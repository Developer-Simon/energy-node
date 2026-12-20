// Package appconfig liest die zentrale Konfigurationsdatei
// /etc/energy-node/config.json, die die frueheren
// werkstatt_iot_dashboard.env und *.env-Dateien vollstaendig ersetzt.
//
// Die Datei ist Pflicht: fehlt sie oder ist sie ungueltig, startet das
// Dashboard nicht. Das eingebettete config.schema.json beschreibt die
// gesamte Datei - auch die Abschnitte "node" und "services", die nur die
// Python-Dienste lesen -, weil dasselbe Schema die Pruefung beim Schreiben
// ueber PUT /api/v1/system/config traegt.
package appconfig

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

// DefaultPath ist der feste Ort der Datei. Abweichungen nur ueber -config.
const DefaultPath = "/etc/energy-node/config.json"

// SchemaVersion ist die Version, die dieser Leser versteht. Weicht die
// Datei ab, bricht der Start ab - so faellt ein Deploy, bei dem Dashboard
// und Python-Dienste auseinanderlaufen, sofort auf. Version 2 hat den
// node-Block aufgeloest: seine Felder leben jetzt als dashboard.node_*.
const SchemaVersion = 2

//go:embed config.schema.json
var schemaJSON []byte

// secretPathPrefixes begrenzt, wohin ein *_file-Feld zeigen darf. Ohne
// diese Regel koennte ein Fehlgriff im Formular den Dienst auf eine
// beliebige Datei zeigen lassen. Geprueft wird nur beim Schreiben durch
// das Dashboard, nicht beim Laden - der Smoke-Test faehrt bewusst mit
// einer config.json in seinem Arbeitsverzeichnis.
var secretPathPrefixes = []string{"/etc/energy-node/", "/etc/energy-node-dashboard/"}

// AllowContainerSecrets erweitert die erlaubten Pfade um /data/secrets/, wo
// der Container seine Secrets ablegt. Aufruf nur, wenn die Form nicht pi ist.
func AllowContainerSecrets() {
	for _, prefix := range secretPathPrefixes {
		if prefix == "/data/secrets/" {
			return
		}
	}
	secretPathPrefixes = append(secretPathPrefixes, "/data/secrets/")
}

type Config struct {
	SchemaVersion int         `json:"schema_version"`
	MQTT          MQTTSection `json:"mqtt"`
	// Exchange ist der optionale Abschnitt fuer den Broker des Quelle-Austauschs.
	// Fehlt er, bleibt er nil.
	Exchange *MQTTSection `json:"exchange,omitempty"`
	// DeviceSource waehlt, woher das Dashboard Geraete liest: "mqtt" (Vorgabe,
	// leeres Feld) oder "ha" (Home Assistant, nur im Add-on). Siehe Source.
	DeviceSource string                 `json:"device_source,omitempty"`
	Paths        PathsSection           `json:"paths"`
	Logging      LoggingSection         `json:"logging"`
	Dashboard    DashboardSection       `json:"dashboard"`
	Tailscale    TailscaleSection       `json:"tailscale"`
	TinyTuya     TinyTuyaSection        `json:"tinytuya"`
	Services     map[string]ServicePoll `json:"services"`
	// InstalledServices spiegelt den optionalen installed_services-Block
	// (E7 der Installer-Spec). Ein fehlender Block bedeutet "alles an";
	// siehe ServiceInstalled.
	InstalledServices map[string]bool `json:"installed_services,omitempty"`
}

type MQTTSection struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	PasswordFile string `json:"password_file"`
}

type PathsSection struct {
	DevicesDir string `json:"devices_dir"`
	DataDir    string `json:"data_dir"`
	// RuntimeDir ist optional. Ist er gesetzt, liegen Laufzeitdaten (Statistik,
	// Laufzeit-Cache, Automations-Verlauf, Batteriezustand) dort statt in
	// data_dir bzw. devices_dir. Leer heisst: der bisherige Ort.
	RuntimeDir string `json:"runtime_dir,omitempty"`
	// ServicesVersionFile ist veraltet und wird ignoriert. Das Feld bleibt,
	// weil bestehende config.json-Dateien den Schluessel noch tragen und das
	// Schema zusaetzliche Schluessel in "paths" ablehnt.
	ServicesVersionFile string `json:"services_version_file"`
}

type LoggingSection struct {
	Level string `json:"level"`
}

