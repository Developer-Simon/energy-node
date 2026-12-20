package hasource

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// Snapshot is the Home Assistant data the dashboard works from at one moment.
type Snapshot struct {
	Areas    []Area
	Devices  []Device
	Entities []Entity
	States   map[string]State // by entity_id
}

// Selection is the user's device choice. *haselect.Store implements it.
type Selection interface {
	Initialized() bool
	Decision(key string) (haselect.Decision, bool)
	Taken(key, entityRegistryID string) bool
}

// index holds the lookups that Wanted and BuildCatalog share.
type index struct {
	devices map[string]Device
	areas   map[string]string
}

func newIndex(snap Snapshot) index {
	idx := index{
		devices: make(map[string]Device, len(snap.Devices)),
		areas:   make(map[string]string, len(snap.Areas)),
	}
	for _, d := range snap.Devices {
		idx.devices[d.ID] = d
	}
	for _, a := range snap.Areas {
		idx.areas[a.ID] = a.Name
	}
	return idx
}

// active returns the selection key of an entity that takes part at all: it
// is not disabled, and its device is neither disabled nor one of the
// dashboard's own devices. Entities without a device form a group keyed by
// their platform. Domain support is checked by the callers.
func (idx index) active(e Entity) (string, bool) {
	if e.DisabledBy != "" {
		return "", false
	}
	if e.DeviceID == "" {
		return DeviceKey(e), true
	}
	dev, ok := idx.devices[e.DeviceID]
	if !ok {
		return DeviceKey(e), true
	}
	if dev.DisabledBy != "" || IsOwnDevice(dev, idx.devices) {
		return "", false
	}
	return DeviceKey(e), true
}

// deviceInfo is the registry device block for e. A group is named after its
// platform.
func (idx index) deviceInfo(e Entity) registry.DeviceInfo {
	if e.DeviceID == "" {
		return registry.DeviceInfo{Name: e.Platform}
	}
	dev := idx.devices[e.DeviceID]
	return registry.DeviceInfo{
		ID:           e.DeviceID,
		Name:         deviceName(dev),
		Manufacturer: dev.Manufacturer,
		Model:        dev.Model,
	}
}

// deviceName is the name the user sees: the name they gave the device, or
// the one Home Assistant derived.
func deviceName(d Device) string {
	if d.NameByUser != "" {
		return d.NameByUser
	}
	return d.Name
}

// Wanted returns the registry entries for every taken entity that has a
// state. Taken entities without a state are returned as registry IDs in
// waiting; the caller keeps them as they are until a state arrives.
func Wanted(snap Snapshot, sel Selection) (ready []registry.Discovery, waiting map[string]bool) {
	waiting = map[string]bool{}
	idx := newIndex(snap)
	for _, e := range snap.Entities {
		if !Supported(Domain(e.EntityID)) {
			continue
		}
		key, ok := idx.active(e)
		if !ok || !sel.Taken(key, e.ID) {
			continue
		}
		st, ok := snap.States[e.EntityID]
		if !ok {
			waiting[e.ID] = true
			continue
		}
		if d, ok := ToDiscovery(e, st, key, idx.deviceInfo(e)); ok {
			ready = append(ready, d)
		}
	}
	return ready, waiting
}

// mergeEvent is one subscribe_entities event. "a" adds entities, "c" changes
// them and "r" removes them.
type mergeEvent struct {
	Added   map[string]addedState   `json:"a"`
	Changed map[string]changedState `json:"c"`
	Removed []string                `json:"r"`
}

type addedState struct {
	S string         `json:"s"`
	A map[string]any `json:"a"`
}

type changedState struct {
	Plus  *stateDelta  `json:"+"`
	Minus *attrRemoval `json:"-,"` // "-" alone would mean "skip this field"
}

type stateDelta struct {
	S *string        `json:"s"`
	A map[string]any `json:"a"`
}

type attrRemoval struct {
	A []string `json:"a"`
}

// Merge applies one subscribe_entities event to states, which it changes in
// place. Changes for entities that are not in states are ignored. A nil
// states map is an error. It returns the sorted entity_ids that were added or changed and the
// sorted entity_ids that were removed.
func Merge(states map[string]State, event json.RawMessage) (changed, removed []string, err error) {
	var ev mergeEvent
	if err := json.Unmarshal(event, &ev); err != nil {
		return nil, nil, fmt.Errorf("hasource: state event: %w", err)
	}
	if states == nil {
		return nil, nil, fmt.Errorf("hasource: state event: nil state map")
	}
	changedSet := map[string]bool{}
	for id, add := range ev.Added {
		states[id] = State{EntityID: id, State: add.S, Attributes: copyAttributes(add.A)}
		changedSet[id] = true
	}
	for id, change := range ev.Changed {
		// A change for an entity we never received a state for cannot be
		// applied to anything. Ignore it rather than invent an empty state.
		st, ok := states[id]
		if !ok {
			continue
		}
		attrs := copyAttributes(st.Attributes)
		if change.Plus != nil {
			if change.Plus.S != nil {
				st.State = *change.Plus.S
			}
			for name, value := range change.Plus.A {
				attrs[name] = value
			}
		}
		if change.Minus != nil {
			for _, name := range change.Minus.A {
				delete(attrs, name)
			}
		}
		st.Attributes = attrs
		states[id] = st
		changedSet[id] = true
	}
	for _, id := range ev.Removed {
		if _, ok := states[id]; ok {
			delete(states, id)
			removed = append(removed, id)
		}
		delete(changedSet, id)
	}
	for id := range changedSet {
		changed = append(changed, id)
	}
	sort.Strings(changed)
	sort.Strings(removed)
	return changed, removed, nil
}

// copyAttributes copies the map so that a state already handed out is never
// changed underneath its reader.
func copyAttributes(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for name, value := range src {
		out[name] = value
	}
	return out
}
