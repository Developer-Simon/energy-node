package mqttclient

import (
	"context"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

const prefixDiscoveryTopic = "homeassistant/sensor/energy_node/pv_power/config"

// prefixDiscoveryPayload belongs to the energy_node device; its state topic is
// a wire topic of the source broker.
const prefixDiscoveryPayload = `{"name":"PV Power","unique_id":"energy_node_pv_power","state_topic":"outstation/energy_node/state","device":{"identifiers":["energy_node"],"name":"Energy Node"}}`

// recordPaho records every wire topic the client subscribes, unsubscribes and
// publishes. The subscribe worker runs in its own goroutine, so access is
// guarded.
type recordPaho struct {
	fakePaho
	mu     sync.Mutex
	subs   []string
	unsubs []string
	pubs   []string
}

func (p *recordPaho) Subscribe(topic string, _ byte, _ mqtt.MessageHandler) mqtt.Token {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.subs = append(p.subs, topic)
	return doneToken{}
}

func (p *recordPaho) Unsubscribe(topics ...string) mqtt.Token {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unsubs = append(p.unsubs, topics...)
	return doneToken{}
}

func (p *recordPaho) Publish(topic string, _ byte, _ bool, _ interface{}) mqtt.Token {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pubs = append(p.pubs, topic)
	return fakeToken{}
}

func (p *recordPaho) published() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.pubs...)
}

func (p *recordPaho) subscribed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.subs...)
}

func newPrefixClient(t *testing.T, prefix string) (*Client, *registry.Registry, *recordPaho) {
	t.Helper()
	reg := registry.New()
	client := NewWithContext(context.Background(), Config{AddressPrefix: prefix}, reg, log.New(io.Discard, "", 0))
	t.Cleanup(client.Close)
	broker := &recordPaho{fakePaho: fakePaho{connected: true}}
	client.paho = broker
	return client, reg, broker
}

func waitForSubscribe(t *testing.T, broker *recordPaho, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		for _, s := range broker.subscribed() {
			if s == want {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("subscribed to %v, want %q on the wire", broker.subscribed(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestClientWithPrefixRegistersPrefixedDevices(t *testing.T) {
	client, reg, broker := newPrefixClient(t, SourcePrefix)

	client.handleDiscovery(nil, fakeMessage{topic: prefixDiscoveryTopic, payload: []byte(prefixDiscoveryPayload)})

	if _, ok := reg.Get("mqtt/energy_node"); !ok {
		t.Fatal("device mqtt/energy_node not registered")
	}
	if _, ok := reg.Get("energy_node"); ok {
		t.Fatal("device registered without prefix")
	}
	// The broker gets the wire topic without prefix.
	waitForSubscribe(t, broker, "outstation/energy_node/state")

	client.handleState(nil, fakeMessage{topic: "outstation/energy_node/state", payload: []byte("42")})
	if value, ok := reg.StatePayload("mqtt/outstation/energy_node/state"); !ok || value != "42" {
		t.Fatalf("state under prefixed topic = (%q, %v), want (\"42\", true)", value, ok)
	}
}

func TestClientWithPrefixReportsAddressesToTheMessageObserver(t *testing.T) {
	client, _, _ := newPrefixClient(t, SourcePrefix)
	var seen []string
	client.SetMessageObserver(func(topic string, _ time.Time) { seen = append(seen, topic) })

	client.handleState(nil, fakeMessage{topic: "outstation/energy_node/state", payload: []byte("1")})

	if len(seen) != 1 || seen[0] != "mqtt/outstation/energy_node/state" {
		t.Fatalf("observer saw %v, want [mqtt/outstation/energy_node/state]", seen)
	}
}

func TestClientWithPrefixPublishesWireTopics(t *testing.T) {
	client, _, broker := newPrefixClient(t, SourcePrefix)

	if err := client.Publish("mqtt/shellies/x/set", "on"); err != nil {
		t.Fatalf("Publish with prefixed address: %v", err)
	}
	if err := client.PublishRetained("mqtt/shellies/x/set", "on"); err != nil {
		t.Fatalf("PublishRetained with prefixed address: %v", err)
	}
	if got := broker.published(); len(got) != 2 || got[0] != "shellies/x/set" || got[1] != "shellies/x/set" {
		t.Fatalf("published %v, want two wire topics shellies/x/set", got)
	}

	err := client.Publish("outstation/x", "on")
	if err == nil || !strings.Contains(err.Error(), `address "outstation/x" does not belong to this connection`) {
		t.Fatalf("Publish without prefix: err = %v", err)
	}
	if err := client.PublishRetained("outstation/x", "on"); err == nil {
		t.Fatal("PublishRetained without prefix: no error")
	}
	if got := broker.published(); len(got) != 2 {
		t.Fatalf("published %v after rejected addresses, want nothing new", got)
	}
}

func TestDeleteDeviceDiscoveryWithPrefixClearsWireTopics(t *testing.T) {
	client, _, broker := newPrefixClient(t, SourcePrefix)
	client.handleDiscovery(nil, fakeMessage{topic: prefixDiscoveryTopic, payload: []byte(prefixDiscoveryPayload)})

	if err := client.DeleteDeviceDiscovery("mqtt/energy_node"); err != nil {
		t.Fatalf("DeleteDeviceDiscovery: %v", err)
	}
	got := broker.published()
	if len(got) != 1 || got[0] != prefixDiscoveryTopic {
		t.Fatalf("published %v, want [%s] without prefix", got, prefixDiscoveryTopic)
	}
}

// fakeFilter is a DeviceFilter that remembers which device IDs were ignored.
type fakeFilter struct {
	ignored map[string]bool
}

func (f *fakeFilter) IsIgnored(deviceID string) bool { return f.ignored[deviceID] }
func (f *fakeFilter) Ignore(view registry.DeviceView) error {
	f.ignored[view.ID] = true
	return nil
}
func (f *fakeFilter) Unignore(deviceID string) error {
	delete(f.ignored, deviceID)
	return nil
}
func (f *fakeFilter) MarkPresent(registry.Discovery) error { return nil }
func (f *fakeFilter) MarkMissing(string) error             { return nil }
func (f *fakeFilter) DiscoveryTopics(string) []string      { return nil }

func TestIgnoredSourceDeviceKeepsItsPrefix(t *testing.T) {
	client, reg, _ := newPrefixClient(t, SourcePrefix)
	filter := &fakeFilter{ignored: map[string]bool{}}
	client.SetDeviceFilter(filter)

	client.handleDiscovery(nil, fakeMessage{topic: prefixDiscoveryTopic, payload: []byte(prefixDiscoveryPayload)})
	if err := client.IgnoreDevice("mqtt/energy_node"); err != nil {
		t.Fatalf("IgnoreDevice: %v", err)
	}
	if !filter.ignored["mqtt/energy_node"] || filter.ignored["energy_node"] {
		t.Fatalf("filter ignored %v, want only mqtt/energy_node", filter.ignored)
	}

	client.handleDiscovery(nil, fakeMessage{topic: prefixDiscoveryTopic, payload: []byte(prefixDiscoveryPayload)})
	if _, ok := reg.Get("mqtt/energy_node"); ok {
		t.Fatal("ignored source device was registered again")
	}
}
