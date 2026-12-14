// Package servicelogs reads journal entries of allowlisted services through
// the system action helper.
package servicelogs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var Units = []string{"dashboard", "updater", "automation", "battery-soc", "shelly",
	"trucki", "tuya", "apsystems", "mosquitto", "caddy", "tailscale"}

// DefaultPortManifestDir holds the manifests of the installed Home Assistant
// ports. Their ha-<domain> units are allowed next to the fixed Units.
// ENERGY_NODE_PORT_MANIFEST_DIR replaces it, so the local demo, which runs
// without root, can show its own port manifests.
var DefaultPortManifestDir = portManifestDirFromEnv()

func portManifestDirFromEnv() string {
	if dir := strings.TrimSpace(os.Getenv("ENERGY_NODE_PORT_MANIFEST_DIR")); dir != "" {
		return dir
	}
	return "/etc/energy-node/manifests"
}

// portKeyPattern is the shape of a Home Assistant port unit key.
var portKeyPattern = regexp.MustCompile(`^ha-[a-z0-9_]{1,40}$`)

var SinceMinutes = []int{15, 60, 360, 1440, 10080}
var LineLimits = []int{100, 200, 500, 1000}

const (
	DefaultUnit         = "dashboard"
	DefaultSinceMinutes = 60
	DefaultLines        = 200
	MaxMessageRunes     = 2000
	MaxConcurrent       = 2
	QueryTimeout        = 10 * time.Second
)

const (
	maxCursorLen = 256
	maxFilterLen = 200
)

type Query struct {
	Unit         string
	SinceMinutes int
	Lines        int
	Cursor       string // leer = erste Abfrage
	Filter       string // Teilstring, Groß-/Kleinschreibung egal, max. 200 Runes
}

type Entry struct {
	Time      time.Time `json:"time"`
	Priority  int       `json:"priority"` // 0..7, fehlt im Journal → 6
	Unit      string    `json:"unit"`     // _SYSTEMD_UNIT
	Message   string    `json:"message"`
	Truncated bool      `json:"truncated,omitempty"`
}

type Result struct {
	Entries []Entry `json:"entries"` // nie nil, älteste zuerst
	Cursor  string  `json:"cursor"`  // __CURSOR der letzten GEHOLTEN Zeile, sonst Query.Cursor
	Limited bool    `json:"limited"` // Anzahl geholter Zeilen == Query.Lines
}

var (
	ErrInvalidQuery = errors.New("invalid log query")
	ErrNotPermitted = errors.New("journal access not permitted")
	ErrJournal      = errors.New("journal read failed")
	ErrTimeout      = errors.New("journal read timed out")
	ErrBusy         = errors.New("too many journal reads")
)

type Runner interface {
	Run(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

// portManifest is one ha_<domain>.json manifest in a port manifest directory
// that carries an ha_port entry: its journal unit, whether it is an
// expert-mode port (ha_port.expert == true, not signed) and whether it is a
// HACS port (ha_port.hacs == true, also expert).
type portManifest struct {
	unit   string
	expert bool
	hacs   bool
}

// portManifests reads ha_<domain>.json in manifestDir. A missing directory
// gives none.
func portManifests(manifestDir string) []portManifest {
	found := []portManifest{}
	paths, _ := filepath.Glob(filepath.Join(manifestDir, "ha_*.json"))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var manifest map[string]json.RawMessage
		if json.Unmarshal(raw, &manifest) != nil {
			continue
		}
		port, ok := manifest["ha_port"]
		if !ok {
			continue
		}
		domain := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "ha_"), ".json")
		if unit := "ha-" + domain; portKeyPattern.MatchString(unit) {
			expert, hacs := portFlags(port)
			found = append(found, portManifest{unit: unit, expert: expert, hacs: hacs})
		}
	}
	return found
}

// portFlags reports whether an ha_port entry marks an expert-mode port and
// whether it marks a HACS port.
func portFlags(raw json.RawMessage) (expert, hacs bool) {
	var port struct {
		Expert bool `json:"expert"`
		HACS   bool `json:"hacs"`
	}
	if json.Unmarshal(raw, &port) != nil {
		return false, false
	}
	return port.Expert, port.HACS
}

// PortUnits returns ha-<domain> for every ha_<domain>.json manifest in
// manifestDir that has an ha_port entry. A missing directory gives no units.
func PortUnits(manifestDir string) []string {
	units := []string{}
	for _, manifest := range portManifests(manifestDir) {
		units = append(units, manifest.unit)
	}
	return units
}

// PortExpertUnits returns the port units of PortUnits whose manifest marks
// them as expert-mode ports (not signed).
func PortExpertUnits(manifestDir string) []string {
	units := []string{}
	for _, manifest := range portManifests(manifestDir) {
		if manifest.expert {
			units = append(units, manifest.unit)
		}
	}
	return units
}

// PortHacsUnits returns the port units of PortUnits whose manifest marks them
// as HACS ports. They are expert ports too, see PortExpertUnits.
func PortHacsUnits(manifestDir string) []string {
	units := []string{}
	for _, manifest := range portManifests(manifestDir) {
		if manifest.hacs {
			units = append(units, manifest.unit)
		}
	}
	return units
}

