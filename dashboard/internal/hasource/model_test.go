package hasource

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/deviceiconname"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// loadCases reads one shared case file from libs/ha-source-cases.
func loadCases[T any](t *testing.T, name string) []T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "libs", "ha-source-cases", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var cases []T
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return cases
}

type mappingCase struct {
	Name       string         `json:"name"`
	EntityID   string         `json:"entity_id"`
	State      string         `json:"state"`
	Attributes map[string]any `json:"attributes"`
	DeviceName string         `json:"device_name"`
	Want       map[string]any `json:"want"`
}

// mappingValue returns the discovery field named key in the normalised form
// the case file uses, so it can be compared with reflect.DeepEqual.
func mappingValue(d registry.Discovery, key string) any {
	e := d.Entity
	switch key {
	case "component":
		return e.Component
	case "name":
		return e.Name
	case "unit":
		return e.UnitOfMeasurement
	case "device_class":
		return e.DeviceClass
	case "state_class":
		return e.StateClass
	case "state_topic":
		return e.StateTopic
	case "command_topic":
		return e.CommandTopic
	case "payload_on":
		return e.PayloadOn
	case "payload_off":
		return e.PayloadOff
	case "payload_press":
		return e.PayloadPress
	case "options":
		out := make([]any, 0, len(e.Options))
		for _, option := range e.Options {
			out = append(out, option)
		}
		return out
	case "min":
		return floatOrNil(e.MinValue)
	case "max":
		return floatOrNil(e.MaxValue)
	case "step":
		return floatOrNil(e.Step)
	}
	return "unknown key " + key
}

func floatOrNil(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func TestMappingCases(t *testing.T) {
	for _, c := range loadCases[mappingCase](t, "mapping.json") {
		t.Run(c.Name, func(t *testing.T) {
			st := State{EntityID: c.EntityID, State: c.State, Attributes: c.Attributes}
			entity := Entity{ID: "abc123", EntityID: c.EntityID, DeviceID: "dev1"}
			d, ok := ToDiscovery(entity, st, "dev1", registry.DeviceInfo{Name: c.DeviceName})

			wantSupported := true
			if v, present := c.Want["supported"]; present {
				wantSupported = v.(bool)
			}
			if ok != wantSupported {
				t.Fatalf("supported = %v, want %v", ok, wantSupported)
			}
			if !ok {
				return
			}
			for key, want := range c.Want {
				if key == "supported" {
					continue
				}
				if got := mappingValue(d, key); !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %#v, want %#v", key, got, want)
				}
			}
		})
	}
}

