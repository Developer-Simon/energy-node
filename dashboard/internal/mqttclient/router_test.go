package mqttclient

import (
	"reflect"
	"testing"
)

type fakePublisher struct {
	calls []string
}

func (f *fakePublisher) Publish(topic, payload string) error {
	f.calls = append(f.calls, "publish "+topic+" "+payload)
	return nil
}

func (f *fakePublisher) PublishRetained(topic, payload string) error {
	f.calls = append(f.calls, "retained "+topic+" "+payload)
	return nil
}

func TestRouterSendsByPrefix(t *testing.T) {
	t.Run("prefix goes to source, rest to exchange", func(t *testing.T) {
		source := &fakePublisher{}
		exchange := &fakePublisher{}
		r := Router{Source: source, Exchange: exchange, Prefix: "mqtt/"}

		if err := r.Publish("mqtt/a/set", "1"); err != nil {
			t.Fatalf("Publish: %v", err)
		}
		if err := r.Publish("outstation/x", "2"); err != nil {
			t.Fatalf("Publish: %v", err)
		}
		if err := r.PublishRetained("mqtt/a/state", "3"); err != nil {
			t.Fatalf("PublishRetained: %v", err)
		}
		if err := r.PublishRetained("outstation/y", "4"); err != nil {
			t.Fatalf("PublishRetained: %v", err)
		}

		wantSource := []string{"publish mqtt/a/set 1", "retained mqtt/a/state 3"}
		wantExchange := []string{"publish outstation/x 2", "retained outstation/y 4"}
		if !reflect.DeepEqual(source.calls, wantSource) {
			t.Errorf("source calls = %v, want %v", source.calls, wantSource)
		}
		if !reflect.DeepEqual(exchange.calls, wantExchange) {
			t.Errorf("exchange calls = %v, want %v", exchange.calls, wantExchange)
		}
	})

	t.Run("empty prefix sends everything to exchange", func(t *testing.T) {
		source := &fakePublisher{}
		exchange := &fakePublisher{}
		r := Router{Source: source, Exchange: exchange, Prefix: ""}

		_ = r.Publish("mqtt/a/set", "1")
		_ = r.PublishRetained("outstation/x", "2")

		if len(source.calls) != 0 {
			t.Errorf("source calls = %v, want none", source.calls)
		}
		if len(exchange.calls) != 2 {
			t.Errorf("exchange calls = %v, want 2", exchange.calls)
		}
	})
}
