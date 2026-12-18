package mqttclient

import "strings"

// Publisher is what the router and both clients offer for sending.
type Publisher interface {
	Publish(topic, payload string) error
	PublishRetained(topic, payload string) error
}

// Router sends an address with Prefix to Source and every other address to
// Exchange. With Prefix "" everything goes to Exchange. The topic is passed
// through unchanged; the clients strip the prefix themselves.
type Router struct {
	Source   Publisher
	Exchange Publisher
	Prefix   string
}

// Publish sends a non-retained message to the connection that owns topic.
func (r Router) Publish(topic, payload string) error {
	return r.pick(topic).Publish(topic, payload)
}

// PublishRetained sends a retained message to the connection that owns topic.
func (r Router) PublishRetained(topic, payload string) error {
	return r.pick(topic).PublishRetained(topic, payload)
}

func (r Router) pick(topic string) Publisher {
	if r.Prefix != "" && strings.HasPrefix(topic, r.Prefix) {
		return r.Source
	}
	return r.Exchange
}
