// Package hanotify stellt Automatik-Meldungen in Home Assistant zu: als
// persistente Benachrichtigung (Glocke) und als Ereignis für Automationen.
package hanotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/companion"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

// EventType ist der Ereignistyp, unter dem Automationen die Meldung empfangen.
const EventType = "energy_node_notification"

// knownLimit ist die Anzahl zuletzt gesehener IDs, die doppelt eingehende
// Meldungen abweisen.
const knownLimit = 200

// Conn ist die Teilmenge von hasource.Conn, die der Notifier braucht.
type Conn interface {
	Call(ctx context.Context, msg map[string]any, out any) error
	Subscribe(ctx context.Context, msg map[string]any, handler func(json.RawMessage)) (int, error)
	Done() <-chan struct{}
}

// Options sind die Einstellungen des Notifiers. Leere Felder bekommen Vorgaben.
type Options struct {
	Now         func() time.Time // Vorgabe time.Now
	Location    *time.Location   // Vorgabe time.Local
	Logf        func(string, ...any)
	CallTimeout time.Duration // Vorgabe 10 s
	RetryDelay  time.Duration // Vorgabe 30 s
}

// entry ist eine Meldung im Puffer. bell und event sind die Merker, dass HA
// den jeweiligen Schritt bestätigt hat oder ablehnte. Nur Run schreibt sie.
type entry struct {
	n     companion.Notification
	count int
	bell  bool
	event bool
}

// Notifier hält die Meldungen bis Home Assistant sie bestätigt hat.
type Notifier struct {
	opts Options

	mu         sync.Mutex
	conn       Conn          // zuletzt angehängte Verbindung
	switchCh   chan struct{} // wird bei jedem Attach geschlossen
	work       chan struct{} // Signal, dass neue Meldungen warten
	queue      []*entry
	counts     map[string]int
	known      map[string]bool
	knownOrder []string
}

