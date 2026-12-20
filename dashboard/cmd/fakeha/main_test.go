package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
	"github.com/gorilla/websocket"
)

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
