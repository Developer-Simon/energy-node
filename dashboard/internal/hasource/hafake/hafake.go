// Package hafake is a fake Home Assistant websocket server for tests. It speaks
// the subset of the Home Assistant API that the hasource package uses.
package hafake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/gorilla/websocket"
)

// Token is the only access token the fake accepts.
const Token = "fake-token"

const haVersion = "2026.12.2"

// Fixture is the initial content of a fake Home Assistant instance.
type Fixture struct {
	Areas    []hasource.Area   `json:"areas"`
	Devices  []hasource.Device `json:"devices"`
	Entities []hasource.Entity `json:"entities"`
	States   []hasource.State  `json:"states"`
	Later    *Fixture          `json:"later,omitempty"` // kommt mit AddLater dazu
}

// Call is one recorded call_service request for a single entity.
type Call struct {
	Domain, Service string
	EntityID        string
	Data            map[string]any
}

// LoadFixture reads a JSON fixture file.
func LoadFixture(path string) (Fixture, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Fixture{}, fmt.Errorf("hafake: read fixture: %w", err)
	}
	var f Fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		return Fixture{}, fmt.Errorf("hafake: parse fixture %s: %w", path, err)
	}
	return f, nil
}

// Event is one event that a client fired with fire_event.
type Event struct {
	Type string
	Data map[string]any
}

// notification is one persistent notification as Home Assistant shows it.
type notification struct {
	NotificationID string `json:"notification_id"`
	Title          string `json:"title"`
	Message        string `json:"message"`
}

// Server is the fake Home Assistant. All shared state is guarded by mu, and
// every message to a client goes through that client's writer goroutine.
type Server struct {
	mu           sync.Mutex
	areas        []hasource.Area
	devices      []hasource.Device
	entities     []hasource.Entity
	states       map[string]hasource.State
	later        *Fixture
	tick         float64
	calls        []Call
	subscribed   []string
	clients      map[*client]struct{}
	restartUntil time.Time
	histories    map[string][]Sample
	statistics   map[statKey][]StatRow
	prefs        json.RawMessage
	requests     map[string]int
	notes        map[string]notification
	events       []Event
	denyEvents   bool
}

// Sample is one recorded state of an entity, valid from At on.
type Sample struct {
	At    time.Time
	State string
}

// StatRow is one statistics row of an entity for one period. Nil fields are
// left out of the answer.
type StatRow struct {
	Start                  time.Time
	Mean, Min, Max, Change *float64
}

type statKey struct{ id, period string }

type client struct {
	ws       *websocket.Conn
	out      chan []byte
	done     chan struct{}
	stopOnce sync.Once
	entities map[int]map[string]bool // subscription id -> entity ids, guarded by Server.mu
	events   map[int]string          // subscription id -> event type, guarded by Server.mu
	notes    map[int]bool            // subscription ids of persistent_notification/subscribe, guarded by Server.mu
}

type command struct {
	ID           int            `json:"id"`
	Type         string         `json:"type"`
	AccessToken  string         `json:"access_token"`
	EntityIDs    []string       `json:"entity_ids"`
	EventType    string         `json:"event_type"`
	EventData    map[string]any `json:"event_data"`
	Subscription int            `json:"subscription"`
	Domain       string         `json:"domain"`
	Service      string         `json:"service"`
	Target       commandTarget  `json:"target"`
	ServiceData  map[string]any `json:"service_data"`
	StartTime    string         `json:"start_time"`
	EndTime      string         `json:"end_time"`
	StatisticIDs []string       `json:"statistic_ids"`
	Period       string         `json:"period"`
	Types        []string       `json:"types"`
}

type commandTarget struct {
	EntityID any `json:"entity_id"`
}

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

// New creates a fake Home Assistant with the given fixture.
func New(f Fixture) *Server {
	s := &Server{
		areas:      append(make([]hasource.Area, 0, len(f.Areas)), f.Areas...),
		devices:    append(make([]hasource.Device, 0, len(f.Devices)), f.Devices...),
		entities:   append(make([]hasource.Entity, 0, len(f.Entities)), f.Entities...),
		states:     make(map[string]hasource.State, len(f.States)),
		later:      f.Later,
		tick:       1,
		clients:    make(map[*client]struct{}),
		histories:  map[string][]Sample{},
		statistics: map[statKey][]StatRow{},
		requests:   map[string]int{},
		notes:      map[string]notification{},
	}
	for _, st := range f.States {
		st = normalize(st)
		s.states[st.EntityID] = st
	}
	return s
}

