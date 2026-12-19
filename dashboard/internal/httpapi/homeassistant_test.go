package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

// haIngressCall sends one request through the add-on ingress over HTTPS. The
// user id header names the Home Assistant user of the request.
func haIngressCall(handler http.Handler, method, path, body string, headers map[string]string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr = ingressAddr(ingressPeer)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-Proto", "https")
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

// haIngressLogin starts the ingress session of the user in headers over HTTPS
// and returns its cookie and CSRF token.
func haIngressLogin(t *testing.T, handler http.Handler, headers map[string]string) (*http.Cookie, string) {
	t.Helper()
	recorder := haIngressCall(handler, http.MethodGet, "/api/v1/auth/session", "", headers, nil, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("ingress session status %d: %s", recorder.Code, recorder.Body.String())
	}
	var session struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == sessionCookieName(true) {
			return cookie, session.CSRFToken
		}
	}
	t.Fatalf("no secure session cookie set: %v", recorder.Header())
	return nil, ""
}

// decodeHomeAssistant reads GET /api/v1/homeassistant into a generic map, so the
// tests can tell an absent key from a null one.
func decodeHomeAssistant(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestHomeAssistantNeedsASession: without a session the endpoint answers 401.
func TestHomeAssistantNeedsASession(t *testing.T) {
	router, _ := pageTestRouter(t, features.Build(features.Inputs{Form: features.FormPi}))
	wantUsersError(t, usersCall(router, http.MethodGet, "/api/v1/homeassistant", "", nil, "", true), http.StatusUnauthorized, "authentication_required")
}

// TestHomeAssistantShowsPairingToUserManagers: on the Pi, an admin over HTTPS
// gets the pairing, the switch and the presets, but no accounts, because the
// Pi has no Home Assistant login.
func TestHomeAssistantShowsPairingToUserManagers(t *testing.T) {
	router, _ := pageTestRouter(t, features.Build(features.Inputs{Form: features.FormPi}))
	cookie, _ := sessionFor(t, router, "admin", usersAdminPassword)

	out := decodeHomeAssistant(t, usersCall(router, http.MethodGet, "/api/v1/homeassistant", "", cookie, "", true))
	if out["form"] != string(features.FormPi) {
		t.Fatalf("form = %v, want pi", out["form"])
	}
	// ha_roles is null until presets are set, but the key is there.
	for _, key := range []string{"companion", "companion_http", "companion_http_editable", "ha_roles"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("%s missing for a user manager over HTTPS: %v", key, out)
		}
	}
	if out["companion_http_editable"] != true {
		t.Fatalf("companion_http_editable = %v, want true over HTTPS", out["companion_http_editable"])
	}
	if _, ok := out["ha_accounts"]; ok {
		t.Fatalf("ha_accounts must be absent on the Pi: %v", out)
	}
}

// TestHomeAssistantHidesPairingOverHTTP: the same admin over plain HTTP gets
// neither the pairing nor the presets. Only the form stays.
func TestHomeAssistantHidesPairingOverHTTP(t *testing.T) {
	router, manager := pageTestRouter(t, features.Build(features.Inputs{Form: features.FormPi}))
	createRestrictedTestAccount(t, manager, "httpadmin", []string{auth.RoleHTTPLogin, auth.RoleUserManagement})
	cookie := loginOverHTTP(t, router, "httpadmin")

	out := decodeHomeAssistant(t, usersCall(router, http.MethodGet, "/api/v1/homeassistant", "", cookie, "", false))
	if out["form"] != string(features.FormPi) {
		t.Fatalf("form = %v, want pi", out["form"])
	}
	for _, key := range []string{"companion", "companion_http", "ha_roles"} {
		if _, ok := out[key]; ok {
			t.Fatalf("%s must be absent over HTTP: %v", key, out)
		}
	}
}

// TestHomeAssistantHidesPairingWithoutTheRight: an account with only the MQTT
// right gets the form and nothing else, even over HTTPS.
func TestHomeAssistantHidesPairingWithoutTheRight(t *testing.T) {
	router, manager := pageTestRouter(t, features.Build(features.Inputs{Form: features.FormPi}))
	cookie, _ := loginWithRoles(t, router, manager, "mqttuser", []string{auth.RoleMQTTConfig})

	out := decodeHomeAssistant(t, usersCall(router, http.MethodGet, "/api/v1/homeassistant", "", cookie, "", true))
	if out["form"] != string(features.FormPi) {
		t.Fatalf("form = %v, want pi", out["form"])
	}
	for _, key := range []string{"companion", "companion_http", "companion_http_editable", "ha_roles", "ha_accounts", "catalog", "me"} {
		if _, ok := out[key]; ok {
			t.Fatalf("%s must be absent without user_management: %v", key, out)
		}
	}
}

