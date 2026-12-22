// Package hasource maps Home Assistant entities onto the registry model, so a
// Home Assistant instance can act as a device source for the dashboard.
package hasource

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/deviceiconname"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// Prefix marks every topic and ID that comes from Home Assistant.
const Prefix = "ha/"

// Area is a Home Assistant area.
type Area struct {
	ID   string `json:"area_id"`
	Name string `json:"name"`
}

// Device is a Home Assistant device registry entry.
type Device struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	NameByUser   string  `json:"name_by_user"`
	AreaID       string  `json:"area_id"`
	ViaDeviceID  string  `json:"via_device_id"`
	EntryType    string  `json:"entry_type"`
	Manufacturer string  `json:"manufacturer"`
	Model        string  `json:"model"`
	DisabledBy   string  `json:"disabled_by"`
	Identifiers  [][]any `json:"identifiers"`
}

// Entity is a Home Assistant entity registry entry.
type Entity struct {
	ID           string `json:"id"`
	EntityID     string `json:"entity_id"`
	DeviceID     string `json:"device_id"`
	AreaID       string `json:"area_id"`
	Platform     string `json:"platform"`
	Name         string `json:"name"`
	OriginalName string `json:"original_name"`
	DisabledBy   string `json:"disabled_by"`
	HiddenBy     string `json:"hidden_by"`
	UniqueID     string `json:"unique_id"`
}

// State is a Home Assistant entity state.
type State struct {
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
}

// supportedDomains lists the domains that map onto a registry component.
var supportedDomains = map[string]bool{
	"sensor":        true,
	"binary_sensor": true,
	"switch":        true,
	"input_boolean": true,
	"light":         true,
	"number":        true,
	"input_number":  true,
	"select":        true,
	"input_select":  true,
	"button":        true,
}

// Domain returns the part of entityID before the dot.
func Domain(entityID string) string {
	domain, _, _ := strings.Cut(entityID, ".")
	return domain
}

// Supported reports whether entities of domain map onto a registry entry.
func Supported(domain string) bool {
	return supportedDomains[domain]
}

// IsOwnDevice reports whether d is one of the dashboard's own devices: either
// d itself carries an mqtt identifier starting with energy_node, or its
// direct via device does. Only one level of via_device_id is followed.
func IsOwnDevice(d Device, byID map[string]Device) bool {
	if hasOwnIdentifier(d) {
		return true
	}
	if d.ViaDeviceID == "" {
		return false
	}
	parent, ok := byID[d.ViaDeviceID]
	return ok && hasOwnIdentifier(parent)
}

func hasOwnIdentifier(d Device) bool {
	for _, identifier := range d.Identifiers {
		if len(identifier) == 2 && identifier[0] == "mqtt" {
			if value, ok := identifier[1].(string); ok && strings.HasPrefix(value, "energy_node") {
				return true
			}
		}
	}
	return false
}

// SuggestedClasses reports whether a device with these classes is worth
// suggesting as an energy source: it needs power, energy or current.
func SuggestedClasses(classes []string) bool {
	for _, class := range classes {
		switch class {
		case "power", "energy", "current":
			return true
		}
	}
	return false
}

// DeviceClass returns attributes.device_class as text, or "".
func DeviceClass(st State) string {
	class, _ := st.Attributes["device_class"].(string)
	return class
}

// DisplayName returns friendly_name without the leading device name. If
// nothing would remain, the name is returned unchanged.
func DisplayName(st State, deviceName string) string {
	name, _ := st.Attributes["friendly_name"].(string)
	if name == "" {
		_, object, _ := strings.Cut(st.EntityID, ".")
		return strings.ReplaceAll(object, "_", " ")
	}
	if deviceName != "" && strings.HasPrefix(name, deviceName+" ") {
		if rest := strings.TrimSpace(strings.TrimPrefix(name, deviceName+" ")); rest != "" {
			return rest
		}
	}
	return name
}

// DeviceKey returns the device the entity belongs to. Entities without a
// device are grouped by their integration platform.
func DeviceKey(e Entity) string {
	if e.DeviceID != "" {
		return e.DeviceID
	}
	return "platform:" + e.Platform
}

