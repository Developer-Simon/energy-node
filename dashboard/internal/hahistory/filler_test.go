package hahistory

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

func floatPtr(v float64) *float64 { return &v }

var fillNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu      sync.Mutex
	calls   int
	records []energystats.HARecord
}

func (s *fakeStore) FillHA(records []energystats.HARecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.records = append(s.records, records...)
	return nil
}

// fakeClient answers hourly means of sensor.pv (1000 W) for the hours in
// hours. Every Stats call is recorded by its from time.
type fakeClient struct {
	mu        sync.Mutex
	hours     []time.Time
	statFroms []time.Time
	onStats   func()
}

func (f *fakeClient) Changes(context.Context, []string, time.Time, time.Time) (map[string][]Change, error) {
	return map[string][]Change{}, nil
}

func (f *fakeClient) Stats(_ context.Context, ids []string, _ string, from, to time.Time) (map[string][]StatRow, error) {
	f.mu.Lock()
	f.statFroms = append(f.statFroms, from)
	onStats := f.onStats
	f.mu.Unlock()
	if onStats != nil {
		onStats()
	}
	out := map[string][]StatRow{}
	for _, h := range f.hours {
		if h.Before(from) || !h.Before(to) {
			continue
		}
		for _, id := range ids {
			out[id] = append(out[id], StatRow{Start: h, Mean: floatPtr(1000)})
		}
	}
	return out, nil
}

func (f *fakeClient) CounterStats(context.Context, []string, time.Time, time.Time) (map[string][]StatRow, error) {
	return map[string][]StatRow{}, nil
}

func (f *fakeClient) Counters(context.Context) (Counters, error) {
	return Counters{}, nil
}

// fillView has one PV entity, sensor.pv.
func fillView(t *testing.T) View {
	t.Helper()
	resolver := energy.NewResolver(map[string]energy.Assignment{"ha/pv": {Role: energy.RolePV}})
	resolver.SetModel(energy.Model{})
	devices := []registry.DeviceView{{ID: "dev", Entities: []registry.EntityView{
		{UniqueID: "ha/pv", ObjectID: "pv", UnitOfMeasurement: "W", Value: "0", HasValue: true, Available: true},
	}}}
	return NewView(devices, resolver, func(uniqueID string) (string, bool) {
		return "sensor.pv", uniqueID == "ha/pv"
	})
}

// hoursBetween lists one start per hour in [from, to).
func hoursBetween(from, to time.Time) []time.Time {
	var out []time.Time
	for h := from; h.Before(to); h = h.Add(time.Hour) {
		out = append(out, h)
	}
	return out
}

func newTestFiller(store HourStore, now time.Time) *Filler {
	f := NewFiller(store, func() time.Time { return now })
	f.pause = 0
	return f
}

func TestHoursSkipsRunningHour(t *testing.T) {
	// At 12:30 the hour from 12:00 is still running and must not be written.
	now := fillNow.Add(30 * time.Minute)
	store := &fakeStore{}
	client := &fakeClient{hours: []time.Time{fillNow.Add(-time.Hour), fillNow}}

	if err := newTestFiller(store, now).Recent(context.Background(), client, fillView(t)); err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(store.records) == 0 {
		t.Fatal("no finished hour written")
	}
	for _, r := range store.records {
		if r.Hour.Equal(fillNow) {
			t.Fatalf("running hour %s was written", r.Hour)
		}
	}
}

func TestRecentReadsLast48Hours(t *testing.T) {
	store := &fakeStore{}
	client := &fakeClient{hours: hoursBetween(fillNow.Add(-72*time.Hour), fillNow)}

	if err := newTestFiller(store, fillNow).Recent(context.Background(), client, fillView(t)); err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(client.statFroms) != 1 || !client.statFroms[0].Equal(fillNow.Add(-48*time.Hour)) {
		t.Fatalf("Recent read from %v, want one call from now minus 48 h", client.statFroms)
	}
	if store.calls != 1 {
		t.Fatalf("FillHA calls = %d, want 1", store.calls)
	}
	for _, r := range store.records {
		if r.Hour.Before(fillNow.Add(-48 * time.Hour)) {
			t.Fatalf("hour %s older than 48 h was written", r.Hour)
		}
	}
}

