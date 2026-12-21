// Package haswitch ordnet die MQTT-Geräte und -Entitäten des Dashboards den
// Geräten und Entitäten zu, die Home Assistant aus denselben Quellen anlegt.
// Die Zuordnung entscheidet, was beim Wechsel umgeschrieben werden kann und
// was nicht.
package haswitch

import (
	"sort"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
)

// Gründe, warum etwas nicht zugeordnet werden kann.
const (
	ReasonNotInHA     = "not_in_ha"
	ReasonDisabled    = "disabled_in_ha"
	ReasonNoDiscovery = "no_discovery"
	ReasonAmbiguous   = "ambiguous"
	ReasonDeselected  = "deselected"
)

// ownDevicePrefix kennt die Geräte des Dashboards selbst. Sie werden nie
// zugeordnet und zählen nicht mit.
const ownDevicePrefix = mqttclient.SourcePrefix + "energy_node"

// OldEntity is one MQTT entity of the dashboard before the switch. IDs carry
// the prefix mqtt/, addresses too.
type OldEntity struct {
	DeviceID, DeviceName, UniqueID, Name, Component string
	StateTopic, CommandTopic, AvailabilityTopic     string
	PayloadOn, PayloadOff                           string
	Options                                         []string
}

// Target is the Home Assistant entity an old entity maps onto. The fields
// hold raw Home Assistant values, without hasource.Prefix.
type Target struct{ RegistryID, EntityID, DeviceID, DeviceName, Name string }

// Missing is an old device that has no usable Home Assistant device.
type Missing struct{ DeviceID, Name, Reason string }

// Check summarises the mapping for the preview.
type Check struct {
	MQTTIntegration bool      `json:"mqtt_integration"`
	Found           int       `json:"found"` // Geräte
	Total           int       `json:"total"`
	Missing         []Missing `json:"missing"`
	PreviousKeys    []string  `json:"previous_keys"` // HA-Geräteschlüssel, die vorher per MQTT kamen
}

// entry is the mapping of one old entity. key is the selection key of the
// Home Assistant entity, used by Restrict.
type entry struct {
	old    OldEntity
	target Target
	key    string
	reason string
}

// device is the mapping of one old device.
type device struct {
	haID   string
	reason string
}

// link ties an old address to one role of an old entity.
type link struct{ uid, suffix string }

// Mapping is the result of Build. It is read-only once built.
type Mapping struct {
	entities map[string]entry  // by old unique ID
	devices  map[string]device // by old device ID
	topics   map[string][]link // by old address, all old entities
}

