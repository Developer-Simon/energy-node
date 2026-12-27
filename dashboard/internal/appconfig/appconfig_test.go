package appconfig_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

func validDocument() map[string]any {
	var document map[string]any
	raw, err := os.ReadFile(filepath.Join("energy-node.config.json"))
	if err != nil {
		panic("Vorlage energy-node.config.json fehlt: " + err.Error())
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		panic("Vorlage ist kein gueltiges JSON: " + err.Error())
	}
	return document
}

func writeConfig(t *testing.T, document map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	return path
}

func TestLoadReadsEverySection(t *testing.T) {
	cfg, err := appconfig.Load(writeConfig(t, validDocument()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MQTT.Host == "" || cfg.MQTT.Port == 0 {
		t.Fatalf("mqtt unvollstaendig: %+v", cfg.MQTT)
	}
	if cfg.Dashboard.Port == 0 || cfg.Dashboard.BindAddress == "" {
		t.Fatalf("dashboard unvollstaendig: %+v", cfg.Dashboard)
	}
	if cfg.Paths.DevicesDir == "" || cfg.Paths.DataDir == "" {
		t.Fatalf("paths unvollstaendig: %+v", cfg.Paths)
	}
	if got, want := cfg.DevicesConfig("shelly"), filepath.Join(cfg.Paths.DevicesDir, "shelly_devices.json"); got != want {
		t.Fatalf("DevicesConfig = %q, erwartet %q", got, want)
	}
	if got, want := cfg.ShellyPresets(), filepath.Join(cfg.Paths.DevicesDir, "shelly_presets.json"); got != want {
		t.Fatalf("ShellyPresets = %q, erwartet %q", got, want)
	}
}

func TestLoadReadsDashboardNodeFields(t *testing.T) {
	cfg, err := appconfig.Load(writeConfig(t, validDocument()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Dashboard.NodeDeviceID != "energy_node" {
		t.Fatalf("NodeDeviceID = %q, want energy_node", cfg.Dashboard.NodeDeviceID)
	}
	if cfg.Dashboard.NodeDeviceName != "Energy Node" {
		t.Fatalf("NodeDeviceName = %q, want Energy Node", cfg.Dashboard.NodeDeviceName)
	}
	if cfg.Dashboard.NodePollIntervalS != 60 || cfg.Dashboard.NodeDiagnosticPollMultiplier != 10 {
		t.Fatalf("node poll = %v / %v, want 60 / 10", cfg.Dashboard.NodePollIntervalS, cfg.Dashboard.NodeDiagnosticPollMultiplier)
	}
	if got := cfg.Services["apsystems"].PollIntervalS; got != 60 {
		t.Fatalf("Services[apsystems].PollIntervalS = %v, want 60", got)
	}
}

func TestLoadRejectsMissingFile(t *testing.T) {
	_, err := appconfig.Load(filepath.Join(t.TempDir(), "fehlt.json"))
	if err == nil || !strings.Contains(err.Error(), "fehlt.json") {
		t.Fatalf("erwartet Fehler mit Dateiname, bekam %v", err)
	}
}

func TestLoadRejectsInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := appconfig.Load(path); err == nil {
		t.Fatal("erwartet Fehler bei ungueltigem JSON")
	}
}

func TestLoadRejectsWrongType(t *testing.T) {
	document := validDocument()
	document["dashboard"].(map[string]any)["port"] = "8080"
	if _, err := appconfig.Load(writeConfig(t, document)); err == nil {
		t.Fatal("erwartet Fehler bei falschem Typ")
	}
}

func TestLoadMigratesSchemaVersionOneInMemory(t *testing.T) {
	path := writeConfig(t, v1Document())

	cfg, err := appconfig.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.SchemaVersion != 2 {
		t.Fatalf("SchemaVersion = %d, want 2", cfg.SchemaVersion)
	}
	if cfg.Dashboard.NodeDeviceID != "energy_node" {
		t.Fatalf("NodeDeviceID = %q, want energy_node", cfg.Dashboard.NodeDeviceID)
	}
	if cfg.Dashboard.NodePollIntervalS != 60 || cfg.Dashboard.NodeDiagnosticPollMultiplier != 10 {
		t.Fatalf("node poll = %v / %v, want 60 / 10", cfg.Dashboard.NodePollIntervalS, cfg.Dashboard.NodeDiagnosticPollMultiplier)
	}

	// Load schreibt nichts zurueck - das Persistieren laeuft ueber den
	// privilegierten Helper in cmd/dashboard, nicht aus diesem Paket.
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Datei nicht mehr lesbar: %v", err)
	}
	var disk map[string]any
	if err := json.Unmarshal(onDisk, &disk); err != nil {
		t.Fatalf("Datei ist kein JSON: %v", err)
	}
	if disk["schema_version"] != float64(1) {
		t.Fatalf("Load hat die Datei veraendert: schema_version %v, want 1", disk["schema_version"])
	}
	if _, err := os.Stat(path + ".v1-backup"); !os.IsNotExist(err) {
		t.Fatalf("Load hat eine Sicherung angelegt (%v), soll es aber nicht", err)
	}
}

func TestIsSchemaVersionOne(t *testing.T) {
	one, _ := json.Marshal(v1Document())
	if !appconfig.IsSchemaVersionOne(one) {
		t.Fatal("schema_version 1 nicht erkannt")
	}
	two, _ := json.Marshal(validDocument())
	if appconfig.IsSchemaVersionOne(two) {
		t.Fatal("schema_version 2 faelschlich als 1 erkannt")
	}
	if appconfig.IsSchemaVersionOne([]byte("{")) {
		t.Fatal("kaputtes JSON als schema_version 1 erkannt")
	}
}

func TestLoadRejectsSchemaVersionMismatch(t *testing.T) {
	document := validDocument()
	document["schema_version"] = float64(99)
	_, err := appconfig.Load(writeConfig(t, document))
	if err == nil || !strings.Contains(err.Error(), "schema_version") {
		t.Fatalf("erwartet schema_version-Fehler, bekam %v", err)
	}
}

func TestLoadRejectsMissingSection(t *testing.T) {
	document := validDocument()
	delete(document, "tinytuya")
	if _, err := appconfig.Load(writeConfig(t, document)); err == nil {
		t.Fatal("erwartet Fehler bei fehlendem Abschnitt")
	}
}

func TestMQTTPasswordReadsFileAndTrims(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "mqtt.pw")
	if err := os.WriteFile(secret, []byte("geheim\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	document := validDocument()
	document["mqtt"].(map[string]any)["password_file"] = secret
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	password, err := cfg.MQTTPassword()
	if err != nil || password != "geheim" {
		t.Fatalf("MQTTPassword = %q, %v", password, err)
	}
}

func TestMQTTPasswordMissingFileNamesFile(t *testing.T) {
	document := validDocument()
	document["mqtt"].(map[string]any)["password_file"] = filepath.Join(t.TempDir(), "mqtt.pw")
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := cfg.MQTTPassword(); err == nil || !strings.Contains(err.Error(), "mqtt.pw") {
		t.Fatalf("erwartet Fehler mit Dateiname, bekam %v", err)
	}
}

func TestEmptyPasswordFileFieldMeansNoPassword(t *testing.T) {
	document := validDocument()
	document["mqtt"].(map[string]any)["password_file"] = ""
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	password, err := cfg.MQTTPassword()
	if err != nil || password != "" {
		t.Fatalf("MQTTPassword = %q, %v", password, err)
	}
}

func TestValidateSecretPaths(t *testing.T) {
	allowed := validDocument()
	allowed["mqtt"].(map[string]any)["password_file"] = "/etc/energy-node/mqtt.pw"
	allowed["dashboard"].(map[string]any)["admin_password_file"] = "/etc/energy-node-dashboard/auth.pw"
	raw, _ := json.Marshal(allowed)
	if err := appconfig.ValidateSecretPaths(raw); err != nil {
		t.Fatalf("erlaubte Pfade abgelehnt: %v", err)
	}

	for _, bad := range []string{"/etc/shadow", "/home/energynode/mqtt.pw", "/etc/energy-node/../shadow", "relativ.pw"} {
		document := validDocument()
		document["mqtt"].(map[string]any)["password_file"] = bad
		raw, _ := json.Marshal(document)
		if err := appconfig.ValidateSecretPaths(raw); err == nil {
			t.Fatalf("Pfad %q haette abgelehnt werden muessen", bad)
		}
	}

	empty := validDocument()
	empty["mqtt"].(map[string]any)["password_file"] = ""
	raw, _ = json.Marshal(empty)
	if err := appconfig.ValidateSecretPaths(raw); err != nil {
		t.Fatalf("leerer Pfad abgelehnt: %v", err)
	}
}

// Die Ablehnung muss einen Katalogschluessel mit den Rohwerten tragen, damit
// die Oberflaeche sie uebersetzen kann (statt eines festen deutschen Satzes).
func TestValidateSecretPathsErrorsCarryCatalogKeys(t *testing.T) {
	cases := []struct {
		value   string
		wantKey string
	}{
		{"/etc/shadow", "error.path_not_allowed.outside"},
		{"relativ.pw", "error.path_not_allowed.relative"},
	}
	for _, tc := range cases {
		document := validDocument()
		document["dashboard"].(map[string]any)["admin_password_file"] = tc.value
		raw, _ := json.Marshal(document)
		err := appconfig.ValidateSecretPaths(raw)
		typed, ok := uierror.From(err)
		if !ok {
			t.Fatalf("%q: err = %v, want *uierror.Error", tc.value, err)
		}
		if typed.Key != tc.wantKey {
			t.Fatalf("%q: key = %q, want %q", tc.value, typed.Key, tc.wantKey)
		}
		if typed.Params["field"] != "dashboard.admin_password_file" || typed.Params["path"] != tc.value {
			t.Fatalf("%q: params = %v", tc.value, typed.Params)
		}
	}
}

func TestSchemaAllowsInstalledServicesBlock(t *testing.T) {
	document := validDocument()
	document["installed_services"] = map[string]any{
		"apsystems":   true,
		"automation":  false,
		"battery_soc": true,
		"shelly":      true,
		"tailscale":   false,
		"trucki":      true,
		"tuya":        true,
	}
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("Load mit installed_services: %v", err)
	}
}

// Seit I2 ist additionalProperties fuer installed_services kein hartes
// "false" mehr, sondern {"type": "boolean"} - ein neuer, dem Schema noch
// unbekannter Dienst darf also erscheinen (Vorwaertskompatibilitaet fuer
// einen kuenftigen achten Dienst), solange sein Wert ein Boolean bleibt.
// Diese Grenze prueft der Test jetzt: ein unbekannter Schluessel mit einem
// Nicht-Boolean-Wert soll weiterhin am Schema scheitern.
func TestSchemaRejectsUnknownInstalledServicesKeyWithNonBooleanValue(t *testing.T) {
	document := validDocument()
	document["installed_services"] = map[string]any{"unbekannt": "an"}
	if _, err := appconfig.Load(writeConfig(t, document)); err == nil {
		t.Fatal("erwartete einen Schema-Fehler fuer einen unbekannten Schluessel mit Nicht-Boolean-Wert")
	}
}

func TestSchemaAcceptsUnknownBooleanInstalledServicesKey(t *testing.T) {
	document := validDocument()
	document["installed_services"] = map[string]any{"unbekannt": true}
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("ein unbekannter, aber boolescher Schluessel sollte akzeptiert werden: %v", err)
	}
}

func TestSchemaInstalledServicesBlockIsOptional(t *testing.T) {
	document := validDocument()
	delete(document, "installed_services")
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("Load ohne installed_services: %v", err)
	}
}

