// Package energydiscovery baut die Home-Assistant-MQTT-Discovery-Configs,
// mit denen sich das Dashboard selbst als ein HA-Gerät ("Energy
// Node") mit read-only Energie-Sensoren anbietet. Die festen und die
// optionalen Sensoren lesen aus demselben retained State-Topic (StateTopic),
// das cmd/dashboard alle 10 s als {"at":…,"balance":energy.Balance,…}
// veröffentlicht; jeder Sensor wählt sein Feld per value_template. Die
// Messketten-Sensoren lesen aus dem zweiten retained Topic ChainsTopic.
// Zusaetzlich bietet optional.go Sensoren fuer Wallbox, Waermepumpe,
// Kategorien und Messketten an, die nur bei Bedarf angekuendigt werden. Siehe
// docs/_internal/mqtt-topics-und-discovery-format.md, Abschnitt "Dashboard als
// Discovery-Publisher".
package energydiscovery

import (
	"encoding/json"
	"strings"
	"sync"
)

const (
	// DeviceID ist die device_id-Ebene des 3-Ebenen-Discovery-Topics und
	// zugleich der unique_id-Präfix. Dasselbe Pfadsegment wie internal/
	// nodeagent — die object_ids kollidieren nicht, beide Sätze bilden über
	// device.identifiers ein HA-Gerät.
	DeviceID = "energy_node"
	// DeviceIdentifier ist der Eintrag in device.identifiers, an dem Home
	// Assistant die Entitäten zu einem Gerät zusammenfasst.
	DeviceIdentifier = "energy_node"

	// The device card is one HA device shared with internal/nodeagent (same
	// identifiers). These three fields are kept byte-identical to nodeagent's
	// deviceBlock so HA's identifier merge cannot make the card flap. Only
	// sw_version differs and it lives here alone (the dashboard build version);
	// nodeagent no longer emits sw_version.
	deviceName         = "Energy Node"
	deviceManufacturer = "Raspberry Pi Foundation"
	deviceModel        = "Raspberry Pi 1 (ARMv6)"

	// StateTopic ist das geteilte, retained JSON-Topic (identisch mit dem
	// Broadcast in cmd/dashboard/main.go).
	StateTopic = "outstation/energy_node/energy/balance"
	// ChainsTopic trägt die retained Messketten-Signale für die
	// Automationen, siehe energy.BuildChainSignals.
	ChainsTopic = "outstation/energy_node/energy/chains"
	// AvailabilityTopic trägt die retained LWT/Birth "0"/"1" des
	// Dashboards; jede Config verweist mit availability_topic hierauf.
	AvailabilityTopic = "outstation/energy_node/status/online"
)

// Message ist eine zu veröffentlichende Discovery-Nachricht. Ein leeres
// Payload ist die HA-Konvention, um eine zuvor retained angekündigte
// Entität wieder zu entfernen.
type Message struct {
	Topic   string
	Payload []byte
}

// sensor beschreibt eine Sensor-Entität. field ist der Schlüssel unterhalb
// von value_json.balance im StateTopic-JSON. Das value_template nutzt die
// Subscript-Form value_json.balance['<feld>'] statt der zweistufigen
// Punkt-Form: Home Assistant versteht beide, aber der value_template-Parser
// des Dashboards (internal/registry) deckt nur genau eine Punktebene plus
// optionalem ['key'] ab, sodass die Punkt-Form die eigene Energie-Kachel
// unaufgelöst ließe.
type sensor struct {
	objectID    string
	name        string
	field       string
	deviceClass string
	unit        string
}

// sensors ist die feste Liste der angebotenen Entitäten, in
// Veröffentlichungsreihenfolge.
var sensors = []sensor{
	{"pv_power", "PV-Leistung", "pv", "power", "W"},
	{"grid_import", "Netzbezug", "grid_import", "power", "W"},
	{"grid_export", "Netzeinspeisung", "grid_export", "power", "W"},
	{"battery_charge", "Batterie-Ladeleistung", "battery_charge", "power", "W"},
	{"battery_discharge", "Batterie-Entladeleistung", "battery_discharge", "power", "W"},
	{"house_load", "Hauslast", "load_total", "power", "W"},
	{"battery_soc", "Batterie-Ladezustand", "battery_soc", "battery", "%"},
}

// DiscoveryTopic baut das 3-Ebenen-Discovery-Config-Topic für eine
// object_id.
func DiscoveryTopic(prefix, objectID string) string {
	return prefix + "/sensor/" + DeviceID + "/" + objectID + "/config"
}

func deviceBlock(swVersion, configurationURL string) map[string]any {
	device := map[string]any{
		"identifiers":  []string{DeviceIdentifier},
		"name":         deviceName,
		"manufacturer": deviceManufacturer,
		"model":        deviceModel,
		"sw_version":   swVersion,
	}
	// Ohne Tailscale-Namen fehlt das Feld ganz. HA loescht einen einmal
	// gesetzten Link dadurch nicht, ein fehlendes Feld aendert nichts.
	if configurationURL != "" {
		device["configuration_url"] = configurationURL
	}
	return device
}

