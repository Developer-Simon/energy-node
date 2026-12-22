package hasource

import (
	"sort"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

// Usage says where a taken entity is used: in a rule or as an energy role.
type Usage struct {
	Kind string `json:"kind"`         // "rule" or "energy_role"
	ID   string `json:"id,omitempty"` // rule ID
	Name string `json:"name"`         // rule name or role
}

// CatalogEntity is one supported entity in the catalog.
type CatalogEntity struct {
	ID          string  `json:"id"` // registry ID
	EntityID    string  `json:"entity_id"`
	Name        string  `json:"name"`
	Domain      string  `json:"domain"`
	DeviceClass string  `json:"device_class,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	Value       string  `json:"value,omitempty"`
	Taken       bool    `json:"taken"`
	Usage       []Usage `json:"usage,omitempty"`
}

// CatalogDevice is one device or group the user can take over.
type CatalogDevice struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Area        string          `json:"area,omitempty"`
	Integration string          `json:"integration"`
	Icon        string          `json:"icon"`
	Suggested   bool            `json:"suggested"`
	Service     bool            `json:"service,omitempty"`
	Group       bool            `json:"group,omitempty"`
	State       string          `json:"state"` // taken, ignored, new
	Entities    []CatalogEntity `json:"entities"`
	Unsupported []string        `json:"unsupported,omitempty"` // names
	// Previous marks a device that came over MQTT before the switch to Home Assistant.
	Previous bool `json:"previous,omitempty"`
}

// Catalog is the device list the user chooses from.
type Catalog struct {
	Initialized   bool            `json:"initialized"`
	Devices       []CatalogDevice `json:"devices"`
	HiddenDevices int             `json:"hidden_devices"`
}

// Summary counts the catalog for the settings page. Groups are not devices.
type Summary struct {
	Initialized bool `json:"initialized"`
	Total       int  `json:"total"`
	Taken       int  `json:"taken"`
	Ignored     int  `json:"ignored"`
	New         int  `json:"new"`
	Entities    int  `json:"entities"` // taken entities, groups included
}

const stateNew = "new"

// catalogEntry collects the entities of one device or group.
type catalogEntry struct {
	key    string
	group  bool
	active []Entity
}

// BuildCatalog lists the devices and groups that have at least one supported
// entity, sorted by area, suggestion and name. Groups come last.
func BuildCatalog(snap Snapshot, sel Selection) Catalog {
	idx := newIndex(snap)
	entries := map[string]*catalogEntry{}
	for _, e := range snap.Entities {
		key, ok := idx.active(e)
		if !ok {
			continue
		}
		entry := entries[key]
		if entry == nil {
			entry = &catalogEntry{key: key, group: e.DeviceID == ""}
			entries[key] = entry
		}
		entry.active = append(entry.active, e)
	}

	hidden := 0
	for _, d := range snap.Devices {
		if d.DisabledBy != "" || IsOwnDevice(d, idx.devices) {
			continue
		}
		if !hasSupported(entries[d.ID]) {
			hidden++
		}
	}
	for key, entry := range entries {
		if _, known := idx.devices[key]; !entry.group && !known && !hasSupported(entry) {
			hidden++
		}
	}

	devices := make([]CatalogDevice, 0, len(entries))
	for _, entry := range entries {
		if hasSupported(entry) {
			devices = append(devices, buildCatalogDevice(idx, snap, sel, entry))
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		a, b := devices[i], devices[j]
		if a.Group != b.Group {
			return !a.Group
		}
		if (a.Area == "") != (b.Area == "") {
			return a.Area != ""
		}
		if a.Area != b.Area {
			return a.Area < b.Area
		}
		if a.Suggested != b.Suggested {
			return a.Suggested
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Key < b.Key
	})
	return Catalog{Initialized: sel.Initialized(), Devices: devices, HiddenDevices: hidden}
}

func hasSupported(entry *catalogEntry) bool {
	if entry == nil {
		return false
	}
	for _, e := range entry.active {
		if Supported(Domain(e.EntityID)) {
			return true
		}
	}
	return false
}

func buildCatalogDevice(idx index, snap Snapshot, sel Selection, entry *catalogEntry) CatalogDevice {
	first := entry.active[0]
	var name, area string
	var dev Device
	if entry.group {
		name = first.Platform
		for _, e := range entry.active {
			if e.AreaID != "" {
				area = idx.areas[e.AreaID]
				break
			}
		}
	} else {
		dev = idx.devices[first.DeviceID]
		name = deviceName(dev)
		area = idx.areas[dev.AreaID]
	}

	var supported []Entity
	var unsupported []string
	var classes, domains []string
	platforms := map[string]int{}
	for _, e := range entry.active {
		platforms[e.Platform]++
		st, hasState := snap.States[e.EntityID]
		if !Supported(Domain(e.EntityID)) {
			unsupported = append(unsupported, entityName(e, st, hasState, name))
			continue
		}
		supported = append(supported, e)
		domains = append(domains, Domain(e.EntityID))
		if hasState {
			if class := DeviceClass(st); class != "" {
				classes = append(classes, class)
			}
		}
	}
	sort.Strings(unsupported)

	service := !entry.group && dev.EntryType == "service"
	entities := make([]CatalogEntity, 0, len(supported))
	for _, e := range supported {
		st, hasState := snap.States[e.EntityID]
		ce := CatalogEntity{
			ID:       e.ID,
			EntityID: e.EntityID,
			Name:     entityName(e, st, hasState, name),
			Domain:   Domain(e.EntityID),
			Taken:    sel.Taken(entry.key, e.ID),
		}
		if hasState {
			ce.DeviceClass = DeviceClass(st)
			ce.Unit = stringAttr(st, "unit_of_measurement")
			if value, _, hasValue := Payload(st); hasValue {
				ce.Value = value
			}
		}
		entities = append(entities, ce)
	}
	sort.Slice(entities, func(i, j int) bool {
		if entities[i].Name != entities[j].Name {
			return entities[i].Name < entities[j].Name
		}
		return entities[i].EntityID < entities[j].EntityID
	})

	return CatalogDevice{
		Key:         entry.key,
		Name:        name,
		Area:        area,
		Integration: mostCommon(platforms),
		Icon:        IconFor(classes, domains, service),
		Suggested:   !entry.group && SuggestedClasses(classes),
		Service:     service,
		Group:       entry.group,
		State:       catalogState(sel, entry),
		Entities:    entities,
		Unsupported: unsupported,
	}
}

// entityName is the friendly name without the device name when a state is
// known, and the registry name otherwise.
func entityName(e Entity, st State, hasState bool, deviceName string) string {
	if hasState {
		return DisplayName(st, deviceName)
	}
	if e.Name != "" {
		return e.Name
	}
	if e.OriginalName != "" {
		return e.OriginalName
	}
	return DisplayName(State{EntityID: e.EntityID}, deviceName)
}

// mostCommon returns the platform with the most entities. Ties go to the
// alphabetically first platform.
func mostCommon(counts map[string]int) string {
	best, bestCount := "", 0
	for platform, n := range counts {
		if n > bestCount || (n == bestCount && platform < best) {
			best, bestCount = platform, n
		}
	}
	return best
}

func catalogState(sel Selection, entry *catalogEntry) string {
	if d, ok := sel.Decision(entry.key); ok {
		return d.State
	}
	if entry.group {
		return haselect.StateIgnored
	}
	return stateNew
}

// Summarize counts the devices of c by state. Groups are left out of the
// device counts but their taken entities count towards Entities.
func Summarize(c Catalog) Summary {
	s := Summary{Initialized: c.Initialized}
	for _, d := range c.Devices {
		for _, e := range d.Entities {
			if e.Taken {
				s.Entities++
			}
		}
		if d.Group {
			continue
		}
		s.Total++
		switch d.State {
		case haselect.StateTaken:
			s.Taken++
		case haselect.StateIgnored:
			s.Ignored++
		case stateNew:
			s.New++
		}
	}
	return s
}
