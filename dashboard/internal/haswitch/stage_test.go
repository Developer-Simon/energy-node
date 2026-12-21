package haswitch

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

const (
	stageEnergy = `{"groups": [{"ref": "mqtt/shelly_wp"}]}`
	stageRules  = `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Wallbox", "enabled": true,
  "conditions": [{"type": "topic_value", "topic": "mqtt/tele/wp/power", "entity_id": "mqtt/shelly_wp_power", "comparison": "above", "value": 5}],
  "actions": []
}]}`
	stageStats = `{"mqtt/shelly_wp_power": {"t": 1234567890123, "v": 0.1}}`
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// stageFixture writes the same three files into dir/data and dir/devices.
func stageFixture(t *testing.T, dir string) (data, devices string) {
	t.Helper()
	data = filepath.Join(dir, "data")
	devices = filepath.Join(dir, "devices")
	writeTestFile(t, filepath.Join(data, "energy.json"), stageEnergy)
	writeTestFile(t, filepath.Join(devices, "automation_rules.json"), stageRules)
	writeTestFile(t, filepath.Join(data, "energystats", "2026-12.json"), stageStats)
	return data, devices
}

func TestTransformWritesSelectionAndRewrites(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	staging := t.TempDir()
	stageFixture(t, staging)

	sel := haselect.File{Version: 1, Devices: map[string]haselect.Decision{}}
	rep, err := Transform(staging, m, sel)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}

	energy := readTestFile(t, filepath.Join(staging, "data", "energy.json"))
	if !strings.Contains(energy, "ha/dev1") || strings.Contains(energy, "mqtt/shelly_wp\"") {
		t.Errorf("energy.json not rewritten:\n%s", energy)
	}
	rules := readTestFile(t, filepath.Join(staging, "devices", "automation_rules.json"))
	if !strings.Contains(rules, "ha/reg1") {
		t.Errorf("automation_rules.json not rewritten:\n%s", rules)
	}
	stats := readTestFile(t, filepath.Join(staging, "data", "energystats", "2026-12.json"))
	if !strings.Contains(stats, "ha/reg1") {
		t.Errorf("energystats not rewritten:\n%s", stats)
	}
	if rep.Areas["rules"] == nil || rep.Areas["map_layout"] == nil {
		t.Errorf("report misses areas: %+v", rep.Areas)
	}

	var got haselect.File
	raw := readTestFile(t, filepath.Join(staging, "data", "ha_selection.json"))
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("ha_selection.json: %v", err)
	}
	if !got.Initialized || got.Version != 1 {
		t.Errorf("ha_selection.json = %+v, want initialized version 1", got)
	}
}

func TestPreviewMatchesTransform(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)

	live := t.TempDir()
	liveData, liveDevices := stageFixture(t, live)
	before := map[string]string{
		"energy": readTestFile(t, filepath.Join(liveData, "energy.json")),
		"rules":  readTestFile(t, filepath.Join(liveDevices, "automation_rules.json")),
		"stats":  readTestFile(t, filepath.Join(liveData, "energystats", "2026-12.json")),
	}

	src := backup.Sources{DataDir: liveData, DevicesDir: liveDevices}
	previewRep, err := Preview(src, m)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}

	staging := t.TempDir()
	stageFixture(t, staging)
	transformRep, err := Transform(staging, m, haselect.File{Version: 1})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}

	if !reflect.DeepEqual(previewRep, transformRep) {
		t.Errorf("reports differ:\npreview   %+v\ntransform %+v", previewRep, transformRep)
	}
	after := map[string]string{
		"energy": readTestFile(t, filepath.Join(liveData, "energy.json")),
		"rules":  readTestFile(t, filepath.Join(liveDevices, "automation_rules.json")),
		"stats":  readTestFile(t, filepath.Join(liveData, "energystats", "2026-12.json")),
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("Preview changed live files")
	}
	if _, err := os.Stat(filepath.Join(liveData, "ha_selection.json")); !os.IsNotExist(err) {
		t.Errorf("Preview wrote ha_selection.json (err %v)", err)
	}
}

func TestPreviewWithRuntimeDir(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)

	data := t.TempDir()
	devices := t.TempDir()
	runtime := t.TempDir()
	writeTestFile(t, filepath.Join(data, "energy.json"), stageEnergy)
	writeTestFile(t, filepath.Join(runtime, "energystats", "2026-12.json"), stageStats)

	src := backup.Sources{DataDir: data, DevicesDir: devices, RuntimeDir: runtime}
	rep, err := Preview(src, m)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if rep.Areas["history"] == nil || rep.Areas["history"].OK == 0 {
		t.Errorf("energystats from runtime_dir not found: %+v", rep.Areas)
	}
}

func TestTransformInvalidJSONNamesFile(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	staging := t.TempDir()
	writeTestFile(t, filepath.Join(staging, "data", "energy.json"), `{"groups": `)

	_, err := Transform(staging, m, haselect.File{Version: 1})
	if err == nil || !strings.Contains(err.Error(), "energy.json") {
		t.Fatalf("Transform error = %v, want one naming energy.json", err)
	}
}

func TestTransformAndPreviewAcceptMissingDirs(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	missing := filepath.Join(t.TempDir(), "none")

	if _, err := Preview(backup.Sources{DataDir: missing, DevicesDir: missing}, m); err != nil {
		t.Errorf("Preview with missing dirs: %v", err)
	}
	if _, err := Transform(missing, m, haselect.File{Version: 1}); err != nil {
		t.Errorf("Transform with missing dirs: %v", err)
	}
}

func TestPreviewCompressedDayProfiles(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)

	data := t.TempDir()
	days := filepath.Join(data, "autolearn", "days")
	if err := os.MkdirAll(days, 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(`{"v": 1, "day": "2026-11-30", "devices": {"mqtt/shelly_wp": {"seen": []}}}`))
	zw.Close()
	writeTestFile(t, filepath.Join(days, "2026-11-30.json.gz"), buf.String())

	src := backup.Sources{DataDir: data, DevicesDir: t.TempDir()}
	rep, err := Preview(src, m)
	if err != nil {
		t.Fatalf("Preview with gzipped day profile: %v", err)
	}
	if rep.Areas["history"] == nil || rep.Areas["history"].OK == 0 {
		t.Errorf("gzipped day profile not counted: %+v", rep.Areas)
	}
}
