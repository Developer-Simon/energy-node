package hasource_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
)

func testFixture() hafake.Fixture {
	return hafake.Fixture{
		Devices:  []hasource.Device{{ID: "dev1", Name: "Plug"}},
		Entities: []hasource.Entity{{ID: "reg-a", EntityID: "sensor.a", DeviceID: "dev1", Platform: "demo"}},
		States: []hasource.State{
			{EntityID: "sensor.a", State: "12", Attributes: map[string]any{"unit_of_measurement": "W"}},
		},
	}
}

func startFake(t *testing.T) (*hafake.Server, string) {
	t.Helper()
	fake := hafake.New(testFixture())
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return fake, "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dialFake(t *testing.T, url string) *hasource.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := hasource.Dial(ctx, url, hafake.Token)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func callCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestDialAuth(t *testing.T) {
	_, url := startFake(t)
	dialFake(t, url)

	ctx := callCtx(t)
	_, err := hasource.Dial(ctx, url, "wrong-token")
	if !errors.Is(err, hasource.ErrAuth) {
		t.Fatalf("Dial with wrong token: got %v, want ErrAuth", err)
	}
}

func TestDialDuringRestartReturnsRestartingError(t *testing.T) {
	fake, url := startFake(t)
	fake.Restart(time.Second)

	_, err := hasource.Dial(callCtx(t), url, hafake.Token)
	var re *hasource.RestartingError
	if !errors.As(err, &re) {
		t.Fatalf("Dial during restart: got %v, want RestartingError", err)
	}
	if re.Status != 502 {
		t.Fatalf("RestartingError.Status = %d, want 502", re.Status)
	}
}

func TestCallReturnsResult(t *testing.T) {
	_, url := startFake(t)
	c := dialFake(t, url)

	var devices []hasource.Device
	err := c.Call(callCtx(t), map[string]any{"type": "config/device_registry/list"}, &devices)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(devices) != 1 || devices[0].Name != "Plug" {
		t.Fatalf("devices = %+v, want one device named Plug", devices)
	}
}

func TestCallUnknownCommand(t *testing.T) {
	_, url := startFake(t)
	c := dialFake(t, url)

	err := c.Call(callCtx(t), map[string]any{"type": "no/such/command"}, nil)
	var re *hasource.ResultError
	if !errors.As(err, &re) {
		t.Fatalf("Call unknown command: got %v, want ResultError", err)
	}
	if re.Code != "unknown_command" {
		t.Fatalf("ResultError.Code = %q, want unknown_command", re.Code)
	}
}

func TestSubscribeReceivesEvents(t *testing.T) {
	fake, url := startFake(t)
	c := dialFake(t, url)

	events := make(chan json.RawMessage, 16)
	_, err := c.Subscribe(callCtx(t), map[string]any{"type": "subscribe_entities"}, func(ev json.RawMessage) {
		events <- ev
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	fake.SetState("sensor.a", "13", nil)

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if strings.Contains(string(ev), `"sensor.a"`) && strings.Contains(string(ev), `"c"`) {
				return
			}
		case <-deadline:
			t.Fatal("no change event for sensor.a received")
		}
	}
}

func TestUnsubscribeStopsEvents(t *testing.T) {
	fake, url := startFake(t)
	c := dialFake(t, url)

	events := make(chan json.RawMessage, 16)
	id, err := c.Subscribe(callCtx(t), map[string]any{"type": "subscribe_entities"}, func(ev json.RawMessage) {
		events <- ev
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	if err := c.Unsubscribe(callCtx(t), id); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	// Events sent before the unsubscribe result are already dispatched here.
	for len(events) > 0 {
		<-events
	}

	fake.SetState("sensor.a", "14", nil)

	select {
	case ev := <-events:
		t.Fatalf("event after Unsubscribe: %s", ev)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestDoneClosesOnRestart(t *testing.T) {
	fake, url := startFake(t)
	c := dialFake(t, url)

	fake.Restart(time.Second)

	select {
	case <-c.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("Done not closed after restart")
	}
	if c.Err() == nil {
		t.Fatal("Err() is nil after the connection closed")
	}
}

func TestCallAfterCloseFails(t *testing.T) {
	_, url := startFake(t)
	c := dialFake(t, url)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	errc := make(chan error, 1)
	go func() {
		errc <- c.Call(context.Background(), map[string]any{"type": "get_states"}, nil)
	}()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("Call after Close returned nil error")
		}
	case <-time.After(time.Second):
		t.Fatal("Call after Close did not return within 1 s")
	}
}
