package hanotify_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/companion"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hanotify"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
)

var (
	loc = time.FixedZone("CET", 3600)
	// at ist 14:05 in loc. Now liegt eine Minute danach.
	at = time.Date(2026, 12, 22, 14, 5, 0, 0, loc)
)

func note(id string) companion.Notification {
	return companion.Notification{
		ID:       id,
		RuleID:   "speicher_leer",
		RuleName: "Speicher leer",
		Kind:     "rule",
		Severity: "warning",
		Title:    "Speicher fast leer",
		Message:  "Noch 8 %",
		HA:       true,
		At:       float64(at.Unix()),
	}
}

// logBook sammelt die Protokollzeilen des Notifiers.
type logBook struct {
	mu    sync.Mutex
	lines []string
}

func (l *logBook) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logBook) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

type harness struct {
	t    *testing.T
	fake *hafake.Server
	url  string
	n    *hanotify.Notifier
	logs *logBook
}

func newHarness(t *testing.T, mutate func(*hanotify.Options)) *harness {
	t.Helper()
	fake := hafake.New(hafake.Fixture{})
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	logs := &logBook{}
	o := hanotify.Options{
		Now:         func() time.Time { return at.Add(time.Minute) },
		Location:    loc,
		Logf:        logs.logf,
		CallTimeout: 2 * time.Second,
		RetryDelay:  10 * time.Millisecond,
	}
	if mutate != nil {
		mutate(&o)
	}
	n := hanotify.New(o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		n.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return &harness{t: t, fake: fake, url: "ws" + strings.TrimPrefix(srv.URL, "http"), n: n, logs: logs}
}

func (h *harness) dial(t *testing.T) *hasource.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := hasource.Dial(ctx, h.url, hafake.Token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// dialRetry wartet, bis Home Assistant nach einem Neustart wieder annimmt.
func (h *harness) dialRetry(t *testing.T) *hasource.Conn {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		c, err := hasource.Dial(ctx, h.url, hafake.Token)
		cancel()
		if err == nil {
			t.Cleanup(func() { _ = c.Close() })
			return c
		}
		if time.Now().After(deadline) {
			t.Fatalf("dial after restart: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func bells(f *hafake.Server) []hafake.Call {
	var out []hafake.Call
	for _, c := range f.Calls() {
		if c.Domain == "persistent_notification" && c.Service == "create" {
			out = append(out, c)
		}
	}
	return out
}

func events(f *hafake.Server) []hafake.Event {
	var out []hafake.Event
	for _, e := range f.Events() {
		if e.Type == "energy_node_notification" {
			out = append(out, e)
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// observed meldet, wann HA eine Meldung als entfernt gemeldet hat.
type observed struct {
	*hasource.Conn
	removed chan struct{}
}

func (o *observed) Subscribe(ctx context.Context, msg map[string]any, handler func(json.RawMessage)) (int, error) {
	return o.Conn.Subscribe(ctx, msg, func(raw json.RawMessage) {
		handler(raw)
		var ev struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &ev) == nil && ev.Type == "removed" {
			select {
			case o.removed <- struct{}{}:
			default:
			}
		}
	})
}

// stallOnce lässt den ersten Aufruf ins Leere laufen, bis die Frist abläuft.
type stallOnce struct {
	*hasource.Conn
	once sync.Once
}

func (s *stallOnce) Call(ctx context.Context, msg map[string]any, out any) error {
	first := false
	s.once.Do(func() { first = true })
	if first {
		<-ctx.Done()
		return ctx.Err()
	}
	return s.Conn.Call(ctx, msg, out)
}

// dropConn bestätigt die Glocke und bricht beim Ereignis ab.
type dropConn struct {
	done      chan struct{}
	closeOnce sync.Once
}

func newDropConn() *dropConn {
	return &dropConn{done: make(chan struct{})}
}

func (d *dropConn) Call(_ context.Context, msg map[string]any, _ any) error {
	if msg["type"] == "call_service" {
		return nil
	}
	d.closeOnce.Do(func() { close(d.done) })
	return errors.New("connection lost")
}

func (d *dropConn) Subscribe(_ context.Context, _ map[string]any, handler func(json.RawMessage)) (int, error) {
	handler(json.RawMessage(`{"type":"current","notifications":{}}`))
	return 1, nil
}

func (d *dropConn) Done() <-chan struct{} {
	return d.done
}

func TestDeliversNotificationAndEvent(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Attach(h.dial(t))
	h.n.Notify(note("a1"))
	waitFor(t, "bell and event", func() bool {
		return len(bells(h.fake)) == 1 && len(events(h.fake)) == 1
	})

	c := bells(h.fake)[0]
	if c.EntityID != "" {
		t.Errorf("bell has a target %q, want none", c.EntityID)
	}
	if got := str(c.Data["notification_id"]); got != "energy_node_rule_speicher_leer" {
		t.Errorf("notification_id = %q", got)
	}
	if got := str(c.Data["title"]); got != "Speicher fast leer" {
		t.Errorf("title = %q", got)
	}
	if got := str(c.Data["message"]); got != "Noch 8 %\n\nSpeicher leer · Energy Node · 14:05" {
		t.Errorf("message = %q", got)
	}

	ev := events(h.fake)[0]
	if got := str(ev.Data["rule_id"]); got != "speicher_leer" {
		t.Errorf("rule_id = %q", got)
	}
	if ev.Data["count"] != 1.0 {
		t.Errorf("count = %v, want 1", ev.Data["count"])
	}
	if _, ok := ev.Data["ha"]; ok {
		t.Errorf("event carries the ha flag")
	}
	if got := str(ev.Data["id"]); got != "a1" {
		t.Errorf("event id = %q", got)
	}
}

func TestScenarioHasOwnID(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Attach(h.dial(t))
	m := note("s1")
	m.Kind = "scenario"
	h.n.Notify(m)
	waitFor(t, "bell", func() bool { return len(bells(h.fake)) == 1 })
	if got := str(bells(h.fake)[0].Data["notification_id"]); got != "energy_node_scenario_speicher_leer" {
		t.Errorf("notification_id = %q", got)
	}
}

func TestIgnoresNotForwarded(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Attach(h.dial(t))
	m := note("a1")
	m.HA = false
	h.n.Notify(m)
	time.Sleep(100 * time.Millisecond)
	if n := len(h.fake.Calls()); n != 0 {
		t.Errorf("calls = %d, want 0", n)
	}
	if n := len(events(h.fake)); n != 0 {
		t.Errorf("events = %d, want 0", n)
	}
}

func TestSameIDDeliveredOnce(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Notify(note("a1"))
	h.n.Notify(note("a1"))
	h.n.Attach(h.dial(t))
	waitFor(t, "first delivery", func() bool { return len(events(h.fake)) == 1 })
	h.n.Notify(note("a1"))
	time.Sleep(100 * time.Millisecond)
	if n := len(bells(h.fake)); n != 1 {
		t.Errorf("bells = %d, want 1", n)
	}
	if n := len(events(h.fake)); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
}

func TestRepeatCountsUp(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Attach(h.dial(t))
	for i, id := range []string{"a1", "a2", "a3"} {
		h.n.Notify(note(id))
		waitFor(t, "event", func() bool { return len(events(h.fake)) == i+1 })
	}
	b := bells(h.fake)
	want := []string{"Speicher fast leer", "Speicher fast leer (2×)", "Speicher fast leer (3×)"}
	for i, w := range want {
		if got := str(b[i].Data["title"]); got != w {
			t.Errorf("bell %d title = %q, want %q", i, got, w)
		}
	}
	for i, e := range events(h.fake) {
		if e.Data["count"] != float64(i+1) {
			t.Errorf("event %d count = %v, want %d", i, e.Data["count"], i+1)
		}
	}
}

func TestDismissResetsCount(t *testing.T) {
	h := newHarness(t, nil)
	o := &observed{Conn: h.dial(t), removed: make(chan struct{}, 8)}
	h.n.Attach(o)
	h.n.Notify(note("a1"))
	waitFor(t, "event 1", func() bool { return len(events(h.fake)) == 1 })
	h.n.Notify(note("a2"))
	waitFor(t, "event 2", func() bool { return len(events(h.fake)) == 2 })

	h.fake.Dismiss("energy_node_rule_speicher_leer")
	select {
	case <-o.removed:
	case <-time.After(5 * time.Second):
		t.Fatal("removal event did not arrive")
	}

	h.n.Notify(note("a3"))
	waitFor(t, "event 3", func() bool { return len(events(h.fake)) == 3 })
	b := bells(h.fake)
	if got := str(b[2].Data["title"]); got != "Speicher fast leer" {
		t.Errorf("title after dismiss = %q, want no suffix", got)
	}
	if e := events(h.fake)[2]; e.Data["count"] != 1.0 {
		t.Errorf("count after dismiss = %v, want 1", e.Data["count"])
	}
}

func TestDeliversAfterReconnect(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Notify(note("a1"))
	time.Sleep(50 * time.Millisecond)
	if n := len(h.fake.Calls()); n != 0 {
		t.Fatalf("calls without connection = %d", n)
	}
	h.n.Attach(h.dial(t))
	waitFor(t, "bell and event", func() bool {
		return len(bells(h.fake)) == 1 && len(events(h.fake)) == 1
	})
	time.Sleep(50 * time.Millisecond)
	if n := len(bells(h.fake)); n != 1 {
		t.Errorf("bells = %d, want 1", n)
	}
	if n := len(events(h.fake)); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
}

func TestRestartResetsCount(t *testing.T) {
	h := newHarness(t, nil)
	h.n.Attach(h.dial(t))
	h.n.Notify(note("a1"))
	waitFor(t, "event 1", func() bool { return len(events(h.fake)) == 1 })
	h.n.Notify(note("a2"))
	waitFor(t, "event 2", func() bool { return len(events(h.fake)) == 2 })

	h.fake.Restart(100 * time.Millisecond)
	h.n.Attach(h.dialRetry(t))
	h.n.Notify(note("a3"))
	waitFor(t, "event 3", func() bool { return len(events(h.fake)) == 3 })
	b := bells(h.fake)
	if got := str(b[2].Data["title"]); got != "Speicher fast leer" {
		t.Errorf("title after restart = %q, want no suffix", got)
	}
	if e := events(h.fake)[2]; e.Data["count"] != 1.0 {
		t.Errorf("count after restart = %v, want 1", e.Data["count"])
	}
}

func TestConnectionLostBetweenSteps(t *testing.T) {
	h := newHarness(t, nil)
	d := newDropConn()
	h.n.Attach(d)
	h.n.Notify(note("a1"))
	select {
	case <-d.done:
	case <-time.After(5 * time.Second):
		t.Fatal("connection was not closed at the event")
	}

	h.n.Attach(h.dial(t))
	waitFor(t, "event", func() bool { return len(events(h.fake)) == 1 })
	if n := len(bells(h.fake)); n != 0 {
		t.Errorf("bell repeated on the new connection: %d", n)
	}
	if e := events(h.fake)[0]; e.Data["count"] != 1.0 {
		t.Errorf("count = %v, want 1", e.Data["count"])
	}
}

func TestTimeoutRetriesOnSameConnection(t *testing.T) {
	h := newHarness(t, func(o *hanotify.Options) {
		o.CallTimeout = 100 * time.Millisecond
	})
	h.n.Attach(&stallOnce{Conn: h.dial(t)})
	h.n.Notify(note("a1"))
	waitFor(t, "bell and event", func() bool {
		return len(bells(h.fake)) == 1 && len(events(h.fake)) == 1
	})
	if got := str(bells(h.fake)[0].Data["title"]); got != "Speicher fast leer" {
		t.Errorf("title = %q", got)
	}
}

func TestDeniedEventDoesNotBlock(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.DenyEvents(true)
	h.n.Attach(h.dial(t))
	h.n.Notify(note("a1"))
	h.n.Notify(note("a2"))
	waitFor(t, "both events attempted and logged", func() bool {
		return len(bells(h.fake)) == 2 && h.fake.Requests("fire_event") == 2 && len(h.logs.all()) >= 1
	})
	time.Sleep(50 * time.Millisecond)
	if n := len(events(h.fake)); n != 0 {
		t.Errorf("events = %d, want 0", n)
	}
	lines := h.logs.all()
	if len(lines) != 1 {
		t.Fatalf("log lines = %d, want 1: %q", len(lines), lines)
	}
	if !strings.Contains(lines[0], "unauthorized") {
		t.Errorf("log line lacks error code: %q", lines[0])
	}
	if strings.Contains(lines[0], "Speicher") || strings.Contains(lines[0], "Noch 8") {
		t.Errorf("log line carries title or text: %q", lines[0])
	}
}

func TestDropsOldAndOverflow(t *testing.T) {
	h := newHarness(t, nil)
	old := note("old")
	old.At = float64(at.Add(-61 * time.Minute).Unix())
	h.n.Notify(old)
	for i := 0; i < 25; i++ {
		m := note(fmt.Sprintf("b%02d", i))
		m.RuleID = fmt.Sprintf("r%02d", i)
		h.n.Notify(m)
	}
	h.n.Attach(h.dial(t))
	waitFor(t, "20 events", func() bool { return len(events(h.fake)) == 20 })
	time.Sleep(50 * time.Millisecond)

	b := bells(h.fake)
	if len(b) != 20 {
		t.Fatalf("bells = %d, want 20", len(b))
	}
	if got := str(b[0].Data["notification_id"]); got != "energy_node_rule_r05" {
		t.Errorf("first bell = %q, want energy_node_rule_r05", got)
	}
	if got := str(b[19].Data["notification_id"]); got != "energy_node_rule_r24" {
		t.Errorf("last bell = %q, want energy_node_rule_r24", got)
	}
	for _, e := range events(h.fake) {
		if str(e.Data["id"]) == "old" {
			t.Errorf("stale notification was delivered")
		}
	}
}

// fakeClock ist eine Uhr, die der Test vorstellt.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// gate lässt Aufrufe scheitern, solange open false ist.
type gate struct {
	*hasource.Conn
	mu       sync.Mutex
	open     bool
	attempts int
}

func (g *gate) Call(ctx context.Context, msg map[string]any, out any) error {
	g.mu.Lock()
	g.attempts++
	open := g.open
	g.mu.Unlock()
	if !open {
		return errors.New("timeout")
	}
	return g.Conn.Call(ctx, msg, out)
}

func (g *gate) setOpen() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open = true
}

func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.attempts
}

func TestExpiredNotificationDroppedBetweenRetries(t *testing.T) {
	clock := &fakeClock{t: at.Add(time.Minute)}
	fake := hafake.New(hafake.Fixture{})
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	n := hanotify.New(hanotify.Options{
		Now:         clock.Now,
		Location:    loc,
		CallTimeout: 2 * time.Second,
		RetryDelay:  10 * time.Millisecond,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		n.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	dctx, dcancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dcancel()
	real, err := hasource.Dial(dctx, url, hafake.Token)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = real.Close() })
	g := &gate{Conn: real}
	n.Attach(g)

	n.Notify(note("old"))
	waitFor(t, "failed attempts on the old message", func() bool { return g.count() >= 2 })

	clock.Advance(61 * time.Minute)
	g.setOpen()
	fresh := note("new")
	fresh.At = float64(clock.Now().Add(-time.Minute).Unix())
	n.Notify(fresh)

	waitFor(t, "new event", func() bool {
		for _, e := range events(fake) {
			if str(e.Data["id"]) == "new" {
				return true
			}
		}
		return false
	})
	time.Sleep(100 * time.Millisecond)
	for _, e := range events(fake) {
		if str(e.Data["id"]) == "old" {
			t.Errorf("expired notification was sent between retries")
		}
	}
	if n := len(events(fake)); n != 1 {
		t.Errorf("events = %d, want 1", n)
	}
	if n := len(bells(fake)); n != 1 {
		t.Errorf("bells = %d, want 1", n)
	}
}