// Build maps the old MQTT entities and devices onto the Home Assistant
// snapshot. Old entities and devices of the dashboard itself are skipped.
func Build(old []OldEntity, snap hasource.Snapshot) (Mapping, Check) {
	devIndex := make(map[string]hasource.Device, len(snap.Devices))
	for _, d := range snap.Devices {
		devIndex[d.ID] = d
	}
	mqttDevices := map[string]hasource.Device{}
	for _, d := range snap.Devices {
		if hasource.IsOwnDevice(d, devIndex) {
			continue
		}
		for _, ident := range mqttIdentifiers(d) {
			if _, dup := mqttDevices[ident]; !dup {
				mqttDevices[ident] = d
			}
		}
	}
	mqttIntegration := false
	haEntities := map[string]hasource.Entity{}
	for _, e := range snap.Entities {
		if e.Platform == "mqtt" {
			mqttIntegration = true
		}
		if e.Platform != "mqtt" {
			continue
		}
		if e.DeviceID != "" {
			if dev, ok := devIndex[e.DeviceID]; ok && hasource.IsOwnDevice(dev, devIndex) {
				continue
			}
		}
		if _, dup := haEntities[e.UniqueID]; !dup {
			haEntities[e.UniqueID] = e
		}
	}

	m := Mapping{
		entities: map[string]entry{},
		devices:  map[string]device{},
		topics:   map[string][]link{},
	}
	var devOrder []string
	devName := map[string]string{}
	for _, o := range old {
		if strings.HasPrefix(o.DeviceID, ownDevicePrefix) {
			continue
		}
		if o.DeviceID != "" {
			if _, seen := devName[o.DeviceID]; !seen {
				devOrder = append(devOrder, o.DeviceID)
				devName[o.DeviceID] = o.DeviceName
			} else if devName[o.DeviceID] == "" {
				devName[o.DeviceID] = o.DeviceName
			}
		}
		m.entities[o.UniqueID] = mapEntity(o, haEntities, devIndex)
		for _, r := range roles(o) {
			m.topics[r.addr] = append(m.topics[r.addr], link{uid: o.UniqueID, suffix: r.suffix})
		}
	}

	check := Check{MQTTIntegration: mqttIntegration, Total: len(devOrder), Missing: []Missing{}}
	previous := map[string]bool{}
	for _, id := range devOrder {
		ident := strings.TrimPrefix(id, mqttclient.SourcePrefix)
		dev, ok := mqttDevices[ident]
		switch {
		case !ok:
			m.devices[id] = device{reason: ReasonNotInHA}
		case dev.DisabledBy != "":
			m.devices[id] = device{reason: ReasonDisabled}
		default:
			m.devices[id] = device{haID: dev.ID}
			previous[dev.ID] = true
		}
		if d := m.devices[id]; d.reason != "" {
			name := devName[id]
			if name == "" {
				name = id
			}
			check.Missing = append(check.Missing, Missing{DeviceID: id, Name: name, Reason: d.reason})
		} else {
			check.Found++
		}
	}
	sort.Slice(check.Missing, func(i, j int) bool { return check.Missing[i].DeviceID < check.Missing[j].DeviceID })

	for _, e := range m.entities {
		if e.reason == "" && e.target.DeviceID != "" {
			previous[e.target.DeviceID] = true
		}
	}
	for id := range previous {
		check.PreviousKeys = append(check.PreviousKeys, id)
	}
	sort.Strings(check.PreviousKeys)
	return m, check
}

// mapEntity looks up the Home Assistant entity with the old unique ID.
func mapEntity(o OldEntity, haEntities map[string]hasource.Entity, devIndex map[string]hasource.Device) entry {
	uid := strings.TrimPrefix(o.UniqueID, mqttclient.SourcePrefix)
	e, ok := haEntities[uid]
	if !ok {
		return entry{old: o, reason: ReasonNotInHA}
	}
	target := Target{
		RegistryID: e.ID,
		EntityID:   e.EntityID,
		DeviceID:   e.DeviceID,
		Name:       e.Name,
	}
	if target.Name == "" {
		target.Name = e.OriginalName
	}
	if target.Name == "" {
		target.Name = e.EntityID
	}
	if dev, ok := devIndex[e.DeviceID]; ok && e.DeviceID != "" {
		target.DeviceName = dev.NameByUser
		if target.DeviceName == "" {
			target.DeviceName = dev.Name
		}
	}
	reason := ""
	if e.DisabledBy != "" {
		reason = ReasonDisabled
	}
	if dev, ok := devIndex[e.DeviceID]; ok && e.DeviceID != "" && dev.DisabledBy != "" {
		reason = ReasonDisabled
	}
	return entry{old: o, target: target, key: hasource.DeviceKey(e), reason: reason}
}

// mqttIdentifiers returns the values of the mqtt identifiers of d.
func mqttIdentifiers(d hasource.Device) []string {
	var out []string
	for _, identifier := range d.Identifiers {
		if len(identifier) != 2 || identifier[0] != "mqtt" {
			continue
		}
		if value, ok := identifier[1].(string); ok {
			out = append(out, value)
		}
	}
	return out
}

// role is one address of an old entity with its Home Assistant suffix.
type role struct{ addr, suffix string }

