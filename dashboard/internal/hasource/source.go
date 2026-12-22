package hasource

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// Errors returned by Publish and Apply.
var (
	ErrNotConnected = errors.New("hasource: Home Assistant is not connected")
	ErrNotTaken     = errors.New("hasource: entity is not taken")
	ErrUnknownTopic = errors.New("hasource: unknown address")
)

const (
	defaultRetryDelay  = 2 * time.Second
	defaultResyncDelay = 2 * time.Second
	// authRetryDelay spaces out retries after a rejected token, so a wrong
	// token does not hammer Home Assistant.
	authRetryDelay = 30 * time.Second
	// requestTimeout bounds one registry read or subscription request.
	requestTimeout = 30 * time.Second
	// callTimeout bounds one service call.
	callTimeout = 10 * time.Second
)

// Options configures a Source.
type Options struct {
	URL, Token  string
	Registry    *registry.Registry
	Selection   *haselect.Store
	Logf        func(string, ...any)
	Now         func() time.Time
	RetryDelay  time.Duration // 2 s
	ResyncDelay time.Duration // 2 s
}

// Status describes the Home Assistant connection for the settings page.
type Status struct {
	Connected  bool      `json:"connected"`
	Restarting bool      `json:"restarting"`
	Since      time.Time `json:"since"` // verbunden seit oder getrennt seit
	LastError  string    `json:"last_error,omitempty"`
}

// Source reads the Home Assistant entities the user has taken over into the
// registry and forwards commands back to Home Assistant.
//
// One goroutine (started by Start) owns the connection and everything that
// belongs to a single session. Subscription handlers run on the connection's
// read goroutine and only queue events. Other goroutines reach the Source
// through Publish, Status, Summary, Catalog, Apply and Resync. mu guards every
// field below. It is never held while calling an observer or the network.
type Source struct {
	opts   Options
	resync chan struct{} // buffered 1, Resync signals without blocking

	mu        sync.Mutex
	started   bool
	status    Status
	conn      *Conn
	snap      Snapshot
	stateObs  func([]registry.StateChange)
	discObs   func(registry.Discovery)
	selObs    func([]string)
	sessObs   func(*Conn)
	taken     []string          // entity_ids of the last reconcile, sorted
	entityIDs map[string]string // registry ID -> entity_id of the registered entities
	hasTaken  bool              // false until the first reconcile
}

// New creates a Source. Nothing is connected until Start.
func New(o Options) *Source {
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.RetryDelay <= 0 {
		o.RetryDelay = defaultRetryDelay
	}
	if o.ResyncDelay <= 0 {
		o.ResyncDelay = defaultResyncDelay
	}
	return &Source{
		opts:      o,
		resync:    make(chan struct{}, 1),
		snap:      Snapshot{States: map[string]State{}},
		entityIDs: map[string]string{},
	}
}

// Start launches the connection goroutine. It returns at once. The goroutine
// ends when ctx ends and closes the connection.
func (s *Source) Start(ctx context.Context) {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()
	go s.run(ctx)
}

// SetStateObserver registers the callback for changed registry values. It
// runs on the source goroutine and must not block.
func (s *Source) SetStateObserver(observer func([]registry.StateChange)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stateObs = observer
}

// SetDiscoveryObserver registers the callback for every registered entity. It
// runs on the source goroutine and must not block.
func (s *Source) SetDiscoveryObserver(observer func(registry.Discovery)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.discObs = observer
}

