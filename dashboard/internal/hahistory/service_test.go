package hahistory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// fakeExchange is an in-process peer. Messages pushed by the test reach the
// service through the channel of the current membership.
type fakeExchange struct {
	mu       sync.Mutex
	series   []historyexchange.Series
	current  chan historyexchange.Message
	joins    int
	leaves   int
	onJoin   func()
	offers   int
	last     historyexchange.Coverage
	delivers []fakeDeliver
}

type fakeDeliver struct {
	to, reqID string
	seq, n    int
	final     bool
}

func (f *fakeExchange) Join() (string, <-chan historyexchange.Message, func()) {
	if f.onJoin != nil {
		f.onJoin()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.joins++
	ch := make(chan historyexchange.Message, 256)
	f.current = ch
	var once sync.Once
	return "p-service", ch, func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.leaves++
			close(ch)
		})
	}
}

func (f *fakeExchange) Series() []historyexchange.Series {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]historyexchange.Series(nil), f.series...)
}

func (f *fakeExchange) Offer(from, label string, browsers, learn historyexchange.Coverage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offers++
	f.last = browsers
}

func (f *fakeExchange) Deliver(from, to, reqID, tier string, seq int, rows []historyexchange.Row, final bool) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivers = append(f.delivers, fakeDeliver{to: to, reqID: reqID, seq: seq, n: len(rows), final: final})
	return true
}

// push sends a request to the service as if a browser had asked.
func (f *fakeExchange) push(t *testing.T, peer, reqID, series string, ranges [][2]int64) {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"peer": peer, "req_id": reqID, "tier": "1m", "series": series, "ranges": ranges,
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	f.mu.Lock()
	ch := f.current
	f.mu.Unlock()
	ch <- historyexchange.Message{Event: "request", Data: data}
}

func (f *fakeExchange) counts() (joins, leaves, offers int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.joins, f.leaves, f.offers
}

func (f *fakeExchange) deliveries() []fakeDeliver {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeDeliver(nil), f.delivers...)
}

type serviceStore struct {
	mu sync.Mutex
	n  int
}

func (f *serviceStore) FillHA(records []energystats.HARecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n += len(records)
	return nil
}

// serviceDevices is the device list of the service tests: one entity with a
// role and one without.
type serviceDevices struct {
	mu      sync.Mutex
	devices []registry.DeviceView
}

func (d *serviceDevices) get() []registry.DeviceView {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]registry.DeviceView(nil), d.devices...)
}

func (d *serviceDevices) set(devices []registry.DeviceView) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.devices = devices
}

// startService runs a Service against fake until the test ends.
func startService(t *testing.T, fake *hafake.Server, ex *fakeExchange, devs *serviceDevices, offerEvery time.Duration) *Service {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	overrides := map[string]energy.Assignment{
		"ha/pv":    {Role: energy.RolePV},
		"ha/extra": {Role: energy.RoleGrid},
	}
	entityID := func(uniqueID string) (string, bool) {
		for _, device := range devs.get() {
			for _, entity := range device.Entities {
				if entity.UniqueID == uniqueID {
					return "sensor." + entity.ObjectID, true
				}
			}
		}
		return "", false
	}
	svc := New(Options{
		URL:        "ws" + strings.TrimPrefix(srv.URL, "http"),
		Token:      hafake.Token,
		Devices:    devs.get,
		Resolver:   energy.NewResolver(overrides),
		EntityID:   entityID,
		Store:      &serviceStore{},
		Now:        func() time.Time { return seriesNow },
		RetryDelay: 10 * time.Millisecond,
		OfferEvery: offerEvery,
	})
	svc.Attach(ex)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		svc.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return svc
}

// waitUntil polls cond for up to five seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// loadHistory records one state per minute for 1200 minutes on sensor.load,
// starting at 2026-12-20 00:00 UTC.
func loadHistory(fake *hafake.Server) (from, to time.Time) {
	base := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	samples := make([]hafake.Sample, 0, 1200)
	for i := 0; i < 1200; i++ {
		samples = append(samples, hafake.Sample{At: base.Add(time.Duration(i) * time.Minute), State: fmt.Sprint(100 + i%50)})
	}
	fake.SetHistory("sensor.load", samples)
	return base, base.Add(1200 * time.Minute)
}

