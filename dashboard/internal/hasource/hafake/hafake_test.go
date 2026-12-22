package hafake_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/gorilla/websocket"
)

func fixture() hafake.Fixture {
	return hafake.Fixture{
		Areas:    []hasource.Area{{ID: "kitchen", Name: "Kitchen"}},
		Devices:  []hasource.Device{{ID: "dev1", Name: "Plug"}},
		Entities: []hasource.Entity{{ID: "reg-a", EntityID: "sensor.a", DeviceID: "dev1", Platform: "demo"}},
		States: []hasource.State{
			{EntityID: "sensor.a", State: "12", Attributes: map[string]any{"unit_of_measurement": "W"}},
			{EntityID: "switch.x", State: "off", Attributes: map[string]any{}},
		},
	}
}

func startServer(t *testing.T, f hafake.Fixture) (*hafake.Server, *httptest.Server) {
	t.Helper()
	fake := hafake.New(f)
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return fake, srv
}

func wsURL(srv *httptest.Server) string {
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dial(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func readMsg(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var msg map[string]any
	if err := conn.ReadJSON(&msg); err != nil {
		t.Fatalf("read: %v", err)
	}
	return msg
}

func login(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()
	conn := dial(t, srv)
	if got := readMsg(t, conn); got["type"] != "auth_required" || got["ha_version"] != "2026.12.2" {
		t.Fatalf("auth_required = %v", got)
	}
	writeJSON(t, conn, map[string]any{"type": "auth", "access_token": hafake.Token})
	if got := readMsg(t, conn); got["type"] != "auth_ok" {
		t.Fatalf("auth reply = %v", got)
	}
	return conn
}

func writeJSON(t *testing.T, conn *websocket.Conn, v any) {
	t.Helper()
	if err := conn.WriteJSON(v); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func eventBody(t *testing.T, msg map[string]any) map[string]any {
	t.Helper()
	if msg["type"] != "event" {
		t.Fatalf("expected event, got %v", msg)
	}
	body, _ := msg["event"].(map[string]any)
	return body
}

func TestAuthAcceptsToken(t *testing.T) {
	_, srv := startServer(t, fixture())
	login(t, srv)
}

func TestAuthRejectsWrongToken(t *testing.T) {
	_, srv := startServer(t, fixture())
	conn := dial(t, srv)
	readMsg(t, conn)
	writeJSON(t, conn, map[string]any{"type": "auth", "access_token": "wrong"})
	got := readMsg(t, conn)
	if got["type"] != "auth_invalid" || got["message"] != "Invalid access token" {
		t.Fatalf("auth reply = %v", got)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("connection stayed open after auth_invalid")
	}
}

func TestGetStatesReturnsFixture(t *testing.T) {
	_, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 1, "type": "get_states"})
	got := readMsg(t, conn)
	if got["id"] != 1.0 || got["success"] != true {
		t.Fatalf("get_states = %v", got)
	}
	list, _ := got["result"].([]any)
	if len(list) != 2 {
		t.Fatalf("states = %v", list)
	}
	first, _ := list[0].(map[string]any)
	if first["entity_id"] != "sensor.a" || first["state"] != "12" {
		t.Fatalf("first state = %v", first)
	}
}

func TestUnknownCommand(t *testing.T) {
	_, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 4, "type": "does/not/exist"})
	got := readMsg(t, conn)
	errBody, _ := got["error"].(map[string]any)
	if got["success"] != false || errBody["code"] != "unknown_command" {
		t.Fatalf("reply = %v", got)
	}
}