// SetSelectionObserver registers the callback for the entity_ids the source
// takes from Home Assistant. It runs on the source goroutine after a reconcile
// that changed the sorted list, and must not block.
func (s *Source) SetSelectionObserver(observer func([]string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selObs = observer
}

// SetSessionObserver registers the callback for every new connection, after
// its first reconcile. It runs on the source goroutine and must not block.
func (s *Source) SetSessionObserver(observer func(*Conn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessObs = observer
}

// TakenEntityIDs returns the entity_ids of the last reconcile, sorted, waiting
// ones included. It reports false before the first reconcile.
func (s *Source) TakenEntityIDs() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasTaken {
		return nil, false
	}
	return append([]string(nil), s.taken...), true
}

// Publish sends a command for topic, which must be Prefix + entity_id + "/set".
func (s *Source) Publish(topic, payload string) error {
	entityID, ok := entityFromCommandTopic(topic)
	if !ok {
		return ErrUnknownTopic
	}
	if !s.isTaken(entityID) {
		return ErrNotTaken
	}
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil || conn.Err() != nil {
		return ErrNotConnected
	}
	domain, service, data, err := ServiceCall(entityID, payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return conn.Call(ctx, map[string]any{
		"type":         "call_service",
		"domain":       domain,
		"service":      service,
		"target":       map[string]any{"entity_id": entityID},
		"service_data": data,
	}, nil)
}

// PublishRetained is Publish. Commands are never retained.
func (s *Source) PublishRetained(topic, payload string) error {
	return s.Publish(topic, payload)
}

// Status returns the current connection state.
func (s *Source) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Catalog returns the device list. While connected it first reads the
// registries and states again. While disconnected it uses the last state.
func (s *Source) Catalog(ctx context.Context) (Catalog, error) {
	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn != nil && conn.Err() == nil {
		if err := s.readAll(ctx, conn); err != nil && conn.Err() == nil {
			return Catalog{}, err
		}
	}
	return BuildCatalog(s.snapshotCopy(), s.opts.Selection), nil
}

// Summary counts the catalog from the last known state, without network.
func (s *Source) Summary() Summary {
	return Summarize(BuildCatalog(s.snapshotCopy(), s.opts.Selection))
}

// Apply stores the user's device choices and schedules a resync.
func (s *Source) Apply(changes map[string]haselect.Decision) error {
	if err := s.opts.Selection.Apply(changes, s.opts.Now()); err != nil {
		return err
	}
	s.Resync()
	return nil
}

// Resync asks the source goroutine to read the registries again after a quiet
// period. It never blocks.
func (s *Source) Resync() {
	select {
	case s.resync <- struct{}{}:
	default:
	}
}

// run keeps one connection alive until ctx ends.
func (s *Source) run(ctx context.Context) {
	everConnected := false
	staleMarked := false
	defer func() {
		s.setDisconnected(ctx.Err(), false)
	}()
	for ctx.Err() == nil {
		conn, err := Dial(ctx, s.opts.URL, s.opts.Token)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			var restarting *RestartingError
			s.setDisconnected(err, everConnected || errors.As(err, &restarting))
			if !staleMarked {
				s.markStale()
				staleMarked = true
			}
			delay := s.opts.RetryDelay
			if errors.Is(err, ErrAuth) {
				s.opts.Logf("hasource: %v, retrying in %s", err, authRetryDelay)
				delay = authRetryDelay
			}
			if !wait(ctx, delay) {
				return
			}
			continue
		}
		everConnected = true
		staleMarked = false
		err = s.serve(ctx, conn)
		_ = conn.Close()
		if ctx.Err() != nil {
			return
		}
		s.opts.Logf("hasource: connection ended: %v", err)
		s.setDisconnected(err, true)
		if !staleMarked {
			s.markStale()
			staleMarked = true
		}
		if !wait(ctx, s.opts.RetryDelay) {
			return
		}
	}
}

// session holds what the source goroutine knows about one connection. Only
// the source goroutine touches it, except queue, which the read goroutine
// feeds.
type session struct {
	conn     *Conn
	queue    *eventQueue
	ready    map[string]bool // entity_ids registered from the last reconcile
	wanted   map[string]bool // entity_ids that are ready or waiting
	stateSub int             // subscribe_entities id, 0 for none
	stateIDs []string        // entity_ids of stateSub, sorted
}

// serve runs one connection until it ends or ctx ends. It returns the reason.
func (s *Source) serve(ctx context.Context, conn *Conn) error {
	sess := &session{
		conn:   conn,
		queue:  newEventQueue(),
		ready:  map[string]bool{},
		wanted: map[string]bool{},
	}
	// A resync requested before this connection is covered by the reads below.
	select {
	case <-s.resync:
	default:
	}
	s.setConn(conn)
	defer s.clearConn(conn)

	if err := s.subscribeRegistry(ctx, sess); err != nil {
		return err
	}
	if err := s.readAll(ctx, conn); err != nil {
		return err
	}
	if err := s.reconcile(ctx, sess); err != nil {
		return err
	}
	s.setConnected()
	s.notifySession(conn)

	var timer *time.Timer
	var timerC <-chan time.Time
	arm := func() {
		if timer == nil {
			timer = time.NewTimer(s.opts.ResyncDelay)
		} else {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(s.opts.ResyncDelay)
		}
		timerC = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-conn.Done():
			return conn.Err()
		case <-sess.queue.notify:
			for _, ev := range sess.queue.drain() {
				switch ev.kind {
				case kindRegistry:
					arm()
				case kindStates:
					if err := s.handleStates(ctx, sess, ev.raw); err != nil {
						return err
					}
				}
			}
		case <-s.resync:
			arm()
		case <-timerC:
			timerC = nil
			if err := s.readRegistries(ctx, conn); err != nil {
				return err
			}
			if err := s.reconcile(ctx, sess); err != nil {
				return err
			}
		}
	}
}

