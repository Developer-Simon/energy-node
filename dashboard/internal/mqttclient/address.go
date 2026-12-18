package mqttclient

import (
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// SourcePrefix marks addresses that belong to a source connection (another
// MQTT broker whose devices the dashboard reads), so they never collide with
// the addresses of the own broker.
const SourcePrefix = "mqtt/"

// prefixDiscovery returns d with prefix in front of Device.ID, Entity.UniqueID,
// DiscoveryTopic, StateTopic, AvailabilityTopic, CommandTopic, every
// Availability[i].Topic and every other topic field of EntityInfo. Empty
// fields stay empty.
func prefixDiscovery(d registry.Discovery, prefix string) registry.Discovery {
	if prefix == "" {
		return d
	}
	p := func(s string) string {
		if s == "" {
			return ""
		}
		return prefix + s
	}
	d.Device.ID = p(d.Device.ID)
	d.Device.ViaDevice = p(d.Device.ViaDevice)
	d.Entity.UniqueID = p(d.Entity.UniqueID)
	d.Entity.StateTopic = p(d.Entity.StateTopic)
	d.Entity.AvailabilityTopic = p(d.Entity.AvailabilityTopic)
	d.Entity.CommandTopic = p(d.Entity.CommandTopic)
	d.DiscoveryTopic = p(d.DiscoveryTopic)
	if d.Entity.Availability != nil {
		avail := make([]registry.AvailabilityInfo, len(d.Entity.Availability))
		for i, a := range d.Entity.Availability {
			a.Topic = p(a.Topic)
			avail[i] = a
		}
		d.Entity.Availability = avail
	}
	return d
}

// toAddress returns the address under which a wire topic is known.
func toAddress(prefix, wireTopic string) string {
	return prefix + wireTopic
}

// toWire returns the topic as it is sent on the wire, without prefix. It
// reports false when address does not carry prefix.
func toWire(prefix, address string) (string, bool) {
	if !strings.HasPrefix(address, prefix) {
		return "", false
	}
	return strings.TrimPrefix(address, prefix), true
}
