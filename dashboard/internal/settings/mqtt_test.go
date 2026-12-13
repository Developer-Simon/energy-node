package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStorePersistsMQTTConfigWithDefaults(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	got, err := store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if !got.PublishEnergyDevice || got.SimulationActive || got.PublishChainSensors {
		t.Fatalf("got %#v, want the documented defaults before anything is saved", got)
	}

	value := MQTTConfig{
		PublishEnergyDevice: false,
		Metrics:             map[string]bool{"cpu_temp": false},
		EnergySensors:       map[string]bool{"wallbox": false},
		PublishChainSensors: true,
		SimulationActive:    true,
	}
	if err := store.SaveMQTT(value); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, value) {
		t.Fatalf("got %#v, want the saved value round-tripped", got)
	}

	// Eine ältere mqtt.json ohne publish_energy_device fällt beim Laden auf den
	// Default zurück, nicht auf Go's Nullwert.
	partial := []byte(`{"simulation_active": true}`)
	if err := os.WriteFile(filepath.Join(dir, "mqtt.json"), partial, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err = NewStore(dir).LoadMQTT(); err != nil {
		t.Fatal(err)
	} else if !got.PublishEnergyDevice || !got.SimulationActive {
		t.Fatalf("got %#v, want fields absent from the file defaulted on load", got)
	}
}

// Eine mqtt.json aus der Zeit, als die Broker-Verbindung noch darin stand,
// lädt weiter. Die alten Felder werden ignoriert und beim nächsten Speichern
// nicht mehr geschrieben.
func TestLoadMQTTIgnoresRemovedFields(t *testing.T) {
	dir := t.TempDir()
	old := []byte(`{"enabled": true, "host": "10.0.0.5", "port": 8883, "client_id": "dashboard",
		"username": "old", "tls": true, "tls_insecure": false, "keepalive_seconds": 30,
		"clean_session": true, "discovery_prefix": "homeassistant", "connect_timeout_seconds": 10,
		"metrics": {"wifi_signal": false}, "simulation_active": true}`)
	if err := os.WriteFile(filepath.Join(dir, "mqtt.json"), old, 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	got, err := store.LoadMQTT()
	if err != nil {
		t.Fatalf("LoadMQTT: %v", err)
	}
	if got.Metrics["wifi_signal"] || !got.SimulationActive {
		t.Fatalf("Metrics oder SimulationActive nicht geladen: %#v", got)
	}
	if err := store.SaveMQTT(got); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "mqtt.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "host") || strings.Contains(string(saved), "enabled") {
		t.Fatalf("mqtt.json behält alte Felder: %s", saved)
	}
}

// Eine alte Revision mit den entfernten Feldern lässt sich wiederherstellen.
func TestRestoreMQTTIgnoresRemovedFieldsInOldRevision(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	revisionDir := filepath.Join(dir, "revisions", "mqtt")
	if err := os.MkdirAll(revisionDir, 0750); err != nil {
		t.Fatal(err)
	}
	old := []byte(`{"enabled": true, "host": "10.0.0.5", "client_id": "dashboard", "metrics": {"cpu_temp": false}}`)
	if err := os.WriteFile(filepath.Join(revisionDir, "2026-01-01T00-00-00.000000000Z.json"), old, 0600); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.MQTTRevisions()
	if err != nil || len(revisions) != 1 {
		t.Fatalf("MQTTRevisions: %v, %d Revisionen", err, len(revisions))
	}
	restored, err := store.RestoreMQTT(revisions[0].Name)
	if err != nil {
		t.Fatalf("RestoreMQTT: %v", err)
	}
	if !restored.PublishEnergyDevice || restored.Metrics["cpu_temp"] {
		t.Fatalf("wiederhergestellt: %#v", restored)
	}
}

