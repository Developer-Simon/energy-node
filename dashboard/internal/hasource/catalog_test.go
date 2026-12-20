package hasource

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

// fixtureSnapshot holds four devices (meter, phone, button, own device), a
// device with only a device_tracker, a powercalc group and one disabled entity.
func fixtureSnapshot() Snapshot {
	return Snapshot{
		Areas: []Area{{ID: "keller", Name: "Keller"}, {ID: "wohn", Name: "Wohnzimmer"}},
		Devices: []Device{
			{ID: "zaehler", Name: "Zähler", AreaID: "keller", Manufacturer: "Shelly", Model: "EM"},
			{ID: "handy", Name: "Handy", NameByUser: "Mein Handy", Manufacturer: "Apple"},
			{ID: "taster", Name: "Taster", AreaID: "wohn", Manufacturer: "Aqara"},
			{ID: "own", Name: "Energy Node", Identifiers: [][]any{{"mqtt", "energy_node_pv"}}},
			{ID: "tracker", Name: "Tracker"},
		},
		Entities: []Entity{
			{ID: "zaehler_power", EntityID: "sensor.zaehler_leistung", DeviceID: "zaehler", Platform: "shelly"},
			{ID: "zaehler_energy", EntityID: "sensor.zaehler_energie", DeviceID: "zaehler", Platform: "shelly"},
			{ID: "zaehler_update", EntityID: "update.zaehler_firmware", DeviceID: "zaehler", Platform: "shelly"},
			{ID: "zaehler_disabled", EntityID: "sensor.zaehler_alt", DeviceID: "zaehler", Platform: "shelly", DisabledBy: "user"},
			{ID: "handy_battery", EntityID: "sensor.handy_akku", DeviceID: "handy", Platform: "mobile_app"},
			{ID: "taster_voltage", EntityID: "sensor.taster_spannung", DeviceID: "taster", Platform: "zigbee"},
			{ID: "taster_battery", EntityID: "sensor.taster_akku", DeviceID: "taster", Platform: "zigbee"},
			{ID: "own_power", EntityID: "sensor.own_power", DeviceID: "own", Platform: "mqtt"},
			{ID: "tracker_home", EntityID: "device_tracker.tracker", DeviceID: "tracker", Platform: "mobile_app"},
			{ID: "pc_power", EntityID: "sensor.virtual_power", Platform: "powercalc"},
		},
		States: map[string]State{
			"sensor.zaehler_leistung": {EntityID: "sensor.zaehler_leistung", State: "120", Attributes: map[string]any{
				"device_class": "power", "unit_of_measurement": "W", "friendly_name": "Zähler Leistung"}},
			"sensor.zaehler_energie": {EntityID: "sensor.zaehler_energie", State: "42.5", Attributes: map[string]any{
				"device_class": "energy", "unit_of_measurement": "kWh", "friendly_name": "Zähler Energie"}},
			"sensor.zaehler_alt": {EntityID: "sensor.zaehler_alt", State: "1", Attributes: map[string]any{
				"device_class": "power", "unit_of_measurement": "W"}},
			"sensor.handy_akku": {EntityID: "sensor.handy_akku", State: "87", Attributes: map[string]any{
				"device_class": "battery", "unit_of_measurement": "%", "friendly_name": "Mein Handy Akku"}},
			"sensor.taster_spannung": {EntityID: "sensor.taster_spannung", State: "3.1", Attributes: map[string]any{
				"device_class": "voltage", "unit_of_measurement": "V", "friendly_name": "Taster Spannung"}},
			"sensor.taster_akku": {EntityID: "sensor.taster_akku", State: "99", Attributes: map[string]any{
				"device_class": "battery", "unit_of_measurement": "%", "friendly_name": "Taster Akku"}},
			"sensor.own_power": {EntityID: "sensor.own_power", State: "1", Attributes: map[string]any{
				"device_class": "power"}},
			"sensor.virtual_power": {EntityID: "sensor.virtual_power", State: "300", Attributes: map[string]any{
				"device_class": "power", "friendly_name": "Virtuelle Leistung"}},
			"device_tracker.tracker": {EntityID: "device_tracker.tracker", State: "home"},
		},
	}
}

