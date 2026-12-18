package mqttclient

import (
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// energyNodePVPowerDiscovery is a realistic energy_node pv_power sensor as
// the dashboard parses it from its retained discovery message.
func energyNodePVPowerDiscovery() registry.Discovery {
	return registry.Discovery{
		Device: registry.DeviceInfo{
			ID:           "energy_node",
			Name:         "Energy Node",
			Manufacturer: "energy-node",
		},
		Entity: registry.EntityInfo{
			UniqueID:          "energy_node_pv_power",
			Component:         "sensor",
			ObjectID:          "pv_power",
			Name:              "PV power",
			StateTopic:        "outstation/energy_node/state",
			AvailabilityTopic: "outstation/energy_node/availability",
			CommandTopic:      "",
			UnitOfMeasurement: "W",
			DeviceClass:       "power",
			StateClass:        "measurement",
			Availability: []registry.AvailabilityInfo{
				{Topic: "outstation/energy_node/availability", PayloadAvailable: "online", PayloadNotAvailable: "offline"},
			},
		},
		DiscoveryTopic:    "homeassistant/sensor/energy_node/pv_power/config",
		DiscoveryRetained: true,
		DiscoverySource:   "own",
	}
}

func TestPrefixDiscoveryPrefixesIDsAndTopics(t *testing.T) {
	in := energyNodePVPowerDiscovery()
	out := prefixDiscovery(in, SourcePrefix)

	checks := []struct {
		name, got, want string
	}{
		{"Device.ID", out.Device.ID, "mqtt/energy_node"},
		{"Entity.UniqueID", out.Entity.UniqueID, "mqtt/energy_node_pv_power"},
		{"DiscoveryTopic", out.DiscoveryTopic, "mqtt/homeassistant/sensor/energy_node/pv_power/config"},
		{"StateTopic", out.Entity.StateTopic, "mqtt/outstation/energy_node/state"},
		{"AvailabilityTopic", out.Entity.AvailabilityTopic, "mqtt/outstation/energy_node/availability"},
		{"Availability[0].Topic", out.Entity.Availability[0].Topic, "mqtt/outstation/energy_node/availability"},
		{"CommandTopic", out.Entity.CommandTopic, ""},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if out.Entity.UnitOfMeasurement != "W" || out.Entity.DeviceClass != "power" {
		t.Errorf("non-topic fields changed: unit=%q class=%q", out.Entity.UnitOfMeasurement, out.Entity.DeviceClass)
	}
	if in.Entity.Availability[0].Topic != "outstation/energy_node/availability" {
		t.Errorf("input Availability slice was mutated: %q", in.Entity.Availability[0].Topic)
	}
}

func TestPrefixDiscoveryWithEmptyPrefixIsUnchanged(t *testing.T) {
	in := energyNodePVPowerDiscovery()
	out := prefixDiscovery(in, "")
	if !reflect.DeepEqual(in, out) {
		t.Errorf("prefixDiscovery with empty prefix changed the discovery:\n in: %+v\nout: %+v", in, out)
	}
}

func TestToWire(t *testing.T) {
	tests := []struct {
		name     string
		prefix   string
		address  string
		wantWire string
		wantOK   bool
	}{
		{"strips source prefix", "mqtt/", "mqtt/a/b", "a/b", true},
		{"rejects address without prefix", "mqtt/", "a/b", "", false},
		{"empty prefix passes through", "", "a/b", "a/b", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := toWire(tt.prefix, tt.address)
			if got != tt.wantWire || ok != tt.wantOK {
				t.Errorf("toWire(%q, %q) = (%q, %v), want (%q, %v)", tt.prefix, tt.address, got, ok, tt.wantWire, tt.wantOK)
			}
		})
	}
}
