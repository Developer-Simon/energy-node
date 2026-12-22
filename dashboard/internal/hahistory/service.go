package hahistory

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

const (
	offerLabel          = "Home Assistant"
	maxRowsPerDeliver   = 500
	maxRowsPerRequest   = 20000
	defaultRetryDelay   = 2 * time.Second
	maxRetryDelay       = 60 * time.Second
	defaultOfferEvery   = 5 * time.Minute
	recentAfterFullHour = 5 * time.Minute
)

// Options configures the Home Assistant history peer.
type Options struct {
	URL, Token string
	Devices    func() []registry.DeviceView
	Resolver   *energy.Resolver
	EntityID   func(uniqueID string) (string, bool)
	Ready      func() bool // hasource verbunden und Register gelesen
	Store      HourStore
	Now        func() time.Time
	Logf       func(string, ...any)
	RetryDelay time.Duration // 2 s
	OfferEvery time.Duration // 5 min
}

// Service is the Home Assistant peer of the history exchange. It keeps its own
// connection to Home Assistant, offers the coverage of its history to browsers
// and learning functions, answers their requests and fills the energy hours.
type Service struct {
	opts   Options
	filler *Filler
	cov    *coverage

	mu       sync.Mutex
	exchange historyexchange.Exchange
}

// New returns a Service that does not connect before Run.
func New(o Options) *Service {
	if o.RetryDelay <= 0 {
		o.RetryDelay = defaultRetryDelay
	}
	if o.OfferEvery <= 0 {
		o.OfferEvery = defaultOfferEvery
	}
	if o.Now == nil {
		o.Now = func() time.Time { return time.Now().UTC() }
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	return &Service{opts: o, filler: NewFiller(o.Store, o.Now), cov: newCoverage(o.Now)}
}

// Attach sets the exchange the service joins. Run waits for it.
func (s *Service) Attach(ex historyexchange.Exchange) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exchange = ex
}

func (s *Service) attached() historyexchange.Exchange {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exchange
}

// Status reports the connection and the refill of the Home Assistant source.
func (s *Service) Status() energystats.SyncStatus {
	return s.filler.Status()
}

// Run connects to Home Assistant and serves the exchange until ctx ends. It
// blocks. A dropped connection is left and dialled again, a dropped exchange
// membership only rejoins.
func (s *Service) Run(ctx context.Context) {
	backoff := s.opts.RetryDelay
	for {
		ex, ok := s.waitReady(ctx)
		if !ok {
			return
		}
		conn, err := hasource.Dial(ctx, s.opts.URL, s.opts.Token)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.opts.Logf("hahistory: verbinden: %v", err)
			if sleep(ctx, backoff) != nil {
				return
			}
			backoff = minDuration(backoff*2, maxRetryDelay)
			continue
		}
		backoff = s.opts.RetryDelay
		s.serve(ctx, conn, ex)
		if ctx.Err() != nil {
			return
		}
		if sleep(ctx, s.opts.RetryDelay) != nil {
			return
		}
	}
}

// waitReady waits until an exchange is attached and the source is ready.
func (s *Service) waitReady(ctx context.Context) (historyexchange.Exchange, bool) {
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		if ex := s.attached(); ex != nil && (s.opts.Ready == nil || s.opts.Ready()) {
			return ex, true
		}
		if sleep(ctx, s.opts.RetryDelay) != nil {
			return nil, false
		}
	}
}

// serve runs the sessions over one connection until it ends.
func (s *Service) serve(ctx context.Context, conn *hasource.Conn, ex historyexchange.Exchange) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-conn.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	defer func() {
		s.filler.SetConnected(false)
		_ = conn.Close()
		s.opts.Logf("hahistory: Verbindung beendet: %v", conn.Err())
	}()

	client := NewClient(conn)
	// Assignments may have changed while disconnected, so the coverage of the
	// last connection is stale.
	s.cov.Reset()
	s.filler.SetConnected(true)
	for ctx.Err() == nil {
		id, in, leave := ex.Join()
		s.newSession(client, ex, id).run(ctx, in)
		leave()
	}
}

// buildView returns the energy model as it stands now.
func (s *Service) buildView() View {
	var devices []registry.DeviceView
	if s.opts.Devices != nil {
		devices = s.opts.Devices()
	}
	return NewView(devices, s.opts.Resolver, s.opts.EntityID)
}