func roles(o OldEntity) []role {
	var out []role
	if o.StateTopic != "" {
		out = append(out, role{o.StateTopic, ""})
	}
	if o.CommandTopic != "" {
		out = append(out, role{o.CommandTopic, "/set"})
	}
	if o.AvailabilityTopic != "" {
		out = append(out, role{o.AvailabilityTopic, "/availability"})
	}
	return out
}

// Restrict returns a copy in which every mapped entity whose selection key
// and registry ID are not taken gets the reason deselected, and so does every
// mapped device whose key is not taken. taken receives the key and a raw
// registry ID, which is empty for devices. The original stays unchanged.
func (m Mapping) Restrict(taken func(key, registryID string) bool) Mapping {
	out := m
	out.entities = make(map[string]entry, len(m.entities))
	for uid, e := range m.entities {
		if e.reason == "" && !taken(e.key, e.target.RegistryID) {
			e.reason = ReasonDeselected
		}
		out.entities[uid] = e
	}
	out.devices = make(map[string]device, len(m.devices))
	for id, d := range m.devices {
		if d.reason == "" && !taken(d.haID, "") {
			d.reason = ReasonDeselected
		}
		out.devices[id] = d
	}
	return out
}

// Entity returns the target of an old entity. The reason is empty when the
// entity is mapped. An unknown or own entity counts as not_in_ha.
func (m Mapping) Entity(oldUID string) (Target, string) {
	e, ok := m.entities[oldUID]
	if !ok {
		return Target{}, ReasonNotInHA
	}
	if e.reason != "" {
		return Target{}, e.reason
	}
	return e.target, ""
}

// Device returns the Home Assistant device ID for an old device, with the
// hasource prefix. The reason is empty when the device is found.
func (m Mapping) Device(oldID string) (string, string) {
	d, ok := m.devices[oldID]
	if !ok {
		return "", ReasonNotInHA
	}
	if d.reason != "" {
		return "", d.reason
	}
	return hasource.Prefix + d.haID, ""
}

// Address translates an old address into the Home Assistant address. When
// oldUID names an old entity that uses addr, that entity decides, so a
// shared topic is resolved. Otherwise the address must belong to exactly one
// old entity. An empty oldUID means no help.
func (m Mapping) Address(addr, oldUID string) (string, string) {
	if addr == "" {
		return "", ReasonNoDiscovery
	}
	if e, ok := m.entities[oldUID]; ok && oldUID != "" {
		if suffix, uses := suffixOf(e.old, addr); uses {
			return m.resolve(oldUID, suffix)
		}
	}
	links := m.topics[addr]
	switch len(links) {
	case 0:
		return "", ReasonNoDiscovery
	case 1:
		return m.resolve(links[0].uid, links[0].suffix)
	}
	return "", ReasonAmbiguous
}

func (m Mapping) resolve(uid, suffix string) (string, string) {
	e := m.entities[uid]
	if e.reason != "" {
		return "", e.reason
	}
	return hasource.Prefix + e.target.EntityID + suffix, ""
}

// suffixOf reports which role of o uses addr.
func suffixOf(o OldEntity, addr string) (string, bool) {
	for _, r := range roles(o) {
		if r.addr == addr {
			return r.suffix, true
		}
	}
	return "", false
}

// Old returns the old entity with this unique ID.
func (m Mapping) Old(oldUID string) (OldEntity, bool) {
	e, ok := m.entities[oldUID]
	return e.old, ok
}

// Preselect proposes a selection for the catalog devices. Devices are taken
// when they are suggested or came over MQTT before, otherwise ignored. Groups
// get no entry.
func Preselect(c hasource.Catalog, previous []string) map[string]haselect.Decision {
	before := make(map[string]bool, len(previous))
	for _, key := range previous {
		before[key] = true
	}
	out := map[string]haselect.Decision{}
	for _, d := range c.Devices {
		if d.Group {
			continue
		}
		state := haselect.StateIgnored
		if d.Suggested || before[d.Key] {
			state = haselect.StateTaken
		}
		out[d.Key] = haselect.Decision{State: state}
	}
	return out
}