func normalize(st hasource.State) hasource.State {
	if st.Attributes == nil {
		st.Attributes = map[string]any{}
	}
	return st
}

// ServeHTTP serves the websocket endpoint. During a restart window it answers
// HTTP 502 instead.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	restarting := time.Now().Before(s.restartUntil)
	s.mu.Unlock()
	if restarting {
		http.Error(w, "restarting", http.StatusBadGateway)
		return
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{
		ws:       ws,
		out:      make(chan []byte, 256),
		done:     make(chan struct{}),
		entities: map[int]map[string]bool{},
		events:   map[int]string{},
		notes:    map[int]bool{},
	}
	if !s.authenticate(c) {
		ws.Close()
		return
	}
	s.mu.Lock()
	if time.Now().Before(s.restartUntil) {
		s.mu.Unlock()
		ws.Close()
		return
	}
	s.clients[c] = struct{}{}
	s.mu.Unlock()
	go c.writeLoop()
	defer s.drop(c)
	s.serve(c)
}

// authenticate runs before the writer goroutine starts, so it writes directly.
func (s *Server) authenticate(c *client) bool {
	if err := c.ws.WriteJSON(map[string]any{"type": "auth_required", "ha_version": haVersion}); err != nil {
		return false
	}
	var msg command
	if err := c.ws.ReadJSON(&msg); err != nil {
		return false
	}
	if msg.Type != "auth" || msg.AccessToken != Token {
		_ = c.ws.WriteJSON(map[string]any{"type": "auth_invalid", "message": "Invalid access token"})
		return false
	}
	return c.ws.WriteJSON(map[string]any{"type": "auth_ok"}) == nil
}

func (s *Server) serve(c *client) {
	for {
		var cmd command
		if err := c.ws.ReadJSON(&cmd); err != nil {
			return
		}
		s.handle(c, cmd)
	}
}

func (c *client) writeLoop() {
	for {
		select {
		case msg := <-c.out:
			if err := c.ws.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *client) stop() {
	c.stopOnce.Do(func() { close(c.done) })
}

// enqueue must be called with Server.mu held. A client that falls too far
// behind is disconnected.
func (s *Server) sendTo(c *client, v any) {
	b, err := json.Marshal(v)
	if err == nil {
		select {
		case c.out <- b:
			return
		default:
		}
	}
	c.stop()
	c.ws.Close()
}

func (s *Server) drop(c *client) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
	c.stop()
	c.ws.Close()
}

func (s *Server) handle(c *client, cmd command) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests[cmd.Type]++
	switch cmd.Type {
	case "history/history_during_period":
		s.historyDuringPeriod(c, cmd)
	case "recorder/statistics_during_period":
		s.statisticsDuringPeriod(c, cmd)
	case "energy/get_prefs":
		if len(s.prefs) == 0 {
			s.failure(c, cmd.ID, "not_found", "Energy preferences not set.")
			return
		}
		s.result(c, cmd.ID, s.prefs)
	case "config/area_registry/list":
		s.result(c, cmd.ID, s.areas)
	case "config/device_registry/list":
		s.result(c, cmd.ID, s.devices)
	case "config/entity_registry/list":
		s.result(c, cmd.ID, s.entities)
	case "get_states":
		s.result(c, cmd.ID, s.statesList())
	case "subscribe_entities":
		s.subscribeEntities(c, cmd)
	case "subscribe_events":
		c.events[cmd.ID] = cmd.EventType
		s.result(c, cmd.ID, nil)
	case "unsubscribe_events":
		delete(c.events, cmd.Subscription)
		delete(c.entities, cmd.Subscription)
		delete(c.notes, cmd.Subscription)
		s.result(c, cmd.ID, nil)
	case "persistent_notification/subscribe":
		c.notes[cmd.ID] = true
		s.result(c, cmd.ID, nil)
		s.sendTo(c, eventMessage(cmd.ID, map[string]any{"type": "current", "notifications": s.notesCopy()}))
	case "call_service":
		s.callService(c, cmd)
	case "fire_event":
		if s.denyEvents {
			s.failure(c, cmd.ID, "unauthorized", "Unauthorized")
			return
		}
		s.events = append(s.events, Event{Type: cmd.EventType, Data: cmd.EventData})
		s.result(c, cmd.ID, nil)
	default:
		s.sendTo(c, map[string]any{
			"id":      cmd.ID,
			"type":    "result",
			"success": false,
			"error":   map[string]any{"code": "unknown_command", "message": "Unknown command."},
		})
	}
}

func (s *Server) result(c *client, id int, res any) {
	s.sendTo(c, map[string]any{"id": id, "type": "result", "success": true, "result": res})
}

