package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

const timezonePath = "/api/v1/system/timezone"

// fakeTimezoneExecutor records the time zone calls and returns err for them.
type fakeTimezoneExecutor struct {
	fakeServiceExecutor
	zones []string
}

func (f *fakeTimezoneExecutor) SetTimezone(_ context.Context, name string) error {
	f.zones = append(f.zones, name)
	return f.err
}

// symlinkLocaltime makes a localtime link in a temp dir that points at target.
func symlinkLocaltime(t *testing.T, target string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "localtime")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeTimezoneConfig writes a config.json with two services, tuya deselected.
func writeTimezoneConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	doc := `{"services":{"shelly":{},"tuya":{}},"installed_services":{"tuya":false}}`
	if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func newTimezoneRouter(t *testing.T, executor SystemActionExecutor, ledger *RestartLedger, localtime, configPath string) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:          manager,
		SystemActions: executor,
		RestartLedger: ledger,
		LocaltimePath: localtime,
		AppConfigPath: configPath,
	})
	return router, manager
}

func requestTimezone(router http.Handler, method string, cookie *http.Cookie, csrfToken string, https bool, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, timezonePath, strings.NewReader(body))
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if https {
		request.Header.Set("X-Forwarded-Proto", "https")
	}
	request.Header.Set("X-CSRF-Token", csrfToken)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func timezoneBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", recorder.Body.String(), err)
	}
	return body
}

func TestTimezoneGetReadsAbsoluteAndRelativeLinks(t *testing.T) {
	cases := []struct {
		name   string
		target string
		want   string
	}{
		{"absolute", "/usr/share/zoneinfo/Europe/Berlin", "Europe/Berlin"},
		{"relative", "../usr/share/zoneinfo/Europe/Berlin", "Europe/Berlin"},
		{"unknown target", "/opt/elsewhere/Berlin", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, _ := newTimezoneRouter(t, &fakeTimezoneExecutor{}, NewRestartLedger(), symlinkLocaltime(t, tc.target), "")
			cookie, _ := loginAsAdmin(t, router)
			recorder := requestTimezone(router, http.MethodGet, cookie, "", true, "")
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			if got := timezoneBody(t, recorder)["timezone"]; got != tc.want {
				t.Fatalf("timezone = %v, want %q", got, tc.want)
			}
		})
	}
}

func TestTimezoneGetIsEmptyWithoutLocaltime(t *testing.T) {
	router, _ := newTimezoneRouter(t, &fakeTimezoneExecutor{}, NewRestartLedger(), filepath.Join(t.TempDir(), "missing"), "")
	cookie, _ := loginAsAdmin(t, router)
	recorder := requestTimezone(router, http.MethodGet, cookie, "", true, "")
	if got := timezoneBody(t, recorder)["timezone"]; got != "" {
		t.Fatalf("timezone = %v, want empty", got)
	}
}

func TestTimezoneRouteNeedsRoleHTTPSCSRFAndAllowsOnlyGetAndPut(t *testing.T) {
	executor := &fakeTimezoneExecutor{}
	router, manager := newTimezoneRouter(t, executor, NewRestartLedger(), symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), "")
	adminCookie, _ := loginAsAdmin(t, router)
	body := `{"timezone":"Europe/Paris"}`

	viewer, viewerCSRF := loginWithRoles(t, router, manager, "viewer", []string{auth.RoleViewEnergy})
	if got := requestTimezone(router, http.MethodPut, viewer, viewerCSRF, true, body); got.Code != http.StatusForbidden {
		t.Fatalf("without system_actions status %d, want 403: %s", got.Code, got.Body.String())
	}

	createRestrictedTestAccount(t, manager, "henry", []string{auth.RoleHTTPLogin, auth.RoleSystemActions})
	httpCookie := loginOverHTTP(t, router, "henry")
	plain := requestTimezone(router, http.MethodPut, httpCookie, "", false, body)
	if plain.Code != http.StatusForbidden {
		t.Fatalf("over HTTP status %d, want 403: %s", plain.Code, plain.Body.String())
	}

	if got := requestTimezone(router, http.MethodPut, adminCookie, "", true, body); got.Code != http.StatusForbidden || errorCodeOf(t, got) != "csrf_failed" {
		t.Fatalf("without CSRF status %d: %s", got.Code, got.Body.String())
	}

	if got := requestTimezone(router, http.MethodPost, adminCookie, "", true, body); got.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d, want 405", got.Code)
	}
	if len(executor.zones) != 0 {
		t.Fatalf("rejected requests reached the executor: %v", executor.zones)
	}
}