// subscribeRegistry listens for registry changes. The handlers only queue.
func (s *Source) subscribeRegistry(ctx context.Context, sess *session) error {
	for _, eventType := range []string{
		"area_registry_updated",
		"device_registry_updated",
		"entity_registry_updated",
	} {
		_, err := sess.conn.Subscribe(ctx, map[string]any{
			"type":       "subscribe_events",
			"event_type": eventType,
		}, func(json.RawMessage) {
			sess.queue.push(event{kind: kindRegistry})
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// readAll reads the registries and every current state.
func (s *Source) readAll(ctx context.Context, conn *Conn) error {
	snap, err := readSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.snap.Areas = snap.Areas
	s.snap.Devices = snap.Devices
	s.snap.Entities = snap.Entities
	s.snap.States = snap.States
	s.mu.Unlock()
	return nil
}

// readRegistries reads areas, devices and entities and keeps the states.
func (s *Source) readRegistries(ctx context.Context, conn *Conn) error {
	areas, devices, entities, err := readRegistryLists(ctx, conn)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.snap.Areas = areas
	s.snap.Devices = devices
	s.snap.Entities = entities
	s.mu.Unlock()
	return nil
}

func (s *Source) call(ctx context.Context, conn *Conn, typ string, out any) error {
	return callWithTimeout(ctx, conn, typ, out)
}

// reconcile brings the registry in line with the selection and the registries
// read last. It runs on the source goroutine.
func (s *Source) reconcile(ctx context.Context, sess *session) error {
	snap := s.snapshotCopy()
	ready, waiting := Wanted(snap, s.opts.Selection)
	now := s.opts.Now()

	sess.ready = make(map[string]bool, len(ready))
	sess.wanted = make(map[string]bool, len(ready)+len(waiting))
	keep := make(map[string]bool, len(ready)+len(waiting))
	var changes []registry.StateChange
	for _, d := range ready {
		entityID := d.Entity.ObjectID
		sess.ready[entityID] = true
		sess.wanted[entityID] = true
		keep[d.Entity.UniqueID] = true
		s.register(d)
		changes = append(changes, s.applyState(snap.States[entityID], now)...)
	}
	for _, e := range snap.Entities {
		if waiting[e.ID] {
			sess.wanted[e.EntityID] = true
			keep[Prefix+e.ID] = true
		}
	}
	s.removeUnwanted(keep)
	s.notifyState(changes)
	s.publishSelection(sess.wanted)
	return s.refreshStateSubscription(ctx, sess)
}

// publishSelection stores the sorted entity_ids of wanted and tells the
// selection observer when the list differs from the previous one.
func (s *Source) publishSelection(wanted map[string]bool) {
	ids := make([]string, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	s.mu.Lock()
	changed := !s.hasTaken || !sameStrings(ids, s.taken)
	s.taken, s.hasTaken = ids, true
	observer := s.selObs
	s.mu.Unlock()
	if changed && observer != nil {
		observer(append([]string(nil), ids...))
	}
}

// removeUnwanted removes every Home Assistant registry entity that is not in
// keep. A device without entities leaves the registry together with its last
// entity.
func (s *Source) removeUnwanted(keep map[string]bool) {
	for _, dev := range s.opts.Registry.Snapshot() {
		for _, e := range dev.Entities {
			if strings.HasPrefix(e.UniqueID, Prefix) && !keep[e.UniqueID] {
				s.opts.Registry.RemoveEntity(e.UniqueID)
			}
		}
	}
	s.mu.Lock()
	for uniqueID := range s.entityIDs {
		if !keep[uniqueID] {
			delete(s.entityIDs, uniqueID)
		}
	}
	s.mu.Unlock()
}

// EntityIDFor returns the entity_id behind a registry ID ("ha/<id>") as of the
// last registration. Entities that are not registered have no entity_id.
func (s *Source) EntityIDFor(uniqueID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entityID, ok := s.entityIDs[uniqueID]
	return entityID, ok
}

// register puts one entity into the registry and reports it to the discovery
// observer, as the MQTT client does for each discovery message.
func (s *Source) register(d registry.Discovery) {
	s.mu.Lock()
	s.entityIDs[d.Entity.UniqueID] = d.Entity.ObjectID
	observer := s.discObs
	s.mu.Unlock()
	s.opts.Registry.UpsertEntity(d)
	if observer != nil {
		observer(d)
	}
}

// refreshStateSubscription subscribes to the states of every entity that is
// ready or waiting. It resubscribes only when that list changed.
func (s *Source) refreshStateSubscription(ctx context.Context, sess *session) error {
	ids := make([]string, 0, len(sess.wanted))
	for id := range sess.wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if sess.stateSub != 0 && sameStrings(ids, sess.stateIDs) {
		return nil
	}
	if sess.stateSub != 0 {
		cctx, cancel := context.WithTimeout(ctx, requestTimeout)
		err := sess.conn.Unsubscribe(cctx, sess.stateSub)
		cancel()
		if err != nil {
			return err
		}
		sess.stateSub = 0
	}
	sess.stateIDs = ids
	if len(ids) == 0 {
		// An empty entity_ids list would mean every entity, so do not subscribe.
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	id, err := sess.conn.Subscribe(cctx, map[string]any{
		"type":       "subscribe_entities",
		"entity_ids": ids,
	}, func(raw json.RawMessage) {
		sess.queue.push(event{kind: kindStates, raw: raw})
	})
	if err != nil {
		return err
	}
	sess.stateSub = id
	return nil
}

// handleStates applies one subscribe_entities event. A waiting entity that
// gets its first state is registered through reconcile.
func (s *Source) handleStates(ctx context.Context, sess *session, raw json.RawMessage) error {
	s.mu.Lock()
	changed, removed, err := Merge(s.snap.States, raw)
	states := make(map[string]State, len(changed))
	for _, id := range changed {
		states[id] = s.snap.States[id]
	}
	s.mu.Unlock()
	if err != nil {
		s.opts.Logf("hasource: %v", err)
		return nil
	}

	now := s.opts.Now()
	var changes []registry.StateChange
	needReconcile := false
	for _, id := range changed {
		switch {
		case sess.ready[id]:
			changes = append(changes, s.applyState(states[id], now)...)
		case sess.wanted[id]:
			needReconcile = true
		}
	}
	for _, id := range removed {
		if sess.ready[id] {
			changes = append(changes, s.setAvailability(id, false, now)...)
		}
	}
	s.notifyState(changes)
	if needReconcile {
		return s.reconcile(ctx, sess)
	}
	return nil
}

// applyState writes availability and, when there is one, the value of st.
// Unavailable keeps the last value. It never writes a zero.
func (s *Source) applyState(st State, now time.Time) []registry.StateChange {
	value, available, hasValue := Payload(st)
	changes := s.setAvailability(st.EntityID, available, now)
	if hasValue {
		changes = append(changes, s.opts.Registry.UpdateTopic(Prefix+st.EntityID, []byte(value), false, now)...)
	}
	return changes
}

func (s *Source) setAvailability(entityID string, available bool, now time.Time) []registry.StateChange {
	payload := "online"
	if !available {
		payload = "offline"
	}
	return s.opts.Registry.UpdateTopic(Prefix+entityID+"/availability", []byte(payload), false, now)
}

func (s *Source) markStale() {
	s.notifyState(s.opts.Registry.MarkStale(Prefix))
}

func (s *Source) notifyState(changes []registry.StateChange) {
	if len(changes) == 0 {
		return
	}
	s.mu.Lock()
	observer := s.stateObs
	s.mu.Unlock()
	if observer != nil {
		observer(changes)
	}
}

// notifySession tells the session observer about a connection that is ready.
// It never holds mu while calling the observer.
func (s *Source) notifySession(conn *Conn) {
	s.mu.Lock()
	observer := s.sessObs
	s.mu.Unlock()
	if observer != nil {
		observer(conn)
	}
}

func (s *Source) setConn(conn *Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conn = conn
}

func (s *Source) clearConn(conn *Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == conn {
		s.conn = nil
	}
}

// setConnected marks the connection as usable. It runs after the first
// reconcile, so Connected means the registry is current.
func (s *Source) setConnected() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = Status{Connected: true, Since: s.opts.Now()}
}

func (s *Source) setDisconnected(err error, restarting bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Connected || s.status.Since.IsZero() {
		s.status.Since = s.opts.Now()
	}
	s.status.Connected = false
	s.status.Restarting = restarting
	s.status.LastError = ""
	if err != nil {
		s.status.LastError = err.Error()
	}
}

// snapshotCopy returns the last snapshot with its own states map, so the
// caller can read it without holding mu.
func (s *Source) snapshotCopy() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	states := make(map[string]State, len(s.snap.States))
	for id, st := range s.snap.States {
		states[id] = st
	}
	snap := s.snap
	snap.States = states
	return snap
}

// isTaken reports whether entityID is taken by the selection and has an entry
// in the registry. The selection is checked too, so a deselected entity stops
// receiving commands at once, without waiting for the resync. Waiting
// entities count, because they keep their registry entry.
func (s *Source) isTaken(entityID string) bool {
	s.mu.Lock()
	var entity Entity
	found := false
	for _, e := range s.snap.Entities {
		if e.EntityID == entityID {
			entity, found = e, true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return false
	}
	if !s.opts.Selection.Taken(DeviceKey(entity), entity.ID) {
		return false
	}
	_, ok := s.opts.Registry.DeviceIDForUnique(Prefix + entity.ID)
	return ok
}

// SelectionTopic carries the Home Assistant entity_ids the dashboard has taken.
const SelectionTopic = "outstation/energy_node/ha/selection"

// SelectionPayload encodes entityIDs sorted as {"entity_ids":[...]}. A nil
// list encodes as an empty list, never as null.
func SelectionPayload(entityIDs []string) []byte {
	ids := append(make([]string, 0, len(entityIDs)), entityIDs...)
	sort.Strings(ids)
	b, _ := json.Marshal(struct {
		EntityIDs []string `json:"entity_ids"`
	}{EntityIDs: ids})
	return b
}

// entityFromCommandTopic extracts entity_id from Prefix + entity_id + "/set".
func entityFromCommandTopic(topic string) (string, bool) {
	if !strings.HasPrefix(topic, Prefix) || !strings.HasSuffix(topic, "/set") {
		return "", false
	}
	entityID := strings.TrimSuffix(strings.TrimPrefix(topic, Prefix), "/set")
	if entityID == "" || strings.Contains(entityID, "/") {
		return "", false
	}
	return entityID, true
}

// wait sleeps for d and reports false when ctx ends first.
func wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// eventKind tells the source goroutine what a queued event is.
type eventKind int

const (
	kindRegistry eventKind = iota + 1
	kindStates
)

type event struct {
	kind eventKind
	raw  json.RawMessage
}

// eventQueue passes events from the read goroutine to the source goroutine.
// It never blocks the sender and never drops an event.
type eventQueue struct {
	mu     sync.Mutex
	items  []event
	notify chan struct{} // buffered 1
}

func newEventQueue() *eventQueue {
	return &eventQueue{notify: make(chan struct{}, 1)}
}

func (q *eventQueue) push(ev event) {
	q.mu.Lock()
	q.items = append(q.items, ev)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *eventQueue) drain() []event {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := q.items
	q.items = nil
	return items
}
