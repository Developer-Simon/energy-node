package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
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

// maxHADeviceBodyBytes limits the body of a PUT on the device selection.
const maxHADeviceBodyBytes = 1 << 20

// haDeviceSelection is the body of PUT /api/v1/homeassistant/devices.
type haDeviceSelection struct {
	Devices       map[string]haselect.Decision `json:"devices"`
	ReenableRules []string                     `json:"reenable_rules"`
}

// handleHADevices serves /api/v1/homeassistant/devices. GET returns the catalog
// of Home Assistant devices with the usage of each entity and needs
// view_devices. PUT saves the selection and switches off the rules that use an
// entity that is no longer taken; it needs delete_device_discovery and CSRF.
func handleHADevices(manager *auth.Manager, source HASource, configs *config.Manager, store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			listHADevices(w, r, source, configs, store)
		case http.MethodPut:
			saveHADevices(w, r, manager, source, configs)
		default:
			methodNotAllowed(w, http.MethodGet, http.MethodPut)
		}
	}
}

// listHADevices answers the GET of handleHADevices.
func listHADevices(w http.ResponseWriter, r *http.Request, source HASource, configs *config.Manager, store *settings.Store) {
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

// saveHADevices answers the PUT of handleHADevices. It saves the decisions,
// then switches off the active rules that use an entity which is no longer
// taken, and switches on the rules named in reenable_rules.
func saveHADevices(w http.ResponseWriter, r *http.Request, manager *auth.Manager, source HASource, configs *config.Manager) {
	if !requireDeviceMutation(w, r, manager, true, true) {
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHADeviceBodyBytes))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "Die Auswahl ist nicht lesbar")
		return
	}
	var body haDeviceSelection
	if err := json.Unmarshal(raw, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "Die Auswahl ist nicht lesbar")
		return
	}
	if source.Status().Restarting {
		writeError(w, http.StatusConflict, "ha_restarting", "Home Assistant startet neu, bitte versuche es gleich erneut")
		return
	}
	catalog, err := source.Catalog(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "ha_unavailable", "Home Assistant antwortet nicht")
		return
	}
	known := map[string]bool{}
	for _, device := range catalog.Devices {
		known[device.Key] = true
	}
	for key := range body.Devices {
		if !known[key] {
			writeErrorKey(w, http.StatusBadRequest, "unknown_device", "error.ha_unknown_device", nil, "Das Gerät ist in Home Assistant nicht bekannt")
			return
		}
	}
	if err := source.Apply(body.Devices); err != nil {
		if errors.Is(err, haselect.ErrInvalid) {
			writeError(w, http.StatusBadRequest, "invalid_selection", "Die Auswahl ist ungültig")
			return
		}
		writeError(w, http.StatusInternalServerError, "selection_save_failed", "Die Auswahl konnte nicht gespeichert werden")
		return
	}
	// The selection is saved now. Re-read the catalog to see which entities
	// are taken after the save.
	after, err := source.Catalog(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "ha_unavailable", "Die Auswahl ist gespeichert, Home Assistant antwortet aber nicht")
		return
	}
	annotateUsage(&after, loadRuleDoc(configs), nil)
	var untaken []string
	for _, device := range after.Devices {
		for _, entity := range device.Entities {
			if entity.Taken {
				continue
			}
			for _, use := range entity.Usage {
				if use.Kind == "rule" {
					untaken = append(untaken, use.ID)
				}
			}
		}
	}
	disabled, err := setRulesEnabled(configs, untaken, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "rules_save_failed", "Die Automatisierungsregeln konnten nicht gespeichert werden")
		return
	}
	reenabled, err := setRulesEnabled(configs, body.ReenableRules, true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "rules_save_failed", "Die Automatisierungsregeln konnten nicht gespeichert werden")
		return
	}
	writeJSON(w, map[string]any{
		"summary":         source.Summary(),
		"disabled_rules":  disabled,
		"reenabled_rules": reenabled,
	})
}

// setRulesEnabled sets the enabled flag of the rules with the given IDs and
// returns the rules whose flag changed. The rule file is saved once, only when
// something changed. The save reloads the rules itself, and a failed reload is
// logged, not returned.
func setRulesEnabled(configs *config.Manager, ids []string, enabled bool) ([]autolearn.RuleRef, error) {
	changed := []autolearn.RuleRef{}
	if len(ids) == 0 {
		return changed, nil
	}
	if configs == nil {
		return nil, errors.New("httpapi: no configuration manager for the rules")
	}
	raw, err := configs.Read("automation_rules")
	if err != nil {
		return nil, err
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	rules, _ := root["rules"].([]any)
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := rule["id"].(string)
		if !wanted[id] {
			continue
		}
		if current, _ := rule["enabled"].(bool); current == enabled {
			continue
		}
		rule["enabled"] = enabled
		name, _ := rule["name"].(string)
		changed = append(changed, autolearn.RuleRef{ID: id, Name: name})
	}
	if len(changed) == 0 {
		return changed, nil
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	saved, err := configs.Save("automation_rules", append(data, '\n'))
	if err != nil {
		return nil, err
	}
	if saved.ReloadFailed {
		log.Printf("httpapi: automation_rules reload after the device selection: %s", saved.ReloadError)
	}
	return changed, nil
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
