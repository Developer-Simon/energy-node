package hasource_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// sourceFixture has a meter with two sensors and a switch on a heat pump. The
// later part adds a new device that the user has not taken.
func sourceFixture() hafake.Fixture {
	return hafake.Fixture{
		Areas: []hasource.Area{{ID: "keller", Name: "Keller"}},
		Devices: []hasource.Device{
			{ID: "zaehler", Name: "Zähler", AreaID: "keller", Manufacturer: "Shelly", Model: "EM"},
			{ID: "wp", Name: "Wärmepumpe", Manufacturer: "Demo"},
		},
		Entities: []hasource.Entity{
			{ID: "zaehler_power", EntityID: "sensor.zaehler_leistung", DeviceID: "zaehler", Platform: "shelly"},
			{ID: "zaehler_energy", EntityID: "sensor.zaehler_energie", DeviceID: "zaehler", Platform: "shelly"},
			{ID: "wp_sperre", EntityID: "switch.wp_sperre", DeviceID: "wp", Platform: "demo"},
		},
		States: []hasource.State{
			{EntityID: "sensor.zaehler_leistung", State: "120", Attributes: map[string]any{
				"device_class": "power", "unit_of_measurement": "W", "friendly_name": "Zähler Leistung"}},
			{EntityID: "sensor.zaehler_energie", State: "42.5", Attributes: map[string]any{
				"device_class": "energy", "unit_of_measurement": "kWh", "friendly_name": "Zähler Energie"}},
			{EntityID: "switch.wp_sperre", State: "off", Attributes: map[string]any{
				"friendly_name": "Wärmepumpe Sperre"}},
		},
		Later: &hafake.Fixture{
			Devices: []hasource.Device{{ID: "neu", Name: "Neu", Manufacturer: "Demo"}},
			Entities: []hasource.Entity{
				{ID: "neu_power", EntityID: "sensor.neu_leistung", DeviceID: "neu", Platform: "demo"},
			},
			States: []hasource.State{
				{EntityID: "sensor.neu_leistung", State: "7", Attributes: map[string]any{
					"device_class": "power", "unit_of_measurement": "W"}},
			},
		},
	}
}

// harness runs a Source against a hafake server.
type harness struct {
	t    *testing.T
	fake *hafake.Server
	src  *hasource.Source
	reg  *registry.Registry
	sel  *haselect.Store
}

func startHarness(t *testing.T, f hafake.Fixture) *harness {
	t.Helper()
	return startHarnessWith(t, f, nil)
}

// startHarnessWith is startHarness, but before runs on the Source before Start,
// so an observer sees the first reconcile too.
func startHarnessWith(t *testing.T, f hafake.Fixture, before func(*hasource.Source)) *harness {
	t.Helper()
	fake := hafake.New(f)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	reg := registry.New()
	sel := haselect.NewStore(t.TempDir())
	src := hasource.New(hasource.Options{
		URL:         "ws" + strings.TrimPrefix(srv.URL, "http"),
		Token:       hafake.Token,
		Registry:    reg,
		Selection:   sel,
		RetryDelay:  20 * time.Millisecond,
		ResyncDelay: 20 * time.Millisecond,
	})
	if before != nil {
		before(src)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	src.Start(ctx)
	return &harness{t: t, fake: fake, src: src, reg: reg, sel: sel}
}

// waitFor polls cond for up to 4 s.
func (h *harness) waitFor(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) waitConnected() {
	h.t.Helper()
	h.waitFor("connection", func() bool { return h.src.Status().Connected })
}

func (h *harness) apply(changes map[string]haselect.Decision) {
	h.t.Helper()
	if err := h.src.Apply(changes); err != nil {
		h.t.Fatalf("Apply: %v", err)
	}
}

func (h *harness) value(uniqueID string) (registry.EntityValue, bool) {
	values := h.reg.Values([]string{uniqueID})
	if len(values) == 0 {
		return registry.EntityValue{}, false
	}
	return values[0], true
}

func (h *harness) registered(uniqueID string) bool {
	_, ok := h.reg.DeviceIDForUnique(uniqueID)
	return ok
}

func equalList(got, want []string) bool {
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

func TestSourceReadsOnlyTakenEntities(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()

	for _, d := range h.reg.Snapshot() {
		if strings.HasPrefix(d.ID, hasource.Prefix) {
			t.Fatalf("without selection the registry has device %s", d.ID)
		}
	}
	if got := h.fake.Subscribed(); len(got) != 0 {
		t.Fatalf("subscribed %v without selection, want none", got)
	}

	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("zaehler power value", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.HasValue && v.Value == "120"
	})
	h.waitFor("subscription to the taken entities", func() bool {
		return equalList(h.fake.Subscribed(), []string{"sensor.zaehler_energie", "sensor.zaehler_leistung"})
	})
	if h.registered("ha/wp_sperre") {
		t.Fatalf("untaken switch is in the registry")
	}
}

func TestSourcePublishSwitch(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"wp": {State: haselect.StateTaken}})
	h.waitFor("switch in registry", func() bool { return h.registered("ha/wp_sperre") })

	if err := h.src.Publish("ha/switch.wp_sperre/set", "on"); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	calls := h.fake.Calls()
	if len(calls) != 1 || calls[0].Domain != "switch" || calls[0].Service != "turn_on" ||
		calls[0].EntityID != "switch.wp_sperre" {
		t.Fatalf("calls = %#v, want switch.turn_on for switch.wp_sperre", calls)
	}
}

