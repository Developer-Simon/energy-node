package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haswitch"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// HASwitchDeps are the dependencies of the switch from MQTT to Home Assistant.
// The router registers its routes only when the feature set has features.HASwitch.
type HASwitchDeps struct {
	URL      string
	Token    string
	Registry *registry.Registry
	// Backup liefert das Archiv vor dem Wechsel und das Datenverzeichnis.
	Backup        *BackupDeps
	AppConfigPath string
	FeatureSet    features.Set
	// Now liefert die Uhrzeit, Standard time.Now.
	Now          func() time.Time
	ReadSnapshot func(ctx context.Context, url, token string) (hasource.Snapshot, error)
}

// haSwitchStatus is the answer of GET /api/v1/homeassistant/switch.
type haSwitchStatus struct {
	Source         string             `json:"source"`
	Offered        bool               `json:"offered"`
	Dismissed      bool               `json:"dismissed"`
	SwitchedAt     *time.Time         `json:"switched_at"`
	Archive        string             `json:"archive"`
	ArchivePresent bool               `json:"archive_present"`
	Devices        int                `json:"devices"`
	DisabledRules  []haswitch.RuleRef `json:"disabled_rules"`
	Failed         string             `json:"failed"`
	BrokerMissing  bool               `json:"broker_missing"`
	MaySwitch      bool               `json:"may_switch"`
	MayStay        bool               `json:"may_stay"`
}

// handleStatus answers GET /api/v1/homeassistant/switch. It needs view_devices,
// checked here as for the device selection.
func (h *HASwitchDeps) handleStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
			return
		}
		cfg, err := appconfig.Load(h.AppConfigPath)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		state, err := haswitch.LoadState(h.Backup.DataDir)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		source := cfg.Source()
		out := haSwitchStatus{
			Source:         source,
			Offered:        source == "mqtt",
			Dismissed:      state.Dismissed,
			Archive:        state.Archive,
			ArchivePresent: h.archivePresent(state.Archive),
			Devices:        state.Devices,
			DisabledRules:  state.DisabledRules,
			Failed:         state.Failed,
			BrokerMissing:  h.brokerMissing(cfg),
			MaySwitch:      haSwitchMayRun(r, auth.RoleBackupImport) && haSwitchMayRun(r, auth.RoleDeleteDeviceDiscovery),
			MayStay:        haSwitchMayRun(r, auth.RoleDeleteDeviceDiscovery),
		}
		if !state.SwitchedAt.IsZero() {
			switched := state.SwitchedAt
			out.SwitchedAt = &switched
		}
		if out.DisabledRules == nil {
			out.DisabledRules = []haswitch.RuleRef{}
		}
		writeJSON(w, out)
	}
}

// brokerMissing says that the add-on has no broker for the exchange: the
// device source is mqtt and mqtt and exchange point at the same host and port.
func (h *HASwitchDeps) brokerMissing(cfg appconfig.Config) bool {
	if h.FeatureSet.Form() != features.FormAddon || cfg.Source() != "mqtt" || cfg.Exchange == nil {
		return false
	}
	return cfg.MQTT.Host == cfg.Exchange.Host && cfg.MQTT.Port == cfg.Exchange.Port
}

// archivePresent says whether the archive of the switch is still in the store.
func (h *HASwitchDeps) archivePresent(id string) bool {
	if id == "" {
		return false
	}
	store, _, err := h.Backup.archiveStore()
	if err != nil {
		return false
	}
	infos, err := store.List()
	if err != nil {
		return false
	}
	for _, info := range infos {
		if info.ID == id {
			return true
		}
	}
	return false
}

// handleStay answers POST /api/v1/homeassistant/switch/stay: the user keeps
// the devices on MQTT and the offer is dismissed.
func (h *HASwitchDeps) handleStay(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !haSwitchWriteAccess(w, r, manager, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		state, err := haswitch.LoadState(h.Backup.DataDir)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		state.Dismissed = true
		if err := haswitch.SaveState(h.Backup.DataDir, state); err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_not_writable", "error.config_not_writable", nil, "Konfiguration konnte nicht geschrieben werden")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// haSwitchMayRun says whether the request's user has the role. Without a user
// no gate applies, as elsewhere.
func haSwitchMayRun(r *http.Request, role string) bool {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		return true
	}
	return auth.HasRole(user, role)
}

// haSwitchWriteAccess checks a write of the switch: a signed-in user with every
// given role, over HTTPS, with a valid CSRF token.
func haSwitchWriteAccess(w http.ResponseWriter, r *http.Request, manager *auth.Manager, roles ...string) bool {
	if manager == nil {
		writeError(w, http.StatusNotImplemented, "authentication_unavailable", "Anmeldung ist nicht konfiguriert")
		return false
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	for _, role := range roles {
		if auth.HasRole(user, role) {
			continue
		}
		if role == auth.RoleBackupImport {
			writeErrorKey(w, http.StatusForbidden, "backup_forbidden", "error.backup_forbidden", nil, "Für das Backup fehlt die Berechtigung")
		} else {
			writeErrorKey(w, http.StatusForbidden, "device_discovery_forbidden", "error.device_discovery_forbidden", nil, "Für diese Geräteaktion fehlt die Berechtigung")
		}
		return false
	}
	if !requireHTTPS(w, r) {
		return false
	}
	return requireCSRF(w, r, manager)
}