func TestSubscribeEntitiesInitialAndChange(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 2, "type": "subscribe_entities", "entity_ids": []string{"sensor.a"}})

	if got := readMsg(t, conn); got["id"] != 2.0 || got["success"] != true || got["result"] != nil {
		t.Fatalf("subscribe result = %v", got)
	}
	initial := eventBody(t, readMsg(t, conn))
	a, _ := initial["a"].(map[string]any)
	sensor, _ := a["sensor.a"].(map[string]any)
	if sensor["s"] != "12" || sensor["lc"] != 1.0 || sensor["lu"] != 1.0 {
		t.Fatalf("initial a = %v", initial)
	}

	fake.SetState("sensor.a", "15", map[string]any{"unit_of_measurement": "W"})
	change := eventBody(t, readMsg(t, conn))
	c, _ := change["c"].(map[string]any)
	plus, _ := c["sensor.a"].(map[string]any)["+"].(map[string]any)
	if plus["s"] != "15" {
		t.Fatalf("change c = %v", change)
	}
	if got := fake.Subscribed(); len(got) != 1 || got[0] != "sensor.a" {
		t.Fatalf("Subscribed() = %v", got)
	}
}

func TestSubscribedIsSorted(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 3, "type": "subscribe_entities", "entity_ids": []string{"switch.x", "sensor.a"}})
	readMsg(t, conn)
	readMsg(t, conn)
	got := fake.Subscribed()
	if len(got) != 2 || got[0] != "sensor.a" || got[1] != "switch.x" {
		t.Fatalf("Subscribed() = %v", got)
	}
}

func TestDropStatesSendsRemoval(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 5, "type": "subscribe_entities", "entity_ids": []string{"sensor.a"}})
	readMsg(t, conn)
	readMsg(t, conn)

	fake.DropStates([]string{"sensor.a"})
	body := eventBody(t, readMsg(t, conn))
	removed, _ := body["r"].([]any)
	if len(removed) != 1 || removed[0] != "sensor.a" {
		t.Fatalf("removal = %v", body)
	}
}

func TestRestartClosesAndRejects(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)

	fake.Restart(time.Second)
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _, err := conn.ReadMessage()
	var closeErr *websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != websocket.CloseNormalClosure {
		t.Fatalf("read after restart = %v, want close 1000", err)
	}

	_, resp, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || resp == nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("dial during restart: err=%v resp=%v, want HTTP 502", err, resp)
	}

	time.Sleep(1100 * time.Millisecond)
	conn2, resp, err := websocket.DefaultDialer.Dial(wsURL(srv), nil)
	if err != nil {
		t.Fatalf("dial after restart: %v", err)
	}
	conn2.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("status after restart = %d, want 101", resp.StatusCode)
	}
}

func TestCallServiceRecordsAndRejectsUnknown(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)

	writeJSON(t, conn, map[string]any{
		"id": 6, "type": "call_service", "domain": "switch", "service": "turn_on",
		"target":       map[string]any{"entity_id": "switch.x"},
		"service_data": map[string]any{},
	})
	if got := readMsg(t, conn); got["success"] != true {
		t.Fatalf("call_service reply = %v", got)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Domain != "switch" || calls[0].Service != "turn_on" || calls[0].EntityID != "switch.x" {
		t.Fatalf("Calls() = %+v", calls)
	}

	writeJSON(t, conn, map[string]any{
		"id": 7, "type": "call_service", "domain": "switch", "service": "turn_on",
		"target": map[string]any{"entity_id": "switch.gone"},
	})
	got := readMsg(t, conn)
	errBody, _ := got["error"].(map[string]any)
	if got["success"] != false || errBody["code"] != "not_found" {
		t.Fatalf("missing entity reply = %v", got)
	}
	if len(fake.Calls()) != 1 {
		t.Fatalf("failed call was recorded: %+v", fake.Calls())
	}
}

func TestRenameEntityEmitsRegistryEvent(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 8, "type": "subscribe_events", "event_type": "entity_registry_updated"})
	readMsg(t, conn)

	fake.RenameEntity("reg-a", "sensor.renamed")
	body := eventBody(t, readMsg(t, conn))
	if body["event_type"] != "entity_registry_updated" {
		t.Fatalf("event = %v", body)
	}
	data, _ := body["data"].(map[string]any)
	if data["action"] != "update" || data["entity_id"] != "sensor.renamed" || data["old_entity_id"] != "sensor.a" {
		t.Fatalf("data = %v", data)
	}
}