func (s *Server) statesList() []hasource.State {
	out := make([]hasource.State, 0, len(s.states))
	for _, st := range s.states {
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EntityID < out[j].EntityID })
	return out
}

func (s *Server) subscribeEntities(c *client, cmd command) {
	ids := map[string]bool{}
	if cmd.EntityIDs == nil {
		for id := range s.states {
			ids[id] = true
		}
	}
	for _, id := range cmd.EntityIDs {
		ids[id] = true
	}
	requested := make([]string, 0, len(ids))
	for id := range ids {
		requested = append(requested, id)
	}
	sort.Strings(requested)
	s.subscribed = requested
	c.entities[cmd.ID] = ids

	s.result(c, cmd.ID, nil)
	added := map[string]any{}
	for id := range ids {
		if st, ok := s.states[id]; ok {
			added[id] = map[string]any{"s": st.State, "a": st.Attributes, "lc": 1.0, "lu": 1.0}
		}
	}
	s.sendTo(c, eventMessage(cmd.ID, map[string]any{"a": added}))
}

func (s *Server) callService(c *client, cmd command) {
	targets := targetIDs(cmd.Target.EntityID)
	for _, id := range targets {
		if _, ok := s.states[id]; !ok {
			s.sendTo(c, map[string]any{
				"id":      cmd.ID,
				"type":    "result",
				"success": false,
				"error":   map[string]any{"code": "not_found", "message": fmt.Sprintf("Entity %s not found.", id)},
			})
			return
		}
	}
	if len(targets) == 0 {
		s.calls = append(s.calls, Call{Domain: cmd.Domain, Service: cmd.Service, Data: cmd.ServiceData})
	}
	for _, id := range targets {
		s.calls = append(s.calls, Call{Domain: cmd.Domain, Service: cmd.Service, EntityID: id, Data: cmd.ServiceData})
	}
	s.result(c, cmd.ID, nil)
	if cmd.Domain == "persistent_notification" && cmd.Service == "create" {
		s.createNotification(cmd.ServiceData)
	}
}

// createNotification stores the notification under its notification_id, as
// persistent_notification.create does, and tells the subscribers whether it was
// added or updated. Must be called with Server.mu held.
func (s *Server) createNotification(data map[string]any) {
	id, _ := data["notification_id"].(string)
	title, _ := data["title"].(string)
	message, _ := data["message"].(string)
	n := notification{NotificationID: id, Title: title, Message: message}
	_, existed := s.notes[id]
	s.notes[id] = n
	typ := "added"
	if existed {
		typ = "updated"
	}
	s.notifyNotes(typ, map[string]notification{id: n})
}

// notifyNotes sends a notification event of the given type to every
// persistent_notification subscription. Must be called with Server.mu held.
func (s *Server) notifyNotes(typ string, notes map[string]notification) {
	for c := range s.clients {
		for subID := range c.notes {
			s.sendTo(c, eventMessage(subID, map[string]any{"type": typ, "notifications": notes}))
		}
	}
}

// notesCopy returns the current notifications. Must be called with Server.mu held.
func (s *Server) notesCopy() map[string]notification {
	out := make(map[string]notification, len(s.notes))
	for id, n := range s.notes {
		out[id] = n
	}
	return out
}

func targetIDs(raw any) []string {
	switch v := raw.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if text, ok := item.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	return nil
}

func eventMessage(id int, body map[string]any) map[string]any {
	return map[string]any{"id": id, "type": "event", "event": body}
}

// notifyStates sends state changes to every entity subscription that covers
// them. Must be called with Server.mu held.
func (s *Server) notifyStates(adds map[string]hasource.State, removes []string) {
	for c := range s.clients {
		for subID, ids := range c.entities {
			changes := map[string]any{}
			for id, st := range adds {
				if ids[id] {
					changes[id] = map[string]any{"+": map[string]any{"s": st.State, "a": st.Attributes, "lu": s.tick}}
				}
			}
			if len(changes) > 0 {
				s.sendTo(c, eventMessage(subID, map[string]any{"c": changes}))
			}
			var gone []string
			for _, id := range removes {
				if ids[id] {
					gone = append(gone, id)
				}
			}
			if len(gone) > 0 {
				s.sendTo(c, eventMessage(subID, map[string]any{"r": gone}))
			}
		}
	}
}

// registryEvent sends a registry event to every event subscription of that
// type. Must be called with Server.mu held.
func (s *Server) registryEvent(eventType string, data map[string]any) {
	for c := range s.clients {
		for subID, subType := range c.events {
			if subType == eventType {
				s.sendTo(c, eventMessage(subID, map[string]any{"event_type": eventType, "data": data}))
			}
		}
	}
}