func loadDevices() *serviceDevices {
	return &serviceDevices{devices: []registry.DeviceView{seriesDevice("ha/load", "load", "W")}}
}

func TestAnswerSplitsRows(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	from, to := loadHistory(fake)
	ex := &fakeExchange{series: []historyexchange.Series{{ID: "ha/load", Unit: "W"}}}
	startService(t, fake, ex, loadDevices(), time.Hour)
	waitUntil(t, "first offer", func() bool { _, _, offers := ex.counts(); return offers > 0 })

	ex.push(t, "p-browser", "r1", "ha/load", [][2]int64{{from.UnixMilli(), to.UnixMilli()}})
	waitUntil(t, "final delivery", func() bool {
		d := ex.deliveries()
		return len(d) > 0 && d[len(d)-1].final
	})

	got := ex.deliveries()
	if len(got) != 3 {
		t.Fatalf("deliveries = %d, want 3 (%+v)", len(got), got)
	}
	total := 0
	for i, d := range got {
		if d.to != "p-browser" || d.reqID != "r1" || d.seq != i {
			t.Fatalf("delivery %d = %+v", i, d)
		}
		if d.final != (i == len(got)-1) {
			t.Fatalf("delivery %d final = %v", i, d.final)
		}
		if d.n > maxRowsPerDeliver {
			t.Fatalf("delivery %d has %d rows", i, d.n)
		}
		total += d.n
	}
	if total != 1200 {
		t.Fatalf("rows delivered = %d, want 1200", total)
	}
}

func TestManyRequestsDoNotOverflow(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	from, to := loadHistory(fake)
	ex := &fakeExchange{series: []historyexchange.Series{{ID: "ha/load", Unit: "W"}}}
	startService(t, fake, ex, loadDevices(), time.Hour)
	waitUntil(t, "first offer", func() bool { _, _, offers := ex.counts(); return offers > 0 })

	const requests = 40
	span := [][2]int64{{from.UnixMilli(), to.UnixMilli()}}
	for i := 0; i < requests; i++ {
		ex.push(t, "p-browser", fmt.Sprintf("r%d", i), "ha/load", span)
	}
	waitUntil(t, "all answers", func() bool {
		finals := 0
		for _, d := range ex.deliveries() {
			if d.final {
				finals++
			}
		}
		return finals == requests
	})
	if joins, leaves, _ := ex.counts(); joins != 1 || leaves != 0 {
		t.Fatalf("membership changed: joins=%d leaves=%d", joins, leaves)
	}
}

func TestRestartLeavesAndRejoins(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	ex := &fakeExchange{series: []historyexchange.Series{{ID: "ha/load", Unit: "W"}}}
	svc := startService(t, fake, ex, loadDevices(), time.Hour)
	waitUntil(t, "first offer", func() bool { _, _, offers := ex.counts(); return offers > 0 })
	waitUntil(t, "connected", func() bool { return svc.Status().Connected })

	fake.Restart(300 * time.Millisecond)
	waitUntil(t, "leave", func() bool { _, leaves, _ := ex.counts(); return leaves > 0 })
	waitUntil(t, "disconnected", func() bool { return !svc.Status().Connected })

	_, _, before := ex.counts()
	waitUntil(t, "new offer after reconnect", func() bool {
		_, _, offers := ex.counts()
		return offers > before && svc.Status().Connected
	})
}