// New legt einen Notifier an. Run muss laufen, damit etwas gesendet wird.
func New(o Options) *Notifier {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Location == nil {
		o.Location = time.Local
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.CallTimeout <= 0 {
		o.CallTimeout = 10 * time.Second
	}
	if o.RetryDelay <= 0 {
		o.RetryDelay = 30 * time.Second
	}
	return &Notifier{
		opts:     o,
		switchCh: make(chan struct{}),
		work:     make(chan struct{}, 1),
		counts:   map[string]int{},
		known:    map[string]bool{},
	}
}

// Attach meldet eine neue Verbindung. Eine laufende Zustellung über eine ältere
// Verbindung bricht ab. Der Aufruf blockiert nicht.
func (n *Notifier) Attach(conn Conn) {
	n.mu.Lock()
	n.conn = conn
	close(n.switchCh)
	n.switchCh = make(chan struct{})
	n.mu.Unlock()
	n.signal()
}

// Notify legt eine Meldung in den Puffer. Ohne HA-Kennzeichen oder mit bereits
// bekannter ID geschieht nichts. Der Aufruf blockiert nicht.
func (n *Notifier) Notify(m companion.Notification) {
	if !m.HA {
		return
	}
	n.mu.Lock()
	if n.known[m.ID] {
		n.mu.Unlock()
		return
	}
	n.known[m.ID] = true
	n.knownOrder = append(n.knownOrder, m.ID)
	if len(n.knownOrder) > knownLimit {
		delete(n.known, n.knownOrder[0])
		n.knownOrder = n.knownOrder[1:]
	}
	n.queue = append(n.queue, &entry{n: m})
	n.trimLocked()
	n.mu.Unlock()
	n.signal()
}

// Run sendet die Meldungen, bis ctx endet. Es ist die einzige sendende
// Goroutine und blockiert.
func (n *Notifier) Run(ctx context.Context) {
	for {
		conn, sw := n.waitConn(ctx)
		if conn == nil {
			return
		}
		n.serve(ctx, conn, sw)
	}
}

func (n *Notifier) signal() {
	select {
	case n.work <- struct{}{}:
	default:
	}
}

// waitConn wartet auf eine Verbindung, die noch offen ist. Es liefert nil,
// wenn ctx endet. sw schließt sich, sobald eine neuere Verbindung angehängt wird.
func (n *Notifier) waitConn(ctx context.Context) (Conn, <-chan struct{}) {
	for {
		n.mu.Lock()
		conn, sw := n.conn, n.switchCh
		n.mu.Unlock()
		if conn != nil && !closed(conn.Done()) {
			return conn, sw
		}
		select {
		case <-ctx.Done():
			return nil, nil
		case <-sw:
		}
	}
}

// serve meldet die Verbindung an und arbeitet den Puffer ab, bis die Verbindung
// endet, ein neuerer Attach kommt oder ctx endet.
func (n *Notifier) serve(ctx context.Context, conn Conn, sw <-chan struct{}) {
	logged := map[string]bool{}
	for {
		err := n.subscribe(ctx, conn)
		if err == nil {
			break
		}
		var re *hasource.ResultError
		if errors.As(err, &re) {
			// Ohne Abo laufen die Zähler weiter, wie bisher.
			n.logOnce(logged, "Abo", re)
			break
		}
		if !n.pause(ctx, conn, sw) {
			return
		}
	}

	for {
		if !alive(ctx, conn, sw) {
			return
		}
		n.mu.Lock()
		n.trimLocked()
		var e *entry
		if len(n.queue) > 0 {
			e = n.queue[0]
		}
		n.mu.Unlock()
		if e == nil {
			select {
			case <-n.work:
			case <-ctx.Done():
				return
			case <-conn.Done():
				return
			case <-sw:
				return
			}
			continue
		}
		if !n.deliver(ctx, conn, e, sw, logged) {
			return
		}
		n.finish(e)
	}
}

// subscribe meldet das Abo der Benachrichtigungen an und wartet auf den
// Ausgangszustand. Erst danach darf gesendet werden.
func (n *Notifier) subscribe(ctx context.Context, conn Conn) error {
	cctx, cancel := context.WithTimeout(ctx, n.opts.CallTimeout)
	defer cancel()
	current := make(chan struct{}, 1)
	_, err := conn.Subscribe(cctx, map[string]any{"type": "persistent_notification/subscribe"}, func(raw json.RawMessage) {
		n.onNotes(conn, raw, current)
	})
	if err != nil {
		return err
	}
	select {
	case <-current:
		return nil
	case <-cctx.Done():
		return cctx.Err()
	}
}

// onNotes verarbeitet ein Ereignis des Abos. Es läuft auf der Lesegoroutine der
// Verbindung und blockiert deshalb nicht.
func (n *Notifier) onNotes(conn Conn, raw json.RawMessage, current chan<- struct{}) {
	var ev struct {
		Type          string                     `json:"type"`
		Notifications map[string]json.RawMessage `json:"notifications"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.conn != conn {
		return
	}
	switch ev.Type {
	case "removed":
		for id := range ev.Notifications {
			delete(n.counts, id)
		}
	case "current":
		for id := range n.counts {
			if _, ok := ev.Notifications[id]; !ok {
				delete(n.counts, id)
			}
		}
		select {
		case current <- struct{}{}:
		default:
		}
	}
}

// deliver schickt Glocke und Ereignis einer Meldung. Es liefert false, wenn die
// Verbindung endet oder ersetzt wird, bevor der Schritt bestätigt ist.
func (n *Notifier) deliver(ctx context.Context, conn Conn, e *entry, sw <-chan struct{}, logged map[string]bool) bool {
	for !e.bell || !e.event {
		// Vor jedem Senden: abgelaufene oder überzählige Meldungen fallen weg.
		n.mu.Lock()
		n.trimLocked()
		inQueue := false
		for _, x := range n.queue {
			if x == e {
				inQueue = true
				break
			}
		}
		if inQueue && !e.bell {
			e.count = n.counts[notificationID(e.n)] + 1
		}
		n.mu.Unlock()
		if !inQueue {
			return true
		}

		var err error
		if !e.bell {
			err = n.call(ctx, conn, n.bellMsg(e))
		} else {
			err = n.call(ctx, conn, n.eventMsg(e))
		}

		var re *hasource.ResultError
		switch {
		case err == nil:
		case errors.As(err, &re):
			step := "Ereignis"
			if !e.bell {
				step = "Glocke"
			}
			n.logOnce(logged, step, re)
		default:
			if !n.pause(ctx, conn, sw) {
				return false
			}
			continue
		}

		if !e.bell {
			e.bell = true
			n.mu.Lock()
			n.counts[notificationID(e.n)] = e.count
			n.mu.Unlock()
		} else {
			e.event = true
		}
	}
	return true
}

// finish nimmt eine vollständig zugestellte Meldung aus dem Puffer.
func (n *Notifier) finish(e *entry) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for i, x := range n.queue {
		if x == e {
			n.queue = append(n.queue[:i], n.queue[i+1:]...)
			return
		}
	}
}

// call sendet einen Befehl mit der Frist CallTimeout.
func (n *Notifier) call(ctx context.Context, conn Conn, msg map[string]any) error {
	cctx, cancel := context.WithTimeout(ctx, n.opts.CallTimeout)
	defer cancel()
	return conn.Call(cctx, msg, nil)
}

// pause wartet RetryDelay und meldet, ob die Verbindung danach noch gilt.
func (n *Notifier) pause(ctx context.Context, conn Conn, sw <-chan struct{}) bool {
	t := time.NewTimer(n.opts.RetryDelay)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	case <-conn.Done():
	case <-sw:
	}
	return alive(ctx, conn, sw)
}

// logOnce schreibt je Schritt und Verbindung eine Zeile, nur mit dem Fehlercode.
func (n *Notifier) logOnce(logged map[string]bool, step string, re *hasource.ResultError) {
	if logged[step] {
		return
	}
	logged[step] = true
	n.opts.Logf("hanotify: %s von Home Assistant abgelehnt (%s)", step, re.Code)
}

// trimLocked wirft Meldungen über NotificationMaxAge und über
// NotificationBufferSize weg, älteste zuerst. Der Aufrufer hält n.mu.
func (n *Notifier) trimLocked() {
	now := float64(n.opts.Now().UnixNano()) / 1e9
	kept := n.queue[:0]
	for _, e := range n.queue {
		if now-e.n.At <= companion.NotificationMaxAge {
			kept = append(kept, e)
		}
	}
	n.queue = kept
	if extra := len(n.queue) - companion.NotificationBufferSize; extra > 0 {
		n.queue = append([]*entry(nil), n.queue[extra:]...)
	}
}

func (n *Notifier) bellMsg(e *entry) map[string]any {
	title := e.n.Title
	if e.count > 1 {
		title = fmt.Sprintf("%s (%d×)", title, e.count)
	}
	at := time.Unix(int64(e.n.At), 0).In(n.opts.Location).Format("15:04")
	return map[string]any{
		"type":    "call_service",
		"domain":  "persistent_notification",
		"service": "create",
		"service_data": map[string]any{
			"notification_id": notificationID(e.n),
			"title":           title,
			"message":         e.n.Message + "\n\n" + e.n.RuleName + " · Energy Node · " + at,
		},
	}
}

func (n *Notifier) eventMsg(e *entry) map[string]any {
	return map[string]any{
		"type":       "fire_event",
		"event_type": EventType,
		"event_data": map[string]any{
			"id":        e.n.ID,
			"rule_id":   e.n.RuleID,
			"rule_name": e.n.RuleName,
			"kind":      e.n.Kind,
			"severity":  e.n.Severity,
			"title":     e.n.Title,
			"message":   e.n.Message,
			"at":        e.n.At,
			"count":     e.count,
		},
	}
}

// notificationID ist die ID der Glocke. Eine Regel ersetzt damit ihre eigene
// Meldung in HA.
func notificationID(m companion.Notification) string {
	return "energy_node_" + m.Kind + "_" + m.RuleID
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// alive meldet, ob ctx läuft, die Verbindung offen ist und keine neuere
// angehängt wurde.
func alive(ctx context.Context, conn Conn, sw <-chan struct{}) bool {
	return ctx.Err() == nil && !closed(conn.Done()) && !closed(sw)
}
