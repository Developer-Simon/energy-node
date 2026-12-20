package hasource

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// TestSilentConnectionCloses uses a server that completes the handshake and
// then never reads again, so it never answers a ping. The client must give up
// once the read deadline passes.
func TestSilentConnectionCloses(t *testing.T) {
	oldPing, oldRead := pingInterval, readTimeout
	pingInterval, readTimeout = 10*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { pingInterval, readTimeout = oldPing, oldRead })

	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		_ = ws.WriteJSON(map[string]any{"type": "auth_required"})
		var auth map[string]any
		_ = ws.ReadJSON(&auth)
		_ = ws.WriteJSON(map[string]any{"type": "auth_ok"})
		<-stop
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })

	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, url, "token")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	select {
	case <-c.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done not closed although the server stopped answering pings")
	}
	if c.Err() == nil {
		t.Fatal("Err() is nil after the silent connection closed")
	}
}