// session is one membership in the exchange. Its reader goroutine drains the
// channel into queue, the worker offers and answers, the filler backfills and
// refills the hours.
type session struct {
	s      *Service
	client Client
	ex     historyexchange.Exchange
	id     string

	// The fields below are used by the worker goroutine only.
	reader   *reader
	fp       string
	browsers historyexchange.Coverage
	learn    historyexchange.Coverage
	cached   bool
	series   []historyexchange.Series // announced at the last offer

	// restart asks the filler to run the backfill again with a new view.
	restart chan struct{}

	viewMu sync.Mutex
	view   View // read by the filler
}

func (s *Service) newSession(client Client, ex historyexchange.Exchange, id string) *session {
	v := s.buildView()
	return &session{
		s:       s,
		client:  client,
		ex:      ex,
		id:      id,
		reader:  newReader(client, v, s.opts.EntityID, s.opts.Now),
		fp:      v.Fingerprint(),
		restart: make(chan struct{}, 1),
		view:    v,
	}
}

// queue is an unbounded list of messages. The reader never blocks on the
// worker, so the exchange never drops this peer for being slow.
type queue struct {
	mu     sync.Mutex
	items  []historyexchange.Message
	notify chan struct{}
}

func newQueue() *queue {
	return &queue{notify: make(chan struct{}, 1)}
}

func (q *queue) push(msg historyexchange.Message) {
	q.mu.Lock()
	q.items = append(q.items, msg)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *queue) pop() (historyexchange.Message, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return historyexchange.Message{}, false
	}
	msg := q.items[0]
	q.items[0] = historyexchange.Message{}
	q.items = q.items[1:]
	return msg, true
}

// run blocks until ctx ends, the channel closes, or a goroutine fails.
func (x *session) run(ctx context.Context, in <-chan historyexchange.Message) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	q := newQueue()
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		defer cancel()
		x.read(ctx, in, q)
	}()
	go func() {
		defer wg.Done()
		defer cancel()
		x.work(ctx, q)
	}()
	go func() {
		defer wg.Done()
		x.fill(ctx)
	}()
	wg.Wait()
}

// read moves the messages of the channel into the queue until it closes.
func (x *session) read(ctx context.Context, in <-chan historyexchange.Message, q *queue) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, open := <-in:
			if !open {
				return
			}
			q.push(msg)
		}
	}
}

// work offers the coverage and answers the requests in arrival order.
func (x *session) work(ctx context.Context, q *queue) {
	x.offer(ctx)
	ticker := time.NewTicker(x.s.opts.OfferEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			x.offer(ctx)
		case <-q.notify:
			for {
				msg, ok := q.pop()
				if !ok {
					break
				}
				if ctx.Err() != nil {
					return
				}
				x.handle(ctx, msg)
			}
		}
	}
}

func (x *session) handle(ctx context.Context, msg historyexchange.Message) {
	switch msg.Event {
	case "peer-joined":
		// A new browser gets the cached offer, unless the devices or the
		// announced series changed since, then it would wait for the ticker.
		if x.cached && x.s.buildView().Fingerprint() == x.fp && slices.Equal(x.ex.Series(), x.series) {
			x.ex.Offer(x.id, offerLabel, x.browsers, x.learn)
		} else {
			x.offer(ctx)
		}
	case "request":
		x.answer(ctx, msg.Data)
	}
}

// offer rebuilds the view, refreshes the coverage and announces it. A changed
// fingerprint discards the coverage and restarts the backfill.
func (x *session) offer(ctx context.Context) {
	v := x.s.buildView()
	x.setView(v)
	x.reader.view = v
	if fp := v.Fingerprint(); fp != x.fp {
		x.fp = fp
		x.reader.dropRoles()
		x.s.cov.Reset()
		x.cached = false
		select {
		case x.restart <- struct{}{}:
		default:
		}
	}
	series := x.ex.Series()
	browsers, learn, err := x.s.cov.Refresh(ctx, x.reader, series)
	if err != nil {
		if ctx.Err() == nil {
			x.s.opts.Logf("hahistory: Deckung: %v", err)
		}
		return
	}
	x.browsers, x.learn, x.cached, x.series = browsers, learn, true, series
	x.ex.Offer(x.id, offerLabel, browsers, learn)
}

