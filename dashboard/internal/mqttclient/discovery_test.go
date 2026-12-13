package mqttclient

import (
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

func TestParseDiscoveryMessagePreservesIcon(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/battery/soc/config",
		[]byte(`{"name":"Battery SoC","unique_id":"battery_soc","icon":"mdi:battery","device":{"identifiers":"battery","name":"Battery"}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if disc.Entity.Icon != "mdi:battery" {
		t.Fatalf("icon = %q, want %q", disc.Entity.Icon, "mdi:battery")
	}
}

func TestParseDiscoveryMessagePreservesFirmware(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/temp/config",
		[]byte(`{"name":"Temperature","unique_id":"node_temp","device":{"identifiers":["node"],"sw_version":"2026.08"}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed || disc.Device.Firmware != "2026.08" {
		t.Fatalf("firmware = %q, removed = %v", disc.Device.Firmware, removed)
	}
}

func TestParseDiscoveryMessagePreservesCommandMetadata(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/switch/shelly/relay/config",
		[]byte(`{"name":"Relay","unique_id":"shelly_relay","command_topic":"shellies/shelly/relay/0/set","payload_on":"ON","payload_off":"OFF","device":{"identifiers":["shelly"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if disc.Entity.CommandTopic != "shellies/shelly/relay/0/set" || disc.Entity.PayloadOn != "ON" || disc.Entity.PayloadOff != "OFF" {
		t.Fatalf("command metadata = %#v", disc.Entity)
	}
}

func TestParseDiscoveryMessagePreservesNumberMetadata(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/number/node/interval/config",
		[]byte(`{"name":"Intervall","unique_id":"node_interval","command_topic":"node/interval/set","min":10,"max":60,"step":5,"device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed || disc.Entity.MinValue == nil || *disc.Entity.MinValue != 10 || disc.Entity.MaxValue == nil || *disc.Entity.MaxValue != 60 || disc.Entity.Step == nil || *disc.Entity.Step != 5 {
		t.Fatalf("number metadata = %#v, removed = %v", disc.Entity, removed)
	}
}

func TestParseDiscoveryMessageAllowsMissingIcon(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/battery/voltage/config",
		[]byte(`{"name":"Battery Voltage","unique_id":"battery_voltage","device":{"identifiers":["battery"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if disc.Entity.Icon != "" {
		t.Fatalf("icon = %q, want empty", disc.Entity.Icon)
	}
}

func TestParseDiscoveryMessageMarksDisabledByDefaultEntityHidden(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/rssi/config",
		[]byte(`{"name":"Signal","unique_id":"node_rssi","enabled_by_default":false,"device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if !disc.Entity.DefaultHidden {
		t.Fatal("entity with enabled_by_default=false was not marked hidden")
	}
}

func TestParseDiscoveryMessageKeepsMissingEnabledByDefaultVisible(t *testing.T) {
	disc, _, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/temperature/config",
		[]byte(`{"name":"Temperature","unique_id":"node_temperature","device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.DefaultHidden {
		t.Fatal("entity without enabled_by_default was marked hidden")
	}
}

func TestParseDiscoveryMessagePreservesConfigEntityCategory(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/number/node/interval/config",
		[]byte(`{"name":"Intervall","unique_id":"node_interval","entity_category":"config","device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if disc.Entity.EntityCategory != "config" {
		t.Fatalf("entity_category = %q, want %q", disc.Entity.EntityCategory, "config")
	}
}

func TestParseDiscoveryMessagePreservesDiagnosticEntityCategory(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/rssi/config",
		[]byte(`{"name":"Signal","unique_id":"node_rssi","entity_category":"diagnostic","device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed {
		t.Fatal("discovery message was treated as a removal")
	}
	if disc.Entity.EntityCategory != "diagnostic" {
		t.Fatalf("entity_category = %q, want %q", disc.Entity.EntityCategory, "diagnostic")
	}
}

func TestParseDiscoveryMessageAllowsMissingEntityCategory(t *testing.T) {
	disc, _, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/temperature/config",
		[]byte(`{"name":"Temperature","unique_id":"node_temperature","device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.EntityCategory != "" {
		t.Fatalf("entity_category = %q, want empty", disc.Entity.EntityCategory)
	}
}

func TestParseDiscoveryMessagePreservesAvailabilityArrayAndMode(t *testing.T) {
	disc, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/temperature/config",
		[]byte(`{"name":"Temperature","unique_id":"node_temperature","availability_mode":"any","availability":[{"topic":"status/node","payload_available":"online"},{"topic":"status/bridge","payload_available":"1"}],"device":{"identifiers":["node"]}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if removed || disc.Entity.AvailabilityMode != "any" || len(disc.Entity.Availability) != 2 {
		t.Fatalf("availability = %#v, removed = %v", disc.Entity, removed)
	}
	if disc.Entity.Availability[1].Topic != "status/bridge" || disc.Entity.Availability[1].PayloadAvailable != "1" {
		t.Fatalf("availability array = %#v", disc.Entity.Availability)
	}
}

func TestParseDiscoveryMessageRejectsAvailabilityWithoutTopic(t *testing.T) {
	_, removed, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/node/temperature/config",
		[]byte(`{"name":"Temperature","availability":[{"payload_available":"online"}]}`),
	)
	if err == nil || removed {
		t.Fatalf("expected invalid availability error, removed = %v", removed)
	}
}

func TestParseDiscoveryMessagePreservesStateClass(t *testing.T) {
	disc, _, err := parseDiscoveryMessage(
		"homeassistant",
		"homeassistant/sensor/inverter/grid_voltage/config",
		[]byte(`{"name":"Grid voltage","unique_id":"inverter_gv","state_class":"measurement","device":{"identifiers":"inverter","name":"Inverter"}}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.StateClass != "measurement" {
		t.Fatalf("state_class = %q, want %q", disc.Entity.StateClass, "measurement")
	}
}

func TestParseDiscoveryMessageReadsSelectOptions(t *testing.T) {
	disc, _, err := parseDiscoveryMessage("homeassistant", "homeassistant/select/z2m/mode/config",
		[]byte(`{"name":"Mode","unique_id":"z2m_mode","command_topic":"z2m/mode/set","options":["auto","charge","off"],"device":{"identifiers":["z2m"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(disc.Entity.Options, ","); got != "auto,charge,off" {
		t.Fatalf("options = %q", got)
	}
}

func TestParseDiscoveryMessageDefaultsButtonPayloadPress(t *testing.T) {
	disc, _, err := parseDiscoveryMessage("homeassistant", "homeassistant/button/dev/restart/config",
		[]byte(`{"name":"Restart","unique_id":"dev_restart","command_topic":"dev/restart/set","device":{"identifiers":["dev"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.PayloadPress != "PRESS" {
		t.Fatalf("payload_press = %q, want PRESS", disc.Entity.PayloadPress)
	}

	disc, _, err = parseDiscoveryMessage("homeassistant", "homeassistant/button/dev/restart/config",
		[]byte(`{"name":"Restart","unique_id":"dev_restart","command_topic":"dev/restart/set","payload_press":"RESTART","device":{"identifiers":["dev"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.PayloadPress != "RESTART" {
		t.Fatalf("payload_press = %q, want RESTART", disc.Entity.PayloadPress)
	}
}

func TestParseDiscoveryMessageReadsTextAndNumberFields(t *testing.T) {
	disc, _, err := parseDiscoveryMessage("homeassistant", "homeassistant/text/dev/name/config",
		[]byte(`{"name":"Name","unique_id":"dev_name","command_topic":"dev/name/set","min":1,"max":32,"pattern":"^[a-z]+$","mode":"password","command_template":"{\"v\": \"{{ value }}\"}","device":{"identifiers":["dev"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	e := disc.Entity
	if e.MinValue == nil || *e.MinValue != 1 || e.MaxValue == nil || *e.MaxValue != 32 {
		t.Fatalf("min/max = %v/%v, want 1/32", e.MinValue, e.MaxValue)
	}
	if e.Pattern != "^[a-z]+$" {
		t.Fatalf("pattern = %q", e.Pattern)
	}
	if e.Mode != "password" {
		t.Fatalf("mode = %q, want password", e.Mode)
	}
	if want := `{"v": "{{ value }}"}`; e.CommandTemplate != want {
		t.Fatalf("command_template = %q, want %q", e.CommandTemplate, want)
	}

	disc, _, err = parseDiscoveryMessage("homeassistant", "homeassistant/number/dev/level/config",
		[]byte(`{"name":"Level","unique_id":"dev_level","command_topic":"dev/level/set","mode":"box","suggested_display_precision":1,"device":{"identifiers":["dev"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if disc.Entity.Mode != "box" {
		t.Fatalf("mode = %q, want box", disc.Entity.Mode)
	}
	if disc.Entity.SuggestedDisplayPrecision == nil || *disc.Entity.SuggestedDisplayPrecision != 1 {
		t.Fatalf("suggested_display_precision = %v, want 1", disc.Entity.SuggestedDisplayPrecision)
	}
}

func TestParseDiscoveryMessageReadsDeviceDetailsAndOrigin(t *testing.T) {
	disc, _, err := parseDiscoveryMessage("homeassistant", "homeassistant/sensor/sh/power/config",
		[]byte(`{"name":"Power","unique_id":"sh_power","device":{"identifiers":["sh"],"hw_version":"Gen3","serial_number":"A8032AB1C2D4","configuration_url":"http://192.168.178.50/"},"origin":{"name":"Shelly-Bridge","sw":"0.12.0","url":"https://example.org"}}`))
	if err != nil {
		t.Fatal(err)
	}
	d := disc.Device
	if d.HWVersion != "Gen3" || d.SerialNumber != "A8032AB1C2D4" || d.ConfigurationURL != "http://192.168.178.50/" {
		t.Fatalf("device details = %#v", d)
	}
	if d.Origin.Name != "Shelly-Bridge" || d.Origin.SWVersion != "0.12.0" || d.Origin.SupportURL != "https://example.org" {
		t.Fatalf("origin (short form) = %#v", d.Origin)
	}

	disc, _, err = parseDiscoveryMessage("homeassistant", "homeassistant/sensor/sh/power/config",
		[]byte(`{"name":"Power","unique_id":"sh_power","device":{"identifiers":["sh"]},"origin":{"name":"Shelly-Bridge","sw":"0.12.0","url":"https://example.org","sw_version":"0.13.0","support_url":"https://support.example.org"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if o := disc.Device.Origin; o.SWVersion != "0.13.0" || o.SupportURL != "https://support.example.org" {
		t.Fatalf("origin long form must win, got %#v", o)
	}
}

func TestParseDiscoveryMessageToleratesWrongJSONTypesInNewFields(t *testing.T) {
	const topic = "homeassistant/select/dev/mode/config"
	tests := []struct {
		name    string
		payload string
		check   func(t *testing.T, disc registry.Discovery)
	}{
		{
			name:    "numeric serial and hw version are taken as text",
			payload: `{"name":"M","unique_id":"dev_mode","device":{"identifiers":["dev"],"serial_number":12345,"hw_version":2},"origin":{"name":"Bridge"}}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Device.SerialNumber != "12345" || disc.Device.HWVersion != "2" {
					t.Fatalf("serial/hw = %q/%q, want 12345/2", disc.Device.SerialNumber, disc.Device.HWVersion)
				}
				if disc.Device.Origin.Name != "Bridge" {
					t.Fatalf("origin name = %q, want Bridge", disc.Device.Origin.Name)
				}
			},
		},
		{
			name:    "whole number with a decimal point sets precision",
			payload: `{"name":"M","unique_id":"dev_mode","suggested_display_precision":1.0}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Entity.SuggestedDisplayPrecision == nil || *disc.Entity.SuggestedDisplayPrecision != 1 {
					t.Fatalf("precision = %v, want 1", disc.Entity.SuggestedDisplayPrecision)
				}
			},
		},
		{
			name:    "non-whole, negative or string precision is ignored",
			payload: `{"name":"M","unique_id":"dev_mode","suggested_display_precision":1.5}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Entity.SuggestedDisplayPrecision != nil {
					t.Fatalf("precision = %d, want nil", *disc.Entity.SuggestedDisplayPrecision)
				}
			},
		},
		{
			name:    "string options are treated as absent",
			payload: `{"name":"M","unique_id":"dev_mode","options":"a"}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Entity.Options != nil {
					t.Fatalf("options = %v, want nil", disc.Entity.Options)
				}
			},
		},
		{
			name:    "options with a non-string element are treated as absent",
			payload: `{"name":"M","unique_id":"dev_mode","options":["a",1]}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Entity.Options != nil {
					t.Fatalf("options = %v, want nil", disc.Entity.Options)
				}
			},
		},
		{
			name:    "string origin is treated as absent",
			payload: `{"name":"M","unique_id":"dev_mode","origin":"x"}`,
			check: func(t *testing.T, disc registry.Discovery) {
				if disc.Device.Origin.Name != "" || disc.Device.Origin.SWVersion != "" {
					t.Fatalf("origin = %+v, want empty", disc.Device.Origin)
				}
			},
		},
		{
			name:    "wrong-typed text fields are treated as absent",
			payload: `{"name":"M","unique_id":"dev_mode","payload_press":5,"mode":1,"command_template":[],"pattern":true,"device":{"identifiers":["dev"],"configuration_url":7}}`,
			check: func(t *testing.T, disc registry.Discovery) {
				e := disc.Entity
				if e.PayloadPress != "" || e.Mode != "" || e.CommandTemplate != "" || e.Pattern != "" {
					t.Fatalf("text fields = %q/%q/%q/%q, want all empty", e.PayloadPress, e.Mode, e.CommandTemplate, e.Pattern)
				}
				if disc.Device.ConfigurationURL != "" {
					t.Fatalf("configuration_url = %q, want empty", disc.Device.ConfigurationURL)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			disc, removed, err := parseDiscoveryMessage("homeassistant", topic, []byte(tc.payload))
			if err != nil {
				t.Fatalf("entity dropped: %v", err)
			}
			if removed {
				t.Fatal("discovery message was treated as a removal")
			}
			if disc.Entity.UniqueID != "dev_mode" {
				t.Fatalf("unique id = %q, want dev_mode (entity not parsed)", disc.Entity.UniqueID)
			}
			tc.check(t, disc)
		})
	}
}