func TestAssignmentChangeRestartsBackfill(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	ex := &fakeExchange{series: []historyexchange.Series{{ID: "ha/load", Unit: "W"}}}
	devs := loadDevices()
	startService(t, fake, ex, devs, 20*time.Millisecond)
	waitUntil(t, "first backfill", func() bool { return fake.Requests("energy/get_prefs") > 0 })
	before := fake.Requests("energy/get_prefs")

	// A new entity with a role changes the fingerprint of the view.
	devs.set(append(devs.get(), seriesDevice("ha/extra", "extra", "W")))
	waitUntil(t, "backfill restarted", func() bool { return fake.Requests("energy/get_prefs") > before })
}

// failingCounters fails every backfill at its first Home Assistant call.
type failingCounters struct {
	*seriesClient
	mu    sync.Mutex
	calls int
}

func (f *failingCounters) Counters(context.Context) (Counters, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return Counters{}, errors.New("home assistant unavailable")
}

func (f *failingCounters) attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestFailedBackfillBacksOff(t *testing.T) {
	svc := New(Options{
		Store:      &serviceStore{},
		Now:        func() time.Time { return seriesNow },
		RetryDelay: 10 * time.Millisecond,
	})
	client := &failingCounters{seriesClient: &seriesClient{}}
	x := &session{s: svc, client: client, restart: make(chan struct{}, 1)}

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	x.fill(ctx)

	// Constant retries of 10 ms would make about 25 attempts in 250 ms. With
	// doubling delays the attempts come at 0, 10, 30, 70 and 150 ms.
	if n := client.attempts(); n < 2 || n > 8 {
		t.Fatalf("backfill attempts = %d in 250 ms, want 2 to 8 with growing delays", n)
	}
}

func TestNewConnectionDropsCoverage(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	ex := &fakeExchange{series: []historyexchange.Series{{ID: "ha/load", Unit: "W"}}}
	var svcRef atomic.Pointer[Service]
	var joinN atomic.Int64
	var rejoinCoverage atomic.Int64
	rejoinCoverage.Store(-1)
	ex.onJoin = func() {
		n := joinN.Add(1)
		svc := svcRef.Load()
		if n > 1 && svc != nil {
			rejoinCoverage.CompareAndSwap(-1, int64(svc.covSize()))
		}
	}
	svc := startService(t, fake, ex, loadDevices(), time.Hour)
	svcRef.Store(svc)
	waitUntil(t, "first offer", func() bool { _, _, offers := ex.counts(); return offers > 0 })
	waitUntil(t, "cached coverage", func() bool { return svc.covSize() > 0 })

	fake.Restart(300 * time.Millisecond)
	waitUntil(t, "rejoin measured", func() bool { return rejoinCoverage.Load() >= 0 })
	if n := rejoinCoverage.Load(); n != 0 {
		t.Fatalf("coverage tallies at the new connection = %d, want 0", n)
	}
}

// covSize returns the number of cached coverage tallies.
func (s *Service) covSize() int {
	s.cov.mu.Lock()
	defer s.cov.mu.Unlock()
	return len(s.cov.browsers)
}

// A browser that joins after the announced series changed must not get the
// cached offer of before.
func TestPeerJoinedRefreshesStaleOffer(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	base := seriesNow.Add(-2 * time.Hour)
	var samples []hafake.Sample
	for i := 0; i < 100; i++ {
		samples = append(samples, hafake.Sample{At: base.Add(time.Duration(i) * time.Minute), State: "500"})
	}
	fake.SetHistory("sensor.pv", samples)
	ex := &fakeExchange{}
	devs := &serviceDevices{devices: []registry.DeviceView{seriesDevice("ha/pv", "pv", "W")}}
	startService(t, fake, ex, devs, time.Hour)
	waitUntil(t, "first offer", func() bool { _, _, n := ex.counts(); return n == 1 })

	ex.mu.Lock()
	ex.series = []historyexchange.Series{{ID: "role:pv", Unit: "W"}}
	ch := ex.current
	ex.mu.Unlock()
	ch <- historyexchange.Message{Event: "peer-joined"}
	waitUntil(t, "offer with role:pv", func() bool {
		ex.mu.Lock()
		defer ex.mu.Unlock()
		_, ok := ex.last["1m"]["role:pv"]
		return ok
	})
}