// sensorPayload baut das JSON einer Sensor-Config. Sie wird von den festen
// Configs und von den optionalen Sensoren (optional.go) gemeinsam genutzt.
// Ein leeres deviceClass fehlt im JSON. Bei einem (theoretischen)
// Marshal-Fehler liefert sie nil, also ein Removal.
func sensorPayload(name, uniqueID, template, deviceClass, unit, stateClass, stateTopic string, device map[string]any) []byte {
	payload := map[string]any{
		"name":                  name,
		"unique_id":             uniqueID,
		"device":                device,
		"state_topic":           stateTopic,
		"value_template":        template,
		"unit_of_measurement":   unit,
		"state_class":           stateClass,
		"availability_topic":    AvailabilityTopic,
		"payload_available":     "1",
		"payload_not_available": "0",
	}
	if deviceClass != "" {
		payload["device_class"] = deviceClass
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		// map[string]any mit reinen JSON-Skalaren/Slices kann nicht
		// fehlschlagen; defensiv trotzdem als Removal behandeln.
		return nil
	}
	return encoded
}

// Configs liefert die sieben festen retained Discovery-Config-Nachrichten
// (die optionalen Sensoren stehen in optional.go). prefix ist der
// HA-Discovery-Präfix (z. B. "homeassistant"), swVersion die
// Dashboard-Build-Version, configurationURL der Geraete-Link aus
// ConfigurationURL ("" laesst ihn weg). Bei enabled == false trägt jede
// Nachricht ein leeres Payload (Removal), die Topics bleiben unverändert.
func Configs(prefix, swVersion, configurationURL string, enabled bool) []Message {
	out := make([]Message, 0, len(sensors))
	device := deviceBlock(swVersion, configurationURL)
	for _, s := range sensors {
		msg := Message{Topic: DiscoveryTopic(prefix, s.objectID)}
		if enabled {
			msg.Payload = sensorPayload(
				s.name,
				DeviceID+"_"+s.objectID,
				"{{ value_json.balance['"+s.field+"'] }}",
				s.deviceClass,
				s.unit,
				"measurement",
				StateTopic,
				device,
			)
		}
		out = append(out, msg)
	}
	return out
}

// LegacyCleanupMessages raeumt den frueheren dashboard-eigenen Topic-Baum
// ab: die retained LWT/Birth, das Bilanz-Topic und die sieben
// dashboard_energy-Discovery-Configs. Nach dem Umzug ist outstation/
// energy_node/... der einzige Node-Topic-Baum (Spec V9).
func LegacyCleanupMessages(prefix string) []Message {
	out := []Message{
		{Topic: "outstation/dashboard/status/online"},
		{Topic: "outstation/dashboard/energy/balance"},
	}
	for _, s := range sensors {
		out = append(out, Message{Topic: prefix + "/sensor/dashboard_energy/" + s.objectID + "/config"})
	}
	return out
}

// ConfigurationURL baut den Geraete-Link ("Geraet besuchen" in Home
// Assistant) aus dem MagicDNS-Namen der Node. Er zeigt auf Caddy (Port 80),
// also auf denselben Weg, den ein Mensch im Browser nimmt. Leer, wenn der
// Name fehlt oder Zeichen enthaelt, die in einem Hostnamen nichts zu suchen
// haben (der Wert landet unveraendert in einem Link).
func ConfigurationURL(dnsName string) string {
	name := strings.TrimSuffix(strings.TrimSpace(dnsName), ".")
	if name == "" {
		return ""
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return ""
		}
	}
	return "http://" + strings.ToLower(name) + "/"
}

// Address haelt den zuletzt ermittelten Geraete-Link. cmd/dashboard fragt
// Tailscale periodisch ab und publiziert die Configs nur neu, wenn Set eine
// Aenderung meldet.
type Address struct {
	mu  sync.Mutex
	url string
}

// Set uebernimmt url und meldet, ob sie sich vom bisherigen Wert
// unterscheidet.
func (a *Address) Set(url string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.url == url {
		return false
	}
	a.url = url
	return true
}

// URL liefert den aktuellen Geraete-Link oder "".
func (a *Address) URL() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.url
}

// sourceNodeIdentifier is the id of a foreign energy node that a source
// connection brought in under its origin prefix (see mqttclient.SourcePrefix).
const sourceNodeIdentifier = "mqtt/" + DeviceIdentifier

// IsNodeDevice reports whether a registry device id belongs to an energy node,
// the own one or a foreign one read from the device source. Such a device
// never takes part in the own balance, chains or learning, because its values
// are already a balance.
func IsNodeDevice(id string) bool {
	return id == DeviceIdentifier || id == sourceNodeIdentifier
}
