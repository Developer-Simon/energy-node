package hahistory_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hahistory"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/gorilla/websocket"
)

var t0 = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

func ptr(v float64) *float64 { return &v }

// dialFake starts a fake Home Assistant and returns a client connected to it.
func dialFake(t *testing.T, fake *hafake.Server) hahistory.Client {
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
	return hahistory.NewClient(conn)
}

func callCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// recorder keeps the commands a recordingServer received.
type recorder struct {
	mu   sync.Mutex
	cmds []map[string]any
}

func (r *recorder) add(cmd map[string]any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cmds = append(r.cmds, cmd)
}

func (r *recorder) commands() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]map[string]any(nil), r.cmds...)
}

// recordingServer answers every command with an empty result and records it.
// hafake does not show the request fields, so this checks them.
func recordingServer(t *testing.T) (hahistory.Client, *recorder) {
	t.Helper()
	rec := &recorder{}
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		if ws.WriteJSON(map[string]any{"type": "auth_required"}) != nil {
			return
		}
		var auth map[string]any
		if ws.ReadJSON(&auth) != nil || ws.WriteJSON(map[string]any{"type": "auth_ok"}) != nil {
			return
		}
		for {
			var cmd map[string]any
			if ws.ReadJSON(&cmd) != nil {
				return
			}
			rec.add(cmd)
			if ws.WriteJSON(map[string]any{"id": cmd["id"], "type": "result", "success": true, "result": map[string]any{}}) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := hasource.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), "any")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return hahistory.NewClient(conn), rec
}

