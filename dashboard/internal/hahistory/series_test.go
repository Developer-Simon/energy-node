package hahistory

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

var seriesNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func at(h, m int) time.Time {
	return time.Date(2026, 12, 21, h, m, 0, 0, time.UTC)
}

func ptr(v float64) *float64 {
	return &v
}

// seriesClient answers from fixed maps and ignores the time window, the reader
// clips the answers itself.
type seriesClient struct {
	changes map[string][]Change
	stats   map[string][]StatRow
}

func (f *seriesClient) Changes(_ context.Context, ids []string, _, _ time.Time) (map[string][]Change, error) {
	out := map[string][]Change{}
	for _, id := range ids {
		if list, ok := f.changes[id]; ok {
			out[id] = list
		}
	}
	return out, nil
}

func (f *seriesClient) Stats(_ context.Context, ids []string, _ string, _, _ time.Time) (map[string][]StatRow, error) {
	out := map[string][]StatRow{}
	for _, id := range ids {
		if list, ok := f.stats[id]; ok {
			out[id] = list
		}
	}
	return out, nil
}

func (f *seriesClient) CounterStats(context.Context, []string, time.Time, time.Time) (map[string][]StatRow, error) {
	return map[string][]StatRow{}, nil
}

func (f *seriesClient) Counters(context.Context) (Counters, error) {
	return Counters{}, nil
}

// seriesDevice returns one device with one Home Assistant entity. Its
// entity_id is sensor.<object>.
func seriesDevice(uniqueID, object, unit string) registry.DeviceView {
	return registry.DeviceView{
		ID: "dev-" + object,
		Entities: []registry.EntityView{{
			UniqueID: uniqueID, ObjectID: object, UnitOfMeasurement: unit, Available: true,
		}},
	}
}

func seriesReader(c Client, devices []registry.DeviceView, overrides map[string]energy.Assignment) *reader {
	entityID := func(uniqueID string) (string, bool) {
		for _, device := range devices {
			for _, entity := range device.Entities {
				if entity.UniqueID == uniqueID {
					return "sensor." + entity.ObjectID, true
				}
			}
		}
		return "", false
	}
	view := NewView(devices, energy.NewResolver(overrides), entityID)
	return newReader(c, view, entityID, func() time.Time { return seriesNow })
}

func TestAnswerFiveMinuteFromStatistics(t *testing.T) {
	c := &seriesClient{stats: map[string][]StatRow{"sensor.pv": {
		{Start: at(10, 0), Mean: ptr(100), Min: ptr(90), Max: ptr(110)},
		{Start: at(10, 5), Mean: ptr(120), Min: ptr(118), Max: ptr(125)},
	}}}
	r := seriesReader(c, []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}, nil)

	rows, err := r.Rows(context.Background(), "ha/pv", "5m", at(10, 0), at(10, 10), false)
	if err != nil {
		t.Fatalf("Rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	first := rows[0]
	if first.TS != at(10, 0).UnixMilli() || first.Series != "ha/pv" || first.U != "W" {
		t.Fatalf("first row = %+v", first)
	}
	if first.Avg != 100 || first.Min != 90 || first.Max != 110 || first.N != 1 {
		t.Fatalf("first row values = %+v, want avg 100 min 90 max 110", first)
	}
}

func TestAnswerFiveMinuteFallsBackToStates(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{"sensor.pv": {
		{At: at(10, 0), Value: 200, OK: true},
		{At: at(10, 7), Value: 300, OK: true},
	}}}
	r := seriesReader(c, []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}, nil)

	rows, err := r.Rows(context.Background(), "ha/pv", "5m", at(10, 0), at(10, 15), false)
	if err != nil {
		t.Fatalf("Rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if rows[0].Avg != 200 || rows[2].Avg != 300 {
		t.Fatalf("edge buckets = %v and %v, want 200 and 300", rows[0].Avg, rows[2].Avg)
	}
	mid := rows[1]
	if mid.Avg != 260 || mid.Min != 200 || mid.Max != 300 {
		t.Fatalf("mid bucket = %+v, want avg 260 min 200 max 300", mid)
	}
}

