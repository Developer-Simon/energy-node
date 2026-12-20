package httpapi

import (
	"context"
	"net/http"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// HASource is the Home Assistant device source as the HTTP API sees it. The
// selection routes need the catalog, the summary, the connection status and
// the saving of the user's choices.
type HASource interface {
	Catalog(ctx context.Context) (hasource.Catalog, error)
	Summary() hasource.Summary
	Status() hasource.Status
	Apply(changes map[string]haselect.Decision) error
}

// handleHADevices serves GET /api/v1/homeassistant/devices: the catalog of
// Home Assistant devices with the usage of each entity. It needs view_devices.
func handleHADevices(source HASource, configs *config.Manager, store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
			return
		}
		catalog, err := source.Catalog(r.Context())
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "ha_unavailable", "Home Assistant antwortet nicht")
			return
		}
		annotateUsage(&catalog, loadRuleDoc(configs), energyRoleLookup(store))
		writeJSON(w, map[string]any{
			"status":   source.Status(),
			"may_edit": haMayEdit(r),
			"catalog":  catalog,
		})
	}
}

// handleHADeviceSummary serves GET /api/v1/homeassistant/devices/summary from
// the last known state, without a network call. It needs view_devices.
func handleHADeviceSummary(source HASource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
			return
		}
		writeJSON(w, map[string]any{
			"status":  source.Status(),
			"summary": source.Summary(),
		})
	}
}

// haMayEdit says whether the request may change the selection. Without a user
// no gate applies, as elsewhere.
func haMayEdit(r *http.Request) bool {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		return true
	}
	return auth.HasRole(user, auth.RoleDeleteDeviceDiscovery)
}

// loadRuleDoc reads the automation rules. A missing or broken file gives an
// empty document, so the usage stays empty instead of failing the catalog.
func loadRuleDoc(configs *config.Manager) autolearn.Doc {
	if configs == nil {
		return autolearn.Doc{}
	}
	raw, err := configs.Read("automation_rules")
	if err != nil {
		return autolearn.Doc{}
	}
	doc, err := autolearn.ParseDoc(raw)
	if err != nil {
		return autolearn.Doc{}
	}
	return doc
}

// energyRoleLookup reads the energy assignments once and returns the role of
// the entity with the given unique ID, if one is assigned.
func energyRoleLookup(store *settings.Store) func(uniqueID string) (string, bool) {
	if store == nil {
		return nil
	}
	cfg, err := store.LoadEnergy()
	if err != nil {
		return nil
	}
	return func(uniqueID string) (string, bool) {
		assignment, ok := cfg.Assignments[uniqueID]
		return string(assignment.Role), ok
	}
}

// annotateUsage adds to every catalog entity the rules that use it and the
// energy role it has. A rule uses an entity when a condition or an action has
// the topic or entity ID ha/<entity_id>, ha/<entity_id>/set or ha/<registry ID>.
func annotateUsage(c *hasource.Catalog, doc autolearn.Doc, roleOf func(uniqueID string) (string, bool)) {
	for di := range c.Devices {
		for ei := range c.Devices[di].Entities {
			entity := &c.Devices[di].Entities[ei]
			keys := map[string]bool{}
			if entity.EntityID != "" {
				keys[hasource.Prefix+entity.EntityID] = true
				keys[hasource.Prefix+entity.EntityID+"/set"] = true
			}
			if entity.ID != "" {
				keys[hasource.Prefix+entity.ID] = true
			}
			if len(keys) > 0 {
				for _, rule := range doc.Rules {
					if ruleUsesKeys(rule, keys) {
						entity.Usage = append(entity.Usage, hasource.Usage{Kind: "rule", ID: rule.ID, Name: rule.Name})
					}
				}
			}
			if roleOf != nil && entity.ID != "" {
				if role, ok := roleOf(hasource.Prefix + entity.ID); ok {
					entity.Usage = append(entity.Usage, hasource.Usage{Kind: "energy_role", Name: role})
				}
			}
		}
	}
}

// ruleUsesKeys reports whether a condition or action of the rule names one of
// the keys as its topic or entity ID.
func ruleUsesKeys(rule autolearn.Rule, keys map[string]bool) bool {
	for _, c := range rule.Conditions {
		if keys[c.Topic] || keys[c.EntityID] {
			return true
		}
	}
	for _, a := range rule.Actions {
		if keys[a.Topic] || keys[a.EntityID] {
			return true
		}
	}
	return false
}
