package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
)

const (
	mqttConfigFileName   = "mqtt.json"
	mqttPasswordFileName = "mqtt_credentials.json"
	legacyBrokerFileName = "mqtt-legacy.json"
)

// legacyMQTTFields sind die Felder, die eine alte mqtt.json vor der
// Vereinheitlichung auf den zentralen Broker trugen. Keiner davon gehört
// mehr in mqtt.json.
var legacyMQTTFields = []string{
	"enabled",
	"host",
	"port",
	"client_id",
	"username",
	"tls",
	"tls_insecure",
	"keepalive_seconds",
	"clean_session",
	"discovery_prefix",
	"connect_timeout_seconds",
}

// LegacyBroker ist die eigene Broker-Verbindung eines alten Nodes. Die JSON-
// Namen entsprechen den alten Feldern in mqtt.json.
type LegacyBroker struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Username    string `json:"username"`
	ClientID    string `json:"client_id"`
	TLS         bool   `json:"tls"`
	TLSInsecure bool   `json:"tls_insecure"`
}

// CentralBroker ist der zentrale Broker, mit dem der Vergleich geschieht.
type CentralBroker struct {
	Host     string
	Port     int
	Username string
}

// legacyMQTTFile liest die alten Felder typisiert aus mqtt.json.
type legacyMQTTFile struct {
	Enabled bool `json:"enabled"`
	LegacyBroker
}

// MigrateMQTT wandert eine alte, eigene Broker-Verbindung aus mqtt.json.
// Ohne alte Felder bleibt alles unverändert. Eine aktive Verbindung zu einem
// anderen Broker wandert nach mqtt-legacy.json. In allen anderen Fällen fallen
// die alten Felder und mqtt_credentials.json weg.
func MigrateMQTT(dir string, central CentralBroker) error {
	path := filepath.Join(dir, mqttConfigFileName)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc, err := decodeMQTTObject(data)
	if err != nil {
		return fmt.Errorf("%s: %w", mqttConfigFileName, err)
	}
	if !hasLegacyMQTTField(doc) {
		return nil
	}
	var old legacyMQTTFile
	if err := json.Unmarshal(data, &old); err != nil {
		return fmt.Errorf("%s: %w", mqttConfigFileName, err)
	}

	moved := old.Enabled && !sameLegacyBroker(old.LegacyBroker, central)
	if moved {
		legacyData, err := json.MarshalIndent(old.LegacyBroker, "", "  ")
		if err != nil {
			return err
		}
		legacyData = append(legacyData, '\n')
		if err := config.AtomicWrite(filepath.Join(dir, legacyBrokerFileName), legacyData, 0600); err != nil {
			return err
		}
	} else if err := removeIfExists(filepath.Join(dir, legacyBrokerFileName)); err != nil {
		// Eine alte mqtt-legacy.json bliebe ohne ihre gelöschte Passwortdatei
		// in Betrieb. Sie fällt daher vor dem Umschreiben von mqtt.json weg.
		return err
	}

	for _, key := range legacyMQTTFields {
		delete(doc, key)
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if err := config.AtomicWrite(path, out, info.Mode().Perm()); err != nil {
		return err
	}

	if moved {
		return nil
	}
	return removeIfExists(filepath.Join(dir, mqttPasswordFileName))
}

// LoadLegacyBroker liest die gewanderte Verbindung. Fehlt die Datei, meldet
// der zweite Rückgabewert false und der Fehler bleibt nil.
func LoadLegacyBroker(dir string) (LegacyBroker, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, legacyBrokerFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return LegacyBroker{}, false, nil
	}
	if err != nil {
		return LegacyBroker{}, false, err
	}
	var broker LegacyBroker
	if err := json.Unmarshal(data, &broker); err != nil {
		return LegacyBroker{}, false, fmt.Errorf("%s: %w", legacyBrokerFileName, err)
	}
	return broker, true, nil
}

// RemoveLegacyBroker löscht mqtt-legacy.json und mqtt_credentials.json.
// Fehlende Dateien sind kein Fehler.
func RemoveLegacyBroker(dir string) error {
	if err := removeIfExists(filepath.Join(dir, legacyBrokerFileName)); err != nil {
		return err
	}
	return removeIfExists(filepath.Join(dir, mqttPasswordFileName))
}

// decodeMQTTObject liest mqtt.json als Objekt und behält Zahlen unverändert,
// damit unbekannte Schlüssel und ihre Werte beim Zurückschreiben bleiben.
func decodeMQTTObject(data []byte) (map[string]any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("kein JSON-Objekt")
	}
	return doc, nil
}

func hasLegacyMQTTField(doc map[string]any) bool {
	for _, key := range legacyMQTTFields {
		if _, ok := doc[key]; ok {
			return true
		}
	}
	return false
}

// sameLegacyBroker meldet, ob die alte Verbindung auf denselben Broker zeigt
// wie der zentrale. TLS gilt immer als anders.
func sameLegacyBroker(legacy LegacyBroker, central CentralBroker) bool {
	if legacy.TLS {
		return false
	}
	return legacy.Port == central.Port &&
		legacy.Username == central.Username &&
		sameBrokerHost(legacy.Host, central.Host)
}

// sameBrokerHost behandelt localhost, 127.0.0.1 und ::1 als gleich.
func sameBrokerHost(a, b string) bool {
	if isLoopbackHost(a) && isLoopbackHost(b) {
		return true
	}
	return strings.EqualFold(a, b)
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