// TestHomeAssistantListsAccountsInTheAddon: an add-on session of a Home
// Assistant admin sees the accounts, the catalog, the presets and its own
// admin flag. The add-on has no companion.
func TestHomeAssistantListsAccountsInTheAddon(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, []string{auth.RoleViewDevices}); err != nil {
		t.Fatal(err)
	}
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	cookie, _ := haIngressLogin(t, router, headers)

	out := decodeHomeAssistant(t, haIngressCall(router, http.MethodGet, "/api/v1/homeassistant", "", headers, cookie, ""))
	if out["form"] != string(features.FormAddon) {
		t.Fatalf("form = %v, want addon", out["form"])
	}
	if accounts, ok := out["ha_accounts"].([]any); !ok || len(accounts) == 0 {
		t.Fatalf("ha_accounts missing or empty: %v", out)
	}
	if catalog, ok := out["catalog"].([]any); !ok || len(catalog) == 0 {
		t.Fatalf("catalog missing or empty: %v", out)
	}
	if out["ha_roles"] == nil {
		t.Fatalf("ha_roles missing for a user manager: %v", out)
	}
	me, ok := out["me"].(map[string]any)
	if !ok || me["ha_admin"] != true {
		t.Fatalf("me.ha_admin must be true for the HA admin: %v", out["me"])
	}
	if _, ok := out["companion"]; ok {
		t.Fatalf("companion must be absent in the add-on: %v", out)
	}
}

// TestHomeAssistantRoutesExistOnlyInTheAddon: the presets route is a 404 on the
// Pi, and in the add-on it accepts a valid preset from a user manager.
func TestHomeAssistantRoutesExistOnlyInTheAddon(t *testing.T) {
	const body = `{"admin":["user_management"],"user":["view_devices"]}`

	t.Run("pi", func(t *testing.T) {
		router, _ := pageTestRouter(t, features.Build(features.Inputs{Form: features.FormPi}))
		cookie, csrf := sessionFor(t, router, "admin", usersAdminPassword)
		wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/homeassistant/roles", body, cookie, csrf, true), http.StatusNotFound, "feature_not_available")
	})

	t.Run("addon", func(t *testing.T) {
		router, manager := newIngressTestRouter(t, &fakeAdmins{})
		if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
			t.Fatal(err)
		}
		headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
		cookie, csrf := haIngressLogin(t, router, headers)
		recorder := haIngressCall(router, http.MethodPut, "/api/v1/homeassistant/roles", body, headers, cookie, csrf)
		wantUsersStatus(t, recorder, http.StatusOK)
	})
}

// TestUsersRoutesStayClosedInTheAddon: the add-on has no local accounts, so the
// old users routes answer 404 there, also for an add-on admin.
func TestUsersRoutesStayClosedInTheAddon(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
		t.Fatal(err)
	}
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	cookie, _ := haIngressLogin(t, router, headers)
	recorder := haIngressCall(router, http.MethodGet, "/api/v1/users/ha-roles", "", headers, cookie, "")
	wantUsersError(t, recorder, http.StatusNotFound, "feature_not_available")
}

// TestHomeAssistantAccountUpdatesRoles: in the add-on, an HA admin sets the own
// roles of another Home Assistant account through the new path.
func TestHomeAssistantAccountUpdatesRoles(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
		t.Fatal(err)
	}
	adminHeaders := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	cookie, csrf := haIngressLogin(t, router, adminHeaders)
	// The second account signs in once, so Home Assistant knows it.
	haIngressLogin(t, router, ingressHeaders("ha-2", "anna", "Anna"))

	recorder := haIngressCall(router, http.MethodPut, "/api/v1/homeassistant/accounts/ha-2", `{"roles":["view_energy"],"roles_custom":true}`, adminHeaders, cookie, csrf)
	wantUsersStatus(t, recorder, http.StatusOK)

	for _, account := range manager.HAAccounts() {
		if account.HAUserID != "ha-2" {
			continue
		}
		if !account.RolesCustom || fmt.Sprint(account.Roles) != "[view_energy]" {
			t.Fatalf("ha-2 roles = %v custom = %v, want [view_energy] true", account.Roles, account.RolesCustom)
		}
		return
	}
	t.Fatal("ha-2 account not found")
}

// Without a display name from Home Assistant, me.name falls back to the username.
func TestHomeAssistantMeNameFallsBackToUsername(t *testing.T) {
	router, _ := newIngressTestRouter(t, &fakeAdmins{})
	headers := withGroups(ingressHeaders("ha-1", "simon", ""), "system-admin")
	cookie, _ := haIngressLogin(t, router, headers)

	out := decodeHomeAssistant(t, haIngressCall(router, http.MethodGet, "/api/v1/homeassistant", "", headers, cookie, ""))
	me, ok := out["me"].(map[string]any)
	if !ok {
		t.Fatalf("me missing: %v", out)
	}
	if me["name"] != "simon" {
		t.Fatalf("me.name = %v, want the username simon", me["name"])
	}
}
