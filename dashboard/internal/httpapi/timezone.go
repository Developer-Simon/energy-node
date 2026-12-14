package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// defaultLocaltimePath is the link that names the system time zone.
const defaultLocaltimePath = "/etc/localtime"

// zoneinfoMarker separates the directory of the zone files from the zone name
// in the target of the localtime link.
const zoneinfoMarker = "zoneinfo/"

// TimezoneSetter sets the system time zone. *systemactions.Executor implements it.
type TimezoneSetter interface {
	SetTimezone(context.Context, string) error
}

// handleSystemTimezone serves /api/v1/system/timezone. GET returns the zone
// that the localtime link names, empty when it names none. PUT with
// {"timezone": "..."} sets a new zone through the helper and records the
// restart targets in the ledger, the same way a saved config does. Setting the
// zone it already has calls nothing and records nothing.
func handleSystemTimezone(authManager *auth.Manager, executor SystemActionExecutor, ledger *RestartLedger, localtimePath, configPath string) http.HandlerFunc {
	if localtimePath == "" {
		localtimePath = defaultLocaltimePath
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, map[string]string{"timezone": currentTimezone(localtimePath)})
		case http.MethodPut:
			handleTimezonePut(w, r, authManager, executor, ledger, localtimePath, configPath)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Nur GET und PUT")
		}
	}
}

func handleTimezonePut(w http.ResponseWriter, r *http.Request, authManager *auth.Manager, executor SystemActionExecutor, ledger *RestartLedger, localtimePath, configPath string) {
	if !requireRole(w, r, authManager, auth.RoleSystemActions, "system_actions_forbidden", "error.system_actions_forbidden", "Für Systemaktionen fehlt die Berechtigung") {
		return
	}
	if !requireHTTPS(w, r) {
		return
	}
	if !requireCSRF(w, r, authManager) {
		return
	}
	setter, ok := executor.(TimezoneSetter)
	if !ok {
		writeError(w, http.StatusNotImplemented, "system_actions_unavailable", "Systemaktionen sind nicht konfiguriert")
		return
	}
	var request struct {
		Timezone string `json:"timezone"`
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<10))
	if err != nil || json.Unmarshal(raw, &request) != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "Anfrage ist ungültig")
		return
	}
	current := currentTimezone(localtimePath)
	if current != "" && request.Timezone == current {
		writeJSON(w, map[string]any{"timezone": current, "restart_pending": ledger.Pending()})
		return
	}
	if err := setter.SetTimezone(r.Context(), request.Timezone); err != nil {
		if errors.Is(err, systemactions.ErrInvalidTimezone) {
			writeErrorKey(w, http.StatusBadRequest, "timezone_unknown", "error.timezone_unknown", nil, "Diese Zeitzone kennt das System nicht")
			return
		}
		writeServiceRestartError(w, err)
		return
	}
	ledger.Add(timezoneRestartTargets(configPath)...)
	writeJSON(w, map[string]any{"timezone": request.Timezone, "restart_pending": ledger.Pending()})
}

// currentTimezone reads the zone name after zoneinfo/ in the target of the
// localtime link. Absolute and relative links both work. A link that does not
// name a valid zone, or no link at all, gives an empty string.
func currentTimezone(localtimePath string) string {
	target, err := os.Readlink(localtimePath)
	if err != nil {
		return ""
	}
	index := strings.Index(target, zoneinfoMarker)
	if index < 0 {
		return ""
	}
	name := target[index+len(zoneinfoMarker):]
	if !systemactions.ValidTimezoneName(name) {
		return ""
	}
	return name
}

// timezoneRestartTargets lists what a zone change restarts: the dashboard and
// every service of the config that is not deselected in installed_services. The
// config is read the way configChanges reads it. Without a readable config the
// fallback list of all services applies.
func timezoneRestartTargets(configPath string) []string {
	var document map[string]any
	if configPath != "" {
		raw, err := os.ReadFile(configPath)
		if err == nil {
			document, _ = parseConfigImpactDocument(raw)
		}
	}
	if document == nil {
		collector := newConfigImpactCollector(configImpactFallbackAll)
		collector.restartAll()
		return collector.finish(nil).Restart
	}
	collector := newConfigImpactCollector(configImpactAllNames(document))
	collector.restartAll()
	return collector.finish(document).Restart
}