// SetState sets or replaces the state of an entity and notifies subscribers.
func (s *Server) SetState(entityID, state string, attrs map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := normalize(hasource.State{EntityID: entityID, State: state, Attributes: attrs})
	s.states[entityID] = st
	s.tick++
	s.notifyStates(map[string]hasource.State{entityID: st}, nil)
}

// RenameEntity changes the entity_id of a registry entry. A state under the
// old entity_id moves to the new one.
func (s *Server) RenameEntity(registryID, newEntityID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, e := range s.entities {
		if e.ID == registryID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	oldEntityID := s.entities[idx].EntityID
	if oldEntityID == newEntityID {
		return
	}
	s.entities[idx].EntityID = newEntityID

	adds := map[string]hasource.State{}
	var removes []string
	if st, ok := s.states[oldEntityID]; ok {
		delete(s.states, oldEntityID)
		st.EntityID = newEntityID
		s.states[newEntityID] = st
		s.tick++
		adds[newEntityID] = st
		removes = append(removes, oldEntityID)
	}
	s.notifyStates(adds, removes)
	s.registryEvent("entity_registry_updated", map[string]any{
		"action":        "update",
		"entity_id":     newEntityID,
		"old_entity_id": oldEntityID,
	})
}

// AddLater adds the Later part of the fixture to the registries and states and
// sends the matching registry events. It does nothing after the first call or
// when the fixture has no Later part.
func (s *Server) AddLater() {
	s.mu.Lock()
	defer s.mu.Unlock()
	later := s.later
	if later == nil {
		return
	}
	s.later = nil

	for _, a := range later.Areas {
		s.areas = append(s.areas, a)
		s.registryEvent("area_registry_updated", map[string]any{"action": "create", "area_id": a.ID})
	}
	for _, d := range later.Devices {
		s.devices = append(s.devices, d)
		s.registryEvent("device_registry_updated", map[string]any{"action": "create", "device_id": d.ID})
	}
	for _, e := range later.Entities {
		s.entities = append(s.entities, e)
		s.registryEvent("entity_registry_updated", map[string]any{"action": "create", "entity_id": e.EntityID})
	}
	adds := map[string]hasource.State{}
	for _, st := range later.States {
		st = normalize(st)
		s.states[st.EntityID] = st
		adds[st.EntityID] = st
	}
	s.tick++
	s.notifyStates(adds, nil)
}

// DropStates removes the states of the given entities, as if the integration
// had not loaded them, and notifies subscribers.
func (s *Server) DropStates(entityIDs []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var removes []string
	for _, id := range entityIDs {
		if _, ok := s.states[id]; ok {
			delete(s.states, id)
			removes = append(removes, id)
		}
	}
	s.notifyStates(nil, removes)
}

// Restart closes every connection with close code 1000 and answers HTTP 502
// for d.
func (s *Server) Restart(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restartUntil = time.Now().Add(d)
	s.notes = map[string]notification{}
	closeMsg := websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")
	for c := range s.clients {
		_ = c.ws.WriteControl(websocket.CloseMessage, closeMsg, time.Now().Add(time.Second))
		c.stop()
		// Closing the socket at once can reset the connection while the close
		// frame is still on its way, and the client then sees 1006 instead of
		// 1000. The client answers the frame, the connection ends by itself,
		// the timer only catches a client that never reads.
		ws := c.ws
		time.AfterFunc(500*time.Millisecond, func() { ws.Close() })
	}
}

// Events returns the events fired with fire_event, in order.
func (s *Server) Events() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Event(nil), s.events...)
}

// DenyEvents makes fire_event answer "unauthorized" while on is true.
func (s *Server) DenyEvents(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.denyEvents = on
}

// Dismiss removes a persistent notification, as a user does in Home Assistant,
// and tells the subscribers. An unknown id does nothing.
func (s *Server) Dismiss(notificationID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.notes[notificationID]
	if !ok {
		return
	}
	delete(s.notes, notificationID)
	s.notifyNotes("removed", map[string]notification{notificationID: n})
}

// Calls returns the recorded service calls in order.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

// Subscribed returns the entity_ids of the last subscribe_entities request,
// sorted.
func (s *Server) Subscribed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.subscribed...)
}

// SetHistory replaces the recorded states of an entity. The samples are kept
// sorted by time.
func (s *Server) SetHistory(entityID string, samples []Sample) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := append([]Sample(nil), samples...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].At.Before(cp[j].At) })
	s.histories[entityID] = cp
}

