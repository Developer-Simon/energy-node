package haswitch

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

// fixture is a small Home Assistant snapshot and the old MQTT entities that
// should map onto it.
func fixture() (hasource.Snapshot, []OldEntity) {
	snap := hasource.Snapshot{
		Devices: []hasource.Device{
			{ID: "dev1", Name: "Shelly WP", Identifiers: [][]any{{"mqtt", "shelly_wp"}}},
			{ID: "devPl", Name: "Steckdose", Identifiers: [][]any{{"mqtt", "shelly_pl"}}},
			{ID: "devDis", Name: "Shelly Dis", DisabledBy: "user", Identifiers: [][]any{{"mqtt", "shelly_dis"}}},
			{ID: "devOwn", Name: "Energy Node", Identifiers: [][]any{{"mqtt", "energy_node_x"}}},
		},
		Entities: []hasource.Entity{
			{ID: "reg1", EntityID: "sensor.wp_leistung", DeviceID: "dev1", Platform: "mqtt", UniqueID: "shelly_wp_power"},
			{ID: "reg2", EntityID: "switch.wp", DeviceID: "dev1", Platform: "mqtt", UniqueID: "shelly_wp_switch"},
			{ID: "regOff", EntityID: "sensor.off", DeviceID: "dev1", Platform: "mqtt", UniqueID: "off_uid", DisabledBy: "user"},
			{ID: "regDis", EntityID: "sensor.dd", DeviceID: "devDis", Platform: "mqtt", UniqueID: "dis_uid"},
			{ID: "reg3", EntityID: "sensor.zaehler_power", Platform: "mqtt", UniqueID: "zaehler_power"},
			{ID: "reg4", EntityID: "sensor.zaehler_x", Platform: "mqtt", UniqueID: "zaehler_x"},
			{ID: "regOwn", EntityID: "sensor.own", DeviceID: "devOwn", Platform: "mqtt", UniqueID: "energy_node_x_status"},
		},
	}
	old := []OldEntity{
		{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/shelly_wp_power", Name: "Leistung", Component: "sensor", StateTopic: "mqtt/tele/wp/power"},
		{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/shelly_wp_switch", Name: "Schalter", Component: "switch", StateTopic: "mqtt/tele/wp/state", CommandTopic: "mqtt/cmnd/wp/POWER", AvailabilityTopic: "mqtt/tele/wp/LWT", PayloadOn: "ON", PayloadOff: "OFF"},
		{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/off_uid", StateTopic: "mqtt/tele/off/x"},
		{DeviceID: "mqtt/shelly_dis", DeviceName: "Shelly Dis", UniqueID: "mqtt/dis_uid", StateTopic: "mqtt/tele/dis/x"},
		{DeviceID: "mqtt/shelly_pl", DeviceName: "Steckdose", UniqueID: "mqtt/unknown", StateTopic: "mqtt/tele/pl/x"},
		{UniqueID: "mqtt/zaehler_power", Name: "Zaehler", StateTopic: "mqtt/tele/zaehler/SENSOR"},
		{UniqueID: "mqtt/zaehler_x", Name: "Zaehler X", StateTopic: "mqtt/tele/zaehler/SENSOR"},
		{DeviceID: "mqtt/energy_node_cfg", UniqueID: "mqtt/energy_node_cfg_x", StateTopic: "mqtt/tele/own/x"},
	}
	return snap, old
}

func TestBuildMapsEntityByUniqueID(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	target, reason := m.Entity("mqtt/shelly_wp_power")
	if reason != "" {
		t.Fatalf("reason = %q, want empty", reason)
	}
	if target.RegistryID != "reg1" || target.EntityID != "sensor.wp_leistung" || target.DeviceID != "dev1" || target.DeviceName != "Shelly WP" {
		t.Fatalf("target = %+v", target)
	}
}

func TestBuildMapsDeviceByIdentifier(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	id, reason := m.Device("mqtt/shelly_wp")
	if reason != "" || id != "ha/dev1" {
		t.Fatalf("Device = %q, %q; want ha/dev1", id, reason)
	}
}

func TestBuildAddresses(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	cases := map[string]string{
		"mqtt/tele/wp/power": "ha/sensor.wp_leistung",
		"mqtt/cmnd/wp/POWER": "ha/switch.wp/set",
		"mqtt/tele/wp/LWT":   "ha/switch.wp/availability",
	}
	for addr, want := range cases {
		got, reason := m.Address(addr, "")
		if reason != "" || got != want {
			t.Errorf("Address(%q) = %q, %q; want %q", addr, got, reason, want)
		}
	}
}

func TestBuildSharedTopicIsAmbiguous(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	const topic = "mqtt/tele/zaehler/SENSOR"
	if got, reason := m.Address(topic, ""); got != "" || reason != "ambiguous" {
		t.Fatalf("Address(shared, \"\") = %q, %q; want ambiguous", got, reason)
	}
	got, reason := m.Address(topic, "mqtt/zaehler_power")
	if reason != "" || got != "ha/sensor.zaehler_power" {
		t.Fatalf("Address(shared, zaehler_power) = %q, %q", got, reason)
	}
}

func TestBuildMissingReasons(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	cases := []struct {
		uid, want string
	}{
		{"mqtt/unknown", "not_in_ha"},
		{"mqtt/off_uid", "disabled_in_ha"},
		{"mqtt/dis_uid", "disabled_in_ha"},
	}
	for _, c := range cases {
		if _, reason := m.Entity(c.uid); reason != c.want {
			t.Errorf("Entity(%q) reason = %q, want %q", c.uid, reason, c.want)
		}
	}
	if _, reason := m.Address("mqtt/raw/cmnd", ""); reason != "no_discovery" {
		t.Errorf("Address(raw) reason = %q, want no_discovery", reason)
	}
	if _, reason := m.Address("mqtt/tele/own/x", ""); reason != "no_discovery" {
		t.Errorf("own device topic reason = %q, want no_discovery", reason)
	}
}

func TestCheckCountsDevices(t *testing.T) {
	snap, _ := fixture()
	old := []OldEntity{
		{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/shelly_wp_power"},
		{DeviceID: "mqtt/shelly_pl", DeviceName: "Steckdose", UniqueID: "mqtt/unknown"},
		{DeviceID: "mqtt/shelly_nope", DeviceName: "Unbekannt", UniqueID: "mqtt/nope"},
		{DeviceID: "mqtt/energy_node_cfg", DeviceName: "Eigen", UniqueID: "mqtt/energy_node_cfg_x"},
	}
	_, check := Build(old, snap)
	if check.Total != 3 || check.Found != 2 {
		t.Fatalf("Total = %d, Found = %d; want 3 and 2", check.Total, check.Found)
	}
	if !check.MQTTIntegration {
		t.Fatal("MQTTIntegration = false, want true")
	}
	if len(check.Missing) != 1 || check.Missing[0].Name != "Unbekannt" || check.Missing[0].Reason != "not_in_ha" {
		t.Fatalf("Missing = %+v", check.Missing)
	}
	if len(check.PreviousKeys) != 2 || check.PreviousKeys[0] != "dev1" || check.PreviousKeys[1] != "devPl" {
		t.Fatalf("PreviousKeys = %v", check.PreviousKeys)
	}
}

func TestCheckWithoutMQTTEntities(t *testing.T) {
	snap := hasource.Snapshot{
		Devices:  []hasource.Device{{ID: "dev1", Identifiers: [][]any{{"mqtt", "shelly_wp"}}}},
		Entities: []hasource.Entity{{ID: "reg1", EntityID: "sensor.x", DeviceID: "dev1", Platform: "shelly"}},
	}
	old := []OldEntity{{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/shelly_wp_power"}}
	_, check := Build(old, snap)
	if check.MQTTIntegration {
		t.Fatal("MQTTIntegration = true, want false")
	}
}

func TestRestrictDropsDeselected(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)

	// The whole device dev1 is ignored.
	none := m.Restrict(func(key, registryID string) bool { return key != "dev1" })
	if _, reason := none.Entity("mqtt/shelly_wp_power"); reason != "deselected" {
		t.Fatalf("device ignored: reason = %q, want deselected", reason)
	}
	if _, reason := none.Address("mqtt/tele/wp/power", ""); reason != "deselected" {
		t.Fatalf("device ignored: address reason = %q, want deselected", reason)
	}

	// Only the switch registry ID is switched off.
	off := m.Restrict(func(key, registryID string) bool { return registryID != "reg2" })
	if _, reason := off.Entity("mqtt/shelly_wp_switch"); reason != "deselected" {
		t.Fatalf("registry off: reason = %q, want deselected", reason)
	}
	if _, reason := off.Entity("mqtt/shelly_wp_power"); reason != "" {
		t.Fatalf("sensor still taken: reason = %q", reason)
	}
}

func TestPreselect(t *testing.T) {
	catalog := hasourceCatalog()
	got := Preselect(catalog, []string{"dev2"})
	if got["dev1"].State != haselect.StateTaken {
		t.Errorf("suggested dev1 = %q, want taken", got["dev1"].State)
	}
	if got["dev2"].State != haselect.StateTaken {
		t.Errorf("previous dev2 = %q, want taken", got["dev2"].State)
	}
	if got["dev3"].State != haselect.StateIgnored {
		t.Errorf("other dev3 = %q, want ignored", got["dev3"].State)
	}
	if _, ok := got["platform:mqtt"]; ok {
		t.Error("group got an entry")
	}
}

func hasourceCatalog() hasource.Catalog {
	return hasource.Catalog{Devices: []hasource.CatalogDevice{
		{Key: "dev1", Suggested: true},
		{Key: "dev2"},
		{Key: "dev3"},
		{Key: "platform:mqtt", Group: true},
	}}
}

func TestRestrictDeselectsDevice(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)

	ignored := m.Restrict(func(key, registryID string) bool { return key != "dev1" })
	if _, reason := ignored.Device("mqtt/shelly_wp"); reason != "deselected" {
		t.Fatalf("ignored device: reason = %q, want deselected", reason)
	}
	if _, reason := m.Device("mqtt/shelly_wp"); reason != "" {
		t.Fatalf("original mapping changed: reason = %q", reason)
	}

	// One entity is switched off, the device stays taken and keeps its mapping.
	partial := m.Restrict(func(key, registryID string) bool { return registryID != "reg2" })
	if id, reason := partial.Device("mqtt/shelly_wp"); reason != "" || id != "ha/dev1" {
		t.Fatalf("taken device with one entity off: Device = %q, %q; want ha/dev1", id, reason)
	}
}