// ToDiscovery maps one entity onto a registry discovery entry. It returns
// false for domains that are not supported.
func ToDiscovery(e Entity, st State, deviceKey string, dev registry.DeviceInfo) (registry.Discovery, bool) {
	domain := Domain(st.EntityID)
	if !Supported(domain) {
		return registry.Discovery{}, false
	}
	component, controllable := componentFor(domain)
	topic := Prefix + st.EntityID
	info := registry.EntityInfo{
		UniqueID:            Prefix + e.ID,
		Component:           component,
		ObjectID:            st.EntityID,
		Name:                DisplayName(st, dev.Name),
		StateTopic:          topic,
		AvailabilityTopic:   topic + "/availability",
		PayloadAvailable:    "online",
		PayloadNotAvailable: "offline",
		DeviceClass:         DeviceClass(st),
		StateClass:          stringAttr(st, "state_class"),
	}
	if controllable {
		info.CommandTopic = topic + "/set"
	}
	switch component {
	case "binary_sensor", "switch":
		info.PayloadOn = "on"
		info.PayloadOff = "off"
	case "button":
		info.PayloadPress = "PRESS"
	case "number":
		info.UnitOfMeasurement = stringAttr(st, "unit_of_measurement")
		info.MinValue = floatAttr(st, "min")
		info.MaxValue = floatAttr(st, "max")
		info.Step = floatAttr(st, "step")
	case "select":
		info.Options = stringSliceAttr(st, "options")
	case "sensor":
		info.UnitOfMeasurement = stringAttr(st, "unit_of_measurement")
	}
	return registry.Discovery{
		Device: registry.DeviceInfo{
			ID:           Prefix + deviceKey,
			Name:         dev.Name,
			Manufacturer: dev.Manufacturer,
			Model:        dev.Model,
		},
		Entity:          info,
		DiscoveryTopic:  topic + "/config",
		DiscoverySource: "ha",
	}, true
}

// componentFor maps a Home Assistant domain onto a registry component and
// reports whether the entity accepts commands.
func componentFor(domain string) (component string, controllable bool) {
	switch domain {
	case "sensor":
		return "sensor", false
	case "binary_sensor":
		return "binary_sensor", false
	case "switch", "input_boolean", "light":
		return "switch", true
	case "number", "input_number":
		return "number", true
	case "select", "input_select":
		return "select", true
	case "button":
		return "button", true
	}
	return "", false
}

// Payload reads the state as an MQTT-style value. unavailable means the
// entity is gone, unknown means it is there but has no value yet.
func Payload(st State) (value string, available bool, hasValue bool) {
	switch st.State {
	case "unavailable":
		return "", false, false
	case "unknown":
		return "", true, false
	}
	return st.State, true, true
}

// ServiceCall translates a command payload into a Home Assistant service
// call. Unsupported payloads and non-numeric values return an error.
func ServiceCall(entityID, payload string) (domain, service string, data map[string]any, err error) {
	domain = Domain(entityID)
	switch domain {
	case "switch", "input_boolean", "light":
		switch payload {
		case "on":
			return domain, "turn_on", map[string]any{}, nil
		case "off":
			return domain, "turn_off", map[string]any{}, nil
		}
	case "number", "input_number":
		value, parseErr := strconv.ParseFloat(payload, 64)
		if parseErr != nil {
			return "", "", nil, fmt.Errorf("%s: payload %q is not a number", entityID, payload)
		}
		return domain, "set_value", map[string]any{"value": value}, nil
	case "select":
		return domain, "select_option", map[string]any{"option": payload}, nil
	case "input_select":
		return domain, "select_option", map[string]any{"option": payload}, nil
	case "button":
		if payload == "PRESS" {
			return domain, "press", map[string]any{}, nil
		}
	}
	return "", "", nil, fmt.Errorf("%s: payload %q is not supported", entityID, payload)
}

// IconFor picks a catalogue icon for an entity from its device classes, its
// domains and whether it is a service entity. The first matching rule wins.
// Names with an icon of their own carry the energy-node: prefix.
func IconFor(classes []string, domains []string, service bool) string {
	has := func(list []string, want string) bool {
		for _, item := range list {
			if item == want {
				return true
			}
		}
		return false
	}
	power := has(classes, "power")
	energy := has(classes, "energy")
	onlyLight := len(domains) > 0
	for _, domain := range domains {
		if domain != "light" {
			onlyLight = false
		}
	}
	switch {
	case service && (power || energy):
		return "sun"
	case service:
		return "device-generic"
	case has(classes, "battery") && power:
		return deviceiconname.Prefix + "battery-home"
	case power && has(domains, "switch"):
		return deviceiconname.Prefix + "plug-smart"
	case power || energy:
		return deviceiconname.Prefix + "meter-electric"
	case onlyLight:
		return "device-generic"
	case has(classes, "temperature"):
		return deviceiconname.Prefix + "thermometer"
	}
	return "sensor"
}

func stringAttr(st State, key string) string {
	value, _ := st.Attributes[key].(string)
	return value
}

func floatAttr(st State, key string) *float64 {
	switch value := st.Attributes[key].(type) {
	case float64:
		return &value
	case string:
		if parsed, err := strconv.ParseFloat(value, 64); err == nil {
			return &parsed
		}
	}
	return nil
}

func stringSliceAttr(st State, key string) []string {
	raw, _ := st.Attributes[key].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}