func TestAnswerLearnIsAbsoluteWatts(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{"sensor.bat": {
		{At: at(10, 0), Value: -0.4, OK: true},
	}}}
	r := seriesReader(c, []registry.DeviceView{seriesDevice("ha/bat", "bat", "kW")}, nil)
	ctx := context.Background()

	learn, err := r.Rows(ctx, "ha/bat", "1m", at(10, 0), at(10, 2), true)
	if err != nil {
		t.Fatalf("learn Rows: %v", err)
	}
	if len(learn) != 2 {
		t.Fatalf("learn rows = %d, want 2", len(learn))
	}
	for _, row := range learn {
		if row.Avg != 400 || row.Min != 400 || row.Max != 400 || row.U != "W" {
			t.Fatalf("learn row = %+v, want 400 W", row)
		}
	}

	browser, err := r.Rows(ctx, "ha/bat", "1m", at(10, 0), at(10, 2), false)
	if err != nil {
		t.Fatalf("browser Rows: %v", err)
	}
	if len(browser) != 2 || browser[0].Avg != -0.4 || browser[0].U != "kW" {
		t.Fatalf("browser rows = %+v, want -0.4 kW", browser)
	}
}

func TestRoleSeriesOneMinute(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{"sensor.pv": {
		{At: at(10, 0), Value: 300, OK: true},
	}}}
	devices := []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}
	overrides := map[string]energy.Assignment{"ha/pv": {Role: energy.RolePV}}
	r := seriesReader(c, devices, overrides)

	rows, err := r.Rows(context.Background(), "role:pv", "1m", at(10, 0), at(10, 3), false)
	if err != nil {
		t.Fatalf("Rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for _, row := range rows {
		if row.Series != "role:pv" || row.U != "W" || row.Avg != 300 || row.Min != 300 || row.Max != 300 {
			t.Fatalf("role row = %+v, want role:pv 300 W with min and max equal avg", row)
		}
	}
}

func TestUnknownSeriesOrTierIsEmpty(t *testing.T) {
	r := seriesReader(&seriesClient{}, []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}, nil)
	ctx := context.Background()

	for _, tc := range []struct{ series, tier string }{
		{"ha/unknown", "1m"},
		{"role:grid", "1h"},
	} {
		rows, err := r.Rows(ctx, tc.series, tc.tier, at(10, 0), at(10, 3), false)
		if err != nil || rows != nil {
			t.Fatalf("Rows(%s, %s) = %v, %v, want nil, nil", tc.series, tc.tier, rows, err)
		}
	}
}

func TestDropRolesForgetsCachedValues(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{"sensor.pv": {
		{At: at(10, 0), Value: 300, OK: true},
	}}}
	devices := []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}
	r := seriesReader(c, devices, map[string]energy.Assignment{"ha/pv": {Role: energy.RolePV}})
	ctx := context.Background()

	first, err := r.Rows(ctx, "role:pv", "1m", at(10, 0), at(10, 3), false)
	if err != nil || len(first) != 3 {
		t.Fatalf("first Rows = %d rows, %v, want 3", len(first), err)
	}

	// The entity is reassigned to grid. The cached role:pv values must not
	// survive the change.
	r.view = NewView(devices, energy.NewResolver(map[string]energy.Assignment{"ha/pv": {Role: energy.RoleGrid}}), r.entityID)
	r.dropRoles()
	second, err := r.Rows(ctx, "role:pv", "1m", at(10, 0), at(10, 3), false)
	if err != nil || len(second) != 0 {
		t.Fatalf("Rows after reassignment = %d rows, %v, want 0", len(second), err)
	}
}

// countingClient counts the Changes calls, that is the reads of Home Assistant
// for entity states.
type countingClient struct {
	*seriesClient
	mu      sync.Mutex
	changes int
}

func (c *countingClient) Changes(ctx context.Context, ids []string, from, to time.Time) (map[string][]Change, error) {
	c.mu.Lock()
	c.changes++
	c.mu.Unlock()
	return c.seriesClient.Changes(ctx, ids, from, to)
}

func (c *countingClient) reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.changes
}

func TestRoleCacheHitsWithinTheSameMinute(t *testing.T) {
	c := &countingClient{seriesClient: &seriesClient{changes: map[string][]Change{"sensor.pv": {
		{At: at(10, 0), Value: 300, OK: true},
	}}}}
	devices := []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}
	r := seriesReader(c, devices, map[string]energy.Assignment{"ha/pv": {Role: energy.RolePV}})
	clock := seriesNow
	r.now = func() time.Time { return clock }
	ctx := context.Background()

	if _, err := r.Rows(ctx, "role:pv", "1m", at(10, 0), at(12, 0), false); err != nil {
		t.Fatalf("first Rows: %v", err)
	}
	reads := c.reads()
	clock = seriesNow.Add(4 * time.Second)
	if _, err := r.Rows(ctx, "role:pv", "1m", at(10, 0), at(12, 0), false); err != nil {
		t.Fatalf("second Rows: %v", err)
	}
	if got := c.reads(); got != reads {
		t.Fatalf("second request read Home Assistant %d more times, want 0", got-reads)
	}
}
