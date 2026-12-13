package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// handleServicesRestart serves POST /api/v1/system/services/restart. Der Körper
// {"service":"shelly"} startet einen Dienst neu, {} alle Dienste. Ein Erfolg
// nimmt die Ziele aus dem Neustart-Ledger, ein Fehler lässt es unverändert.
// Der Dashboard-Dienst bleibt beim Neustart aller Dienste ausstehend, weil er
// sich selbst beendet.
func handleServicesRestart(authManager *auth.Manager, executor SystemActionExecutor, ledger *RestartLedger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !requireRole(w, r, authManager, auth.RoleSystemActions, "system_actions_forbidden", "error.system_actions_forbidden", "Für Systemaktionen fehlt die Berechtigung") {
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		var request struct {
			Service string `json:"service"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<10))
		if err != nil || json.Unmarshal(raw, &request) != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", "Anfrage ist ungültig")
			return
		}
		if request.Service == "" {
			if err := executor.Execute(r.Context(), systemactions.RestartServices); err != nil {
				writeServiceRestartError(w, err)
				return
			}
			var targets []string
			for _, target := range ledger.Pending() {
				if target != "dashboard" {
					targets = append(targets, target)
				}
			}
			ledger.Done(targets...)
			writeJSON(w, map[string]any{"restart_pending": ledger.Pending()})
			return
		}
		restarter, ok := executor.(systemactions.ServiceRestarter)
		if !ok {
			writeError(w, http.StatusNotImplemented, "system_actions_unavailable", "Systemaktionen sind nicht konfiguriert")
			return
		}
		if err := restarter.RestartService(r.Context(), request.Service); err != nil {
			switch {
			case errors.Is(err, systemactions.ErrInvalidService):
				writeErrorKey(w, http.StatusBadRequest, "service_unknown", "error.service_unknown", nil, "Diesen Dienst gibt es nicht")
			case errors.Is(err, systemactions.ErrServiceNotEnabled):
				writeErrorKey(w, http.StatusConflict, "service_not_enabled", "error.service_not_enabled", nil, "Dieser Dienst ist nicht eingeschaltet")
			default:
				writeServiceRestartError(w, err)
			}
			return
		}
		ledger.Done(request.Service)
		writeJSON(w, map[string]any{"restart_pending": ledger.Pending()})
	}
}

// writeServiceRestartError reports a failed helper call. A busy lock gets its
// own code, every other failure the generic system action code.
func writeServiceRestartError(w http.ResponseWriter, err error) {
	if errors.Is(err, systemactions.ErrBusy) {
		writeError(w, http.StatusConflict, "system_action_busy", "Eine Systemaktion läuft bereits")
		return
	}
	writeError(w, http.StatusInternalServerError, "system_action_failed", "Systemaktion konnte nicht gestartet werden")
}
