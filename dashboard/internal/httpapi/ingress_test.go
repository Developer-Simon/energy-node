package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

const ingressPeer = "172.30.32.2"

// fakeAdmins answers IsAdmin and counts the questions.
type fakeAdmins struct {
	admin bool
	calls int
}

func (f *fakeAdmins) IsAdmin(context.Context, string, string) bool {
	f.calls++
	return f.admin
}

// newIngressTestRouter builds the add-on form with ingress from ingressPeer.
func newIngressTestRouter(t *testing.T, admins auth.AdminResolver) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	set := features.Build(features.Inputs{Form: features.FormAddon})
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:       manager,
		FeatureSet: set,
		Ingress:    &IngressOptions{Peer: ingressPeer, Admins: admins},
	})
	return router, manager
}

// ingressCall sends GET /api/v1/auth/session from remote with the given headers
// and an optional session cookie.
func ingressCall(handler http.Handler, remote string, headers map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	request.RemoteAddr = remote
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func ingressHeaders(userID, username, displayName string) map[string]string {
	return map[string]string{
		"X-Remote-User-Id":           userID,
		"X-Remote-User-Name":         username,
		"X-Remote-User-Display-Name": displayName,
	}
}

func withGroups(headers map[string]string, groups string) map[string]string {
	headers["X-Remote-User-Groups"] = groups
	return headers
}

type ingressSessionBody struct {
	Username       string   `json:"username"`
	Trusted        bool     `json:"trusted"`
	Roles          []string `json:"roles"`
	Withheld       []string `json:"withheld"`
	UserManagement bool     `json:"user_management"`
	SystemActions  bool     `json:"system_actions"`
}

func decodeIngressSession(t *testing.T, recorder *httptest.ResponseRecorder) ingressSessionBody {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body ingressSessionBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func sessionCookieFrom(t *testing.T, recorder *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range recorder.Result().Cookies() {
		if c.Name == sessionCookieName(false) {
			return c
		}
	}
	t.Fatalf("no session cookie set: %v", recorder.Header())
	return nil
}

// TestIngressTakesAdminFromTheGroupsHeader: the groups header decides admin
// status. The admin resolver is asked only when the header is missing.
func TestIngressTakesAdminFromTheGroupsHeader(t *testing.T) {
	cases := []struct {
		name      string
		groups    *string
		resolver  bool
		wantAdmin bool
		wantCalls int
	}{
		{name: "system-admin", groups: strPtr("system-admin,system-users"), resolver: false, wantAdmin: true},
		{name: "system-users", groups: strPtr("system-users"), resolver: true, wantAdmin: false},
		{name: "no header, no supervisor", groups: nil, resolver: false, wantAdmin: false, wantCalls: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			admins := &fakeAdmins{admin: tc.resolver}
			router, manager := newIngressTestRouter(t, admins)
			if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, []string{auth.RoleViewDevices}); err != nil {
				t.Fatal(err)
			}
			headers := ingressHeaders("ha-1", "simon", "Simon")
			if tc.groups != nil {
				headers = withGroups(headers, *tc.groups)
			}
			body := decodeIngressSession(t, ingressCall(router, ingressAddr(ingressPeer), headers, nil))
			if body.UserManagement != tc.wantAdmin {
				t.Fatalf("user_management = %v, want %v", body.UserManagement, tc.wantAdmin)
			}
			if admins.calls != tc.wantCalls {
				t.Fatalf("resolver asked %d times, want %d", admins.calls, tc.wantCalls)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

func ingressAddr(host string) string { return host + ":5555" }

// TestIngressRejectsOtherPeers: the same valid headers from another address
// are refused and create no session.
func TestIngressRejectsOtherPeers(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	wantUsersError(t, ingressCall(router, "10.0.0.5:1234", headers, nil), http.StatusForbidden, "ingress_only")
	if n := len(manager.Sessions("")); n != 0 {
		t.Fatalf("%d sessions after a refused peer, want none", n)
	}
}

// TestIngressRequiresUserHeader: a request from the ingress peer without the
// user id header is 401.
func TestIngressRequiresUserHeader(t *testing.T) {
	router, _ := newIngressTestRouter(t, &fakeAdmins{})
	wantUsersError(t, ingressCall(router, ingressAddr(ingressPeer), nil, nil), http.StatusUnauthorized, "ingress_user_missing")
}

// TestIngressCreatesASessionAndCookie: the first request from the ingress
// starts a session, sets the cookie and answers with the admin rights.
func TestIngressCreatesASessionAndCookie(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
		t.Fatal(err)
	}
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	recorder := ingressCall(router, ingressAddr(ingressPeer), headers, nil)
	body := decodeIngressSession(t, recorder)
	if !body.UserManagement {
		t.Fatalf("admin rights missing: %s", recorder.Body.String())
	}
	sessionCookieFrom(t, recorder)
}

// TestIngressReusesTheSessionOfTheSameUser: a second request with the cookie
// and the same user keeps the session and sets no new cookie.
func TestIngressReusesTheSessionOfTheSameUser(t *testing.T) {
	router, _ := newIngressTestRouter(t, &fakeAdmins{})
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-users")
	first := ingressCall(router, ingressAddr(ingressPeer), headers, nil)
	cookie := sessionCookieFrom(t, first)

	second := ingressCall(router, ingressAddr(ingressPeer), headers, cookie)
	decodeIngressSession(t, second)
	if len(second.Result().Cookies()) != 0 {
		t.Fatalf("a reused session must not set a cookie, got %v", second.Result().Cookies())
	}
}

// TestIngressReplacesTheSessionOfAnotherUser: the cookie of user a does not
// carry over to user b, whose header decides.
func TestIngressReplacesTheSessionOfAnotherUser(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
		t.Fatal(err)
	}
	adminHeaders := withGroups(ingressHeaders("ha-a", "anna", "Anna"), "system-admin")
	cookie := sessionCookieFrom(t, ingressCall(router, ingressAddr(ingressPeer), adminHeaders, nil))

	userHeaders := withGroups(ingressHeaders("ha-b", "bert", "Bert"), "system-users")
	recorder := ingressCall(router, ingressAddr(ingressPeer), userHeaders, cookie)
	body := decodeIngressSession(t, recorder)
	if body.Username != "bert" || body.UserManagement {
		t.Fatalf("session of bert expected without admin rights, got %+v", body)
	}
	sessionCookieFrom(t, recorder)
}

// TestIngressKeepsCustomRoles: an account with its own roles keeps them, even
// when it is an admin in Home Assistant.
func TestIngressKeepsCustomRoles(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleUserManagement}, nil); err != nil {
		t.Fatal(err)
	}
	headers := withGroups(ingressHeaders("ha-a", "anna", "Anna"), "system-admin")
	ingressCall(router, ingressAddr(ingressPeer), headers, nil)
	if _, err := manager.UpdateHAAccount("admin", "ha-a", []string{auth.RoleViewEnergy}, false, true); err != nil {
		t.Fatal(err)
	}

	body := decodeIngressSession(t, ingressCall(router, ingressAddr(ingressPeer), headers, nil))
	if len(body.Roles) != 1 || body.Roles[0] != auth.RoleViewEnergy {
		t.Fatalf("roles = %v, want [%s]", body.Roles, auth.RoleViewEnergy)
	}
	if body.UserManagement {
		t.Fatal("the preset admin role must not come back for a custom account")
	}
}

// TestIngressGrantsHTTPSOnlyRolesOverHTTP: over the ingress, plain HTTP still
// grants the HTTPS-only roles, nothing is withheld.
func TestIngressGrantsHTTPSOnlyRolesOverHTTP(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	if err := manager.SetHARoles("admin", []string{auth.RoleSystemActions}, nil); err != nil {
		t.Fatal(err)
	}
	headers := withGroups(ingressHeaders("ha-1", "simon", "Simon"), "system-admin")
	body := decodeIngressSession(t, ingressCall(router, ingressAddr(ingressPeer), headers, nil))
	if !body.SystemActions {
		t.Fatalf("system_actions must be granted over the ingress: %+v", body)
	}
	if len(body.Withheld) != 0 {
		t.Fatalf("withheld = %v, want none", body.Withheld)
	}
	if !body.Trusted {
		t.Fatal("an ingress session must be trusted")
	}
}

// TestPiStillWithholdsHTTPSOnlyRolesOverHTTP: without the ingress, a local
// session over HTTP keeps withholding its HTTPS-only roles.
func TestPiStillWithholdsHTTPSOnlyRolesOverHTTP(t *testing.T) {
	router, manager := newRestrictedTestRouter(t, nil)
	createRestrictedTestAccount(t, manager, "henry", []string{auth.RoleHTTPLogin, auth.RoleSystemActions})
	body := fmt.Sprintf(`{"username":"henry","password":%q}`, restrictedTestPassword)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("HTTP login status %d: %s", recorder.Code, recorder.Body.String())
	}
	var session restrictedSessionBody
	if err := json.Unmarshal(recorder.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.SystemActions || !containsString(session.Withheld, auth.RoleSystemActions) {
		t.Fatalf("system_actions must be withheld over HTTP on the Pi: %s", recorder.Body.String())
	}
}

// TestLocalLoginRoutesNeedLocalUsers: the add-on form has no local accounts, so
// the login route is missing there. The Pi form keeps it.
func TestLocalLoginRoutesNeedLocalUsers(t *testing.T) {
	login := func(form features.Form) *httptest.ResponseRecorder {
		router := newPageTestRouter(t, features.Build(features.Inputs{Form: form}))
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"x","password":"y"}`))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}
	wantUsersError(t, login(features.FormAddon), http.StatusNotFound, "feature_not_available")
	wantUsersError(t, login(features.FormPi), http.StatusUnauthorized, "invalid_credentials")
}

// TestIngressLeavesHealthOpen: the health route needs neither the ingress
// address nor a user header, so liveness checks from other addresses reach it. Other routes stay closed to such a request.
func TestIngressLeavesHealthOpen(t *testing.T) {
	router, manager := newIngressTestRouter(t, &fakeAdmins{})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	request.RemoteAddr = "172.30.32.1:5555"
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	// The ingress gate lets the request pass. The login gate behind it answers
	// 401 as on every form, so the smoke test accepts it as "alive".
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("health status %d, want 401 from the login gate: %s", recorder.Code, recorder.Body.String())
	}
	if n := len(manager.Sessions("")); n != 0 {
		t.Fatalf("%d sessions after a health call, want none", n)
	}
	wantUsersError(t, ingressCall(router, "172.30.32.1:5555", nil, nil), http.StatusForbidden, "ingress_only")
}
