package haswitch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
)

// settleResultFile ist der Name der Ergebnisdatei aus dem Paket backup.
const settleResultFile = "backup-result.json"

var (
	settleMarkerAt = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	settleNow      = time.Date(2026, 12, 21, 10, 5, 0, 0, time.UTC)
	settleOld      = []byte(`{"broker":"old"}`)
)

// settleRecorder zeichnet die Aufrufe von Settle auf.
type settleRecorder struct {
	applied  [][]byte
	restarts int
	applyErr error
}

func (r *settleRecorder) deps(dataDir string) SettleDeps {
	return SettleDeps{
		DataDir: dataDir,
		ApplyConfig: func(_ context.Context, config []byte) error {
			r.applied = append(r.applied, config)
			return r.applyErr
		},
		Restart: func(_ context.Context) error {
			r.restarts++
			return nil
		},
		Now: func() time.Time { return settleNow },
	}
}

// settleSetup legt eine Marke mit der alten Konfiguration an und schreibt optional ein Ergebnis.
func settleSetup(t *testing.T, target string, result string) string {
	t.Helper()
	dir := t.TempDir()
	m := Marker{
		At:            settleMarkerAt,
		Target:        target,
		Archive:       "archive-1",
		Devices:       3,
		DisabledRules: []RuleRef{{ID: "rule-1"}},
	}
	if err := WriteMarker(dir, m, settleOld); err != nil {
		t.Fatal(err)
	}
	if result != "" {
		if err := os.WriteFile(filepath.Join(dir, settleResultFile), []byte(result), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func settleResult(t *testing.T, ok bool, code string, at time.Time) string {
	t.Helper()
	data, err := json.Marshal(backup.Result{OK: ok, Code: code, FinishedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSettleSuccessHA(t *testing.T) {
	dir := settleSetup(t, "ha", settleResult(t, true, "", settleMarkerAt.Add(time.Minute)))
	rec := &settleRecorder{}

	if err := Settle(context.Background(), rec.deps(dir)); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := State{
		SwitchedAt:    settleMarkerAt,
		Archive:       "archive-1",
		Devices:       3,
		DisabledRules: []RuleRef{{ID: "rule-1"}},
	}
	if s.Dismissed || !reflect.DeepEqual(s.SwitchedAt, want.SwitchedAt) || s.Archive != want.Archive ||
		s.Devices != want.Devices || !reflect.DeepEqual(s.DisabledRules, want.DisabledRules) || s.Failed != "" {
		t.Fatalf("state %+v, want switched state %+v", s, want)
	}
	if len(rec.applied) != 0 || rec.restarts != 0 {
		t.Fatalf("success must not touch the config or restart, applied %d, restarts %d", len(rec.applied), rec.restarts)
	}
	if _, _, ok, _ := ReadMarker(dir); ok {
		t.Fatal("marker still present after settle")
	}
}

func TestSettleSuccessBack(t *testing.T) {
	dir := settleSetup(t, "mqtt", settleResult(t, true, "", settleMarkerAt.Add(time.Minute)))
	rec := &settleRecorder{}

	if err := Settle(context.Background(), rec.deps(dir)); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Dismissed || !s.SwitchedAt.IsZero() || s.Archive != "" || s.Devices != 0 || s.DisabledRules != nil {
		t.Fatalf("state %+v, want dismissed without archive", s)
	}
	if _, _, ok, _ := ReadMarker(dir); ok {
		t.Fatal("marker still present after settle")
	}
}

func TestSettleFailedRestoresConfig(t *testing.T) {
	dir := settleSetup(t, "ha", settleResult(t, false, "apply_failed", settleMarkerAt.Add(time.Minute)))
	rec := &settleRecorder{}

	if err := Settle(context.Background(), rec.deps(dir)); err != nil {
		t.Fatal(err)
	}
	if len(rec.applied) != 1 || string(rec.applied[0]) != string(settleOld) {
		t.Fatalf("applied %q, want the old config once", rec.applied)
	}
	if rec.restarts != 1 {
		t.Fatalf("restarts %d, want 1", rec.restarts)
	}
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Failed != "apply_failed" {
		t.Fatalf("failed %q, want apply_failed", s.Failed)
	}
	if _, _, ok, _ := ReadMarker(dir); ok {
		t.Fatal("marker still present after settle")
	}
}

func TestSettleResultOlderThanMarker(t *testing.T) {
	dir := settleSetup(t, "ha", settleResult(t, true, "", settleMarkerAt.Add(-time.Minute)))
	rec := &settleRecorder{}

	if err := Settle(context.Background(), rec.deps(dir)); err != nil {
		t.Fatal(err)
	}
	if len(rec.applied) != 1 || string(rec.applied[0]) != string(settleOld) || rec.restarts != 1 {
		t.Fatalf("applied %q restarts %d, want the old config and one restart", rec.applied, rec.restarts)
	}
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Failed != "apply_missing" {
		t.Fatalf("failed %q, want apply_missing", s.Failed)
	}
}

func TestSettleNoMarker(t *testing.T) {
	dir := t.TempDir()
	rec := &settleRecorder{}

	if err := Settle(context.Background(), rec.deps(dir)); err != nil {
		t.Fatal(err)
	}
	if len(rec.applied) != 0 || rec.restarts != 0 {
		t.Fatalf("without a marker nothing may run, applied %d, restarts %d", len(rec.applied), rec.restarts)
	}
	if _, err := os.Stat(filepath.Join(dir, StateFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state file written without a marker: %v", err)
	}
}
