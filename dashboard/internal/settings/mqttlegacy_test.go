package settings

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var testCentral = CentralBroker{Host: "127.0.0.1", Port: 1883, Username: "energy"}

// oldMQTTJSON baut eine mqtt.json mit alten Feldern sowie den Werten, die
// jede Migration erhalten muss.
func oldMQTTJSON(t *testing.T, enabled bool, host string, port int, username string, tls bool) []byte {
	t.Helper()
	doc := map[string]any{
		"enabled":                 enabled,
		"host":                    host,
		"port":                    port,
		"client_id":               "dashboard",
		"username":                username,
		"tls":                     tls,
		"tls_insecure":            false,
		"keepalive_seconds":       30,
		"clean_session":           true,
		"discovery_prefix":        "homeassistant",
		"connect_timeout_seconds": 10,
		"metrics":                 map[string]any{"wifi_signal": false},
		"simulation_active":       true,
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func readObject(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func assertFileExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil {
		t.Fatalf("%s fehlt: %v", filepath.Base(path), err)
	}
	if !want && err == nil {
		t.Fatalf("%s sollte fehlen", filepath.Base(path))
	}
	if !want && !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", filepath.Base(path), err)
	}
}

// assertMigratedMQTT prüft, dass mqtt.json nur noch die Nicht-Alt-Felder hat.
func assertMigratedMQTT(t *testing.T, dir string) {
	t.Helper()
	doc := readObject(t, filepath.Join(dir, "mqtt.json"))
	for _, key := range legacyMQTTFields {
		if _, ok := doc[key]; ok {
			t.Fatalf("mqtt.json enthält noch das alte Feld %q", key)
		}
	}
	metrics, ok := doc["metrics"].(map[string]any)
	if !ok || metrics["wifi_signal"] != false {
		t.Fatalf("metrics nicht erhalten: %v", doc["metrics"])
	}
	if doc["simulation_active"] != true {
		t.Fatalf("simulation_active nicht erhalten: %v", doc["simulation_active"])
	}
}

func TestMigrateMQTTWithoutFileChangesNothing(t *testing.T) {
	dir := t.TempDir()
	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}
	assertFileExists(t, filepath.Join(dir, "mqtt.json"), false)
	assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
}

func TestMigrateMQTTWithoutOldFieldsChangesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mqtt.json")
	data := []byte(`{"metrics":{"wifi_signal":false},"simulation_active":true}`)
	writeTestFile(t, path, data)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, data) {
		t.Fatalf("Datei ohne alte Felder wurde geändert: %s", after)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Fatalf("Änderungszeit geändert: %v", info.ModTime())
	}
}

func TestMigrateMQTTDisabledRemovesOldFieldsAndPassword(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, false, "10.0.0.5", 1883, "old", false))
	writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}

	assertMigratedMQTT(t, dir)
	assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), false)
	assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
}

func TestMigrateMQTTSameLoopbackAddressRemovesOldFieldsAndPassword(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, true, "localhost", 1883, "energy", false))
	writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}

	assertMigratedMQTT(t, dir)
	assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), false)
	assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
}

func TestMigrateMQTTDifferentConnectionMovesToLegacy(t *testing.T) {
	cases := []struct {
		name     string
		host     string
		port     int
		username string
		tls      bool
	}{
		{"anderer Host", "192.168.1.20", 1883, "energy", false},
		{"anderer Port", "127.0.0.1", 1884, "energy", false},
		{"anderer Benutzer", "127.0.0.1", 1883, "other", false},
		{"TLS", "127.0.0.1", 1883, "energy", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, true, tc.host, tc.port, tc.username, tc.tls))
			writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))

			if err := MigrateMQTT(dir, testCentral); err != nil {
				t.Fatal(err)
			}

			assertMigratedMQTT(t, dir)
			assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), true)

			info, err := os.Stat(filepath.Join(dir, "mqtt-legacy.json"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Fatalf("Modus der Legacy-Datei: %o", info.Mode().Perm())
			}

			legacy, ok, err := LoadLegacyBroker(dir)
			if err != nil || !ok {
				t.Fatalf("LoadLegacyBroker: ok=%v err=%v", ok, err)
			}
			want := LegacyBroker{Host: tc.host, Port: tc.port, Username: tc.username, ClientID: "dashboard", TLS: tc.tls}
			if legacy != want {
				t.Fatalf("Legacy-Werte %+v, erwartet %+v", legacy, want)
			}
		})
	}
}