// newSelection returns a real haselect store holding decisions. With no
// decisions the store is not initialized.
func newSelection(t *testing.T, decisions map[string]haselect.Decision) *haselect.Store {
	t.Helper()
	store := haselect.NewStore(t.TempDir())
	if len(decisions) == 0 {
		return store
	}
	if err := store.Apply(decisions, time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatalf("apply selection: %v", err)
	}
	return store
}

func TestCatalogStatesAndSuggestion(t *testing.T) {
	snap := fixtureSnapshot()

	cat := BuildCatalog(snap, newSelection(t, nil))
	if cat.Initialized {
		t.Fatalf("catalog initialized without a selection")
	}
	byKey := map[string]CatalogDevice{}
	var order []string
	for _, d := range cat.Devices {
		byKey[d.Key] = d
		order = append(order, d.Key)
	}
	if want := []string{"zaehler", "taster", "handy", "platform:powercalc"}; !equalStrings(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if _, ok := byKey["own"]; ok {
		t.Fatalf("own device must not be in the catalog")
	}
	if d := byKey["zaehler"]; !d.Suggested || d.State != "new" || d.Integration != "shelly" || d.Icon == "" {
		t.Fatalf("zaehler = %#v, want suggested, new, shelly", d)
	}
	if d := byKey["taster"]; d.Suggested || d.State != "new" {
		t.Fatalf("taster = %#v, want not suggested and new", d)
	}
	if d := byKey["handy"]; d.Suggested || d.State != "new" || d.Name != "Mein Handy" {
		t.Fatalf("handy = %#v, want not suggested, new, named by user", d)
	}
	group := byKey["platform:powercalc"]
	if !group.Group || group.State != "ignored" || group.Suggested {
		t.Fatalf("group = %#v, want Group, ignored, not suggested", group)
	}
	if got := byKey["zaehler"].Unsupported; !equalStrings(got, []string{"zaehler firmware"}) {
		t.Fatalf("zaehler unsupported = %v", got)
	}

	cat = BuildCatalog(snap, newSelection(t, map[string]haselect.Decision{
		"zaehler": {State: haselect.StateTaken},
	}))
	if !cat.Initialized {
		t.Fatalf("catalog not initialized after a selection")
	}
	for _, d := range cat.Devices {
		if d.Key == "zaehler" && d.State != "taken" {
			t.Fatalf("zaehler state = %q, want taken", d.State)
		}
	}
}

func TestCatalogHiddenDevices(t *testing.T) {
	cat := BuildCatalog(fixtureSnapshot(), newSelection(t, nil))
	if cat.HiddenDevices != 1 {
		t.Fatalf("HiddenDevices = %d, want 1", cat.HiddenDevices)
	}
	for _, d := range cat.Devices {
		if d.Key == "tracker" {
			t.Fatalf("device with only a device_tracker must be hidden")
		}
	}
}

func TestSummarize(t *testing.T) {
	cat := BuildCatalog(fixtureSnapshot(), newSelection(t, map[string]haselect.Decision{
		"zaehler":            {State: haselect.StateTaken, Off: []string{"zaehler_energy"}},
		"handy":              {State: haselect.StateIgnored},
		"platform:powercalc": {State: haselect.StateTaken},
	}))
	got := Summarize(cat)
	want := Summary{Initialized: true, Total: 3, Taken: 1, Ignored: 1, New: 1, Entities: 2}
	if got != want {
		t.Fatalf("Summarize = %#v, want %#v", got, want)
	}
	if _, err := json.Marshal(cat); err != nil {
		t.Fatalf("catalog does not marshal: %v", err)
	}
}

func equalStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