func TestAddLaterSendsRegistryEventsAndStates(t *testing.T) {
	f := fixture()
	f.Later = &hafake.Fixture{
		Areas:    []hasource.Area{{ID: "garden", Name: "Garden"}},
		Entities: []hasource.Entity{{ID: "reg-b", EntityID: "sensor.b", Platform: "demo"}},
		States:   []hasource.State{{EntityID: "sensor.b", State: "3"}},
	}
	fake, srv := startServer(t, f)
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 9, "type": "subscribe_events", "event_type": "area_registry_updated"})
	readMsg(t, conn)

	fake.AddLater()
	body := eventBody(t, readMsg(t, conn))
	data, _ := body["data"].(map[string]any)
	if body["event_type"] != "area_registry_updated" || data["area_id"] != "garden" {
		t.Fatalf("event = %v", body)
	}
}

func TestLoadFixture(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.json")
	raw, err := json.Marshal(fixture())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := hafake.LoadFixture(path)
	if err != nil {
		t.Fatalf("LoadFixture: %v", err)
	}
	if len(f.Entities) != 1 || len(f.States) != 2 || f.Later != nil {
		t.Fatalf("fixture = %+v", f)
	}
	if _, err := hafake.LoadFixture(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("missing file did not fail")
	}
}

func TestConcurrentSetStateWhileSubscribed(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	writeJSON(t, conn, map[string]any{"id": 10, "type": "subscribe_entities", "entity_ids": []string{"sensor.a"}})
	readMsg(t, conn)
	readMsg(t, conn)

	const writers, perWriter = 4, 10
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < perWriter; i++ {
				fake.SetState("sensor.a", "v", nil)
			}
		}()
	}
	for i := 0; i < writers*perWriter; i++ {
		body := eventBody(t, readMsg(t, conn))
		if _, ok := body["c"]; !ok {
			t.Fatalf("expected change event, got %v", body)
		}
	}
	wg.Wait()
}

// roundTrip sends one command with the given id and returns the result message.
func roundTrip(t *testing.T, conn *websocket.Conn, id int, msg map[string]any) map[string]any {
	t.Helper()
	msg["id"] = id
	writeJSON(t, conn, msg)
	got := readMsg(t, conn)
	if got["type"] != "result" || int(got["id"].(float64)) != id {
		t.Fatalf("reply to %v = %v", msg["type"], got)
	}
	return got
}

var histT0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestHistoryDuringPeriodWindowAndStartState(t *testing.T) {
	fake, srv := startServer(t, fixture())
	fake.SetHistory("sensor.a", []hafake.Sample{
		{At: histT0.Add(-10 * time.Minute), State: "5"},
		{At: histT0.Add(1 * time.Minute), State: "7"},
		{At: histT0.Add(2 * time.Minute), State: "8"},
		{At: histT0.Add(10 * time.Minute), State: "9"},
	})
	conn := login(t, srv)
	got := roundTrip(t, conn, 1, map[string]any{
		"type":       "history/history_during_period",
		"entity_ids": []string{"sensor.a"},
		"start_time": histT0.Format(time.RFC3339),
		"end_time":   histT0.Add(5 * time.Minute).Format(time.RFC3339),
	})
	if got["success"] != true {
		t.Fatalf("history = %v", got)
	}
	rows := got["result"].(map[string]any)["sensor.a"].([]any)
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (start state, 7, 8): %v", len(rows), rows)
	}
	want := []struct {
		state string
		at    time.Time
	}{{"5", histT0}, {"7", histT0.Add(time.Minute)}, {"8", histT0.Add(2 * time.Minute)}}
	for i, w := range want {
		row := rows[i].(map[string]any)
		if row["s"] != w.state {
			t.Errorf("row %d state = %v, want %s", i, row["s"], w.state)
		}
		if lc := row["lc"].(float64); lc != float64(w.at.Unix()) {
			t.Errorf("row %d lc = %v, want %d", i, lc, w.at.Unix())
		}
	}
}