func TestSourcePublishRejectsNotTaken(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"wp": {State: haselect.StateIgnored}})

	err := h.src.Publish("ha/switch.wp_sperre/set", "on")
	if !errors.Is(err, hasource.ErrNotTaken) {
		t.Fatalf("Publish on ignored device: %v, want ErrNotTaken", err)
	}
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %#v, want none", calls)
	}
	if err := h.src.Publish("ha/sensor.zaehler_leistung", "1"); !errors.Is(err, hasource.ErrUnknownTopic) {
		t.Fatalf("Publish without /set: %v, want ErrUnknownTopic", err)
	}
}

func TestSourceStateChangeReachesRegistry(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()

	observed := make(chan registry.StateChange, 64)
	h.src.SetStateObserver(func(changes []registry.StateChange) {
		for _, c := range changes {
			select {
			case observed <- c:
			default:
			}
		}
	})
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("initial value", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.Value == "120"
	})

	h.fake.SetState("sensor.zaehler_leistung", "150", nil)
	h.waitFor("new value", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.Value == "150"
	})
	h.waitFor("observer call for the new value", func() bool {
		for {
			select {
			case c := <-observed:
				if c.UniqueID == "ha/zaehler_power" && c.Value == "150" {
					return true
				}
			default:
				return false
			}
		}
	})
}

func TestSourceUnavailableIsNotZero(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("initial value", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.Value == "120"
	})

	h.fake.SetState("sensor.zaehler_leistung", "unavailable", nil)
	h.waitFor("entity unavailable", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.HasAvailability && !v.Available
	})
	v, _ := h.value("ha/zaehler_power")
	if v.Value != "120" {
		t.Fatalf("value after unavailable = %q, want the last value 120", v.Value)
	}
}

func TestSourceRestartMarksStaleAndRecovers(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("initial value", func() bool {
		v, ok := h.value("ha/zaehler_power")
		return ok && v.Value == "120"
	})

	h.fake.Restart(500 * time.Millisecond)
	h.waitFor("restarting status", func() bool {
		st := h.src.Status()
		return st.Restarting && !st.Connected
	})
	if v, _ := h.value("ha/zaehler_power"); !v.Stale {
		t.Fatalf("entity is not stale while Home Assistant restarts")
	}
	h.fake.DropStates([]string{"sensor.zaehler_energie"})

	h.waitConnected()
	if !h.registered("ha/zaehler_energy") {
		t.Fatalf("waiting entity was removed from the registry after reconnect")
	}
}

func TestSourceNewDeviceIsReportedNotRead(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{
		"zaehler": {State: haselect.StateTaken},
		"wp":      {State: haselect.StateTaken},
	})
	h.waitFor("both devices registered", func() bool {
		return h.registered("ha/zaehler_power") && h.registered("ha/wp_sperre")
	})
	if n := h.src.Summary().New; n != 0 {
		t.Fatalf("Summary().New before the new device = %d, want 0", n)
	}

	h.fake.AddLater()
	h.waitFor("new device counted", func() bool { return h.src.Summary().New == 1 })
	for _, id := range h.fake.Subscribed() {
		if id == "sensor.neu_leistung" {
			t.Fatalf("untaken new device is subscribed")
		}
	}
	if h.registered("ha/neu_power") {
		t.Fatalf("untaken new device is in the registry")
	}
}

