package companion

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// startStreamQuery öffnet einen Strom mit der Abfrage query (ohne "?") und
// liefert den Leser. Die Aufräumfunktionen laufen in umgekehrter Reihenfolge.
func startStreamQuery(t *testing.T, hub *Hub, query string) *bufio.Reader {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeStream(w, r, nil)
	}))
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "?" + query)
	if err != nil {
		t.Fatalf("get stream: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	t.Cleanup(hub.Close)
	return bufio.NewReader(resp.Body)
}

// readNotificationEvent liest das nächste Ereignis und überspringt ping.
func readNotificationEvent(t *testing.T, br *bufio.Reader) (string, string) {
	t.Helper()
	for {
		event, data := readEvent(t, br)
		if event != "ping" {
			return event, data
		}
	}
}

// readNotification liest das nächste Ereignis, prüft den Namen und liefert
// die dekodierte Benachrichtigung.
func readNotification(t *testing.T, br *bufio.Reader) Notification {
	t.Helper()
	event, data := readNotificationEvent(t, br)
	if event != "notification" {
		t.Fatalf("event = %q, want notification", event)
	}
	var n Notification
	if err := json.Unmarshal([]byte(data), &n); err != nil {
		t.Fatalf("decode notification: %v", err)
	}
	return n
}

func nowSeconds() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

func testNotification(id string, at float64) Notification {
	return Notification{
		ID:       id,
		RuleID:   "rule-" + id,
		RuleName: "Regel",
		Kind:     "rule",
		Severity: "info",
		Title:    "Titel",
		Message:  "Text",
		At:       at,
		HA:       true,
	}
}

func TestParseNotificationRejectsGarbage(t *testing.T) {
	for _, p := range []string{`online`, `{}`, `{"id":"a","severity":"loud","title":"T","kind":"rule"}`, `{"id":"a","severity":"info","title":"","kind":"rule"}`} {
		if _, ok := ParseNotification([]byte(p)); ok {
			t.Errorf("accepted %s", p)
		}
	}
}

func TestParseNotificationAcceptsValid(t *testing.T) {
	n, ok := ParseNotification([]byte(`{"id":"a","rule_id":"r","kind":"scenario","severity":"warning","title":"T","at":5}`))
	if !ok {
		t.Fatal("valid payload rejected")
	}
	if n.ID != "a" || n.Kind != "scenario" || n.Severity != "warning" || n.At != 5 {
		t.Fatalf("parsed = %+v", n)
	}
}

func TestNotifyIgnoresNotForwarded(t *testing.T) {
	hub := NewHub()
	n := testNotification("a", nowSeconds())
	n.HA = false
	hub.Notify(n)
	if len(hub.notifications) != 0 {
		t.Fatalf("buffer has %d entries, want 0", len(hub.notifications))
	}
}

func TestNotificationIsSentOnOpenStream(t *testing.T) {
	hub := NewHub()
	br := startStreamQuery(t, hub, "")
	waitConnected(t, hub)

	hub.Notify(testNotification("a", nowSeconds()))

	event, data := readNotificationEvent(t, br)
	if event != "notification" {
		t.Fatalf("event = %q, want notification", event)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, has := raw["ha"]; has {
		t.Fatalf("data contains ha field: %s", data)
	}
	var got Notification
	if err := json.Unmarshal([]byte(data), &got); err != nil {
		t.Fatalf("decode notification: %v", err)
	}
	if got.RuleID != "rule-a" {
		t.Fatalf("rule_id = %q, want rule-a", got.RuleID)
	}
}

// waitDelivered wartet, bis der Hub jede gepufferte Benachrichtigung als
// zugestellt gemerkt hat.
func waitDelivered(t *testing.T, hub *Hub) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(hub.pendingNotifications(0)) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("notifications not marked as delivered")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestNotificationsQueuedWithoutStreamAreReplayedOnConnect(t *testing.T) {
	hub := NewHub()
	at := nowSeconds()
	for i := 1; i <= 3; i++ {
		hub.Notify(testNotification(fmt.Sprintf("n%d", i), at))
	}

	br := startStreamQuery(t, hub, "")
	for i := 1; i <= 3; i++ {
		got := readNotification(t, br)
		if want := fmt.Sprintf("n%d", i); got.ID != want {
			t.Fatalf("event %d id = %q, want %q", i, got.ID, want)
		}
	}

	// Der Hub merkt die Zustellung erst nach dem Senden. Vorher bekäme der
	// zweite Strom den letzten Eintrag noch einmal.
	waitDelivered(t, hub)

	// Ein zweiter Strom ohne since bekommt die bereits gesendeten Einträge
	// nicht noch einmal. Das erste Ereignis ist die neue Benachrichtigung.
	br2 := startStreamQuery(t, hub, "")
	hub.Notify(testNotification("n4", at))
	if got := readNotification(t, br2); got.ID != "n4" {
		t.Fatalf("second stream first id = %q, want n4", got.ID)
	}
}

func TestStreamSinceReplaysDeliveredNewerNotifications(t *testing.T) {
	hub := NewHub()
	br := startStreamQuery(t, hub, "")
	waitConnected(t, hub)

	// Zeitstempel relativ zu jetzt, sonst verwirft der Ein-Stunden-Filter sie.
	base := float64(time.Now().Unix())
	hub.Notify(testNotification("a", base-20))
	hub.Notify(testNotification("b", base-10))
	if got := readNotification(t, br); got.ID != "a" {
		t.Fatalf("first id = %q, want a", got.ID)
	}
	if got := readNotification(t, br); got.ID != "b" {
		t.Fatalf("second id = %q, want b", got.ID)
	}

	br2 := startStreamQuery(t, hub, fmt.Sprintf("since=%.0f", base-20))
	if got := readNotification(t, br2); got.ID != "b" {
		t.Fatalf("replayed id = %q, want b", got.ID)
	}
}

func TestNotificationBufferKeepsNewest20(t *testing.T) {
	hub := NewHub()
	at := nowSeconds()
	for i := 1; i <= 25; i++ {
		hub.Notify(testNotification(fmt.Sprintf("n%d", i), at))
	}

	br := startStreamQuery(t, hub, "")
	var ids []string
	for i := 0; i < 20; i++ {
		ids = append(ids, readNotification(t, br).ID)
	}
	if ids[0] != "n6" || ids[19] != "n25" {
		t.Fatalf("ids = %v, want n6..n25", ids)
	}
}

func TestNotificationBufferDropsOlderThanOneHour(t *testing.T) {
	hub := NewHub()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	hub.now = func() time.Time { return now }

	hub.Notify(testNotification("old", float64(now.Add(-61*time.Minute).Unix())))
	hub.Notify(testNotification("new", float64(now.Unix())))

	br := startStreamQuery(t, hub, "")
	if got := readNotification(t, br); got.ID != "new" {
		t.Fatalf("first id = %q, want new (old must be dropped)", got.ID)
	}
}

func TestNotifyOnNilHubIsNoop(t *testing.T) {
	var hub *Hub
	hub.Notify(testNotification("a", nowSeconds()))
}

func TestNotifyDropsDuplicateID(t *testing.T) {
	hub := NewHub()
	at := nowSeconds()
	hub.Notify(testNotification("a", at))
	dup := testNotification("a", at)
	dup.Title = "Anderer Titel"
	hub.Notify(dup)
	if len(hub.notifications) != 1 {
		t.Fatalf("buffer has %d entries, want 1", len(hub.notifications))
	}
}