func TestChangesParsesStates(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	fake.SetHistory("sensor.a", []hafake.Sample{
		{At: t0.Add(time.Minute), State: "12.5"},
		{At: t0.Add(2 * time.Minute), State: "unavailable"},
		{At: t0.Add(3 * time.Minute), State: "NaN"},
	})
	client := dialFake(t, fake)

	got, err := client.Changes(callCtx(t), []string{"sensor.a"}, t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	rows := got["sensor.a"]
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	wantOK := []bool{true, false, false}
	for i, row := range rows {
		if row.OK != wantOK[i] {
			t.Errorf("row %d OK = %v, want %v", i, row.OK, wantOK[i])
		}
	}
	if rows[0].Value != 12.5 || !rows[0].At.Equal(t0.Add(time.Minute)) {
		t.Errorf("first row = %+v, want 12.5 at %v", rows[0], t0.Add(time.Minute))
	}
}

func TestChangesSplitsCalls(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	var ids []string
	for i := 0; i < 12; i++ {
		id := "sensor.e" + string(rune('a'+i))
		ids = append(ids, id)
		fake.SetHistory(id, []hafake.Sample{
			{At: t0, State: "1"},
			{At: t0.Add(36 * time.Hour), State: "2"},
		})
	}
	client := dialFake(t, fake)

	got, err := client.Changes(callCtx(t), ids, t0, t0.Add(48*time.Hour))
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if n := fake.Requests("history/history_during_period"); n != 4 {
		t.Fatalf("history requests = %d, want 4", n)
	}
	boundary := t0.Add(24 * time.Hour)
	for _, id := range ids {
		rows := got[id]
		if len(rows) != 2 {
			t.Fatalf("%s rows = %d, want 2 (no duplicate start state)", id, len(rows))
		}
		if !rows[0].At.Equal(t0) || !rows[1].At.Equal(t0.Add(36*time.Hour)) {
			t.Errorf("%s times = %v, %v", id, rows[0].At, rows[1].At)
		}
		for _, row := range rows {
			if row.At.Equal(boundary) {
				t.Errorf("%s has a row at the day boundary", id)
			}
		}
	}
}

func TestStatsReadsMilliseconds(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	fake.SetStatistics("sensor.a", "5minute", []hafake.StatRow{
		{Start: t0, Mean: ptr(12.5)},
		{Start: t0.Add(5 * time.Minute), Mean: ptr(13)},
	})
	client := dialFake(t, fake)

	got, err := client.Stats(callCtx(t), []string{"sensor.a"}, "5minute", t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	rows := got["sensor.a"]
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if !rows[0].Start.Equal(t0) || rows[0].Mean == nil || *rows[0].Mean != 12.5 {
		t.Errorf("first row = %+v", rows[0])
	}
	if !rows[1].Start.Equal(t0.Add(5*time.Minute)) || rows[1].Mean == nil || *rows[1].Mean != 13 {
		t.Errorf("second row = %+v", rows[1])
	}
}

func TestCounterStatsAsksForWh(t *testing.T) {
	client, rec := recordingServer(t)

	if _, err := client.CounterStats(callCtx(t), []string{"sensor.imp"}, t0, t0.Add(time.Hour)); err != nil {
		t.Fatalf("CounterStats: %v", err)
	}
	cmds := rec.commands()
	if len(cmds) != 1 {
		t.Fatalf("commands = %d, want 1", len(cmds))
	}
	units, _ := cmds[0]["units"].(map[string]any)
	if units["energy"] != "Wh" {
		t.Errorf("units = %v, want energy Wh", cmds[0]["units"])
	}
	types, _ := cmds[0]["types"].([]any)
	if !reflect.DeepEqual(types, []any{"change"}) {
		t.Errorf("types = %v, want [change]", cmds[0]["types"])
	}
}

func TestCountersNewAndLegacyGrid(t *testing.T) {
	want := hahistory.Counters{
		Solar:       []string{"sensor.solar"},
		GridFrom:    []string{"sensor.imp"},
		GridTo:      []string{"sensor.exp"},
		BatteryFrom: []string{"sensor.dis"},
		BatteryTo:   []string{"sensor.chg"},
	}
	legacy := `{"energy_sources":[
		{"type":"solar","stat_energy_from":"sensor.solar"},
		{"type":"grid","flow_from":[{"stat_energy_from":"sensor.imp"}],"flow_to":[{"stat_energy_to":"sensor.exp"}]},
		{"type":"battery","stat_energy_from":"sensor.dis","stat_energy_to":"sensor.chg"}]}`
	current := `{"energy_sources":[
		{"type":"solar","stat_energy_from":"sensor.solar"},
		{"type":"grid","stat_energy_from":"sensor.imp","stat_energy_to":"sensor.exp"},
		{"type":"battery","stat_energy_from":"sensor.dis","stat_energy_to":"sensor.chg"}]}`

	for name, raw := range map[string]string{"legacy": legacy, "current": current} {
		fake := hafake.New(hafake.Fixture{})
		fake.SetEnergyPrefs([]byte(raw))
		client := dialFake(t, fake)
		got, err := client.Counters(callCtx(t))
		if err != nil {
			t.Fatalf("%s Counters: %v", name, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s Counters = %+v, want %+v", name, got, want)
		}
	}
}

func TestCountersWithoutPrefs(t *testing.T) {
	client := dialFake(t, hafake.New(hafake.Fixture{}))
	got, err := client.Counters(callCtx(t))
	if err != nil {
		t.Fatalf("Counters without prefs: %v", err)
	}
	if !reflect.DeepEqual(got, hahistory.Counters{}) {
		t.Errorf("Counters = %+v, want empty", got)
	}
}

func TestChangesKeepsChangeAtBoundary(t *testing.T) {
	fake := hafake.New(hafake.Fixture{})
	fake.SetHistory("sensor.a", []hafake.Sample{
		{At: t0, State: "1"},
		{At: t0.Add(24 * time.Hour), State: "2"},
		{At: t0.Add(36 * time.Hour), State: "3"},
	})
	client := dialFake(t, fake)

	got, err := client.Changes(callCtx(t), []string{"sensor.a"}, t0, t0.Add(48*time.Hour))
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	rows := got["sensor.a"]
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (change at boundary must be kept)", len(rows))
	}
	wantValues := []float64{1, 2, 3}
	for i, row := range rows {
		if !row.OK || row.Value != wantValues[i] {
			t.Errorf("row %d = %+v, want value %v", i, row, wantValues[i])
		}
	}
	if !rows[1].At.Equal(t0.Add(24 * time.Hour)) {
		t.Errorf("row 1 at %v, want the boundary", rows[1].At)
	}
}