func TestStatisticsDuringPeriodFiltersRowsAndTypes(t *testing.T) {
	fake, srv := startServer(t, fixture())
	mean := func(v float64) *float64 { return &v }
	fake.SetStatistics("sensor.a", "hour", []hafake.StatRow{
		{Start: histT0, Mean: mean(1), Min: mean(0), Max: mean(2), Change: mean(3)},
		{Start: histT0.Add(time.Hour), Mean: mean(4), Min: mean(3), Max: mean(5), Change: mean(6)},
		{Start: histT0.Add(2 * time.Hour), Mean: mean(7), Change: mean(8)},
	})
	conn := login(t, srv)
	got := roundTrip(t, conn, 1, map[string]any{
		"type":          "recorder/statistics_during_period",
		"statistic_ids": []string{"sensor.a"},
		"period":        "hour",
		"types":         []string{"mean", "change"},
		"start_time":    histT0.Add(time.Hour).Format(time.RFC3339),
		"end_time":      histT0.Add(3 * time.Hour).Format(time.RFC3339),
	})
	if got["success"] != true {
		t.Fatalf("statistics = %v", got)
	}
	rows := got["result"].(map[string]any)["sensor.a"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %v", len(rows), rows)
	}
	first := rows[0].(map[string]any)
	if first["start"] != float64(histT0.Add(time.Hour).UnixMilli()) {
		t.Errorf("start = %v", first["start"])
	}
	if first["end"] != float64(histT0.Add(2*time.Hour).UnixMilli()) {
		t.Errorf("end = %v", first["end"])
	}
	if first["mean"] != 4.0 || first["change"] != 6.0 {
		t.Errorf("mean/change = %v/%v", first["mean"], first["change"])
	}
	if _, ok := first["min"]; ok {
		t.Errorf("min present although not requested: %v", first)
	}
}

func TestEnergyPrefsNotFoundThenReturned(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	got := roundTrip(t, conn, 1, map[string]any{"type": "energy/get_prefs"})
	errObj, _ := got["error"].(map[string]any)
	if got["success"] != false || errObj["code"] != "not_found" {
		t.Fatalf("without prefs = %v, want not_found", got)
	}

	fake.SetEnergyPrefs(json.RawMessage(`{"energy_sources":[{"type":"solar","stat_energy_from":"sensor.pv_energy"}]}`))
	got = roundTrip(t, conn, 2, map[string]any{"type": "energy/get_prefs"})
	res, _ := got["result"].(map[string]any)
	sources, _ := res["energy_sources"].([]any)
	if got["success"] != true || len(sources) != 1 {
		t.Fatalf("with prefs = %v", got)
	}
}

func TestRequestsCountsPerCommandType(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	window := map[string]any{
		"start_time": histT0.Format(time.RFC3339),
		"end_time":   histT0.Add(time.Hour).Format(time.RFC3339),
	}
	for i := 1; i <= 2; i++ {
		msg := map[string]any{"type": "history/history_during_period", "entity_ids": []string{"sensor.a"}}
		for k, v := range window {
			msg[k] = v
		}
		roundTrip(t, conn, i, msg)
	}
	msg := map[string]any{"type": "recorder/statistics_during_period", "statistic_ids": []string{"sensor.a"}, "period": "hour"}
	for k, v := range window {
		msg[k] = v
	}
	roundTrip(t, conn, 3, msg)

	if n := fake.Requests("history/history_during_period"); n != 2 {
		t.Errorf("history requests = %d, want 2", n)
	}
	if n := fake.Requests("recorder/statistics_during_period"); n != 1 {
		t.Errorf("statistics requests = %d, want 1", n)
	}
	if n := fake.Requests("energy/get_prefs"); n != 0 {
		t.Errorf("prefs requests = %d, want 0", n)
	}
}

func TestCallWithoutTargetIsRecorded(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)

	got := roundTrip(t, conn, 1, map[string]any{
		"type": "call_service", "domain": "system_log", "service": "clear", "service_data": map[string]any{},
	})
	if got["success"] != true {
		t.Fatalf("call without target = %v", got)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Domain != "system_log" || calls[0].Service != "clear" || calls[0].EntityID != "" {
		t.Fatalf("Calls() = %+v, want one call without entity", calls)
	}
}

