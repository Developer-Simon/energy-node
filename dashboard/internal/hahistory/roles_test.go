package hahistory_test

import (
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hahistory"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

var roleAt = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// roleEntityIDs maps registry IDs to entity_ids for the views under test.
func roleEntityIDs(m map[string]string) func(string) (string, bool) {
	return func(uniqueID string) (string, bool) {
		id, ok := m[uniqueID]
		return id, ok
	}
}

func TestViewAppliesAssignments(t *testing.T) {
	resolver := energy.NewResolver(map[string]energy.Assignment{
		"ha/grid": {Role: energy.RoleGrid, Scale: 2, Invert: true},
	})
	devices := []registry.DeviceView{{
		ID: "ha/dev", Name: "Zaehler",
		Entities: []registry.EntityView{{UniqueID: "ha/grid", ObjectID: "grid", UnitOfMeasurement: "kW", Value: "0.5", HasValue: true, Available: true}},
	}}
	view := hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{"ha/grid": "sensor.grid"}))

	snapshot := view.At(roleAt, map[string]float64{"sensor.grid": 0.5})
	if got := hahistory.RoleSeries(snapshot)["role:grid"]; got != -1000 {
		t.Fatalf("role:grid = %v, want -1000", got)
	}
}

func TestViewSkipsForeignAndUnassigned(t *testing.T) {
	resolver := energy.NewResolver(map[string]energy.Assignment{
		"ha/pv":         {Role: energy.RolePV},
		"mqtt/pv":       {Role: energy.RolePV},
		"ha/unassigned": {},
	})
	devices := []registry.DeviceView{{
		ID: "dev",
		Entities: []registry.EntityView{
			{UniqueID: "ha/pv", ObjectID: "pv", UnitOfMeasurement: "W", Value: "100", HasValue: true, Available: true},
			{UniqueID: "mqtt/pv", ObjectID: "pv_mqtt", UnitOfMeasurement: "W", Value: "100", HasValue: true, Available: true},
			{UniqueID: "ha/unassigned", ObjectID: "foo", Name: "Foo", UnitOfMeasurement: "W", Value: "100", HasValue: true, Available: true},
		},
	}}
	view := hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{
		"ha/pv":         "sensor.pv",
		"mqtt/pv":       "sensor.mqtt_pv",
		"ha/unassigned": "sensor.foo",
	}))

	ids := view.EntityIDs()
	if len(ids) != 1 || ids[0] != "sensor.pv" {
		t.Fatalf("EntityIDs = %v, want [sensor.pv]", ids)
	}
}

func TestViewIgnoresLiveState(t *testing.T) {
	resolver := energy.NewResolver(map[string]energy.Assignment{"ha/pv": {Role: energy.RolePV}})
	devices := []registry.DeviceView{{
		ID: "dev",
		Entities: []registry.EntityView{{
			UniqueID: "ha/pv", ObjectID: "pv", UnitOfMeasurement: "W",
			Value: "999", HasValue: true, Stale: true, HasAvailability: true, Available: false,
		}},
	}}
	view := hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{"ha/pv": "sensor.pv"}))

	snapshot := view.At(roleAt, map[string]float64{"sensor.pv": 300})
	if got := snapshot.Value("pv"); got != 300 {
		t.Fatalf("pv = %v, want 300 from the section, not the live state", got)
	}
	for _, state := range snapshot.Roles {
		if state.Role == energy.RolePV && state.Freshness != "fresh" {
			t.Fatalf("pv freshness = %q, want fresh", state.Freshness)
		}
	}
}

func TestViewReferencePointDoesNotCount(t *testing.T) {
	resolver := energy.NewResolver(map[string]energy.Assignment{
		"ha/meter": {Role: energy.RolePV},
		"ha/ref":   {Role: energy.RolePV},
	})
	resolver.SetModel(energy.Model{Chains: map[string]energy.Chain{
		"kette": {Label: "Kette", Points: []string{"ha/meter", "ha/ref"}, Counting: "ha/meter"},
	}})
	devices := []registry.DeviceView{{
		ID: "dev",
		Entities: []registry.EntityView{
			{UniqueID: "ha/meter", ObjectID: "meter", UnitOfMeasurement: "W", Value: "800", HasValue: true, Available: true},
			{UniqueID: "ha/ref", ObjectID: "ref", UnitOfMeasurement: "W", Value: "300", HasValue: true, Available: true},
		},
	}}
	view := hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{
		"ha/meter": "sensor.meter",
		"ha/ref":   "sensor.ref",
	}))

	snapshot := view.At(roleAt, map[string]float64{"sensor.meter": 800, "sensor.ref": 300})
	if got := snapshot.Value("pv"); got != 800 {
		t.Fatalf("pv = %v, want 800 (only the counting point)", got)
	}
}