func TestServiceInstalledDefaultsToTrueWithoutBlock(t *testing.T) {
	document := validDocument()
	delete(document, "installed_services")
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for _, key := range []string{"automation", "tailscale", "tuya", "irrelevant"} {
		if !cfg.ServiceInstalled(key) {
			t.Fatalf("ServiceInstalled(%q) = false, erwartet true ohne Block", key)
		}
	}
}

func TestServiceInstalledRespectsBlock(t *testing.T) {
	document := validDocument()
	document["installed_services"] = map[string]any{
		"automation": false,
		"tailscale":  true,
	}
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ServiceInstalled("automation") {
		t.Fatal("automation sollte false sein")
	}
	if !cfg.ServiceInstalled("tailscale") {
		t.Fatal("tailscale sollte true sein")
	}
	// tuya steht nicht im Block -> "nicht genannt heisst an", dieselbe Regel
	// wie fuer den fehlenden Block insgesamt.
	if !cfg.ServiceInstalled("tuya") {
		t.Fatal("tuya (nicht im Block genannt) sollte true sein")
	}
}

func TestRuntimePathFallsBackToLegacyDir(t *testing.T) {
	cfg, err := appconfig.Load(writeConfig(t, validDocument()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, want := cfg.RuntimePath(cfg.Paths.DataDir, "runtime.json"), filepath.Join(cfg.Paths.DataDir, "runtime.json"); got != want {
		t.Fatalf("RuntimePath = %q, erwartet %q", got, want)
	}
}

func TestRuntimePathUsesRuntimeDir(t *testing.T) {
	document := validDocument()
	document["paths"].(map[string]any)["runtime_dir"] = "/mnt/ssd/energy-node/runtime"
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Paths.RuntimeDir != "/mnt/ssd/energy-node/runtime" {
		t.Fatalf("RuntimeDir = %q", cfg.Paths.RuntimeDir)
	}
	if got, want := cfg.RuntimePath(cfg.Paths.DataDir, "energystats"), filepath.Join("/mnt/ssd/energy-node/runtime", "energystats"); got != want {
		t.Fatalf("RuntimePath = %q, erwartet %q", got, want)
	}
}

func TestSchemaAcceptsConfigWithoutRuntimeDir(t *testing.T) {
	document := validDocument()
	delete(document["paths"].(map[string]any), "runtime_dir")
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("Load ohne runtime_dir: %v", err)
	}
}

func TestSchemaAcceptsHAPortSection(t *testing.T) {
	document := validDocument()
	document["services"].(map[string]any)["ha_nordpool"] = map[string]any{"service_id": "ha_nordpool"}
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("Load mit HA-Port-Abschnitt: %v", err)
	}
}

