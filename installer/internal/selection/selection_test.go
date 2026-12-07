package selection_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
)

func testManifest() *bundle.Manifest {
	return &bundle.Manifest{
		Steps: []bundle.StepEntry{
			{ID: "10", Optional: false},
			{ID: "40", Optional: true, Default: true},
			{ID: "70", Optional: true, Default: true},
			{ID: "83", Optional: true, Default: false, ServiceID: "shelly"},
		},
	}
}

func TestLoadMissingFileSelectsEverything(t *testing.T) {
	s, err := selection.Load(filepath.Join(t.TempDir(), "selection.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !s.Selected("40") || !s.Selected("83") {
		t.Fatalf("a missing selection.json must select every step")
	}
}

func TestLoadUnmentionedStepIsSelected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := os.WriteFile(path, []byte(`{"steps":{"70":false}}`), 0o644); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	s, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !s.Selected("40") {
		t.Fatalf("a step not mentioned in selection.json must be selected")
	}
	if s.Selected("70") {
		t.Fatalf("70 was explicitly deselected")
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "selection.json")
	original := &selection.Selection{Steps: map[string]bool{"40": false, "70": true}}
	if err := selection.Save(path, original); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Selected("40") {
		t.Fatalf("round trip lost the deselection of 40")
	}
	if !loaded.Selected("70") {
		t.Fatalf("round trip lost the selection of 70")
	}
}

func TestDefaultForUsesManifestDefaults(t *testing.T) {
	s := selection.DefaultFor(testManifest())
	if !s.Selected("40") || !s.Selected("70") {
		t.Fatalf("steps defaulting to on must be selected")
	}
	if s.Selected("83") {
		t.Fatalf("a step defaulting to off must not be selected")
	}
	// Core steps never appear in Steps at all -- Selected always answers
	// true for them regardless, and nothing should ever ask.
	if _, present := s.Steps["10"]; present {
		t.Fatalf("a core step must not appear in the selection")
	}
}

func TestSaveNormalisesHAPorts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	original := &selection.Selection{
		Steps:   map[string]bool{"40": true},
		HAPorts: []string{"nordpool", "ecowitt", "nordpool", ""},
	}
	if err := selection.Save(path, original); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{"ecowitt", "nordpool"}
	if !reflect.DeepEqual(loaded.HAPorts, want) {
		t.Fatalf("HAPorts = %v, want %v (sorted, without duplicates or blanks)", loaded.HAPorts, want)
	}
	if len(original.HAPorts) != 4 {
		t.Fatalf("Save changed the caller's HAPorts to %v", original.HAPorts)
	}
}

func TestLoadWithoutHAPorts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := os.WriteFile(path, []byte(`{"steps":{"70":false}}`), 0o644); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	s, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.HAPorts == nil || len(s.HAPorts) != 0 {
		t.Fatalf("HAPorts = %#v, want an empty non-nil list for an old selection.json", s.HAPorts)
	}
}

func saveErrCode(t *testing.T, s *selection.Selection) string {
	t.Helper()
	err := selection.Save(filepath.Join(t.TempDir(), "selection.json"), s)
	var selErr *selection.Error
	if !errors.As(err, &selErr) {
		t.Fatalf("Save err = %v, want *selection.Error", err)
	}
	return selErr.Code
}

func TestSaveRejectsConflict(t *testing.T) {
	s := &selection.Selection{
		Steps:         map[string]bool{},
		HAPorts:       []string{"nina"},
		HAPortsExpert: []string{"nina", "xyz"},
		ExpertDevices: nil,
	}
	if code := saveErrCode(t, s); code != "HA_PORT_CONFLICT" {
		t.Fatalf("code = %q, want HA_PORT_CONFLICT", code)
	}
}

func TestSaveRejectsEmptyDevices(t *testing.T) {
	for _, raw := range []string{`[]`, `{}`, `[1]`, `"x"`, `[{"a":1}`} {
		s := &selection.Selection{
			Steps:         map[string]bool{},
			HAPortsExpert: []string{"xyz"},
			ExpertDevices: map[string]json.RawMessage{"xyz": json.RawMessage(raw)},
		}
		if code := saveErrCode(t, s); code != "HA_EXPERT_DEVICES_INVALID" {
			t.Fatalf("devices %s: code = %q, want HA_EXPERT_DEVICES_INVALID", raw, code)
		}
	}
}

func TestSaveAndLoadExpertPorts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	devices := json.RawMessage(`[{"name":"Inverter"}]`)
	in := &selection.Selection{
		Steps:         map[string]bool{"40": true},
		HAPortsExpert: []string{"xyz", "abc", "xyz"},
		ExpertDevices: map[string]json.RawMessage{"xyz": devices},
	}
	if err := selection.Save(path, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if want := []string{"abc", "xyz"}; !reflect.DeepEqual(loaded.HAPortsExpert, want) {
		t.Fatalf("HAPortsExpert = %v, want %v", loaded.HAPortsExpert, want)
	}
	if got := loaded.ExpertDevices["xyz"]; string(got) == "" {
		t.Fatalf("ExpertDevices lost the file for xyz")
	}
}

func hacsSelection(src selection.ExpertSource) *selection.Selection {
	return &selection.Selection{
		Steps:                map[string]bool{},
		HAPortsExpert:        []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": src},
	}
}

func TestSaveRejectsUnconfirmed(t *testing.T) {
	s := hacsSelection(selection.ExpertSource{Kind: "hacs", Repo: "o/n", Commit: "aaa"})
	if code := saveErrCode(t, s); code != "HA_HACS_NOT_CONFIRMED" {
		t.Fatalf("code = %q, want HA_HACS_NOT_CONFIRMED", code)
	}
}

func TestSaveRejectsStaleConfirmation(t *testing.T) {
	s := hacsSelection(selection.ExpertSource{Kind: "hacs", Repo: "o/n", Commit: "bbb", ConfirmedCommit: "aaa"})
	if code := saveErrCode(t, s); code != "HA_HACS_NOT_CONFIRMED" {
		t.Fatalf("code = %q, want HA_HACS_NOT_CONFIRMED", code)
	}
}

func TestSaveDropsOrphanSource(t *testing.T) {
	s := hacsSelection(selection.ExpertSource{Kind: "hacs", Repo: "o/n", Commit: "aaa", ConfirmedCommit: "aaa"})
	s.HAPortsExpertSources["xyz"] = selection.ExpertSource{Kind: "hacs", Repo: "o/x", Commit: "ccc", ConfirmedCommit: "ccc"}
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := selection.Save(path, s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := loaded.HAPortsExpertSources["xyz"]; ok {
		t.Fatalf("orphan source kept: %v", loaded.HAPortsExpertSources)
	}
	if got := loaded.HAPortsExpertSources["nina"]; got.Commit != "aaa" {
		t.Fatalf("confirmed source lost: %+v", got)
	}
}
