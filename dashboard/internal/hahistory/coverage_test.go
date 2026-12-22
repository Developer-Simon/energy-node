package hahistory

import (
	"context"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// fakeHA starts a fake Home Assistant and returns a Client connected to it.
func fakeHA(t *testing.T, fake *hafake.Server) Client {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := hasource.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), hafake.Token)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return NewClient(conn)
}

// coverageReader builds a reader over devices. Its clock is now.
func coverageReader(c Client, devices []registry.DeviceView, overrides map[string]energy.Assignment, now func() time.Time) *reader {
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
	return newReader(c, view, entityID, now)
}

// bucketCounts counts the rows of rows per bucket of the grid that starts at
// start with step length, the way the browser census does.
func bucketCounts(rows []historyexchange.Row, start, step int64, n int) []int {
	out := make([]int, n)
	for _, row := range rows {
		if row.TS < start || row.TS >= start+int64(n)*step {
			continue
		}
		out[(row.TS-start)/step]++
	}
	return out
}

func TestOffersAnnouncedSeriesOnly(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{
		"sensor.pv":   {{At: at(10, 0), Value: 300, OK: true}},
		"sensor.grid": {{At: at(10, 0), Value: 150, OK: true}},
		"sensor.load": {{At: at(10, 0), Value: 450, OK: true}},
	}}
	devices := []registry.DeviceView{
		seriesDevice("ha/pv", "pv", "W"),
		seriesDevice("ha/grid", "grid", "W"),
		seriesDevice("ha/load", "load", "W"),
	}
	overrides := map[string]energy.Assignment{
		"ha/pv":   {Role: energy.RolePV},
		"ha/grid": {Role: energy.RoleGrid},
	}
	r := coverageReader(c, devices, overrides, func() time.Time { return seriesNow })
	cov := newCoverage(func() time.Time { return seriesNow })

	announced := []historyexchange.Series{
		{ID: "role:grid", Unit: "W"},
		{ID: "ha/load", Unit: "W"},
	}
	browsers, learn, err := cov.Refresh(context.Background(), r, announced)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	for _, tier := range []string{"1m", "5m"} {
		got := keysOf(browsers[tier])
		want := []string{"ha/load", "role:grid"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("browser offer tier %s = %v, want %v", tier, got, want)
		}
	}
	got := keysOf(learn["1m"])
	want := []string{"ha/grid", "ha/load", "ha/pv", "role:pv"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("learn offer = %v, want %v", got, want)
	}
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestCoverageCountsMatchDelivery(t *testing.T) {
	c := &seriesClient{changes: map[string][]Change{"sensor.pv": {
		{At: at(9, 20), Value: 200, OK: true},
		{At: at(10, 40), Value: 300, OK: true},
		{At: at(11, 5), Value: 0, OK: false},
		{At: at(11, 30), Value: 400, OK: true},
	}}}
	devices := []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}
	r := coverageReader(c, devices, nil, func() time.Time { return seriesNow })
	cov := newCoverage(func() time.Time { return seriesNow })

	browsers, _, err := cov.Refresh(context.Background(), r, []historyexchange.Series{{ID: "ha/pv", Unit: "W"}})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	for _, tier := range []string{"1m", "5m"} {
		census, ok := browsers[tier]["ha/pv"]
		if !ok {
			t.Fatalf("tier %s has no census for ha/pv", tier)
		}
		start, step, _ := Raster(tier, seriesNow.UnixMilli())
		rows, err := r.Rows(context.Background(), "ha/pv", tier, time.UnixMilli(start).UTC(), seriesNow, false)
		if err != nil {
			t.Fatalf("Rows: %v", err)
		}
		want := bucketCounts(rows, start, step, len(census.N))
		if !reflect.DeepEqual(census.N, want) {
			t.Fatalf("tier %s census = %v, want the delivered counts %v", tier, census.N, want)
		}
		if census.From != start || census.Step != step {
			t.Fatalf("tier %s grid = from %d step %d, want %d %d", tier, census.From, census.Step, start, step)
		}
	}
}

func TestCoverageSecondRunIsIncremental(t *testing.T) {
	now := seriesNow
	clock := func() time.Time { return now }
	fake := hafake.New(hafake.Fixture{})
	var samples []hafake.Sample
	for moment := seriesNow.Add(-10 * 24 * time.Hour); moment.Before(seriesNow.Add(2 * time.Hour)); moment = moment.Add(15 * time.Minute) {
		samples = append(samples, hafake.Sample{At: moment, State: "250"})
	}
	fake.SetHistory("sensor.pv", samples)
	client := fakeHA(t, fake)
	devices := []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}
	announced := []historyexchange.Series{{ID: "ha/pv", Unit: "W"}}
	ctx := context.Background()

	cov := newCoverage(clock)
	if _, _, err := cov.Refresh(ctx, coverageReader(client, devices, nil, clock), announced); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	firstReads := fake.Requests("history/history_during_period")

	now = seriesNow.Add(time.Hour)
	if _, _, err := cov.Refresh(ctx, coverageReader(client, devices, nil, clock), announced); err != nil {
		t.Fatalf("second Refresh: %v", err)
	}
	secondReads := fake.Requests("history/history_during_period") - firstReads
	// One read per series and grid: the last two raster steps fit in one 24 h
	// chunk, so the second run stays far below the whole-window first run.
	if secondReads > 4 || secondReads*10 >= firstReads {
		t.Fatalf("second run read %d times, first run %d times, want at most 4 short reads", secondReads, firstReads)
	}

	// The merged counts must equal a run from scratch at the same moment.
	fresh := newCoverage(clock)
	wantBrowsers, wantLearn, err := fresh.Refresh(ctx, coverageReader(client, devices, nil, clock), announced)
	if err != nil {
		t.Fatalf("fresh Refresh: %v", err)
	}
	gotBrowsers, gotLearn, err := cov.Refresh(ctx, coverageReader(client, devices, nil, clock), announced)
	if err != nil {
		t.Fatalf("third Refresh: %v", err)
	}
	if !reflect.DeepEqual(gotBrowsers, wantBrowsers) || !reflect.DeepEqual(gotLearn, wantLearn) {
		t.Fatalf("incremental coverage differs from a full run\nbrowsers got %+v\nwant %+v\nlearn got %+v\nwant %+v", gotBrowsers, wantBrowsers, gotLearn, wantLearn)
	}
}