func TestToDiscoveryIDs(t *testing.T) {
	st := State{EntityID: "sensor.zaehler_leistung", State: "1"}
	entity := Entity{ID: "abc123", EntityID: st.EntityID, DeviceID: "dev1"}
	d, ok := ToDiscovery(entity, st, "dev1", registry.DeviceInfo{Name: "Stromzähler"})
	if !ok {
		t.Fatal("sensor not mapped")
	}
	checks := []struct{ name, got, want string }{
		{"Device.ID", d.Device.ID, "ha/dev1"},
		{"Entity.UniqueID", d.Entity.UniqueID, "ha/abc123"},
		{"Entity.ObjectID", d.Entity.ObjectID, "sensor.zaehler_leistung"},
		{"Entity.AvailabilityTopic", d.Entity.AvailabilityTopic, "ha/sensor.zaehler_leistung/availability"},
		{"Entity.PayloadAvailable", d.Entity.PayloadAvailable, "online"},
		{"Entity.PayloadNotAvailable", d.Entity.PayloadNotAvailable, "offline"},
		{"DiscoveryTopic", d.DiscoveryTopic, "ha/sensor.zaehler_leistung/config"},
		{"DiscoverySource", d.DiscoverySource, "ha"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestDeviceKeyWithoutDevice(t *testing.T) {
	if got := DeviceKey(Entity{Platform: "powercalc"}); got != "platform:powercalc" {
		t.Errorf("DeviceKey = %q, want platform:powercalc", got)
	}
}

type payloadCase struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Want  struct {
		Available bool   `json:"available"`
		HasValue  bool   `json:"has_value"`
		Value     string `json:"value"`
	} `json:"want"`
}

func TestPayloadCases(t *testing.T) {
	for _, c := range loadCases[payloadCase](t, "payload.json") {
		t.Run(c.Name, func(t *testing.T) {
			value, available, hasValue := Payload(State{State: c.State})
			if available != c.Want.Available || hasValue != c.Want.HasValue {
				t.Fatalf("available=%v has_value=%v, want %v %v", available, hasValue, c.Want.Available, c.Want.HasValue)
			}
			if c.Want.HasValue && value != c.Want.Value {
				t.Errorf("value = %q, want %q", value, c.Want.Value)
			}
		})
	}
}

type serviceCase struct {
	Name     string `json:"name"`
	EntityID string `json:"entity_id"`
	Payload  string `json:"payload"`
	Want     struct {
		Domain  string         `json:"domain"`
		Service string         `json:"service"`
		Data    map[string]any `json:"data"`
		Error   bool           `json:"error"`
	} `json:"want"`
}

func TestServiceCases(t *testing.T) {
	for _, c := range loadCases[serviceCase](t, "service.json") {
		t.Run(c.Name, func(t *testing.T) {
			domain, service, data, err := ServiceCall(c.EntityID, c.Payload)
			if c.Want.Error {
				if err == nil {
					t.Fatalf("want error, got %s.%s %v", domain, service, data)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if domain != c.Want.Domain || service != c.Want.Service {
				t.Errorf("service = %s.%s, want %s.%s", domain, service, c.Want.Domain, c.Want.Service)
			}
			if c.Want.Data != nil && !reflect.DeepEqual(data, c.Want.Data) {
				t.Errorf("data = %#v, want %#v", data, c.Want.Data)
			}
		})
	}
}

type suggestCase struct {
	Name    string   `json:"name"`
	Classes []string `json:"classes"`
	Device  *Device  `json:"device"`
	Devices []Device `json:"devices"`
	Want    bool     `json:"want"`
}

func TestSuggestCases(t *testing.T) {
	for _, c := range loadCases[suggestCase](t, "suggest.json") {
		t.Run(c.Name, func(t *testing.T) {
			byID := map[string]Device{}
			for _, d := range c.Devices {
				byID[d.ID] = d
			}
			got := SuggestedClasses(c.Classes)
			if c.Device != nil && IsOwnDevice(*c.Device, byID) {
				got = false
			}
			if got != c.Want {
				t.Errorf("suggested = %v, want %v", got, c.Want)
			}
		})
	}
}

func TestIconForReturnsCatalogueNames(t *testing.T) {
	cases := []struct {
		classes, domains []string
		service          bool
	}{
		{[]string{"battery", "power"}, []string{"sensor"}, false},
		{[]string{"power"}, []string{"switch"}, false},
		{[]string{"energy"}, []string{"sensor"}, false},
		{nil, []string{"light"}, false},
		{[]string{"temperature"}, []string{"sensor"}, false},
		{[]string{"power"}, []string{"sensor"}, true},
		{nil, []string{"sensor"}, true},
		{nil, []string{"sensor"}, false},
	}
	fallbacks := map[string]bool{"sensor": true, "device-generic": true, "sun": true}
	for _, c := range cases {
		name := IconFor(c.classes, c.domains, c.service)
		if !deviceiconname.Valid(name) && !fallbacks[name] {
			t.Errorf("IconFor(%v, %v, %v) = %q, not a catalogue name", c.classes, c.domains, c.service, name)
		}
	}
}

func TestIconForRuleOrder(t *testing.T) {
	cases := []struct {
		name             string
		classes, domains []string
		service          bool
		want             string
	}{
		{"service mit Leistung ist Sonne", []string{"power"}, []string{"sensor"}, true, "sun"},
		{"service mit Energie ist Sonne", []string{"energy"}, []string{"sensor"}, true, "sun"},
		{"service ohne Leistung ist Gerät", nil, []string{"sensor"}, true, "device-generic"},
		{"Batterie und Leistung", []string{"battery", "power"}, []string{"sensor"}, false, "energy-node:battery-home"},
		{"Leistung am Schalter", []string{"power"}, []string{"switch"}, false, "energy-node:plug-smart"},
		{"Energie", []string{"energy"}, []string{"sensor"}, false, "energy-node:meter-electric"},
		{"nur Licht", nil, []string{"light"}, false, "device-generic"},
		{"Licht und Schalter ist nicht nur Licht", nil, []string{"light", "switch"}, false, "sensor"},
		{"Temperatur", []string{"temperature"}, []string{"sensor"}, false, "energy-node:thermometer"},
		{"sonst Sensor", nil, []string{"sensor"}, false, "sensor"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IconFor(c.classes, c.domains, c.service); got != c.want {
				t.Errorf("IconFor = %q, want %q", got, c.want)
			}
		})
	}
}