// answer serves one request. An unknown series, tier 1h or a failed read
// ends with an empty final delivery.
func (x *session) answer(ctx context.Context, data json.RawMessage) {
	var req struct {
		Peer   string     `json:"peer"`
		ReqID  string     `json:"req_id"`
		Tier   string     `json:"tier"`
		Series string     `json:"series"`
		Ranges [][2]int64 `json:"ranges"`
	}
	if err := json.Unmarshal(data, &req); err != nil || req.Peer == "" {
		return
	}
	learn := req.Peer == historyexchange.LearnPeerID
	rows, err := x.rows(ctx, req.Series, req.Tier, req.Ranges, learn)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		x.s.opts.Logf("hahistory: Nachfrage: %v", err)
		rows = nil
	}
	x.deliver(req.Peer, req.ReqID, req.Tier, rows)
}

// rows reads the ranges of one request, at most maxRowsPerRequest rows.
func (x *session) rows(ctx context.Context, series, tier string, ranges [][2]int64, learn bool) ([]historyexchange.Row, error) {
	var out []historyexchange.Row
	for _, span := range ranges {
		if len(out) >= maxRowsPerRequest {
			break
		}
		part, err := x.reader.Rows(ctx, series, tier, time.UnixMilli(span[0]).UTC(), time.UnixMilli(span[1]).UTC(), learn)
		if err != nil {
			return nil, err
		}
		if room := maxRowsPerRequest - len(out); len(part) > room {
			part = part[:room]
		}
		out = append(out, part...)
	}
	return out, nil
}

// deliver sends rows in deliveries of at most maxRowsPerDeliver. The last one
// is final. An empty answer is a single empty final delivery.
func (x *session) deliver(to, reqID, tier string, rows []historyexchange.Row) {
	if len(rows) == 0 {
		x.ex.Deliver(x.id, to, reqID, tier, 0, []historyexchange.Row{}, true)
		return
	}
	seq := 0
	for start := 0; start < len(rows); start += maxRowsPerDeliver {
		end := min(start+maxRowsPerDeliver, len(rows))
		if !x.ex.Deliver(x.id, to, reqID, tier, seq, rows[start:end], end == len(rows)) {
			return
		}
		seq++
	}
}

// fill runs the backfill, then the recent refill after every full hour.
func (x *session) fill(ctx context.Context) {
	backfill := true
	backoff := x.s.opts.RetryDelay
	for {
		if backfill {
			restarted, err := x.runRestartable(ctx, func(c context.Context) error {
				return x.s.filler.Backfill(c, x.client, x.getView())
			})
			if ctx.Err() != nil {
				return
			}
			if restarted {
				continue
			}
			if err != nil {
				x.s.opts.Logf("hahistory: Rückfüllen: %v", err)
				if sleep(ctx, backoff) != nil {
					return
				}
				backoff = minDuration(backoff*2, maxRetryDelay)
				continue
			}
			backfill = false
			backoff = x.s.opts.RetryDelay
		}
		timer := time.NewTimer(recentDelay(x.s.opts.Now()))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-x.restart:
			timer.Stop()
			backfill = true
		case <-timer.C:
			err := x.s.filler.Recent(ctx, x.client, x.getView())
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				x.s.opts.Logf("hahistory: Nachfüllen: %v", err)
			}
		}
	}
}

// runRestartable runs fn and cancels it when a restart is requested. restarted
// is true in that case.
func (x *session) runRestartable(ctx context.Context, fn func(context.Context) error) (bool, error) {
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var hit atomic.Bool
	watcherDone := make(chan struct{})
	go func() {
		defer close(watcherDone)
		select {
		case <-x.restart:
			hit.Store(true)
			cancel()
		case <-bctx.Done():
		}
	}()
	err := fn(bctx)
	cancel()
	<-watcherDone
	return hit.Load(), err
}

func (x *session) setView(v View) {
	x.viewMu.Lock()
	defer x.viewMu.Unlock()
	x.view = v
}

func (x *session) getView() View {
	x.viewMu.Lock()
	defer x.viewMu.Unlock()
	return x.view
}

// recentDelay is the time until 5 minutes after the next full hour.
func recentDelay(now time.Time) time.Duration {
	next := now.UTC().Truncate(time.Hour).Add(recentAfterFullHour)
	if !now.Before(next) {
		next = next.Add(time.Hour)
	}
	return next.Sub(now)
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
