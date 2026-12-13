package companion

import (
	"encoding/json"
	"time"
)

const (
	// notificationBufferSize ist die Anzahl der Benachrichtigungen, die der
	// Hub für die Companion-Integration vorhält.
	notificationBufferSize = 20
	// notificationMaxAge ist das Alter in Sekunden, ab dem eine
	// Benachrichtigung nicht mehr gesendet wird.
	notificationMaxAge = 3600.0
)

// Notification ist eine Benachrichtigung aus einer Automation, die über den
// Companion-Strom an Home Assistant gemeldet wird.
type Notification struct {
	ID       string  `json:"id"`
	RuleID   string  `json:"rule_id"`
	RuleName string  `json:"rule_name"`
	Kind     string  `json:"kind"`
	Severity string  `json:"severity"`
	Title    string  `json:"title"`
	Message  string  `json:"message"`
	At       float64 `json:"at"`
	HA       bool    `json:"ha,omitempty"`
}

// bufferedNotification ist ein Puffereintrag mit dem Zustand der Auslieferung.
type bufferedNotification struct {
	n         Notification
	delivered bool
}

// ParseNotification liest eine Benachrichtigung aus dem JSON-Inhalt. Es liefert
// false bei ungültigem JSON, leerer ID, unbekanntem Severity, leerem Title
// oder einem Kind ausser rule und scenario.
func ParseNotification(payload []byte) (Notification, bool) {
	var n Notification
	if err := json.Unmarshal(payload, &n); err != nil {
		return Notification{}, false
	}
	if n.ID == "" || n.Title == "" {
		return Notification{}, false
	}
	switch n.Severity {
	case "info", "warning", "critical":
	default:
		return Notification{}, false
	}
	switch n.Kind {
	case "rule", "scenario":
	default:
		return Notification{}, false
	}
	return n, true
}

// Notify legt eine weitergeleitete Benachrichtigung in den Puffer und weckt
// den aktuellen Strom. Ohne HA-Kennzeichen oder mit bereits bekannter ID
// geschieht nichts. Auf einem nil-Hub ist der Aufruf ein No-op.
func (h *Hub) Notify(n Notification) {
	if h == nil || !n.HA {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, e := range h.notifications {
		if e.n.ID == n.ID {
			return
		}
	}
	h.notifications = append(h.notifications, bufferedNotification{n: n})
	h.trimLocked()
	if h.current != nil {
		select {
		case h.current.wake <- struct{}{}:
		default:
		}
	}
}

// trimLocked wirft alte Einträge und Einträge über der Puffergrenze weg.
// Der Aufrufer hält h.mu.
func (h *Hub) trimLocked() {
	now := float64(h.clock().UnixNano()) / 1e9
	kept := h.notifications[:0]
	for _, e := range h.notifications {
		if now-e.n.At <= notificationMaxAge {
			kept = append(kept, e)
		}
	}
	h.notifications = kept
	if extra := len(h.notifications) - notificationBufferSize; extra > 0 {
		h.notifications = append([]bufferedNotification(nil), h.notifications[extra:]...)
	}
}

// clock liefert die aktuelle Zeit, in Tests überschreibbar über h.now.
func (h *Hub) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// pendingNotifications liefert die Einträge, die auf den Strom gehören. Das
// sind alle nicht ausgelieferten sowie, bei since > 0, die ausgelieferten mit
// At > since. Der Aufrufer hält h.mu nicht.
func (h *Hub) pendingNotifications(since float64) []Notification {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.trimLocked()
	var out []Notification
	for _, e := range h.notifications {
		if !e.delivered || (since > 0 && e.n.At > since) {
			out = append(out, e.n)
		}
	}
	return out
}

// markDelivered setzt den Auslieferungszustand des Eintrags id.
func (h *Hub) markDelivered(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range h.notifications {
		if h.notifications[i].n.ID == id {
			h.notifications[i].delivered = true
		}
	}
}
