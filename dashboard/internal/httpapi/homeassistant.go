package httpapi

import (
	"net/http"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/companion"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

const haAccountsPathPrefix = "/api/v1/homeassistant/accounts/"

// handleHomeAssistant serves GET /api/v1/homeassistant: what the settings page
// Home Assistant shows about pairing, presets and accounts. Each part needs the
// right that may change it, the rest stays empty, so the page can show the
// return path to a user who may only configure MQTT.
func handleHomeAssistant(manager *auth.Manager, hub *companion.Hub, set features.Set, source HASource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if manager == nil {
			writeError(w, http.StatusNotImplemented, "authentication_unavailable", "Anmeldung ist nicht konfiguriert")
			return
		}
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		manage := auth.HasRole(user, auth.RoleUserManagement) && requestTrusted(r)
		out := map[string]any{"form": string(set.Form()), "source": "mqtt"}
		if set.Has(features.HASource) {
			out["source"] = "ha"
			if source != nil {
				out["selection"] = map[string]any{"status": source.Status(), "summary": source.Summary()}
			}
		}
		if manage && set.Has(features.Companion) {
			out["companion"] = companionListing(manager, hub)
			out["companion_http"] = manager.CompanionHTTPAllowed()
			out["companion_http_editable"] = isSecureRequest(r)
		}
		if manage {
			out["ha_roles"] = haRolesListing(manager)
		}
		if manage && set.Has(features.HALogin) {
			out["ha_accounts"] = manager.HAAccounts()
			out["catalog"] = usersCatalog()
		}
		if user.HAUserID != "" {
			name := user.DisplayName
			if name == "" {
				name = user.Username
			}
			me := map[string]any{"name": name, "ha_admin": false}
			for _, account := range manager.HAAccounts() {
				if account.HAUserID == user.HAUserID {
					me["ha_admin"] = account.HAAdmin
				}
			}
			out["me"] = me
		}
		writeJSON(w, out)
	}
}

// handleHomeAssistantAccount serves PUT and DELETE
// /api/v1/homeassistant/accounts/{ha_user_id} in the add-on, where the users
// routes do not exist. Same handler as /api/v1/users/ha:{id}.
func handleHomeAssistantAccount(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, haAccountsPathPrefix)
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		handleHAAccount(manager, id).ServeHTTP(w, r)
	}
}