func TestBackfillStopsAfterTwoEmptyChunks(t *testing.T) {
	store := &fakeStore{}
	// 100 days of data: two 90-day chunks hold data, the next two are empty.
	client := &fakeClient{hours: hoursBetween(fillNow.Add(-100*24*time.Hour), fillNow.Add(-time.Hour))}
	f := newTestFiller(store, fillNow)

	if err := f.Backfill(context.Background(), client, fillView(t)); err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if len(client.statFroms) != 4 {
		t.Fatalf("chunks read = %d, want 4", len(client.statFroms))
	}
	if store.calls != 2 {
		t.Fatalf("FillHA calls = %d, want 2", store.calls)
	}
	if st := f.Status(); !st.Current || st.BackfillFrom != nil {
		t.Fatalf("Status after backfill = %+v, want Current and no BackfillFrom", st)
	}
}

func TestBackfillNoStatistics(t *testing.T) {
	store := &fakeStore{}
	client := &fakeClient{}
	f := newTestFiller(store, fillNow)
	f.SetConnected(true)

	if err := f.Backfill(context.Background(), client, fillView(t)); err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if store.calls != 0 {
		t.Fatalf("FillHA calls = %d, want 0", store.calls)
	}
	if st := f.Status(); !st.Connected || !st.Current {
		t.Fatalf("Status = %+v, want Connected and Current", st)
	}
}

func TestBackfillCancelled(t *testing.T) {
	store := &fakeStore{}
	client := &fakeClient{hours: hoursBetween(fillNow.Add(-100*24*time.Hour), fillNow.Add(-time.Hour))}
	ctx, cancel := context.WithCancel(context.Background())
	client.onStats = cancel
	f := newTestFiller(store, fillNow)

	err := f.Backfill(ctx, client, fillView(t))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Backfill error = %v, want context.Canceled", err)
	}
	if len(client.statFroms) != 1 {
		t.Fatalf("chunks read = %d, want 1", len(client.statFroms))
	}
	if store.calls != 0 {
		t.Fatalf("FillHA calls = %d, want 0 after cancel", store.calls)
	}
	if st := f.Status(); st.Current || st.BackfillFrom != nil {
		t.Fatalf("Status after cancel = %+v, want not Current and no BackfillFrom", st)
	}
}

func TestRunsDoNotOverlap(t *testing.T) {
	store := &fakeStore{}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	first := &fakeClient{hours: hoursBetween(fillNow.Add(-100*24*time.Hour), fillNow.Add(-time.Hour))}
	first.onStats = func() {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}
	f := newTestFiller(store, fillNow)

	firstDone := make(chan error, 1)
	go func() { firstDone <- f.Backfill(context.Background(), first, fillView(t)) }()
	<-started

	secondStats := make(chan struct{}, 1)
	second := &fakeClient{onStats: func() { secondStats <- struct{}{} }}
	secondDone := make(chan error, 1)
	go func() { secondDone <- f.Recent(context.Background(), second, fillView(t)) }()

	select {
	case <-secondStats:
		t.Fatal("second run read while the first run was still reading")
	case <-time.After(50 * time.Millisecond):
	}
	if st := f.Status(); st.Current || st.BackfillFrom == nil {
		t.Fatalf("Status during first run = %+v, want running and not Current", st)
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first Backfill: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second Recent: %v", err)
	}
	if len(second.statFroms) != 1 {
		t.Fatalf("second run reads = %d, want 1", len(second.statFroms))
	}
}

func TestBackfillHoursContiguousAcrossChunks(t *testing.T) {
	store := &fakeStore{}
	data := hoursBetween(fillNow.Add(-200*24*time.Hour), fillNow.Add(-time.Hour))
	client := &fakeClient{hours: data}

	if err := newTestFiller(store, fillNow).Backfill(context.Background(), client, fillView(t)); err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	// Every hour carries one record per role, so count pv, which is set in each hour.
	seen := map[time.Time]int{}
	for _, r := range store.records {
		if r.Role == "pv" {
			seen[r.Hour]++
		}
	}
	if len(seen) != len(data) {
		t.Fatalf("hours written = %d, want %d", len(seen), len(data))
	}
	for _, h := range data {
		if seen[h] != 1 {
			t.Fatalf("hour %s written %d times, want 1", h, seen[h])
		}
	}
}
