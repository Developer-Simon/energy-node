package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

const servicesRestartPath = "/api/v1/system/services/restart"

// fakeServiceExecutor records the calls and returns err for each of them.
type fakeServiceExecutor struct {
	calls []string
	err   error
}

func (f *fakeServiceExecutor) Execute(_ context.Context, action systemactions.Action) error {
	f.calls = append(f.calls, "action:"+string(action))
	return f.err
}

func (f *fakeServiceExecutor) RestartService(_ context.Context, service string) error {
	f.calls = append(f.calls, "service:"+service)
	return f.err
}

// helperRunner stands in for sudo and the helper. It ends with exitCode, so
// the real Executor sees the same exit statuses as from the helper.
type helperRunner struct {
	calls    [][]string
	exitCode int
}

func (r *helperRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, append([]string{name}, args...))
	if r.exitCode == 0 {
		return nil
	}
	return exec.Command("sh", "-c", fmt.Sprintf("exit %d", r.exitCode)).Run()
}

func newServicesRestartRouter(t *testing.T, executor SystemActionExecutor, ledger *RestartLedger) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:          manager,
		SystemActions: executor,
		RestartLedger: ledger,
	})
	return router, manager
}

func postServicesRestart(router http.Handler, cookie *http.Cookie, csrfToken, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, servicesRestartPath, strings.NewReader(body))
	if cookie != nil {
		request.AddCookie(cookie)
	}
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-CSRF-Token", csrfToken)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func errorCodeOf(t *testing.T, recorder *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body %q: %v", recorder.Body.String(), err)
	}
	return body.Code
}

func TestServicesRestartRouteNeedsRoleHTTPSCSRFAndPost(t *testing.T) {
	executor := &fakeServiceExecutor{}
	router, manager := newServicesRestartRouter(t, executor, NewRestartLedger())
	adminCookie, _ := loginAsAdmin(t, router)

	viewer, viewerCSRF := loginWithRoles(t, router, manager, "viewer", []string{auth.RoleViewEnergy})
	if got := postServicesRestart(router, viewer, viewerCSRF, `{"service":"shelly"}`); got.Code != http.StatusForbidden {
		t.Fatalf("without system_actions status %d, want 403: %s", got.Code, got.Body.String())
	}

	// Eine Sitzung aus dem Login über HTTP ist eingeschränkt und hält
	// system_actions nicht, der Aufruf bleibt also mit 403 stehen.
	createRestrictedTestAccount(t, manager, "henry", []string{auth.RoleHTTPLogin, auth.RoleSystemActions})
	httpCookie := loginOverHTTP(t, router, "henry")
	plain := httptest.NewRequest(http.MethodPost, servicesRestartPath, strings.NewReader(`{"service":"shelly"}`))
	plain.AddCookie(httpCookie)
	plainRecorder := httptest.NewRecorder()
	router.ServeHTTP(plainRecorder, plain)
	if plainRecorder.Code != http.StatusForbidden {
		t.Fatalf("over HTTP status %d, want 403: %s", plainRecorder.Code, plainRecorder.Body.String())
	}

	if got := postServicesRestart(router, adminCookie, "", `{"service":"shelly"}`); got.Code != http.StatusForbidden || errorCodeOf(t, got) != "csrf_failed" {
		t.Fatalf("without CSRF status %d: %s", got.Code, got.Body.String())
	}

	get := httptest.NewRequest(http.MethodGet, servicesRestartPath, nil)
	get.AddCookie(adminCookie)
	get.Header.Set("X-Forwarded-Proto", "https")
	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, get)
	if getRecorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status %d, want 405", getRecorder.Code)
	}
	if len(executor.calls) != 0 {
		t.Fatalf("rejected requests reached the executor: %v", executor.calls)
	}
}

func TestServicesRestartRouteMapsErrors(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		err    error
		status int
		code   string
	}{
		{"unknown service", `{"service":"mosquitto"}`, systemactions.ErrInvalidService, http.StatusBadRequest, "service_unknown"},
		{"not enabled", `{"service":"tuya"}`, systemactions.ErrServiceNotEnabled, http.StatusConflict, "service_not_enabled"},
		{"busy", `{"service":"tuya"}`, systemactions.ErrBusy, http.StatusConflict, "system_action_busy"},
		{"helper failure", `{"service":"tuya"}`, fmt.Errorf("exit status 1"), http.StatusInternalServerError, "system_action_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			executor := &fakeServiceExecutor{err: tc.err}
			router, _ := newServicesRestartRouter(t, executor, NewRestartLedger())
			cookie, csrf := loginAsAdmin(t, router)
			recorder := postServicesRestart(router, cookie, csrf, tc.body)
			if recorder.Code != tc.status || errorCodeOf(t, recorder) != tc.code {
				t.Fatalf("status %d: %s, want %d %s", recorder.Code, recorder.Body.String(), tc.status, tc.code)
			}
		})
	}
}

