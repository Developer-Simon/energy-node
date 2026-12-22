package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/gorilla/websocket"
)

func historyFixture() hafake.Fixture {
	return hafake.Fixture{States: []hasource.State{
		{EntityID: "sensor.wechselrichter_leistung", State: "3420", Attributes: map[string]any{"device_class": "power", "unit_of_measurement": "W"}},
		{EntityID: "sensor.wechselrichter_energie_gesamt", State: "24812", Attributes: map[string]any{"device_class": "energy", "unit_of_measurement": "kWh"}},
	}}
}

var historyNow = time.Date(2026, 12, 20, 15, 30, 0, 0, time.UTC)

func TestBuildHistoryTwoDaysGivesHourRowsAndIsDeterministic(t *testing.T) {
	first := buildHistory(historyFixture(), 2, historyNow)
	second := buildHistory(historyFixture(), 2, historyNow)

	if got := len(first.stats["sensor.wechselrichter_leistung"]["hour"]); got != 48 {
		t.Fatalf("power hour rows = %d, want 48", got)
	}
	if got := len(first.stats["sensor.wechselrichter_energie_gesamt"]["hour"]); got != 48 {
		t.Fatalf("counter hour rows = %d, want 48", got)
	}
	if got := len(first.states["sensor.wechselrichter_leistung"]); got != 2*24*60+30 {
		t.Fatalf("minute states = %d, want %d", got, 2*24*60+30)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatal("two builds with the same arguments differ")
	}
}

func TestBuildHistoryCounterIsIntegralOfPower(t *testing.T) {
	h := buildHistory(historyFixture(), 2, historyNow)
	states := h.states["sensor.wechselrichter_leistung"]
	counter := h.stats["sensor.wechselrichter_energie_gesamt"]["hour"]
	// Check the first hour with power in it, mid-day, so the sum is not zero.
	for i, row := range counter {
		if row.Change == nil || *row.Change <= 0 {
			continue
		}
		var sum float64
		for _, s := range states[i*60 : i*60+60] {
			v, err := strconv.ParseFloat(s.State, 64)
			if err != nil {
				t.Fatalf("state %q: %v", s.State, err)
			}
			sum += v
		}
		if want := sum / 60; math.Abs(*row.Change-want) > 0.11 {
			t.Fatalf("hour %d change = %v Wh, integral = %v Wh", i, *row.Change, want)
		}
		return
	}
	t.Fatal("no hour with a positive counter change found")
}

func TestBuildHistoryEnergyPrefsNameCounters(t *testing.T) {
	h := buildHistory(historyFixture(), 1, historyNow)
	var prefs struct {
		EnergySources []struct {
			Type           string `json:"type"`
			StatEnergyFrom string `json:"stat_energy_from"`
		} `json:"energy_sources"`
	}
	if err := json.Unmarshal(h.prefs, &prefs); err != nil {
		t.Fatalf("prefs: %v", err)
	}
	if len(prefs.EnergySources) != 1 || prefs.EnergySources[0].Type != "solar" ||
		prefs.EnergySources[0].StatEnergyFrom != "sensor.wechselrichter_energie_gesamt" {
		t.Fatalf("prefs = %s, want one solar source", h.prefs)
	}
}

func TestControlRestart(t *testing.T) {
	srv := hafake.New(hafake.Fixture{
		States: []hasource.State{{EntityID: "sensor.a", State: "1"}},
	})
	ts := httptest.NewServer(newHandler(srv))
	t.Cleanup(ts.Close)

	resp, err := http.Post(ts.URL+"/control/restart?seconds=2", "text/plain", nil)
	if err != nil {
		t.Fatalf("post restart: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("restart status = %d, want 204", resp.StatusCode)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/core/websocket"
	conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err == nil {
		conn.Close()
		t.Fatal("websocket dial succeeded during the restart window")
	}
	if resp == nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("websocket during restart: resp = %v, err = %v, want HTTP 502", resp, err)
	}

	time.Sleep(2100 * time.Millisecond)
	conn, _, err = websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("websocket after the restart window: %v", err)
	}
	conn.Close()
}

func TestControlEvents(t *testing.T) {
	srv := hafake.New(hafake.Fixture{})
	ts := httptest.NewServer(newHandler(srv))
	t.Cleanup(ts.Close)

	decode := func() []map[string]any {
		t.Helper()
		resp, err := http.Get(ts.URL + "/control/events")
		if err != nil {
			t.Fatalf("get events: %v", err)
		}
		defer resp.Body.Close()
		var out []map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode events: %v", err)
		}
		return out
	}
	if got := decode(); got == nil || len(got) != 0 {
		t.Fatalf("empty events = %v, want []", got)
	}

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/core/websocket"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	var msg map[string]any
	_ = conn.ReadJSON(&msg)
	if err := conn.WriteJSON(map[string]any{"type": "auth", "access_token": hafake.Token}); err != nil {
		t.Fatal(err)
	}
	_ = conn.ReadJSON(&msg)
	if err := conn.WriteJSON(map[string]any{"id": 1, "type": "fire_event", "event_type": "custom_a", "event_data": map[string]any{"n": 1}}); err != nil {
		t.Fatal(err)
	}
	_ = conn.ReadJSON(&msg)

	got := decode()
	if len(got) != 1 || got[0]["type"] != "custom_a" || got[0]["data"].(map[string]any)["n"] != float64(1) {
		t.Fatalf("events = %v, want one custom_a with n=1", got)
	}
}
