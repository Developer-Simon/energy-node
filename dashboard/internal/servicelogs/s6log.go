package servicelogs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultS6LogDir holds one folder per service with s6-log's current and
// archived files (@<tai64n>.s).
const DefaultS6LogDir = "/data/logs"

// s6TimeLayout is the timestamp s6-log T writes in the containers: date and
// time separated by a space, nanoseconds, no offset. The text follows after
// two spaces. s6TimeLayoutT is the ISO 8601 variant with a T, accepted too.
const (
	s6TimeLayout  = "2006-01-02 15:04:05.999999999"
	s6TimeLayoutT = "2006-01-02T15:04:05.999999999"
)

var (
	s6ErrorWord   = regexp.MustCompile(`\b(ERROR|CRITICAL)\b`)
	s6WarningWord = regexp.MustCompile(`\bWARNING\b`)
)

// S6LogReader reads the s6-log folders below dir in the same shape as the
// journal Reader: one folder per unit, archives first, then current.
type S6LogReader struct {
	dir     string
	now     func() time.Time
	timeout time.Duration
	sem     chan struct{}
}

// NewS6LogReader reads the s6-log folders below dir. Only units in Units
// with a folder below dir are valid.
func NewS6LogReader(dir string) *S6LogReader {
	return &S6LogReader{
		dir:     dir,
		now:     time.Now,
		timeout: QueryTimeout,
		sem:     make(chan struct{}, MaxConcurrent),
	}
}

// Read validates the query, reads the unit's folder and returns the matching
// entries. Without a cursor it gives the newest lines of the last SinceMinutes,
// with a cursor the lines after it, oldest first, at most Lines of them.
func (r *S6LogReader) Read(ctx context.Context, q Query) (Result, error) {
	checked := q
	checked.Cursor = ""
	if err := checked.ValidateWith(nil); err != nil {
		return Result{}, err
	}
	folder := filepath.Join(r.dir, q.Unit)
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		return Result{}, fmt.Errorf("%w: no log folder for unit %q", ErrInvalidQuery, q.Unit)
	}
	var cursor time.Time
	if q.Cursor != "" {
		parsed, err := time.Parse(time.RFC3339Nano, q.Cursor)
		if err != nil || len(q.Cursor) > maxCursorLen {
			return Result{}, fmt.Errorf("%w: cursor", ErrInvalidQuery)
		}
		cursor = parsed
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		return Result{}, ErrBusy
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	now := r.now()
	cutoff := now.Add(-time.Duration(q.SinceMinutes) * time.Minute)
	kept, err := readS6Folder(ctx, folder)
	if err != nil {
		return Result{}, err
	}
	candidates := make([]s6Record, 0, len(kept))
	for _, line := range kept {
		if q.Cursor != "" {
			if line.time.After(cursor) {
				candidates = append(candidates, line)
			}
		} else if line.time.After(cutoff) {
			candidates = append(candidates, line)
		}
	}
	if q.Cursor == "" && len(candidates) > q.Lines {
		candidates = candidates[len(candidates)-q.Lines:]
	} else if q.Cursor != "" && len(candidates) > q.Lines {
		candidates = candidates[:q.Lines]
	}

	result := Result{Entries: []Entry{}, Cursor: q.Cursor}
	needle := strings.ToLower(q.Filter)
	for _, line := range candidates {
		entry := s6Entry(q.Unit, line)
		result.Cursor = line.time.Format(time.RFC3339Nano)
		if needle == "" || strings.Contains(strings.ToLower(entry.Message), needle) {
			result.Entries = append(result.Entries, entry)
		}
	}
	result.Limited = len(candidates) == q.Lines
	return result, nil
}

// s6Record is one timestamped line of an s6-log file.
type s6Record struct {
	time time.Time
	text string
}

// readS6Folder reads the archives in name order, then current, and returns
// the lines with a valid timestamp in file order.
func readS6Folder(ctx context.Context, folder string) ([]s6Record, error) {
	archives, _ := filepath.Glob(filepath.Join(folder, "@*.s"))
	sort.Strings(archives)
	files := append(archives, filepath.Join(folder, "current"))

	lines := []s6Record{}
	for _, path := range files {
		fileLines, err := readS6File(ctx, path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, s6ReadError(err)
		}
		lines = append(lines, fileLines...)
	}
	return lines, nil
}

// readS6File returns the lines of one s6-log file that start with a valid
// timestamp. Other lines are skipped.
func readS6File(ctx context.Context, path string) ([]s6Record, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var lines []s6Record
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxScanLine)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if ts, text, ok := parseS6Line(scanner.Text()); ok {
			lines = append(lines, s6Record{time: ts, text: text})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

// parseS6Line splits one s6-log T line into its timestamp and text. The
// timestamp is the date and time fields (T variant as one field), the text
// is the rest with leading spaces removed. A line without a valid timestamp
// gives false.
func parseS6Line(raw string) (time.Time, string, bool) {
	if stamp, text, found := strings.Cut(raw, " "); found {
		if ts, err := time.ParseInLocation(s6TimeLayoutT, stamp, time.Local); err == nil {
			return ts, text, true
		}
	}
	date, rest, found := strings.Cut(raw, " ")
	if !found {
		return time.Time{}, "", false
	}
	clock, text, _ := strings.Cut(rest, " ")
	ts, err := time.ParseInLocation(s6TimeLayout, date+" "+clock, time.Local)
	if err != nil {
		return time.Time{}, "", false
	}
	return ts, strings.TrimLeft(text, " "), true
}

// s6ReadError maps a failed read to the package errors: a passed deadline is
// ErrTimeout as in the journal Reader, anything else is ErrJournal.
func s6ReadError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	return fmt.Errorf("%w: %s", ErrJournal, err)
}

// s6Entry builds the entry of one line: priority from the level words, the
// message cut to MaxMessageRunes.
func s6Entry(unit string, line s6Record) Entry {
	prio := 6
	switch {
	case s6ErrorWord.MatchString(line.text):
		prio = 3
	case s6WarningWord.MatchString(line.text):
		prio = 4
	}

	msg := line.text
	truncated := false
	if utf8.RuneCountInString(msg) > MaxMessageRunes {
		msg = string([]rune(msg)[:MaxMessageRunes])
		truncated = true
	}
	return Entry{
		Time:      line.time,
		Priority:  prio,
		Unit:      unit,
		Message:   msg,
		Truncated: truncated,
	}
}