func TestSourceRenameMovesAddress(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("power entity registered", func() bool { return h.registered("ha/zaehler_power") })

	h.fake.RenameEntity("zaehler_power", "sensor.zaehler_leistung_neu")
	h.waitFor("state topic follows the new entity_id", func() bool {
		dev, ok := h.reg.Get("ha/zaehler")
		if !ok {
			return false
		}
		for _, e := range dev.Entities {
			if e.UniqueID == "ha/zaehler_power" {
				return e.StateTopic == "ha/sensor.zaehler_leistung_neu"
			}
		}
		return false
	})
	h.waitFor("old address unsubscribed", func() bool {
		for _, id := range h.fake.Subscribed() {
			if id == "sensor.zaehler_leistung" {
				return false
			}
		}
		return true
	})
}

func TestSourceDeselectRemoves(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("power entity registered", func() bool { return h.registered("ha/zaehler_power") })

	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateIgnored}})
	h.waitFor("entity removed", func() bool { return !h.registered("ha/zaehler_power") })
	if _, ok := h.reg.Get("ha/zaehler"); ok {
		t.Fatalf("device ha/zaehler is still in the registry")
	}
	if !h.src.Status().Connected {
		t.Fatalf("deselecting dropped the connection")
	}
}

func TestResyncDoesNotBlock(t *testing.T) {
	src := hasource.New(hasource.Options{Registry: registry.New(), Selection: haselect.NewStore(t.TempDir())})
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			src.Resync()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Resync blocked without a running source")
	}
}

func TestSourcePublishStopsAtOnceOnDeselect(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"wp": {State: haselect.StateTaken}})
	h.waitFor("switch in registry", func() bool { return h.registered("ha/wp_sperre") })

	// Write the deselection into the store only, without a resync, so nothing
	// can remove the registry entry before Publish runs.
	if err := h.sel.Apply(map[string]haselect.Decision{"wp": {State: haselect.StateIgnored}}, time.Now()); err != nil {
		t.Fatalf("Selection.Apply: %v", err)
	}
	err := h.src.Publish("ha/switch.wp_sperre/set", "on")
	if !errors.Is(err, hasource.ErrNotTaken) {
		t.Fatalf("Publish right after deselect: %v, want ErrNotTaken", err)
	}
	if calls := h.fake.Calls(); len(calls) != 0 {
		t.Fatalf("calls = %#v, want none after deselect", calls)
	}
}

// selectionRecorder keeps every list the selection observer receives.
type selectionRecorder struct {
	mu    sync.Mutex
	calls [][]string
}

func (r *selectionRecorder) observe(ids []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, ids)
}

func (r *selectionRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func (r *selectionRecorder) all() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]string(nil), r.calls...)
}

func (r *selectionRecorder) last() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) == 0 {
		return nil
	}
	return r.calls[len(r.calls)-1]
}

func TestSelectionObserverAfterFirstReconcile(t *testing.T) {
	rec := &selectionRecorder{}
	h := startHarnessWith(t, sourceFixture(), func(s *hasource.Source) {
		s.SetSelectionObserver(rec.observe)
	})
	// The energy sensor has no state yet, so it waits and still counts as taken.
	h.fake.DropStates([]string{"sensor.zaehler_energie"})
	h.waitConnected()
	h.waitFor("first selection", func() bool { return rec.count() == 1 })
	if got := rec.all()[0]; len(got) != 0 {
		t.Fatalf("first selection = %v, want empty", got)
	}

	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	want := []string{"sensor.zaehler_energie", "sensor.zaehler_leistung"}
	h.waitFor("taken selection", func() bool { return equalList(rec.last(), want) })
}