func TestServicesRestartRouteUsesTheRealExecutorForUnknownKeys(t *testing.T) {
	runner := &helperRunner{}
	executor := systemactions.NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	router, _ := newServicesRestartRouter(t, executor, NewRestartLedger())
	cookie, csrf := loginAsAdmin(t, router)
	recorder := postServicesRestart(router, cookie, csrf, `{"service":"ha_../x"}`)
	if recorder.Code != http.StatusBadRequest || errorCodeOf(t, recorder) != "service_unknown" {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if len(runner.calls) != 0 {
		t.Fatalf("unknown service ran %v", runner.calls)
	}
}

func TestServicesRestartRouteReportsNotEnabledFromTheHelper(t *testing.T) {
	runner := &helperRunner{exitCode: 66}
	executor := systemactions.NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	router, _ := newServicesRestartRouter(t, executor, NewRestartLedger())
	cookie, csrf := loginAsAdmin(t, router)
	recorder := postServicesRestart(router, cookie, csrf, `{"service":"ha_nina"}`)
	if recorder.Code != http.StatusConflict || errorCodeOf(t, recorder) != "service_not_enabled" {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	want := []string{"sudo", "-n", "/usr/local/sbin/energy-node-dashboard-system-action", "restart-service", "ha-nina"}
	if len(runner.calls) != 1 || !reflect.DeepEqual(runner.calls[0], want) {
		t.Fatalf("helper calls %v, want [%v]", runner.calls, want)
	}
}

func TestServicesRestartRouteReturnsPendingAndClearsTheRestartedService(t *testing.T) {
	ledger := NewRestartLedger()
	ledger.Add("dashboard", "shelly", "tuya")
	router, _ := newServicesRestartRouter(t, &fakeServiceExecutor{}, ledger)
	cookie, csrf := loginAsAdmin(t, router)

	recorder := postServicesRestart(router, cookie, csrf, `{"service":"shelly"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		RestartPending []string `json:"restart_pending"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if want := []string{"dashboard", "tuya"}; !reflect.DeepEqual(body.RestartPending, want) {
		t.Fatalf("restart_pending = %v, want %v", body.RestartPending, want)
	}
}

func TestServicesRestartAllClearsEveryTargetExceptTheDashboard(t *testing.T) {
	ledger := NewRestartLedger()
	ledger.Add("dashboard", "shelly", "tuya")
	executor := &fakeServiceExecutor{}
	router, _ := newServicesRestartRouter(t, executor, ledger)
	cookie, csrf := loginAsAdmin(t, router)

	recorder := postServicesRestart(router, cookie, csrf, `{}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if want := []string{"action:restart-services"}; !reflect.DeepEqual(executor.calls, want) {
		t.Fatalf("executor calls %v, want %v", executor.calls, want)
	}
	if want := []string{"dashboard"}; !reflect.DeepEqual(ledger.Pending(), want) {
		t.Fatalf("pending after restart of all = %v, want %v", ledger.Pending(), want)
	}
}

func TestServicesRestartFailureLeavesTheLedgerAlone(t *testing.T) {
	ledger := NewRestartLedger()
	ledger.Add("dashboard", "shelly", "tuya")
	router, _ := newServicesRestartRouter(t, &fakeServiceExecutor{err: fmt.Errorf("exit status 1")}, ledger)
	cookie, csrf := loginAsAdmin(t, router)

	for _, body := range []string{`{}`, `{"service":"shelly"}`} {
		if recorder := postServicesRestart(router, cookie, csrf, body); recorder.Code == http.StatusOK {
			t.Fatalf("%s: status 200 on a failed action", body)
		}
	}
	if want := []string{"dashboard", "shelly", "tuya"}; !reflect.DeepEqual(ledger.Pending(), want) {
		t.Fatalf("pending after failures = %v, want %v", ledger.Pending(), want)
	}
}