func TestTimezonePutPassesTheExactNameToTheExecutor(t *testing.T) {
	executor := &fakeTimezoneExecutor{}
	router, _ := newTimezoneRouter(t, executor, NewRestartLedger(), symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), "")
	cookie, csrf := loginAsAdmin(t, router)
	recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"America/Argentina/Buenos_Aires"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if !slices.Equal(executor.zones, []string{"America/Argentina/Buenos_Aires"}) {
		t.Fatalf("executor zones = %v", executor.zones)
	}
	if got := timezoneBody(t, recorder)["timezone"]; got != "America/Argentina/Buenos_Aires" {
		t.Fatalf("response timezone = %v", got)
	}
}

func TestTimezonePutRejectsBadNamesWithTheCatalogCode(t *testing.T) {
	executor := &fakeTimezoneExecutor{fakeServiceExecutor: fakeServiceExecutor{err: systemactions.ErrInvalidTimezone}}
	router, _ := newTimezoneRouter(t, executor, NewRestartLedger(), symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), "")
	cookie, csrf := loginAsAdmin(t, router)
	recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"Europe/Atlantis"}`)
	if recorder.Code != http.StatusBadRequest || errorCodeOf(t, recorder) != "timezone_unknown" {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	body := timezoneBody(t, recorder)
	if body["message_key"] != "error.timezone_unknown" || body["message"] != "Diese Zeitzone kennt das System nicht" {
		t.Fatalf("message = %v / %v", body["message_key"], body["message"])
	}
}

func TestTimezonePutMapsBusyAndHelperFailures(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"busy", systemactions.ErrBusy, http.StatusConflict, "system_action_busy"},
		{"helper failure", fmt.Errorf("exit status 1"), http.StatusInternalServerError, "system_action_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ledger := NewRestartLedger()
			router, _ := newTimezoneRouter(t, &fakeTimezoneExecutor{fakeServiceExecutor: fakeServiceExecutor{err: tc.err}}, ledger, symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), writeTimezoneConfig(t))
			cookie, csrf := loginAsAdmin(t, router)
			recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"Europe/Paris"}`)
			if recorder.Code != tc.status || errorCodeOf(t, recorder) != tc.code {
				t.Fatalf("status %d: %s, want %d %s", recorder.Code, recorder.Body.String(), tc.status, tc.code)
			}
			if pending := ledger.Pending(); len(pending) != 0 {
				t.Fatalf("failed change recorded restarts: %v", pending)
			}
		})
	}
}

func TestTimezonePutRecordsDashboardAndEnabledServices(t *testing.T) {
	ledger := NewRestartLedger()
	executor := &fakeTimezoneExecutor{}
	router, _ := newTimezoneRouter(t, executor, ledger, symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), writeTimezoneConfig(t))
	cookie, csrf := loginAsAdmin(t, router)
	recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"Europe/Paris"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		RestartPending []string `json:"restart_pending"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	// tuya is deselected in installed_services, so only the dashboard and shelly restart.
	if want := []string{"dashboard", "shelly"}; !slices.Equal(body.RestartPending, want) {
		t.Fatalf("restart_pending = %v, want %v", body.RestartPending, want)
	}
	if !slices.Equal(ledger.Pending(), []string{"dashboard", "shelly"}) {
		t.Fatalf("ledger = %v", ledger.Pending())
	}
}

func TestTimezonePutWithoutReadableConfigRecordsEveryService(t *testing.T) {
	ledger := NewRestartLedger()
	router, _ := newTimezoneRouter(t, &fakeTimezoneExecutor{}, ledger, symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), "")
	cookie, csrf := loginAsAdmin(t, router)
	if recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"Europe/Paris"}`); recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if !slices.Equal(ledger.Pending(), configImpactFallbackAll) {
		t.Fatalf("ledger = %v, want %v", ledger.Pending(), configImpactFallbackAll)
	}
}

func TestTimezonePutToTheSameZoneCallsNothingAndRecordsNothing(t *testing.T) {
	ledger := NewRestartLedger()
	executor := &fakeTimezoneExecutor{fakeServiceExecutor: fakeServiceExecutor{err: errors.New("must not be called")}}
	router, _ := newTimezoneRouter(t, executor, ledger, symlinkLocaltime(t, "/usr/share/zoneinfo/Europe/Berlin"), writeTimezoneConfig(t))
	cookie, csrf := loginAsAdmin(t, router)
	recorder := requestTimezone(router, http.MethodPut, cookie, csrf, true, `{"timezone":"Europe/Berlin"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if len(executor.zones) != 0 || len(executor.calls) != 0 {
		t.Fatalf("same zone reached the executor: %v %v", executor.zones, executor.calls)
	}
	if pending := ledger.Pending(); len(pending) != 0 {
		t.Fatalf("same zone recorded restarts: %v", pending)
	}
}