func TestSelectionObserverNotCalledWhenUnchanged(t *testing.T) {
	rec := &selectionRecorder{}
	h := startHarnessWith(t, sourceFixture(), func(s *hasource.Source) {
		s.SetSelectionObserver(rec.observe)
	})
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("taken selection", func() bool { return rec.count() == 2 })

	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	time.Sleep(200 * time.Millisecond)
	if n := rec.count(); n != 2 {
		t.Fatalf("observer calls = %d after an unchanged reconcile, want 2", n)
	}
}

func TestSelectionFollowsRename(t *testing.T) {
	rec := &selectionRecorder{}
	h := startHarnessWith(t, sourceFixture(), func(s *hasource.Source) {
		s.SetSelectionObserver(rec.observe)
	})
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("taken selection", func() bool {
		return equalList(rec.last(), []string{"sensor.zaehler_energie", "sensor.zaehler_leistung"})
	})

	h.fake.RenameEntity("zaehler_power", "sensor.zaehler_leistung_neu")
	want := []string{"sensor.zaehler_energie", "sensor.zaehler_leistung_neu"}
	h.waitFor("renamed selection", func() bool { return equalList(rec.last(), want) })
}

func TestTakenEntityIDsBeforeConnect(t *testing.T) {
	src := hasource.New(hasource.Options{Registry: registry.New(), Selection: haselect.NewStore(t.TempDir())})
	ids, ok := src.TakenEntityIDs()
	if ok || ids != nil {
		t.Fatalf("TakenEntityIDs before Start = %v, %v, want nil, false", ids, ok)
	}
}

func TestSelectionPayloadEmpty(t *testing.T) {
	if got := string(hasource.SelectionPayload(nil)); got != `{"entity_ids":[]}` {
		t.Fatalf("SelectionPayload(nil) = %s, want {\"entity_ids\":[]}", got)
	}
}

func TestSelectionPayloadSorted(t *testing.T) {
	in := []string{"switch.wp_sperre", "sensor.zaehler_energie"}
	want := `{"entity_ids":["sensor.zaehler_energie","switch.wp_sperre"]}`
	if got := string(hasource.SelectionPayload(in)); got != want {
		t.Fatalf("SelectionPayload = %s, want %s", got, want)
	}
	if in[0] != "switch.wp_sperre" {
		t.Fatalf("SelectionPayload sorted its argument in place")
	}
}

func TestSourceEntityIDFor(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("zaehler power registered", func() bool { return h.registered("ha/zaehler_power") })

	if id, ok := h.src.EntityIDFor("ha/zaehler_power"); !ok || id != "sensor.zaehler_leistung" {
		t.Fatalf("EntityIDFor(ha/zaehler_power) = %q %v, want sensor.zaehler_leistung true", id, ok)
	}
	if _, ok := h.src.EntityIDFor("ha/wp_sperre"); ok {
		t.Fatalf("untaken entity has an entity_id")
	}
	if _, ok := h.src.EntityIDFor("mqtt/zaehler_power"); ok {
		t.Fatalf("foreign address has an entity_id")
	}
}

func TestSourceEntityIDForAfterDeselect(t *testing.T) {
	h := startHarness(t, sourceFixture())
	h.waitConnected()
	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateTaken}})
	h.waitFor("zaehler power registered", func() bool { return h.registered("ha/zaehler_power") })

	h.apply(map[string]haselect.Decision{"zaehler": {State: haselect.StateIgnored}})
	h.waitFor("entity_id forgotten", func() bool {
		_, ok := h.src.EntityIDFor("ha/zaehler_power")
		return !ok
	})
}

func TestSessionObserverRunsPerConnection(t *testing.T) {
	var mu sync.Mutex
	var conns []*hasource.Conn
	h := startHarnessWith(t, sourceFixture(), func(s *hasource.Source) {
		s.SetSessionObserver(func(c *hasource.Conn) {
			mu.Lock()
			defer mu.Unlock()
			conns = append(conns, c)
		})
	})
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(conns)
	}
	h.waitFor("first session", func() bool { return count() == 1 })
	h.waitConnected()

	h.fake.Restart(500 * time.Millisecond)
	h.waitFor("second session", func() bool { return count() == 2 })
	h.waitConnected()

	mu.Lock()
	defer mu.Unlock()
	if conns[0] == conns[1] {
		t.Fatal("observer got the same connection twice")
	}
}