func TestFireEventIsRecorded(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)

	roundTrip(t, conn, 1, map[string]any{"type": "fire_event", "event_type": "custom_a", "event_data": map[string]any{"n": 1}})
	roundTrip(t, conn, 2, map[string]any{"type": "fire_event", "event_type": "custom_b"})

	events := fake.Events()
	if len(events) != 2 || events[0].Type != "custom_a" || events[1].Type != "custom_b" {
		t.Fatalf("Events() = %+v, want custom_a then custom_b", events)
	}
	if events[0].Data["n"] != float64(1) {
		t.Fatalf("event data = %v, want n=1", events[0].Data)
	}
}

func TestDenyEventsAnswersUnauthorized(t *testing.T) {
	fake, srv := startServer(t, fixture())
	fake.DenyEvents(true)

	c, err := hasource.Dial(context.Background(), wsURL(srv), hafake.Token)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })

	err = c.Call(context.Background(), map[string]any{"type": "fire_event", "event_type": "custom_a"}, nil)
	var re *hasource.ResultError
	if !errors.As(err, &re) || re.Code != "unauthorized" {
		t.Fatalf("fire_event with denied events: err = %v, want ResultError unauthorized", err)
	}
	if n := len(fake.Events()); n != 0 {
		t.Fatalf("Events() has %d entries after a denied event, want 0", n)
	}
}

func TestPersistentNotificationSubscription(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)

	roundTrip(t, conn, 1, map[string]any{"type": "persistent_notification/subscribe"})
	current := eventBody(t, readMsg(t, conn))
	if current["type"] != "current" || len(current["notifications"].(map[string]any)) != 0 {
		t.Fatalf("first event = %v, want current without notifications", current)
	}

	create := func(id int, message string) {
		t.Helper()
		roundTrip(t, conn, id, map[string]any{
			"type": "call_service", "domain": "persistent_notification", "service": "create",
			"service_data": map[string]any{"notification_id": "n1", "title": "Titel", "message": message},
		})
	}
	notificationOf := func(body map[string]any, typ string) map[string]any {
		t.Helper()
		if body["type"] != typ {
			t.Fatalf("event type = %v, want %s", body["type"], typ)
		}
		notes, _ := body["notifications"].(map[string]any)
		n, _ := notes["n1"].(map[string]any)
		if n == nil {
			t.Fatalf("event %v has no notification n1", body)
		}
		return n
	}

	create(2, "Text")
	added := notificationOf(eventBody(t, readMsg(t, conn)), "added")
	if added["notification_id"] != "n1" || added["title"] != "Titel" || added["message"] != "Text" {
		t.Fatalf("added = %v", added)
	}

	create(3, "Neu")
	updated := notificationOf(eventBody(t, readMsg(t, conn)), "updated")
	if updated["message"] != "Neu" {
		t.Fatalf("updated = %v", updated)
	}

	fake.Dismiss("n1")
	notificationOf(eventBody(t, readMsg(t, conn)), "removed")

	roundTrip(t, conn, 4, map[string]any{"type": "unsubscribe_events", "subscription": 1})
	create(5, "Still there")
	roundTrip(t, conn, 6, map[string]any{"type": "get_states"})
}

func TestRestartClearsNotifications(t *testing.T) {
	fake, srv := startServer(t, fixture())
	conn := login(t, srv)
	roundTrip(t, conn, 1, map[string]any{
		"type": "call_service", "domain": "persistent_notification", "service": "create",
		"service_data": map[string]any{"notification_id": "n1", "title": "T", "message": "M"},
	})

	fake.Restart(time.Second)
	time.Sleep(1100 * time.Millisecond)
	conn2 := login(t, srv)
	roundTrip(t, conn2, 1, map[string]any{"type": "persistent_notification/subscribe"})
	current := eventBody(t, readMsg(t, conn2))
	if notes, _ := current["notifications"].(map[string]any); current["type"] != "current" || len(notes) != 0 {
		t.Fatalf("after restart current = %v, want no notifications", current)
	}
}