func TestMQTTRevisionsCanBeReadAndRestored(t *testing.T) {
	store := NewStore(t.TempDir())
	first := DefaultMQTT()
	first.SimulationActive = true
	second := first
	second.SimulationActive = false

	if err := store.SaveMQTT(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveMQTT(second); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.MQTTRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d revisions, want 1 (the pre-second-save copy of the first save)", len(revisions))
	}

	restored, err := store.RestoreMQTT(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if !restored.SimulationActive {
		t.Fatalf("got simulation_active=false after restore, want true")
	}
	current, err := store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if !current.SimulationActive {
		t.Fatalf("got current simulation_active=false after restore, want true")
	}
}

func TestMQTTConfigMetricEnabledDefaultsTrue(t *testing.T) {
	if !DefaultMQTT().MetricEnabled("cpu_temp") {
		t.Fatal("MetricEnabled without a map = false, want true")
	}
	cfg := DefaultMQTT()
	cfg.Metrics = map[string]bool{"cpu_temp": false}
	if cfg.MetricEnabled("cpu_temp") {
		t.Fatal("MetricEnabled(cpu_temp) = true after setting false")
	}
	if !cfg.MetricEnabled("ram") {
		t.Fatal("MetricEnabled(ram) = false although only cpu_temp was disabled")
	}
}

func TestMQTTConfigSimulationActiveRoundTrips(t *testing.T) {
	store := NewStore(t.TempDir())
	cfg := DefaultMQTT()
	cfg.SimulationActive = true
	if err := store.SaveMQTT(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadMQTT()
	if err != nil || !got.SimulationActive {
		t.Fatalf("SimulationActive = %v, err %v; want true", got.SimulationActive, err)
	}
}

func TestMQTTConfigPublishEnergyDeviceDefaultsTrue(t *testing.T) {
	if !DefaultMQTT().PublishEnergyDevice {
		t.Fatal("DefaultMQTT().PublishEnergyDevice = false, want true")
	}

	dir := t.TempDir()
	// Datei ohne das neue Feld -> muss beim Laden auf true defaulten.
	partial := []byte(`{"simulation_active": false}`)
	if err := os.WriteFile(filepath.Join(dir, "mqtt.json"), partial, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if !got.PublishEnergyDevice {
		t.Fatalf("PublishEnergyDevice = false after loading a file without the key, want true")
	}

	// Explizit false speichern und laden -> bleibt false.
	off := DefaultMQTT()
	off.PublishEnergyDevice = false
	store := NewStore(t.TempDir())
	if err := store.SaveMQTT(off); err != nil {
		t.Fatal(err)
	}
	if roundTripped, err := store.LoadMQTT(); err != nil {
		t.Fatal(err)
	} else if roundTripped.PublishEnergyDevice {
		t.Fatal("PublishEnergyDevice = true after saving false, want false")
	}
}

func TestMQTTConfigPublishChainSensorsOmitempty(t *testing.T) {
	dir := t.TempDir()
	// Alte mqtt.json ohne das Feld -> false.
	partial := []byte(`{"simulation_active": false}`)
	if err := os.WriteFile(filepath.Join(dir, "mqtt.json"), partial, 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	got, err := store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if got.PublishChainSensors {
		t.Fatal("PublishChainSensors = true for a file without the key, want false")
	}

	// Unveraendert gespeichert: das Feld taucht nicht auf.
	if err := store.SaveMQTT(got); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "mqtt.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "publish_chain_sensors") {
		t.Fatalf("mqtt.json gained publish_chain_sensors while off: %s", saved)
	}

	// Eingeschaltet -> wird gespeichert und geladen.
	on := got
	on.PublishChainSensors = true
	if err := store.SaveMQTT(on); err != nil {
		t.Fatal(err)
	}
	if reloaded, err := NewStore(dir).LoadMQTT(); err != nil || !reloaded.PublishChainSensors {
		t.Fatalf("PublishChainSensors after reload = %v, err %v; want true", reloaded.PublishChainSensors, err)
	}
}