func TestSchemaRejectsUnknownService(t *testing.T) {
	document := validDocument()
	document["services"].(map[string]any)["foo"] = map[string]any{"service_id": "foo"}
	if _, err := appconfig.Load(writeConfig(t, document)); err == nil {
		t.Fatal("erwartete einen Schema-Fehler fuer den unbekannten Dienst foo")
	}
}

func TestSchemaRejectsHAPortExtraField(t *testing.T) {
	document := validDocument()
	document["services"].(map[string]any)["ha_nordpool"] = map[string]any{
		"service_id": "ha_nordpool",
		"bogus":      60,
	}
	if _, err := appconfig.Load(writeConfig(t, document)); err == nil {
		t.Fatal("erwartete einen Schema-Fehler fuer ein Zusatzfeld in einem HA-Port-Abschnitt")
	}
}

func TestParseMatchesLoadOfTemplate(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("energy-node.config.json"))
	if err != nil {
		t.Fatal(err)
	}
	fromParse, err := appconfig.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fromLoad, err := appconfig.Load(filepath.Join("energy-node.config.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(fromParse, fromLoad) {
		t.Fatalf("Parse = %+v, Load = %+v", fromParse, fromLoad)
	}
}

// Spec 4.4: device_identifier, log_level und sweep_interval_seconds werden
// nicht mehr gelesen. Eine Datei ohne sie muss laden, damit neue Installationen
// sie nicht mehr brauchen.
func TestLoadAcceptsAConfigWithoutTheRetiredFields(t *testing.T) {
	document := validDocument()
	dashboard := document["dashboard"].(map[string]any)
	delete(dashboard, "device_identifier")
	delete(dashboard, "log_level")
	delete(dashboard, "sweep_interval_seconds")
	if _, err := appconfig.Load(writeConfig(t, document)); err != nil {
		t.Fatalf("Load ohne ausgemusterte Felder: %v", err)
	}
}