func TestRoleSeriesMatchesRecorder(t *testing.T) {
	categories := map[string]energy.Category{"pool": {Label: "Pool", Base: energy.CategoryConsumer}}
	cases := []struct {
		name   string
		values map[energy.Role]float64
		want   map[string]float64
	}{
		{"pv", map[energy.Role]float64{energy.RolePV: 1200}, map[string]float64{"role:pv": 1200}},
		{"battery split", map[energy.Role]float64{energy.RoleBatteryCharge: 300, energy.RoleBatteryDischarge: 100}, map[string]float64{"role:battery": 200}},
		{"battery combined", map[energy.Role]float64{energy.RoleBattery: -400}, map[string]float64{"role:battery": -400}},
		{"grid split", map[energy.Role]float64{energy.RoleGridImport: 500, energy.RoleGridExport: 200}, map[string]float64{"role:grid": 300}},
		{"grid combined", map[energy.Role]float64{energy.RoleGrid: -250}, map[string]float64{"role:grid": -250}},
		{"load wallbox heat pump", map[energy.Role]float64{energy.RoleLoad: 900, energy.RoleWallbox: 0, energy.RoleHeatPump: 1500}, map[string]float64{"role:load": 900, "role:wallbox": 0, "role:heat_pump": 1500}},
		{"battery soc", map[energy.Role]float64{energy.RoleBatterySoC: 64}, map[string]float64{"role:battery_soc": 64}},
		{"custom consumer", map[energy.Role]float64{"custom:pool": 150}, map[string]float64{"role:custom:consumer:pool": 150}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := energy.Snapshot{Values: tc.values, Categories: categories}
			got := hahistory.RoleSeries(snapshot)
			if len(got) != len(tc.want) {
				t.Fatalf("series = %v, want %v", got, tc.want)
			}
			for key, want := range tc.want {
				if value, ok := got[key]; !ok || value != want {
					t.Fatalf("%s = %v (present %v), want %v", key, value, ok, want)
				}
			}
		})
	}
}

// fingerprintView builds a one-entity view with the given device ID and
// assignment, so each fingerprint test changes exactly one thing.
func fingerprintView(t *testing.T, deviceID string, assignment energy.Assignment, interpretation *energy.Interpretation) hahistory.View {
	t.Helper()
	resolver := energy.NewResolver(map[string]energy.Assignment{"ha/grid": assignment})
	if interpretation != nil {
		resolver.SetInterpretation(*interpretation)
	}
	devices := []registry.DeviceView{{
		ID:       deviceID,
		Entities: []registry.EntityView{{UniqueID: "ha/grid", ObjectID: "grid", UnitOfMeasurement: "W", Value: "100", HasValue: true, Available: true}},
	}}
	return hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{"ha/grid": "sensor.grid"}))
}

func TestFingerprintStableForEqualViews(t *testing.T) {
	base := energy.Assignment{Role: energy.RoleGrid, Scale: 1}
	a := fingerprintView(t, "dev", base, nil)
	b := fingerprintView(t, "dev", base, nil)
	if a.Fingerprint() == "" || a.Fingerprint() != b.Fingerprint() {
		t.Fatalf("equal views: %q vs %q", a.Fingerprint(), b.Fingerprint())
	}
}

func TestFingerprintChangesWithInputs(t *testing.T) {
	base := energy.Assignment{Role: energy.RoleGrid, Scale: 1}
	want := fingerprintView(t, "dev", base, nil).Fingerprint()

	changed := map[string]string{
		"scale":  fingerprintView(t, "dev", energy.Assignment{Role: energy.RoleGrid, Scale: 2}, nil).Fingerprint(),
		"invert": fingerprintView(t, "dev", energy.Assignment{Role: energy.RoleGrid, Scale: 1, Invert: true}, nil).Fingerprint(),
		"role":   fingerprintView(t, "dev", energy.Assignment{Role: energy.RolePV, Scale: 1}, nil).Fingerprint(),
		"device": fingerprintView(t, "other", base, nil).Fingerprint(),
	}
	interpretation := energy.DefaultInterpretation()
	interpretation.LoadMode = energy.LoadModeMeasured
	changed["interpretation"] = fingerprintView(t, "dev", base, &interpretation).Fingerprint()

	for name, got := range changed {
		if got == want {
			t.Fatalf("fingerprint did not change with %s", name)
		}
	}
}

func TestAtLeavesInputUnchangedAndIsRepeatable(t *testing.T) {
	resolver := energy.NewResolver(map[string]energy.Assignment{"ha/grid": {Role: energy.RoleGrid, Scale: 1}})
	devices := []registry.DeviceView{{
		ID: "dev",
		Entities: []registry.EntityView{{
			UniqueID: "ha/grid", ObjectID: "grid", UnitOfMeasurement: "W",
			Value: "999", HasValue: true, Stale: true, Available: false, HasAvailability: true,
		}},
	}}
	view := hahistory.NewView(devices, resolver, roleEntityIDs(map[string]string{"ha/grid": "sensor.grid"}))
	values := map[string]float64{"sensor.grid": 250}

	first := view.At(roleAt, values)
	second := view.At(roleAt, values)
	if got := first.Value("grid"); got != 250 || second.Value("grid") != 250 {
		t.Fatalf("At = %v and %v, want 250 both times", got, second.Value("grid"))
	}
	entity := devices[0].Entities[0]
	if entity.Value != "999" || !entity.Stale || entity.Available || !entity.HasValue {
		t.Fatalf("input device was changed: %+v", entity)
	}
}
