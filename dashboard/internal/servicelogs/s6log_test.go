package servicelogs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// s6Now is the fixed clock of the s6-log tests, in local time like the
// timestamps s6-log T writes.
var s6Now = time.Date(2026, 12, 18, 12, 30, 0, 0, time.Local)

// s6Stamp formats t the way s6-log T prints it in the containers, without offset.
func s6Stamp(t time.Time) string {
	return t.Format("2006-01-02 15:04:05.000000000")
}

// s6Line is one s6-log T line for the given time and text: date and time,
// two spaces, text.
func s6Line(t time.Time, text string) string {
	return s6Stamp(t) + "  " + text
}

// writeS6 writes one file of the service folder unit below dir.
func writeS6(t *testing.T, dir, unit, file string, lines ...string) {
	t.Helper()
	folder := filepath.Join(dir, unit)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(folder, file), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newS6Test returns a reader on dir with the fixed clock.
func newS6Test(dir string) *S6LogReader {
	r := NewS6LogReader(dir)
	r.now = func() time.Time { return s6Now }
	return r
}

func TestS6LogReadsArchivesBeforeCurrent(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current",
		s6Line(s6Now.Add(-1*time.Minute), "new"))
	writeS6(t, dir, "dashboard", "@400000006700000001.s",
		s6Line(s6Now.Add(-2*time.Minute), "old"))

	res, err := newS6Test(dir).Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(res.Entries))
	}
	if res.Entries[0].Message != "old" || res.Entries[1].Message != "new" {
		t.Errorf("order = %q, %q; want old, new", res.Entries[0].Message, res.Entries[1].Message)
	}
	if res.Entries[0].Unit != "dashboard" {
		t.Errorf("Unit = %q, want dashboard", res.Entries[0].Unit)
	}
}

func TestS6LogHonoursSinceAndLines(t *testing.T) {
	// LineLimits has no 2, so the limit case uses 101 lines and Lines 100.
	dir := t.TempDir()
	lines := []string{s6Line(s6Now.Add(-20*time.Minute), "twenty")}
	for i := 101; i >= 1; i-- {
		lines = append(lines, s6Line(s6Now.Add(-time.Duration(i)*time.Second), fmt.Sprintf("m%03d", i)))
	}
	writeS6(t, dir, "dashboard", "current", lines...)
	r := newS6Test(dir)

	res, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 15, Lines: 100})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(res.Entries) != 100 {
		t.Fatalf("Lines 100 entries = %d, want 100", len(res.Entries))
	}
	if got := res.Entries[0].Message; got != "m100" {
		t.Errorf("oldest kept = %q, want m100 (the 100 newest of the window)", got)
	}
	if !res.Limited {
		t.Error("100 of 100 lines: Limited = false, want true")
	}

	res, err = r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 15, Lines: 200})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(res.Entries) != 101 {
		t.Fatalf("SinceMinutes 15 entries = %d, want 101 (the 20 minute old line is out)", len(res.Entries))
	}
	if res.Limited {
		t.Error("101 of 200 lines: Limited = true, want false")
	}
}

func TestS6LogCursorContinuesWithoutDuplicates(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current",
		s6Line(s6Now.Add(-10*time.Minute), "first"),
		s6Line(s6Now.Add(-5*time.Minute), "second"))
	r := newS6Test(dir)

	first, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if err != nil {
		t.Fatalf("first Read() error = %v", err)
	}
	if first.Cursor == "" {
		t.Fatal("first Cursor is empty")
	}

	writeS6(t, dir, "dashboard", "current",
		s6Line(s6Now.Add(-10*time.Minute), "first"),
		s6Line(s6Now.Add(-5*time.Minute), "second"),
		s6Line(s6Now.Add(-1*time.Minute), "third"))

	next, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200, Cursor: first.Cursor})
	if err != nil {
		t.Fatalf("Read() with cursor error = %v", err)
	}
	if len(next.Entries) != 1 || next.Entries[0].Message != "third" {
		t.Fatalf("entries after cursor = %+v, want only third", next.Entries)
	}
	if next.Cursor == first.Cursor {
		t.Error("cursor did not advance")
	}
}

func TestS6LogPriorityFromLevelWords(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current",
		s6Line(s6Now.Add(-3*time.Minute), "ERROR x"),
		s6Line(s6Now.Add(-2*time.Minute), "WARNING y"),
		s6Line(s6Now.Add(-1*time.Minute), "terror"),
		s6Line(s6Now.Add(-1*time.Minute), "CRITICAL z"))

	res, err := newS6Test(dir).Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	want := []int{3, 4, 6, 3}
	if len(res.Entries) != len(want) {
		t.Fatalf("entries = %d, want %d", len(res.Entries), len(want))
	}
	for i, p := range want {
		if res.Entries[i].Priority != p {
			t.Errorf("entry %d (%q) priority = %d, want %d", i, res.Entries[i].Message, res.Entries[i].Priority, p)
		}
	}
}

func TestS6LogRejectsUnknownOrMissingUnits(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current", s6Line(s6Now.Add(-1*time.Minute), "x"))
	r := newS6Test(dir)

	for _, unit := range []string{"sshd", "caddy"} {
		_, err := r.Read(context.Background(), Query{Unit: unit, SinceMinutes: 60, Lines: 200})
		if !errors.Is(err, ErrInvalidQuery) {
			t.Errorf("unit %q: Read() error = %v, want ErrInvalidQuery", unit, err)
		}
	}
}

func TestS6LogSkipsLinesWithoutTimestamp(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current",
		"no timestamp here",
		"2026-13-45T99:00:00 bad date",
		s6Line(s6Now.Add(-1*time.Minute), "kept"))

	res, err := newS6Test(dir).Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(res.Entries) != 1 || res.Entries[0].Message != "kept" {
		t.Fatalf("entries = %+v, want only kept", res.Entries)
	}
}

func TestS6LogTimeoutReleasesSlot(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current", s6Line(s6Now.Add(-1*time.Minute), "x"))
	r := newS6Test(dir)
	r.timeout = time.Nanosecond

	_, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Read() with passed deadline error = %v, want ErrTimeout", err)
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	r.timeout = QueryTimeout
	if _, err := r.Read(cancelled, Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200}); err == nil {
		t.Fatal("Read() with cancelled context error = nil, want an error")
	}

	if _, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200}); err != nil {
		t.Fatalf("Read() after timeouts error = %v, want nil (slot must be released)", err)
	}
}

func TestS6LogParsesRealLineAndTVariant(t *testing.T) {
	dir := t.TempDir()
	writeS6(t, dir, "dashboard", "current",
		"2026-12-18 21:46:59.608873271  mqttclient: 2026/12/18 21:46:59 connected, subscribing to homeassistant/+/+/+/config",
		"2026-12-18T21:46:58.000000000 tlayout message")
	r := NewS6LogReader(dir)
	r.now = func() time.Time { return time.Date(2026, 12, 18, 21, 47, 0, 0, time.Local) }

	res, err := r.Read(context.Background(), Query{Unit: "dashboard", SinceMinutes: 60, Lines: 200})
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(res.Entries))
	}
	if got, want := res.Entries[0].Message, "mqttclient: 2026/12/18 21:46:59 connected, subscribing to homeassistant/+/+/+/config"; got != want {
		t.Errorf("real line message = %q, want %q", got, want)
	}
	if got, want := res.Entries[1].Message, "tlayout message"; got != want {
		t.Errorf("T variant message = %q, want %q", got, want)
	}
}
