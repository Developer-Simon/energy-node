package hasource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// ErrAuth is returned by Dial when Home Assistant rejects the access token.
var ErrAuth = errors.New("hasource: authentication rejected")

// errClosed is the connection error after Close.
var errClosed = errors.New("hasource: connection closed")

// maxMessage is the read limit per websocket message. The entity registry
// alone reached 1.65 MB in a test.
const maxMessage = 16 << 20

// writeTimeout bounds one websocket write so a stalled peer cannot block
// callers forever.
const writeTimeout = 10 * time.Second

// Keepalive timings. A ping goes out every pingInterval. Any pong or received
// message extends the read deadline by readTimeout, so a silently dropped
// network closes the connection. Variables so a test can shorten them.
var (
	pingInterval = 30 * time.Second
	readTimeout  = 60 * time.Second
)

// RestartingError is returned by Dial when Home Assistant answers the upgrade
// with HTTP 502, 503 or 504, which it does while it restarts.
type RestartingError struct{ Status int }

func (e *RestartingError) Error() string {
	return fmt.Sprintf("hasource: home assistant is restarting (HTTP %d)", e.Status)
}

// ResultError is a command result with success false.
type ResultError struct{ Code, Message string }

func (e *ResultError) Error() string {
	return fmt.Sprintf("hasource: %s: %s", e.Code, e.Message)
}

// Conn is an authenticated websocket connection to the Home Assistant API.
// Calls and subscriptions may be used from several goroutines at once.
type Conn struct {
	ws      *websocket.Conn
	writeMu sync.Mutex // serialises writes, gorilla allows one writer

	mu      sync.Mutex // guards nextID, pending, err
	nextID  int
	pending map[int]*pending
	err     error

	closeOnce sync.Once
	done      chan struct{}
}

// pending is a request waiting for its result. onEvent is set for
// subscriptions and stays registered until Unsubscribe. The fields below
// replied, ok and abandoned are guarded by Conn.mu.
type pending struct {
	res       chan reply
	onEvent   func(json.RawMessage)
	replied   bool // the result has arrived
	ok        bool // the result was a success
	abandoned bool // Subscribe gave up before the result arrived
}

type reply struct {
	result json.RawMessage
	err    error
}

// Dial opens a websocket to url and authenticates with token.
func Dial(ctx context.Context, url, token string) (*Conn, error) {
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, url, nil)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout) {
			return nil, &RestartingError{Status: resp.StatusCode}
		}
		return nil, fmt.Errorf("hasource: dial: %w", err)
	}
	ws.SetReadLimit(maxMessage)

	// Closing the socket on cancellation unblocks the handshake reads. The
	// stop call below ends the watch once the handshake is done.
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	err = authenticate(ws, token)
	if !stop() {
		err = errors.Join(err, ctx.Err())
	}
	if err != nil {
		_ = ws.Close()
		return nil, err
	}

	c := &Conn{
		ws:      ws,
		pending: map[int]*pending{},
		done:    make(chan struct{}),
	}
	_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(readTimeout))
	})
	go c.readLoop()
	go c.keepalive()
	return c, nil
}

func authenticate(ws *websocket.Conn, token string) error {
	var hello struct {
		Type string `json:"type"`
	}
	if err := ws.ReadJSON(&hello); err != nil {
		return fmt.Errorf("hasource: read greeting: %w", err)
	}
	if hello.Type != "auth_required" {
		return fmt.Errorf("hasource: unexpected greeting %q", hello.Type)
	}
	if err := ws.WriteJSON(map[string]any{"type": "auth", "access_token": token}); err != nil {
		return fmt.Errorf("hasource: send auth: %w", err)
	}
	var answer struct {
		Type string `json:"type"`
	}
	if err := ws.ReadJSON(&answer); err != nil {
		return fmt.Errorf("hasource: read auth answer: %w", err)
	}
	switch answer.Type {
	case "auth_ok":
		return nil
	case "auth_invalid":
		return ErrAuth
	default:
		return fmt.Errorf("hasource: unexpected auth answer %q", answer.Type)
	}
}

// Call sends msg, waits for its result and decodes the result into out. out
// may be nil. Call sets the id field of msg itself.
func (c *Conn) Call(ctx context.Context, msg map[string]any, out any) error {
	id, p, err := c.send(msg, nil)
	if err != nil {
		return err
	}
	raw, err := c.wait(ctx, id, p)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("hasource: decode result: %w", err)
	}
	return nil
}

// Subscribe sends msg as a subscription request and returns its id. handler
// receives every event of that subscription. It runs on the read goroutine,
// so it must not block and must not call Conn methods that wait for the
// server. Events that arrive right after the result are delivered.
func (c *Conn) Subscribe(ctx context.Context, msg map[string]any, handler func(event json.RawMessage)) (int, error) {
	id, p, err := c.send(msg, handler)
	if err != nil {
		return 0, err
	}
	select {
	case r := <-p.res:
		if r.err != nil {
			return 0, r.err
		}
		return id, nil
	case <-ctx.Done():
		c.abandon(id, p)
		return 0, ctx.Err()
	case <-c.done:
		c.forget(id)
		return 0, c.Err()
	}
}