// SetStatistics replaces the statistics rows of an entity for one period
// ("5minute" or "hour"). The rows are kept sorted by start time.
func (s *Server) SetStatistics(id, period string, rows []StatRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := append([]StatRow(nil), rows...)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].Start.Before(cp[j].Start) })
	s.statistics[statKey{id, period}] = cp
}

// SetEnergyPrefs sets the answer of energy/get_prefs. Without it the command
// fails with not_found.
func (s *Server) SetEnergyPrefs(raw json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prefs = append(json.RawMessage(nil), raw...)
}

// Requests returns how often the command of type typ has been received.
func (s *Server) Requests(typ string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[typ]
}

// failure answers a command with success false. Must be called with Server.mu held.
func (s *Server) failure(c *client, id int, code, message string) {
	s.sendTo(c, map[string]any{
		"id":      id,
		"type":    "result",
		"success": false,
		"error":   map[string]any{"code": code, "message": message},
	})
}

// window parses start_time and end_time. It answers invalid_format and
// returns false when one of them is not an RFC 3339 time.
func (s *Server) window(c *client, cmd command) (from, to time.Time, ok bool) {
	from, errFrom := time.Parse(time.RFC3339Nano, cmd.StartTime)
	to, errTo := time.Parse(time.RFC3339Nano, cmd.EndTime)
	if errFrom != nil || errTo != nil {
		s.failure(c, cmd.ID, "invalid_format", "start_time and end_time must be RFC 3339 times.")
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func historyRow(state string, at time.Time) map[string]any {
	sec := float64(at.UnixNano()) / 1e9
	return map[string]any{"s": state, "lu": sec, "lc": sec}
}

// historyDuringPeriod answers history/history_during_period for [start, end).
// When an earlier sample exists, the state valid at start comes first and
// carries the start time, unless a sample already sits exactly at start.
// Must be called with Server.mu held.
func (s *Server) historyDuringPeriod(c *client, cmd command) {
	from, to, ok := s.window(c, cmd)
	if !ok {
		return
	}
	out := map[string][]map[string]any{}
	for _, id := range cmd.EntityIDs {
		var before *Sample
		var inWindow []Sample
		for i, sm := range s.histories[id] {
			if sm.At.Before(from) {
				before = &s.histories[id][i]
				continue
			}
			if !sm.At.Before(to) {
				break
			}
			inWindow = append(inWindow, sm)
		}
		var rows []map[string]any
		if before != nil && (len(inWindow) == 0 || !inWindow[0].At.Equal(from)) {
			rows = append(rows, historyRow(before.State, from))
		}
		for _, sm := range inWindow {
			rows = append(rows, historyRow(sm.State, sm.At))
		}
		if len(rows) > 0 {
			out[id] = rows
		}
	}
	s.result(c, cmd.ID, out)
}

// periodWidth returns the length of one statistics period.
func periodWidth(period string) (time.Duration, bool) {
	switch period {
	case "5minute":
		return 5 * time.Minute, true
	case "hour":
		return time.Hour, true
	}
	return 0, false
}

// statisticsDuringPeriod answers recorder/statistics_during_period for the
// rows that start within [start, end). An empty types list returns all types.
// Must be called with Server.mu held.
func (s *Server) statisticsDuringPeriod(c *client, cmd command) {
	from, to, ok := s.window(c, cmd)
	if !ok {
		return
	}
	width, ok := periodWidth(cmd.Period)
	if !ok {
		s.failure(c, cmd.ID, "invalid_format", "Unsupported period.")
		return
	}
	wanted := map[string]bool{}
	for _, typ := range cmd.Types {
		wanted[typ] = true
	}
	keep := func(typ string) bool { return len(wanted) == 0 || wanted[typ] }

	out := map[string][]map[string]any{}
	for _, id := range cmd.StatisticIDs {
		var rows []map[string]any
		for _, r := range s.statistics[statKey{id, cmd.Period}] {
			if r.Start.Before(from) || !r.Start.Before(to) {
				continue
			}
			row := map[string]any{
				"start": r.Start.UnixMilli(),
				"end":   r.Start.Add(width).UnixMilli(),
			}
			for typ, v := range map[string]*float64{"mean": r.Mean, "min": r.Min, "max": r.Max, "change": r.Change} {
				if v != nil && keep(typ) {
					row[typ] = *v
				}
			}
			rows = append(rows, row)
		}
		if len(rows) > 0 {
			out[id] = rows
		}
	}
	s.result(c, cmd.ID, out)
}