// Spec 4.4: die Vorlage behaelt die ausgemusterten Felder, damit bestehende
// Installationen und Dokumentation mit denselben Schluesseln uebereinstimmen.
func TestTemplateStillCarriesTheRetiredFields(t *testing.T) {
	dashboard := validDocument()["dashboard"].(map[string]any)
	for _, key := range []string{"device_identifier", "log_level", "sweep_interval_seconds"} {
		if _, ok := dashboard[key]; !ok {
			t.Errorf("Vorlage fehlt %q (Spec 4.4)", key)
		}
	}
}

func TestParseRejectsInvalidJSON(t *testing.T) {
	if _, err := appconfig.Parse([]byte("{")); err == nil {
		t.Fatal("erwartet Fehler bei ungueltigem JSON")
	}
}

func TestExchangeSectionIsOptional(t *testing.T) {
	cfg, err := appconfig.Load(writeConfig(t, validDocument()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Exchange != nil {
		t.Fatalf("Exchange = %+v, want nil without section", cfg.Exchange)
	}
	password, err := cfg.ExchangePassword()
	if err != nil || password != "" {
		t.Fatalf("ExchangePassword = %q, %v, want \"\", nil", password, err)
	}
}

func TestExchangeSectionIsRead(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "exchange.pw")
	if err := os.WriteFile(secret, []byte("austausch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	document := validDocument()
	document["exchange"] = map[string]any{
		"host":          "127.0.0.1",
		"port":          1884,
		"username":      "en",
		"password_file": secret,
	}
	cfg, err := appconfig.Load(writeConfig(t, document))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Exchange == nil {
		t.Fatal("Exchange = nil, want section")
	}
	if cfg.Exchange.Host != "127.0.0.1" || cfg.Exchange.Port != 1884 || cfg.Exchange.Username != "en" {
		t.Fatalf("Exchange = %+v", cfg.Exchange)
	}
	password, err := cfg.ExchangePassword()
	if err != nil || password != "austausch" {
		t.Fatalf("ExchangePassword = %q, %v", password, err)
	}
}

// Im Container liegen die Secrets unter /data/secrets/. Erst nach
// AllowContainerSecrets() darf ein *_file-Feld dorthin zeigen; andere Pfade
// unter /data bleiben abgelehnt.
func TestContainerSecretsOnlyAfterAllowContainerSecrets(t *testing.T) {
	t.Cleanup(appconfig.ResetSecretPathsForTest)

	check := func(path string) error {
		document := validDocument()
		document["mqtt"].(map[string]any)["password_file"] = path
		raw, _ := json.Marshal(document)
		return appconfig.ValidateSecretPaths(raw)
	}

	if err := check("/data/secrets/mqtt.pw"); err == nil {
		t.Fatal("/data/secrets/mqtt.pw vor AllowContainerSecrets abgelehnt werden muss")
	}

	appconfig.AllowContainerSecrets()

	if err := check("/data/secrets/mqtt.pw"); err != nil {
		t.Fatalf("/data/secrets/mqtt.pw nach AllowContainerSecrets abgelehnt: %v", err)
	}
	if err := check("/data/other.pw"); err == nil {
		t.Fatal("/data/other.pw haette auch nach AllowContainerSecrets abgelehnt werden muessen")
	}
}

func TestDeviceSourceDefaultsToMQTT(t *testing.T) {
	cfg, err := appconfig.Load(writeConfig(t, validDocument()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Source(); got != "mqtt" {
		t.Fatalf("Source() = %q, want mqtt", got)
	}
}

func TestDeviceSourceRejectsUnknownValue(t *testing.T) {
	document := validDocument()
	document["device_source"] = "zigbee"
	_, err := appconfig.Load(writeConfig(t, document))
	if err == nil {
		t.Fatal("Load: want error for device_source zigbee, got nil")
	}
	if !strings.Contains(err.Error(), "device_source") {
		t.Fatalf("error %q does not name device_source", err)
	}
}

func TestHAPortRateFields(t *testing.T) {
	cases := []struct {
		name    string
		section map[string]any
		valid   bool
	}{
		{"nur service_id", map[string]any{"service_id": "ha_nordpool"}, true},
		{"mit beiden Raten", map[string]any{"service_id": "ha_nordpool", "poll_interval_s": 300, "diagnostic_poll_multiplier": 12}, true},
		{"poll_interval_s 0", map[string]any{"service_id": "ha_nordpool", "poll_interval_s": 0}, false},
		{"multiplier 0.5", map[string]any{"service_id": "ha_nordpool", "diagnostic_poll_multiplier": 0.5}, false},
		{"unbekanntes Feld", map[string]any{"service_id": "ha_nordpool", "bogus": 1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			document := validDocument()
			document["services"].(map[string]any)["ha_nordpool"] = tc.section
			_, err := appconfig.Load(writeConfig(t, document))
			if tc.valid && err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !tc.valid && err == nil {
				t.Fatal("erwartete einen Schema-Fehler")
			}
		})
	}
}

func TestParseReadsHAPortRates(t *testing.T) {
	document := validDocument()
	document["services"].(map[string]any)["ha_nordpool"] = map[string]any{
		"service_id":                 "ha_nordpool",
		"poll_interval_s":            300,
		"diagnostic_poll_multiplier": 12,
	}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := appconfig.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := appconfig.ServicePoll{PollIntervalS: 300, DiagnosticPollMultiplier: 12}
	if got := cfg.Services["ha_nordpool"]; got != want {
		t.Fatalf("Services[ha_nordpool] = %+v, want %+v", got, want)
	}
}