// abandon gives up on a subscription whose context ended. Its handler is
// dropped. If the server confirms it later, or already has, it is
// unsubscribed again so it does not leak.
func (c *Conn) abandon(id int, p *pending) {
	c.mu.Lock()
	if !p.replied {
		p.abandoned = true
		p.onEvent = nil
		c.mu.Unlock()
		return
	}
	delete(c.pending, id)
	ok := p.ok
	c.mu.Unlock()
	if ok {
		c.unsubscribeLate(id)
	}
}

// unsubscribeLate asks the server to drop a subscription nobody waits for.
// It runs in its own goroutine and gives up after a short timeout.
func (c *Conn) unsubscribeLate(id int) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		_ = c.Call(ctx, map[string]any{"type": "unsubscribe_events", "subscription": id}, nil)
	}()
}

// Unsubscribe ends the subscription id. Its handler is removed before the
// request is sent, so no event reaches it after Unsubscribe is called.
func (c *Conn) Unsubscribe(ctx context.Context, id int) error {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
	return c.Call(ctx, map[string]any{"type": "unsubscribe_events", "subscription": id}, nil)
}

// Done is closed when the connection ends, for example on a restart or Close.
func (c *Conn) Done() <-chan struct{} {
	return c.done
}

// Err returns why the connection ended, or nil while it is open.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Close ends the connection. It is safe to call more than once.
func (c *Conn) Close() error {
	c.fail(errClosed)
	return c.ws.Close()
}

// send registers the request before writing it, so an event that follows the
// result, or comes before it, finds its handler.
func (c *Conn) send(msg map[string]any, onEvent func(json.RawMessage)) (int, *pending, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return 0, nil, err
	}
	c.nextID++
	id := c.nextID
	p := &pending{res: make(chan reply, 1), onEvent: onEvent}
	c.pending[id] = p
	c.mu.Unlock()

	out := make(map[string]any, len(msg)+1)
	for k, v := range msg {
		out[k] = v
	}
	out["id"] = id

	c.writeMu.Lock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	err := c.ws.WriteJSON(out)
	c.writeMu.Unlock()
	if err != nil {
		c.forget(id)
		c.fail(err)
		return 0, nil, fmt.Errorf("hasource: write: %w", err)
	}
	return id, p, nil
}

// wait returns when the result arrives, the context ends or the connection
// closes.
func (c *Conn) wait(ctx context.Context, id int, p *pending) (json.RawMessage, error) {
	select {
	case r := <-p.res:
		return r.result, r.err
	case <-ctx.Done():
		c.forget(id)
		return nil, ctx.Err()
	case <-c.done:
		c.forget(id)
		select {
		case r := <-p.res:
			return r.result, r.err
		default:
		}
		return nil, c.Err()
	}
}

func (c *Conn) forget(id int) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// fail records the first reason the connection ended and closes Done.
func (c *Conn) fail(err error) {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.err = err
		c.mu.Unlock()
		close(c.done)
	})
}

// keepalive pings the server until the connection ends. A failed ping ends the
// connection.
func (c *Conn) keepalive() {
	t := time.NewTicker(pingInterval)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				c.fail(err)
				_ = c.ws.Close()
				return
			}
		}
	}
}

func (c *Conn) readLoop() {
	for {
		var env struct {
			ID      int             `json:"id"`
			Type    string          `json:"type"`
			Success bool            `json:"success"`
			Result  json.RawMessage `json:"result"`
			Error   *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Event json.RawMessage `json:"event"`
		}
		if err := c.ws.ReadJSON(&env); err != nil {
			c.fail(err)
			_ = c.ws.Close()
			return
		}
		_ = c.ws.SetReadDeadline(time.Now().Add(readTimeout))
		switch env.Type {
		case "result":
			c.deliverResult(env.ID, env.Success, env.Result, env.Error)
		case "event":
			c.deliverEvent(env.ID, env.Event)
		}
	}
}

func (c *Conn) deliverResult(id int, success bool, result json.RawMessage, rerr *struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}) {
	c.mu.Lock()
	p := c.pending[id]
	orphan := false
	if p != nil {
		p.replied, p.ok = true, success
		// A plain call is finished with its result. A subscription stays until
		// Unsubscribe, unless its request failed or nobody waits for it.
		if p.onEvent == nil || !success {
			delete(c.pending, id)
		}
		orphan = p.abandoned && success
	}
	c.mu.Unlock()
	if orphan {
		c.unsubscribeLate(id)
	}
	if p == nil {
		return
	}

	var r reply
	if success {
		r.result = result
	} else {
		re := &ResultError{}
		if rerr != nil {
			re.Code, re.Message = rerr.Code, rerr.Message
		}
		r.err = re
	}
	select {
	case p.res <- r:
	default:
	}
}

func (c *Conn) deliverEvent(id int, event json.RawMessage) {
	c.mu.Lock()
	var handler func(json.RawMessage)
	if p := c.pending[id]; p != nil {
		handler = p.onEvent
	}
	c.mu.Unlock()
	if handler != nil {
		handler(event)
	}
}
