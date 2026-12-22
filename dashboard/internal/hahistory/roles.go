package hahistory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// haPrefix marks the registry IDs that come from Home Assistant.
const haPrefix = "ha/"

// View is the energy model as it stood at a past moment. It holds the Home
// Assistant entities that have a role or sit in a measurement chain, and
// reruns energy.Aggregate with the values of that moment. Roles, scaling,
// groups and chains are the current ones, so a history reads like the live
// view would have read it today.
type View struct {
	devices     []registry.DeviceView
	resolver    *energy.Resolver
	entityIDs   map[string]string // registry ID -> entity_id
	units       map[string]string // registry ID -> unit of every Home Assistant entity
	ids         []string          // sorted entity_ids
	hasGrid     bool
	fingerprint string
}

// NewView keeps only the entities with the haPrefix that have a role or are a
// chain point. entityID maps a registry ID to its entity_id.
func NewView(devices []registry.DeviceView, resolver *energy.Resolver, entityID func(string) (string, bool)) View {
	if resolver == nil {
		resolver = energy.NewResolver(nil)
	}
	model := resolver.Model()
	view := View{resolver: resolver, entityIDs: map[string]string{}, units: map[string]string{}}
	type fingerprintEntity struct {
		DeviceID string                    `json:"device_id"`
		UniqueID string                    `json:"unique_id"`
		EntityID string                    `json:"entity_id"`
		Role     energy.ResolvedAssignment `json:"role"`
	}
	var fingerprintEntities []fingerprintEntity
	for _, device := range devices {
		var kept []registry.EntityView
		for _, entity := range device.Entities {
			if !strings.HasPrefix(entity.UniqueID, haPrefix) {
				continue
			}
			view.units[entity.UniqueID] = entity.UnitOfMeasurement
			assignment, hasRole := resolver.Resolve(entity)
			_, _, chainPoint := model.ChainOf(entity.UniqueID)
			if !chainPoint && (!hasRole || assignment.Role == energy.RoleSwitch) {
				continue
			}
			id, ok := entityID(entity.UniqueID)
			if !ok {
				continue
			}
			view.entityIDs[entity.UniqueID] = id
			view.ids = append(view.ids, id)
			if hasRole {
				switch assignment.Role {
				case energy.RoleGrid, energy.RoleGridImport, energy.RoleGridExport:
					view.hasGrid = true
				}
			}
			fingerprintEntities = append(fingerprintEntities, fingerprintEntity{DeviceID: device.ID, UniqueID: entity.UniqueID, EntityID: id, Role: assignment})
			kept = append(kept, entity)
		}
		if len(kept) == 0 {
			continue
		}
		copied := device
		copied.Entities = kept
		view.devices = append(view.devices, copied)
	}
	sort.Strings(view.ids)
	sort.Slice(fingerprintEntities, func(i, j int) bool {
		return fingerprintEntities[i].UniqueID < fingerprintEntities[j].UniqueID
	})
	fingerprint, _ := json.Marshal(struct {
		Entities       []fingerprintEntity   `json:"entities"`
		Model          energy.Model          `json:"model"`
		Interpretation energy.Interpretation `json:"interpretation"`
	}{fingerprintEntities, model, resolver.Interpretation()})
	sum := sha256.Sum256(fingerprint)
	view.fingerprint = hex.EncodeToString(sum[:])
	return view
}

// EntityIDs returns the entity_ids of the view, sorted.
func (v View) EntityIDs() []string {
	return append([]string(nil), v.ids...)
}

// HasGrid reports whether a grid role is assigned to an entity of the view.
func (v View) HasGrid() bool {
	return v.hasGrid
}

// Fingerprint changes when the entities, their roles, the model or the
// interpretation change. A stored section is then no longer comparable.
func (v View) Fingerprint() string {
	return v.fingerprint
}

// At aggregates the view with the values at the moment at. values is keyed by
// entity_id. The devices of the view are copied, the input stays unchanged.
// Entities without a value in values count as missing, and their live state is
// ignored.
func (v View) At(at time.Time, values map[string]float64) energy.Snapshot {
	devices := make([]registry.DeviceView, 0, len(v.devices))
	for _, device := range v.devices {
		copied := device
		copied.Entities = make([]registry.EntityView, 0, len(device.Entities))
		for _, entity := range device.Entities {
			entity.Stale = false
			entity.Available = true
			entity.LastSeen = at
			entity.Value = ""
			entity.HasValue = false
			if value, ok := values[v.entityIDs[entity.UniqueID]]; ok {
				entity.Value = strconv.FormatFloat(value, 'f', -1, 64)
				entity.HasValue = true
			}
			copied.Entities = append(copied.Entities, entity)
		}
		devices = append(devices, copied)
	}
	return energy.Aggregate(devices, v.resolver, at).WithInterpretation(v.resolver.Interpretation())
}

// RoleSeries lists the series of the snapshot the way the browser recorder
// writes them in roleSamples() of history-recorder.js. Keys are "role:...".
// Only roles with a value appear.
func RoleSeries(s energy.Snapshot) map[string]float64 {
	out := map[string]float64{}
	if s.HasValue("pv") {
		out["role:pv"] = s.Value("pv")
	}
	if s.HasValue("battery") || s.HasValue("battery_charge") || s.HasValue("battery_discharge") {
		out["role:battery"] = s.BatteryChargePower() - s.BatteryDischargePower()
	}
	if s.HasValue("grid") || s.HasValue("grid_import") || s.HasValue("grid_export") {
		out["role:grid"] = s.GridImportPower() - s.GridExportPower()
	}
	for _, role := range []string{"load", "wallbox", "heat_pump", "battery_soc"} {
		if s.HasValue(role) {
			out["role:"+role] = s.Value(role)
		}
	}
	for role, value := range s.Values {
		id, ok := role.CategoryID()
		if !ok {
			continue
		}
		category, known := s.Categories[id]
		if !known || category.Base == "" {
			continue
		}
		out["role:custom:"+string(category.Base)+":"+id] = value
	}
	return out
}
