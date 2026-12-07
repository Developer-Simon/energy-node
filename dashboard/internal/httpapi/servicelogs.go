package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/servicelogs"
)

// portManifestDir is where the installed Home Assistant port manifests live.
// A variable so tests can point it at a temporary directory.
var portManifestDir = servicelogs.DefaultPortManifestDir

// portLogUnits returns the Home Assistant port units the log screen may show.
// It is kept apart from the fixed units, so this part can be switched off alone.
func portLogUnits() []string {
	return servicelogs.PortUnits(portManifestDir)
}

// ServiceLogReader reads the journal entries of one allowlisted service.
// *servicelogs.Reader implements it.
type ServiceLogReader interface {
	Read(context.Context, servicelogs.Query) (servicelogs.Result, error)
}

// requireViewLogs gates the read-only service log endpoints behind the
// view_logs role (which requires view_diagnostics), without a CSRF token:
// reading a journal changes nothing. It sets Cache-Control: no-store because
// journal lines can contain anything a service logged.
func requireViewLogs(w http.ResponseWriter, r *http.Request, manager *auth.Manager) bool {
	w.Header().Set("Cache-Control", "no-store")
	return requireRole(w, r, manager, auth.RoleViewLogs, "logs_forbidden", "error.logs_forbidden", "Für die Dienstprotokolle fehlt die Berechtigung")
}

// handleServiceLogs answers GET /api/v1/system/logs. Missing since and lines
// take their defaults, a missing unit fails validation.
func handleServiceLogs(manager *auth.Manager, reader ServiceLogReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireViewLogs(w, r, manager) {
			return
		}
		values := r.URL.Query()
		query := servicelogs.Query{
			Unit:         values.Get("unit"),
			SinceMinutes: servicelogs.DefaultSinceMinutes,
			Lines:        servicelogs.DefaultLines,
			Cursor:       values.Get("cursor"),
			Filter:       values.Get("q"),
		}
		if raw := values.Get("since"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "log_query_invalid", "Die Log-Abfrage ist ungültig.")
				return
			}
			query.SinceMinutes = n
		}
		if raw := values.Get("lines"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, "log_query_invalid", "Die Log-Abfrage ist ungültig.")
				return
			}
			query.Lines = n
		}
		if err := query.ValidateWith(portLogUnits()); err != nil {
			writeError(w, http.StatusBadRequest, "log_query_invalid", "Die Log-Abfrage ist ungültig.")
			return
		}
		result, err := reader.Read(r.Context(), query)
		if err != nil {
			writeServiceLogError(w, err)
			return
		}
		writeJSON(w, result)
	}
}

// writeServiceLogError maps the servicelogs errors to status and code. The
// checks run in the same order as the package's own error mapping.
func writeServiceLogError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, servicelogs.ErrInvalidQuery):
		writeError(w, http.StatusBadRequest, "log_query_invalid", "Die Log-Abfrage ist ungültig.")
	case errors.Is(err, servicelogs.ErrNotPermitted):
		writeError(w, http.StatusServiceUnavailable, "journal_not_permitted", "Das Dashboard darf das Journal nicht lesen. Nach dem nächsten Update ist die Berechtigung eingerichtet.")
	case errors.Is(err, servicelogs.ErrTimeout):
		writeError(w, http.StatusGatewayTimeout, "journal_timeout", "Das Journal hat nicht rechtzeitig geantwortet.")
	case errors.Is(err, servicelogs.ErrBusy):
		writeError(w, http.StatusTooManyRequests, "journal_busy", "Es laufen bereits zwei Log-Abfragen. Bitte gleich noch einmal versuchen.")
	default:
		writeError(w, http.StatusBadGateway, "journal_failed", "Das Journal konnte nicht gelesen werden: "+err.Error())
	}
}

// handleServiceLogUnits answers GET /api/v1/system/logs/units with the
// allowlists and defaults the log screen offers.
func handleServiceLogUnits(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireViewLogs(w, r, manager) {
			return
		}
		writeJSON(w, map[string]any{
			"units":                 slices.Concat(servicelogs.Units, portLogUnits()),
			"expert_units":          servicelogs.PortExpertUnits(portManifestDir),
			"hacs_units":            servicelogs.PortHacsUnits(portManifestDir),
			"since_minutes":         servicelogs.SinceMinutes,
			"lines":                 servicelogs.LineLimits,
			"default_unit":          servicelogs.DefaultUnit,
			"default_since_minutes": servicelogs.DefaultSinceMinutes,
			"default_lines":         servicelogs.DefaultLines,
		})
	}
}