// PortTitles returns the manifest titles of the Home Assistant ports in
// manifestDir, keyed by service_id (ha_<domain>). Only manifests whose
// service_id starts with ha_ and whose ha_port carries a non-empty title
// count. A missing directory or a broken file is skipped.
func PortTitles(manifestDir string) map[string]map[string]string {
	titles := map[string]map[string]string{}
	paths, _ := filepath.Glob(filepath.Join(manifestDir, "ha_*.json"))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var manifest struct {
			ServiceID string `json:"service_id"`
			HAPort    struct {
				Title map[string]string `json:"title"`
			} `json:"ha_port"`
		}
		if json.Unmarshal(raw, &manifest) != nil {
			continue
		}
		if !strings.HasPrefix(manifest.ServiceID, "ha_") || len(manifest.HAPort.Title) == 0 {
			continue
		}
		titles[manifest.ServiceID] = manifest.HAPort.Title
	}
	return titles
}

// Validate checks every field against the allowlists. The cursor must match
// what the helper accepts (prefix "s=", at most 256 characters, only
// [A-Za-z0-9=;]), so an invalid cursor is rejected before any sudo call.
func (q Query) Validate() error {
	return q.ValidateWith(nil)
}

// ValidateWith is Validate with extra allowed unit keys, such as the port
// units from PortUnits. An extra key must also match portKeyPattern.
func (q Query) ValidateWith(extra []string) error {
	allowed := slices.Contains(Units, q.Unit) ||
		(slices.Contains(extra, q.Unit) && portKeyPattern.MatchString(q.Unit))
	if !allowed {
		return fmt.Errorf("%w: unit %q", ErrInvalidQuery, q.Unit)
	}
	if !slices.Contains(SinceMinutes, q.SinceMinutes) {
		return fmt.Errorf("%w: since %d", ErrInvalidQuery, q.SinceMinutes)
	}
	if !slices.Contains(LineLimits, q.Lines) {
		return fmt.Errorf("%w: lines %d", ErrInvalidQuery, q.Lines)
	}
	if q.Cursor != "" {
		if !strings.HasPrefix(q.Cursor, "s=") || len(q.Cursor) > maxCursorLen {
			return fmt.Errorf("%w: cursor", ErrInvalidQuery)
		}
		for _, c := range q.Cursor {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '=' || c == ';') {
				return fmt.Errorf("%w: cursor", ErrInvalidQuery)
			}
		}
	}
	if utf8.RuneCountInString(q.Filter) > maxFilterLen {
		return fmt.Errorf("%w: filter longer than %d characters", ErrInvalidQuery, maxFilterLen)
	}
	return nil
}

const maxScanLine = 1 << 20

// Reader runs the system action helper's read-journal action for one query at
// a time per slot, and never more than MaxConcurrent at once.
type Reader struct {
	runner          Runner
	helper          string
	timeout         time.Duration
	sem             chan struct{}
	portManifestDir string
}

// NewReader returns a Reader that calls helper through sudo. A nil runner
// executes the real commands.
func NewReader(runner Runner, helper string) *Reader {
	if runner == nil {
		runner = execRunner{}
	}
	return &Reader{
		runner:          runner,
		helper:          helper,
		timeout:         QueryTimeout,
		sem:             make(chan struct{}, MaxConcurrent),
		portManifestDir: DefaultPortManifestDir,
	}
}

// Read validates the query, runs the helper and returns the matching entries.
// The filter is applied here, the cursor advances past every fetched line.
func (r *Reader) Read(ctx context.Context, q Query) (Result, error) {
	if err := q.ValidateWith(PortUnits(r.portManifestDir)); err != nil {
		return Result{}, err
	}

	select {
	case r.sem <- struct{}{}:
		defer func() { <-r.sem }()
	default:
		return Result{}, ErrBusy
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	args := []string{"-n", r.helper, "read-journal", q.Unit, strconv.Itoa(q.SinceMinutes), strconv.Itoa(q.Lines)}
	if q.Cursor != "" {
		args = append(args, q.Cursor)
	}
	stdout, stderr, err := r.runner.Run(ctx, "sudo", args...)
	if err != nil {
		return Result{}, mapRunError(ctx, err, stderr)
	}

	result := Result{Entries: []Entry{}, Cursor: q.Cursor}
	needle := strings.ToLower(q.Filter)
	fetched := 0
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(make([]byte, 0, 64*1024), maxScanLine)
	for scanner.Scan() {
		entry, cursor, ok := parseLine(scanner.Bytes())
		if !ok {
			continue
		}
		fetched++
		result.Cursor = cursor
		if needle == "" || strings.Contains(strings.ToLower(entry.Message), needle) {
			result.Entries = append(result.Entries, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		return Result{}, fmt.Errorf("%w: %s", ErrJournal, err)
	}
	result.Limited = fetched == q.Lines
	return result, nil
}

// mapRunError turns a failed helper call into one of the package errors. The
// checks run in this order: deadline, sudo refusal, helper rejection, rest.
func mapRunError(ctx context.Context, err error, stderr []byte) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrTimeout
	}
	detail := firstStderrLine(stderr)
	if strings.HasPrefix(detail, "sudo:") {
		return fmt.Errorf("%w: %s", ErrNotPermitted, detail)
	}
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) && (exit.ExitCode() == 64 || exit.ExitCode() == 65) {
		return fmt.Errorf("%w: helper rejected the query", ErrInvalidQuery)
	}
	if detail == "" {
		return ErrJournal
	}
	return fmt.Errorf("%w: %s", ErrJournal, detail)
}

// firstStderrLine returns the first non-empty stderr line, cut to 200 characters.
func firstStderrLine(stderr []byte) string {
	for _, line := range strings.Split(string(stderr), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if utf8.RuneCountInString(line) > 200 {
			line = string([]rune(line)[:200])
		}
		return line
	}
	return ""
}

// execRunner runs real commands and collects their output.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}