type TLSSection struct {
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

type DashboardSection struct {
	BindAddress                  string     `json:"bind_address"`
	Port                         int        `json:"port"`
	ClientID                     string     `json:"client_id"`
	DeviceIdentifier             string     `json:"device_identifier"`
	LogLevel                     string     `json:"log_level"`
	SweepIntervalSeconds         int        `json:"sweep_interval_seconds"`
	AdminUsername                string     `json:"admin_username"`
	AdminPasswordFile            string     `json:"admin_password_file"`
	TLS                          TLSSection `json:"tls"`
	SystemActionHelper           string     `json:"system_action_helper"`
	MosquittoBridgeTarget        string     `json:"mosquitto_bridge_target"`
	NodeDeviceID                 string     `json:"node_device_id"`
	NodeDeviceName               string     `json:"node_device_name"`
	NodePollIntervalS            float64    `json:"node_poll_interval_s"`
	NodeDiagnosticPollMultiplier float64    `json:"node_diagnostic_poll_multiplier"`
	// CompanionEnabled schaltet den Port des Home Assistant Companions ab.
	// Fehlt der Schluessel, ist der Companion an.
	CompanionEnabled *bool `json:"companion_enabled,omitempty"`
}

// ServicePoll ist der Ausschnitt aus services.<name>, den internal/nodeagent
// fuer das Frische-Fenster der Bridge-Liveness braucht. Go modelliert
// services sonst nicht (das ist die Python-Seite); weitere Felder werden
// von encoding/json ignoriert.
type ServicePoll struct {
	PollIntervalS            float64 `json:"poll_interval_s"`
	DiagnosticPollMultiplier float64 `json:"diagnostic_poll_multiplier"`
}

type TailscaleSection struct {
	Bin            string `json:"bin"`
	StatusTimeoutS int    `json:"status_timeout_s"`
}

type TinyTuyaSection struct {
	ProbePython   string `json:"probe_python"`
	ProbeScript   string `json:"probe_script"`
	ProbeTimeoutS int    `json:"probe_timeout_s"`
}

// Schema liefert das eingebettete Schema fuer die Pruefung beim Schreiben.
func Schema() []byte { return schemaJSON }

// IsSchemaVersionOne meldet, ob das Dokument schema_version 1 traegt - die
// eine Version, die MigrateV1toV2 annimmt. Ungueltiges JSON oder eine
// fehlende Versionsangabe zaehlen als "nein". cmd/dashboard nutzt das, um
// die einmalige v1->v2-Migration ueber den privilegierten System-Action-
// Helper zu persistieren.
func IsSchemaVersionOne(data []byte) bool {
	var probe struct {
		SchemaVersion int `json:"schema_version"`
	}
	return json.Unmarshal(data, &probe) == nil && probe.SchemaVersion == 1
}

// Load liest und validiert die Datei oder liefert einen Fehler, der Datei
// und Ursache nennt. Eine schema_version-1-Datei wird beim Laden in-memory
// nach v2 migriert (MigrateV1toV2) - Load schreibt dabei nichts zurueck;
// das Persistieren uebernimmt cmd/dashboard ueber den privilegierten
// Helper, weil /etc/energy-node der Dienstgruppe gegenueber nur lesbar ist.
func Load(path string) (Config, error) {
	if path == "" {
		path = DefaultPath
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("%s: Konfigurationsdatei nicht lesbar (anderer Pfad ueber -config): %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// Parse validiert ein Konfigurationsdokument ohne Dateizugriff und liefert
// die Konfiguration. Fehler nennen keinen Pfad, Load stellt ihn voran.
func Parse(data []byte) (Config, error) {
	if IsSchemaVersionOne(data) {
		migrated, _, mErr := MigrateV1toV2(data)
		if mErr != nil {
			return Config{}, fmt.Errorf("schema_version 1 liess sich nicht auf 2 migrieren: %w", mErr)
		}
		data = migrated
	}
	if err := config.ValidateDocument(data, schemaJSON); err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("ungueltiges JSON: %w", err)
	}
	if cfg.SchemaVersion != SchemaVersion {
		return Config{}, fmt.Errorf("schema_version %d passt nicht zu erwarteter Version %d", cfg.SchemaVersion, SchemaVersion)
	}
	return cfg, nil
}

// Source liefert die Geraetequelle. Ohne Feld gilt "mqtt".
func (c Config) Source() string {
	if c.DeviceSource == "" {
		return "mqtt"
	}
	return c.DeviceSource
}

// DevicesConfig loest die Konvention devices_dir/<name>_devices.json auf.
func (c Config) DevicesConfig(name string) string {
	return filepath.Join(c.Paths.DevicesDir, name+"_devices.json")
}

// ShellyPresets loest devices_dir/shelly_presets.json auf.
func (c Config) ShellyPresets() string {
	return filepath.Join(c.Paths.DevicesDir, "shelly_presets.json")
}

// RuntimePath loest eine Laufzeitdatei auf. Ohne runtime_dir gilt der bisherige
// Ort legacyDir/rel, sonst runtime_dir/rel.
func (c Config) RuntimePath(legacyDir, rel string) string {
	if c.Paths.RuntimeDir == "" {
		return filepath.Join(legacyDir, rel)
	}
	return filepath.Join(c.Paths.RuntimeDir, rel)
}

// ServiceInstalled berichtet, ob der optionale Dienst mit diesem
// installed_services-Schluessel aktiv ist. Ein fehlender Block und ein im
// Block nicht genannter Schluessel bedeuten beide "an" - dieselbe Regel, die
// selection.Selected und step_selected auf der Installer-Seite schon
// durchsetzen (E7: "fehlend heisst alles an").
func (c Config) ServiceInstalled(key string) bool {
	if c.InstalledServices == nil {
		return true
	}
	v, ok := c.InstalledServices[key]
	if !ok {
		return true
	}
	return v
}

// MQTTPassword liest das Broker-Passwort aus der referenzierten Datei.
func (c Config) MQTTPassword() (string, error) { return readSecret(c.MQTT.PasswordFile) }

// ExchangePassword liest das Passwort des Austausch-Brokers. Fehlt der Abschnitt,
// gibt es kein Passwort und keinen Fehler.
func (c Config) ExchangePassword() (string, error) {
	if c.Exchange == nil {
		return "", nil
	}
	return readSecret(c.Exchange.PasswordFile)
}

// AdminPassword liest das Admin-Passwort aus der referenzierten Datei.
func (c Config) AdminPassword() (string, error) { return readSecret(c.Dashboard.AdminPasswordFile) }

// readSecret liefert "" fuer ein leeres Feld (kein Passwort gesetzt) und
// einen Fehler mit Dateiname, wenn ein gesetzter Pfad nicht lesbar ist -
// nie stillschweigend ein leeres Passwort.
func readSecret(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: Passwortdatei nicht lesbar: %w", path, err)
	}
	return strings.TrimRight(string(data), " \t\r\n"), nil
}

// ValidateSecretPaths prueft alle *_file-Felder eines zu schreibenden
// Dokuments gegen die Allowlist.
func ValidateSecretPaths(data []byte) error {
	var document struct {
		MQTT struct {
			PasswordFile string `json:"password_file"`
		} `json:"mqtt"`
		Exchange struct {
			PasswordFile string `json:"password_file"`
		} `json:"exchange"`
		Dashboard struct {
			AdminPasswordFile string     `json:"admin_password_file"`
			TLS               TLSSection `json:"tls"`
		} `json:"dashboard"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("ungueltiges JSON: %w", err)
	}
	fields := []struct {
		name  string
		value string
	}{
		{"mqtt.password_file", document.MQTT.PasswordFile},
		{"exchange.password_file", document.Exchange.PasswordFile},
		{"dashboard.admin_password_file", document.Dashboard.AdminPasswordFile},
		{"dashboard.tls.cert_file", document.Dashboard.TLS.CertFile},
		{"dashboard.tls.key_file", document.Dashboard.TLS.KeyFile},
	}
	for _, field := range fields {
		if err := checkSecretPath(field.name, field.value); err != nil {
			return err
		}
	}
	return nil
}

func checkSecretPath(name, value string) error {
	if value == "" {
		return nil
	}
	if !filepath.IsAbs(value) {
		return uierror.New("error.path_not_allowed.relative",
			fmt.Sprintf("%s: erwartet absoluten Pfad, gefunden %q", name, value),
			map[string]any{"field": name, "path": value})
	}
	cleaned := filepath.Clean(value)
	for _, prefix := range secretPathPrefixes {
		if strings.HasPrefix(cleaned, prefix) {
			return nil
		}
	}
	allowed := strings.Join(secretPathPrefixes, " und ")
	return uierror.New("error.path_not_allowed.outside",
		fmt.Sprintf("%s: %q liegt ausserhalb von %s", name, value, allowed),
		map[string]any{"field": name, "path": value, "allowed": strings.Join(secretPathPrefixes, ", ")})
}
