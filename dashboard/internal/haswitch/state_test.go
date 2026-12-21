package haswitch

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var stateTestTime = time.Date(2026, 12, 21, 10, 30, 0, 0, time.UTC)

func TestLoadStateMissingFileReturnsVersionOne(t *testing.T) {
	s, err := LoadState(t.TempDir())
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if s.Version != 1 {
		t.Errorf("Version = %d, want 1", s.Version)
	}
	if s.Dismissed || !s.SwitchedAt.IsZero() || s.Archive != "" || s.Devices != 0 || s.DisabledRules != nil || s.Failed != "" {
		t.Errorf("missing file must yield the zero state, got %+v", s)
	}
}

func TestSaveAndLoadStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := State{
		Version:       1,
		Dismissed:     true,
		SwitchedAt:    stateTestTime,
		Archive:       "backup-2026-12-21.tar.gz",
		Devices:       7,
		DisabledRules: []RuleRef{{ID: "r1", Name: "Wallbox"}},
		Failed:        "restart fehlgeschlagen",
	}
	if err := SaveState(dir, want); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip mismatch:\n got  %+v\n want %+v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, StateFile)); err != nil {
		t.Errorf("state file not written under %s: %v", StateFile, err)
	}
}

func TestLoadStateCorruptFileReturnsError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, StateFile), []byte("{kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(dir); err == nil {
		t.Error("LoadState on corrupt JSON returned no error")
	}
}

func TestWriteAndReadMarkerRoundTrip(t *testing.T) {
	dir := t.TempDir()
	m := Marker{
		At:            stateTestTime,
		Target:        "ha",
		Archive:       "backup.tar.gz",
		Devices:       3,
		DisabledRules: []RuleRef{{ID: "a1", Name: "Pumpe"}},
	}
	previous := []byte(`{"mqtt_host": "alt"}`)
	if err := WriteMarker(dir, m, previous); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}
	got, cfg, ok, err := ReadMarker(dir)
	if err != nil {
		t.Fatalf("ReadMarker: %v", err)
	}
	if !ok {
		t.Fatal("ReadMarker reports no marker after WriteMarker")
	}
	if !reflect.DeepEqual(got, m) {
		t.Errorf("marker mismatch:\n got  %+v\n want %+v", got, m)
	}
	if string(cfg) != string(previous) {
		t.Errorf("previous config = %q, want %q", cfg, previous)
	}
}

func TestReadMarkerMissingFolder(t *testing.T) {
	m, cfg, ok, err := ReadMarker(t.TempDir())
	if err != nil {
		t.Fatalf("ReadMarker on missing folder: %v", err)
	}
	if ok {
		t.Error("ok = true without a marker")
	}
	if !reflect.DeepEqual(m, Marker{}) || cfg != nil {
		t.Errorf("expected zero marker and nil config, got %+v, %q", m, cfg)
	}
}

func TestReadMarkerCorruptReturnsError(t *testing.T) {
	dir := t.TempDir()
	pending := filepath.Join(dir, PendingDir)
	if err := os.MkdirAll(pending, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pending, "marker.json"), []byte("{kaputt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := ReadMarker(dir); err == nil {
		t.Error("ReadMarker on corrupt marker returned no error")
	}
}

func TestRemoveMarker(t *testing.T) {
	dir := t.TempDir()
	if err := RemoveMarker(dir); err != nil {
		t.Errorf("RemoveMarker on missing folder: %v", err)
	}
	if err := WriteMarker(dir, Marker{At: stateTestTime, Target: "mqtt"}, []byte("{}")); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}
	if err := RemoveMarker(dir); err != nil {
		t.Fatalf("RemoveMarker: %v", err)
	}
	if _, _, ok, err := ReadMarker(dir); err != nil || ok {
		t.Errorf("after RemoveMarker: ok=%v err=%v, want no marker", ok, err)
	}
}
