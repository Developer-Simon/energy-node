package hahistory_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hahistory"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

var hourStart = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func ptrFloat(v float64) *float64 { return &v }

// hourView builds a view from assignments keyed by registry ID ("ha/pv").
// The entity_id is "sensor." plus the part after "ha/".
func hourView(model energy.Model, assignments map[string]energy.Assignment) hahistory.View {
	resolver := energy.NewResolver(assignments)
	resolver.SetModel(model)
	ids := map[string]string{}
	var entities []registry.EntityView
	for uniqueID := range assignments {
		entities = append(entities, registry.EntityView{UniqueID: uniqueID, ObjectID: strings.TrimPrefix(uniqueID, "ha/"), UnitOfMeasurement: "W", Value: "0", HasValue: true, Available: true})
		ids[uniqueID] = "sensor." + strings.TrimPrefix(uniqueID, "ha/")
	}
	devices := []registry.DeviceView{{ID: "dev", Entities: entities}}
	return hahistory.NewView(devices, resolver, func(uniqueID string) (string, bool) {
		id, ok := ids[uniqueID]
		return id, ok
	})
}

// hourMeans returns one mean row per entity_id at hourStart.
func hourMeans(values map[string]float64) map[string][]hahistory.StatRow {
	out := map[string][]hahistory.StatRow{}
	for id, v := range values {
		out[id] = []hahistory.StatRow{{Start: hourStart, Mean: ptrFloat(v)}}
	}
	return out
}

// hourCounters returns one change row per statistic ID at hourStart.
func hourCounters(values map[string]float64) map[string][]hahistory.StatRow {
	out := map[string][]hahistory.StatRow{}
	for id, v := range values {
		out[id] = []hahistory.StatRow{{Start: hourStart, Change: ptrFloat(v)}}
	}
	return out
}

func roleMap(records []energystats.HARecord) map[string]float64 {
	out := map[string]float64{}
	for _, r := range records {
		out[r.Role] = r.KWh
	}
	return out
}

func wantKWh(t *testing.T, got map[string]float64, role string, want float64) {
	t.Helper()
	value, ok := got[role]
	if !ok {
		t.Fatalf("%s missing, got %v", role, got)
	}
	if math.Abs(value-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", role, value, want)
	}
}

func TestHoursFromMeans(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/pv":      {Role: energy.RolePV},
		"ha/grid":    {Role: energy.RoleGrid},
		"ha/battery": {Role: energy.RoleBattery},
	})
	means := hourMeans(map[string]float64{"sensor.pv": 2000, "sensor.grid": -500, "sensor.battery": 300})

	got := roleMap(hahistory.HourRecords(view, means, nil, hahistory.Counters{}))

	wantKWh(t, got, "pv", 2.0)
	wantKWh(t, got, "grid_export", 0.5)
	wantKWh(t, got, "battery_charge", 0.3)
	wantKWh(t, got, "load_total", 1.2)
}

func TestHoursCountersBeatMeans(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/grid": {Role: energy.RoleGrid},
	})
	means := hourMeans(map[string]float64{"sensor.grid": 0})
	counters := hourCounters(map[string]float64{"sensor.from": 400, "sensor.to": 400})
	c := hahistory.Counters{GridFrom: []string{"sensor.from"}, GridTo: []string{"sensor.to"}}

	got := roleMap(hahistory.HourRecords(view, means, counters, c))

	wantKWh(t, got, "grid_import", 0.4)
	wantKWh(t, got, "grid_export", 0.4)
}

func TestHoursSumsSeveralCounters(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/pv": {Role: energy.RolePV},
	})
	means := hourMeans(map[string]float64{"sensor.pv": 0})
	counters := hourCounters(map[string]float64{"sensor.solar_a": 600, "sensor.solar_b": 400})
	c := hahistory.Counters{Solar: []string{"sensor.solar_a", "sensor.solar_b"}}

	got := roleMap(hahistory.HourRecords(view, means, counters, c))

	wantKWh(t, got, "pv", 1.0)
}

func TestHoursCounterResetFallsBack(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/pv":   {Role: energy.RolePV},
		"ha/grid": {Role: energy.RoleGrid},
	})
	means := hourMeans(map[string]float64{"sensor.pv": 2000, "sensor.grid": -500})
	counters := hourCounters(map[string]float64{"sensor.solar": 2500, "sensor.from": -5, "sensor.to": 400})
	c := hahistory.Counters{Solar: []string{"sensor.solar"}, GridFrom: []string{"sensor.from"}, GridTo: []string{"sensor.to"}}

	got := roleMap(hahistory.HourRecords(view, means, counters, c))

	wantKWh(t, got, "pv", 2.5)
	wantKWh(t, got, "grid_export", 0.5)
	wantKWh(t, got, "grid_import", 0)
}

func TestHoursProducerCategoryNotCountedTwice(t *testing.T) {
	model := energy.Model{Categories: map[string]energy.Category{"balkon": {Label: "Balkon", Base: energy.CategoryProducer}}}
	view := hourView(model, map[string]energy.Assignment{
		"ha/pv":     {Role: energy.RolePV},
		"ha/balkon": {Role: energy.CustomRole("balkon")},
	})
	means := hourMeans(map[string]float64{"sensor.balkon": 300})
	counters := hourCounters(map[string]float64{"sensor.solar": 1000})
	c := hahistory.Counters{Solar: []string{"sensor.solar"}}

	got := roleMap(hahistory.HourRecords(view, means, counters, c))

	wantKWh(t, got, "pv", 1.0)
	wantKWh(t, got, "custom:balkon", 0.3)
}

func TestHoursWithoutGridValueSkipped(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/pv":   {Role: energy.RolePV},
		"ha/grid": {Role: energy.RoleGrid},
	})
	means := hourMeans(map[string]float64{"sensor.pv": 2000})

	records := hahistory.HourRecords(view, means, nil, hahistory.Counters{})

	if len(records) != 0 {
		t.Fatalf("got %d records, want the hour skipped", len(records))
	}
}

func TestHoursWithoutGridRoleKept(t *testing.T) {
	view := hourView(energy.Model{}, map[string]energy.Assignment{
		"ha/pv": {Role: energy.RolePV},
	})
	means := hourMeans(map[string]float64{"sensor.pv": 2000})

	got := roleMap(hahistory.HourRecords(view, means, nil, hahistory.Counters{}))

	wantKWh(t, got, "pv", 2.0)
}