func TestMigrateMQTTRerunWithStaleLegacyMatchesFullRun(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, true, "192.168.1.20", 1883, "energy", false))
	writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))
	writeTestFile(t, filepath.Join(dir, "mqtt-legacy.json"), []byte(`{"host":"stale","port":1,"username":"stale"}`))

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}

	assertMigratedMQTT(t, dir)
	assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), true)
	legacy, ok, err := LoadLegacyBroker(dir)
	if err != nil || !ok {
		t.Fatalf("LoadLegacyBroker: ok=%v err=%v", ok, err)
	}
	if legacy.Host != "192.168.1.20" || legacy.Port != 1883 || legacy.Username != "energy" {
		t.Fatalf("Legacy-Datei nicht aus mqtt.json übernommen: %+v", legacy)
	}
}

func TestMigrateMQTTSecondRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, true, "192.168.1.20", 1883, "energy", false))
	writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(dir, "mqtt.json"))
	if err != nil {
		t.Fatal(err)
	}
	legacyFirst, err := os.ReadFile(filepath.Join(dir, "mqtt-legacy.json"))
	if err != nil {
		t.Fatal(err)
	}

	if err := MigrateMQTT(dir, testCentral); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(filepath.Join(dir, "mqtt.json"))
	if err != nil {
		t.Fatal(err)
	}
	legacySecond, err := os.ReadFile(filepath.Join(dir, "mqtt-legacy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) || !bytes.Equal(legacyFirst, legacySecond) {
		t.Fatal("zweiter Lauf hat Dateien verändert")
	}
}

func TestMigrateMQTTBrokenJSONFailsAndKeepsFile(t *testing.T) {
	dir := t.TempDir()
	broken := []byte(`{"enabled": true, "host": `)
	path := filepath.Join(dir, "mqtt.json")
	writeTestFile(t, path, broken)

	if err := MigrateMQTT(dir, testCentral); err == nil {
		t.Fatal("kaputtes JSON muss einen Fehler liefern")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, broken) {
		t.Fatal("kaputtes JSON wurde verändert")
	}
	assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
}

func TestRemoveLegacyBrokerRemovesBothFilesAndToleratesMissing(t *testing.T) {
	dir := t.TempDir()
	if err := RemoveLegacyBroker(dir); err != nil {
		t.Fatalf("fehlende Dateien sind kein Fehler: %v", err)
	}

	writeTestFile(t, filepath.Join(dir, "mqtt-legacy.json"), []byte(`{"host":"10.0.0.5"}`))
	writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))
	if err := RemoveLegacyBroker(dir); err != nil {
		t.Fatal(err)
	}
	assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
	assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), false)
}

func TestMigrateMQTTNotMovedRemovesStaleLegacyFile(t *testing.T) {
	cases := []struct {
		name    string
		enabled bool
		host    string
	}{
		{"deaktiviert", false, "10.0.0.5"},
		{"gleicher Broker", true, "localhost"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "mqtt.json"), oldMQTTJSON(t, tc.enabled, tc.host, 1883, "energy", false))
			writeTestFile(t, filepath.Join(dir, "mqtt_credentials.json"), []byte(`{"password":"x"}`))
			writeTestFile(t, filepath.Join(dir, "mqtt-legacy.json"), []byte(`{"host":"stale","port":1,"username":"stale"}`))

			if err := MigrateMQTT(dir, testCentral); err != nil {
				t.Fatal(err)
			}

			assertMigratedMQTT(t, dir)
			assertFileExists(t, filepath.Join(dir, "mqtt-legacy.json"), false)
			assertFileExists(t, filepath.Join(dir, "mqtt_credentials.json"), false)
		})
	}
}
