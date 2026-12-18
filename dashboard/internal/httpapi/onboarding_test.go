package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/companion"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/example"
	"github.com/Developer-Simon/energy-node-dashboard/internal/onboarding"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/versions"
)

// onboardingView is the GET /api/v1/onboarding response.
type onboardingView struct {
	Role  string `json:"role"`
	Setup struct {
		Done  bool              `json:"done"`
		Steps map[string]string `json:"steps"`
		Items []struct {
			ID        string `json:"id"`
			Area      string `json:"area"`
			Installer bool   `json:"installer"`
			State     string `json:"state"`
		} `json:"items"`
	} `json:"setup"`
	Queue   []string `json:"queue"`
	Explore struct {
		CurrentVersion string `json:"current_version"`
		Items          []struct {
			ID      string            `json:"id"`
			Version string            `json:"version"`
			Minor   string            `json:"minor"`
			Archive bool              `json:"archive"`
			PR      int               `json:"pr"`
			Text    string            `json:"text"`
			I18n    map[string]string `json:"i18n"`
			Details *struct {
				Text map[string]string `json:"text"`
				Doc  string            `json:"doc"`
			} `json:"details"`
			Tour *struct {
				Steps []struct {
					Target string `json:"target"`
					Need   string `json:"need"`
				} `json:"steps"`
				Stale bool `json:"stale"`
			} `json:"tour"`
		} `json:"items"`
		BaselineSeen bool `json:"baseline_seen"`
	} `json:"explore"`
	User struct {
		Seen     []string `json:"seen"`
		Welcomed bool     `json:"welcomed"`
		Run      *struct {
			Mode  string `json:"mode"`
			From  string `json:"from"`
			Index int    `json:"index"`
			All   bool   `json:"all"`
		} `json:"run"`
		Queue []string `json:"queue"`
	} `json:"user"`
}

// newOnboardingTestRouter builds a router whose users live in usersPath and
// whose onboarding progress lives in onboardingDir.
func newOnboardingTestRouter(t *testing.T, usersPath, onboardingDir string) (http.Handler, *auth.Manager) {
	t.Helper()
	return newOnboardingRouterWithSettings(t, usersPath, onboardingDir, t.TempDir())
}

// newOnboardingRouterWithSettings is newOnboardingTestRouter with the settings
// of the installation in settingsDir, so a test can prepare them first.
func newOnboardingRouterWithSettings(t *testing.T, usersPath, onboardingDir, settingsDir string) (http.Handler, *auth.Manager) {
	t.Helper()
	return newOnboardingRouterWithState(t, usersPath, onboardingDir, settingsDir, t.TempDir())
}

// newOnboardingRouterWithState is newOnboardingRouterWithSettings with the
// installer state (changelog, manifests) in stateDir.
func newOnboardingRouterWithState(t *testing.T, usersPath, onboardingDir, settingsDir, stateDir string) (http.Handler, *auth.Manager) {
	t.Helper()
	return newOnboardingRouterWithTargets(t, usersPath, onboardingDir, settingsDir, stateDir, nil)
}

// newOnboardingRouterWithTargets is newOnboardingRouterWithState with the
// data-tour targets of the web UI as the caller names them (nil: none).
func newOnboardingRouterWithTargets(t *testing.T, usersPath, onboardingDir, settingsDir, stateDir string, targets func() map[string]bool) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(usersPath, "admin", usersAdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	hub := companion.NewHub()
	manager.SetHAVerifier(hub)
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(settingsDir), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:              manager,
		Onboarding:        onboarding.NewStore(onboardingDir),
		InstallerStateDir: stateDir,
		TourTargets:       targets,
	})
	return router, manager
}

// itemState returns the state of one setup item, or "" when it is missing or open.
func itemState(view onboardingView, id string) string {
	for _, item := range view.Setup.Items {
		if item.ID == id {
			return item.State
		}
	}
	return ""
}

// newOnboardingRouterWithExample is newTestOnboardingRouter with the data dir
// of the example in dataDir and the settings in settingsDir, so a test can
// write the example note and the simulation switch first.
func newOnboardingRouterWithExample(t *testing.T, dataDir, settingsDir string) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", usersAdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	hub := companion.NewHub()
	manager.SetHAVerifier(hub)
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(settingsDir), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:              manager,
		Onboarding:        onboarding.NewStore(t.TempDir()),
		InstallerStateDir: t.TempDir(),
		DataDir:           dataDir,
	})
	return router, manager
}

// setupItem returns the item with the given id from the setup list and whether
// it is there at all. An open item is there with an empty state.
func setupItem(view onboardingView, id string) (string, bool) {
	for _, item := range view.Setup.Items {
		if item.ID == id {
			return item.State, true
		}
	}
	return "", false
}

// TestExampleStepOpenWhileRunning checks that the example step is in the setup
// list and open while the example note exists and the simulation runs.
func TestExampleStepOpenWhileRunning(t *testing.T) {
	dataDir, settingsDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, example.NoteFileName), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(settingsDir)
	mqtt, err := store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	mqtt.SimulationActive = true
	if err := store.SaveMQTT(mqtt); err != nil {
		t.Fatal(err)
	}
	router, _ := newOnboardingRouterWithExample(t, dataDir, settingsDir)
	adminCookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	state, present := setupItem(getOnboarding(t, router, adminCookie), "example")
	if !present {
		t.Fatal("example step missing while the example runs")
	}
	if state != "" {
		t.Fatalf("example = %q while running, want open", state)
	}
}

// TestExampleStepDoneWhenSimulationOff checks that the example step counts as
// done once the note exists but the simulation is off.
func TestExampleStepDoneWhenSimulationOff(t *testing.T) {
	dataDir, settingsDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, example.NoteFileName), []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router, _ := newOnboardingRouterWithExample(t, dataDir, settingsDir)
	adminCookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	if state, _ := setupItem(getOnboarding(t, router, adminCookie), "example"); state != string(onboarding.StepDone) {
		t.Fatalf("example = %q with the simulation off, want %q", state, onboarding.StepDone)
	}
}

// TestExampleStepMissingWithoutNote checks that the example step is absent when
// no example note exists.
func TestExampleStepMissingWithoutNote(t *testing.T) {
	router, _ := newOnboardingRouterWithExample(t, t.TempDir(), t.TempDir())
	adminCookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	if _, present := setupItem(getOnboarding(t, router, adminCookie), "example"); present {
		t.Fatal("example step present without a note")
	}
}

func newTestOnboardingRouter(t *testing.T) (http.Handler, *auth.Manager) {
	t.Helper()
	return newOnboardingTestRouter(t, filepath.Join(t.TempDir(), "users.json"), t.TempDir())
}

// guestSession starts a guest session over HTTPS and returns its cookie and
// CSRF token.
func guestSession(t *testing.T, router http.Handler) (*http.Cookie, string) {
	t.Helper()
	recorder := usersCall(router, http.MethodPost, "/api/v1/auth/guest", "", nil, "", true)
	wantUsersStatus(t, recorder, http.StatusOK)
	var session struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	return recorder.Result().Cookies()[0], session.CSRFToken
}

func getOnboarding(t *testing.T, router http.Handler, cookie *http.Cookie) onboardingView {
	t.Helper()
	recorder := usersCall(router, http.MethodGet, "/api/v1/onboarding", "", cookie, "", true)
	wantUsersStatus(t, recorder, http.StatusOK)
	var view onboardingView
	if err := json.Unmarshal(recorder.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestOnboardingGetRoles(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	adminCookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	readerCookie, _ := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})
	guestCookie, _ := guestSession(t, router)

	admin := getOnboarding(t, router, adminCookie)
	if admin.Role != "admin" {
		t.Fatalf("admin role = %q", admin.Role)
	}
	if admin.Setup.Done || admin.Setup.Steps == nil {
		t.Fatalf("fresh setup = %+v", admin.Setup)
	}
	if admin.User.Seen == nil || admin.User.Queue == nil {
		t.Fatalf("seen and queue must be empty lists, not null: %+v", admin.User)
	}
	if admin.User.Run != nil || admin.User.Welcomed {
		t.Fatalf("fresh user = %+v", admin.User)
	}

	if role := getOnboarding(t, router, readerCookie).Role; role != "user" {
		t.Fatalf("reader role = %q, want user", role)
	}
	if role := getOnboarding(t, router, guestCookie).Role; role != "guest" {
		t.Fatalf("guest role = %q, want guest", role)
	}
}

func TestOnboardingGetDetectsGuestAccessOff(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	adminCookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	if state := itemState(getOnboarding(t, router, adminCookie), "guest"); state == string(onboarding.StepDone) {
		t.Fatalf("guest done with guest access on: %q", state)
	}
	if err := manager.SetGuestAccess("admin", false); err != nil {
		t.Fatal(err)
	}
	if state := itemState(getOnboarding(t, router, adminCookie), "guest"); state != string(onboarding.StepDone) {
		t.Fatalf("guest = %q, want %q", state, onboarding.StepDone)
	}
}

func TestStepRequiresAdmin(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	adminCookie, adminCSRF := sessionFor(t, router, "admin", usersAdminPassword)
	readerCookie, readerCSRF := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})
	guestCookie, guestCSRF := guestSession(t, router)
	body := `{"id":"theme","state":"done"}`

	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", body, guestCookie, guestCSRF, true), http.StatusForbidden, "onboarding_forbidden")
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", body, readerCookie, readerCSRF, true), http.StatusForbidden, "onboarding_forbidden")
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", body, adminCookie, adminCSRF, true), http.StatusOK)
}

func TestStepRejectsUnknownState(t *testing.T) {
	router, _ := newTestOnboardingRouter(t)
	cookie, csrf := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", `{"id":"theme","state":"maybe"}`, cookie, csrf, true), http.StatusBadRequest, "onboarding_invalid")
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", `{"state":"done"}`, cookie, csrf, true), http.StatusBadRequest, "onboarding_invalid")
}

func TestSetupCompleteIsGlobal(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	firstCookie, firstCSRF := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersStatus(t, usersCall(router, http.MethodPost, "/api/v1/onboarding/setup/complete", "", firstCookie, firstCSRF, true), http.StatusOK)

	secondCookie, _ := loginWithRoles(t, router, manager, "second", []string{auth.RoleUserManagement})
	view := getOnboarding(t, router, secondCookie)
	if !view.Setup.Done {
		t.Fatal("second admin sees setup.done = false after the first admin completed it")
	}
	if view.Role != "admin" {
		t.Fatalf("second role = %q, want admin", view.Role)
	}
}

func TestMeOnlyTouchesOwnAccount(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	adminCookie, adminCSRF := sessionFor(t, router, "admin", usersAdminPassword)
	otherCookie, _ := loginWithRoles(t, router, manager, "other", []string{auth.RoleViewLogs})

	body := `{"seen_add":["intro","intro"],"welcomed":true,"queue":["theme"],"run":{"mode":"full","from":"start","index":2}}`
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", body, adminCookie, adminCSRF, true), http.StatusOK)

	admin := getOnboarding(t, router, adminCookie)
	if !admin.User.Welcomed || len(admin.User.Seen) != 1 || admin.User.Seen[0] != "intro" {
		t.Fatalf("admin user = %+v, want welcomed with one seen intro", admin.User)
	}
	if len(admin.User.Queue) != 1 || admin.User.Queue[0] != "theme" {
		t.Fatalf("admin queue = %v", admin.User.Queue)
	}
	if admin.User.Run == nil || admin.User.Run.Mode != "full" || admin.User.Run.Index != 2 {
		t.Fatalf("admin run = %+v", admin.User.Run)
	}

	other := getOnboarding(t, router, otherCookie)
	if other.User.Welcomed || len(other.User.Seen) != 0 || len(other.User.Queue) != 0 || other.User.Run != nil {
		t.Fatalf("other user changed by the admin: %+v", other.User)
	}

	// null ends the run, the other fields stay as they are
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", `{"run":null}`, adminCookie, adminCSRF, true), http.StatusOK)
	admin = getOnboarding(t, router, adminCookie)
	if admin.User.Run != nil || !admin.User.Welcomed || len(admin.User.Seen) != 1 {
		t.Fatalf("after run null: %+v", admin.User)
	}
}

// The all flag of a repeat run is stored with the run and comes back after a restart.
func TestRepeatRunKeepsAllFlag(t *testing.T) {
	usersPath := filepath.Join(t.TempDir(), "users.json")
	stateDir := t.TempDir()
	router, _ := newOnboardingTestRouter(t, usersPath, stateDir)
	cookie, csrf := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", `{"run":{"mode":"setup","from":"users","index":0,"all":true}}`, cookie, csrf, true), http.StatusOK)

	restarted, _ := newOnboardingTestRouter(t, usersPath, stateDir)
	restartedCookie, _ := sessionFor(t, restarted, "admin", usersAdminPassword)
	view := getOnboarding(t, restarted, restartedCookie)
	if view.User.Run == nil || !view.User.Run.All || view.User.Run.From != "users" {
		t.Fatalf("repeat run after restart = %+v, want all flag kept", view.User.Run)
	}
}

func TestRunSurvivesRestart(t *testing.T) {
	usersPath := filepath.Join(t.TempDir(), "users.json")
	stateDir := t.TempDir()
	router, _ := newOnboardingTestRouter(t, usersPath, stateDir)
	cookie, csrf := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", `{"run":{"mode":"full","from":"start","index":3}}`, cookie, csrf, true), http.StatusOK)

	restarted, _ := newOnboardingTestRouter(t, usersPath, stateDir)
	restartedCookie, _ := sessionFor(t, restarted, "admin", usersAdminPassword)
	view := getOnboarding(t, restarted, restartedCookie)
	if view.User.Run == nil || view.User.Run.Index != 3 || view.User.Run.From != "start" {
		t.Fatalf("run after restart = %+v", view.User.Run)
	}
}

func TestStateChangeNeedsCSRF(t *testing.T) {
	router, _ := newTestOnboardingRouter(t)
	cookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", `{"id":"theme","state":"done"}`, cookie, "", true), http.StatusForbidden, "csrf_failed")
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", `{"welcomed":true}`, cookie, "wrong", true), http.StatusForbidden, "csrf_failed")
	wantUsersError(t, usersCall(router, http.MethodPost, "/api/v1/onboarding/setup/complete", "", cookie, "", true), http.StatusForbidden, "csrf_failed")
}

func TestUnauthenticated401(t *testing.T) {
	router, _ := newTestOnboardingRouter(t)
	wantUsersError(t, usersCall(router, http.MethodGet, "/api/v1/onboarding", "", nil, "", true), http.StatusUnauthorized, "authentication_required")
	wantUsersError(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/step", `{"id":"theme","state":"done"}`, nil, "", true), http.StatusUnauthorized, "authentication_required")
}

// onboardingLimitCase is one request against the input limits. fill prepares
// the stored progress before the request.
type onboardingLimitCase struct {
	name   string
	method string
	path   string
	body   map[string]any
	fill   func(t *testing.T, store *onboarding.Store)
}

func fillSetupSteps(t *testing.T, store *onboarding.Store, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		if err := store.SetStep(fmt.Sprintf("step%03d", i), onboarding.StepDone); err != nil {
			t.Fatal(err)
		}
	}
}

func fillSeen(t *testing.T, store *onboarding.Store, count int) {
	t.Helper()
	seen := make([]string, count)
	for i := range seen {
		seen[i] = fmt.Sprintf("seen%03d", i)
	}
	if err := store.UpdateUser("admin", func(own *onboarding.UserProgress) { own.Seen = seen }); err != nil {
		t.Fatal(err)
	}
}

func repeatedIDs(prefix string, count int) []string {
	ids := make([]string, count)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%03d", prefix, i)
	}
	return ids
}

func runOnboardingLimitCase(t *testing.T, tc onboardingLimitCase, wantStatus int, wantCode string) {
	t.Helper()
	dir := t.TempDir()
	router, _ := newOnboardingTestRouter(t, filepath.Join(t.TempDir(), "users.json"), dir)
	store := onboarding.NewStore(dir)
	if err := store.SetStep("baseline", onboarding.StepDone); err != nil {
		t.Fatal(err)
	}
	if tc.fill != nil {
		tc.fill(t, store)
	}
	cookie, csrf := sessionFor(t, router, "admin", usersAdminPassword)
	stored := filepath.Join(dir, "onboarding.json")
	before, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(tc.body)
	if err != nil {
		t.Fatal(err)
	}
	recorder := usersCall(router, tc.method, tc.path, string(body), cookie, csrf, true)
	if wantStatus == http.StatusOK {
		wantUsersStatus(t, recorder, http.StatusOK)
		return
	}
	wantUsersError(t, recorder, wantStatus, wantCode)
	after, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("stored progress changed by a rejected request:\nbefore %s\nafter  %s", before, after)
	}
}

const (
	limitStepPath = "/api/v1/onboarding/step"
	limitMePath   = "/api/v1/onboarding/me"
)

func TestOnboardingInputLimitsRejected(t *testing.T) {
	cases := []onboardingLimitCase{
		{name: "step id empty", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": "", "state": "done"}},
		{name: "step id 65 bytes", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": strings.Repeat("a", 65), "state": "done"}},
		{name: "new step id with 200 steps stored", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": "theme", "state": "done"}, fill: func(t *testing.T, store *onboarding.Store) {
			fillSetupSteps(t, store, 199)
		}},
		{name: "seen_add entry empty", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": []string{""}}},
		{name: "seen_add entry 65 bytes", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": []string{strings.Repeat("a", 65)}}},
		{name: "seen_add 101 entries", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": repeatedIDs("i", 101)}},
		{name: "seen would reach 501", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": []string{"new"}}, fill: func(t *testing.T, store *onboarding.Store) {
			fillSeen(t, store, 500)
		}},
		{name: "queue 6 entries", method: http.MethodPut, path: limitMePath, body: map[string]any{"queue": repeatedIDs("q", 6)}},
		{name: "queue entry empty", method: http.MethodPut, path: limitMePath, body: map[string]any{"queue": []string{""}}},
		{name: "queue entry 65 bytes", method: http.MethodPut, path: limitMePath, body: map[string]any{"queue": []string{strings.Repeat("q", 65)}}},
		{name: "run mode 33 bytes", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": strings.Repeat("m", 33), "from": "start", "index": 0}}},
		{name: "run index -1", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": "full", "from": "start", "index": -1}}},
		{name: "run index 1001", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": "full", "from": "start", "index": 1001}}},
		{name: "run from 65 bytes", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": "full", "from": strings.Repeat("f", 65), "index": 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runOnboardingLimitCase(t, tc, http.StatusBadRequest, "onboarding_invalid")
		})
	}
}

func TestOnboardingInputLimitsAtBoundary(t *testing.T) {
	cases := []onboardingLimitCase{
		{name: "step id 64 bytes", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": strings.Repeat("a", 64), "state": "later"}},
		{name: "step id known with 200 steps stored", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": "step000", "state": "later"}, fill: func(t *testing.T, store *onboarding.Store) {
			fillSetupSteps(t, store, 199)
		}},
		{name: "200th step id", method: http.MethodPut, path: limitStepPath, body: map[string]any{"id": "theme", "state": "done"}, fill: func(t *testing.T, store *onboarding.Store) {
			fillSetupSteps(t, store, 198)
		}},
		{name: "seen_add 100 entries", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": repeatedIDs("i", 100)}},
		{name: "seen reaches exactly 500", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": []string{"new"}}, fill: func(t *testing.T, store *onboarding.Store) {
			fillSeen(t, store, 499)
		}},
		{name: "seen_add 64 byte id", method: http.MethodPut, path: limitMePath, body: map[string]any{"seen_add": []string{strings.Repeat("s", 64)}}},
		{name: "queue 5 entries", method: http.MethodPut, path: limitMePath, body: map[string]any{"queue": repeatedIDs("q", 5)}},
		{name: "queue entry 64 bytes", method: http.MethodPut, path: limitMePath, body: map[string]any{"queue": []string{strings.Repeat("q", 64)}}},
		{name: "run at the limits", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": strings.Repeat("m", 32), "from": strings.Repeat("f", 64), "index": 1000}}},
		{name: "run index 0", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": "full", "from": "start", "index": 0}}},
		{name: "run without a source", method: http.MethodPut, path: limitMePath, body: map[string]any{"run": map[string]any{"mode": "full", "from": "", "index": 0}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runOnboardingLimitCase(t, tc, http.StatusOK, "")
		})
	}
}

func TestQueueAdminGetsSetupFirst(t *testing.T) {
	router, _ := newTestOnboardingRouter(t)
	cookie, _ := sessionFor(t, router, "admin", usersAdminPassword)

	view := getOnboarding(t, router, cookie)
	if want := []string{"setup", "explore"}; !slices.Equal(view.Queue, want) {
		t.Fatalf("admin queue = %v, want %v", view.Queue, want)
	}
	if len(view.Setup.Items) == 0 {
		t.Fatal("setup items are missing")
	}
}

func TestQueueNeverContainsSetupForGuest(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	guestCookie, _ := guestSession(t, router)
	readerCookie, _ := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})

	for name, cookie := range map[string]*http.Cookie{"guest": guestCookie, "user": readerCookie} {
		view := getOnboarding(t, router, cookie)
		if slices.Contains(view.Queue, "setup") {
			t.Fatalf("%s queue = %v, must not contain setup", name, view.Queue)
		}
	}
}

func TestSecondAdminDoesNotRestartSetup(t *testing.T) {
	router, manager := newTestOnboardingRouter(t)
	firstCookie, firstCSRF := sessionFor(t, router, "admin", usersAdminPassword)
	wantUsersStatus(t, usersCall(router, http.MethodPost, "/api/v1/onboarding/setup/complete", "", firstCookie, firstCSRF, true), http.StatusOK)

	secondCookie, _ := loginWithRoles(t, router, manager, "second", []string{auth.RoleUserManagement})
	view := getOnboarding(t, router, secondCookie)
	if want := []string{"explore"}; !slices.Equal(view.Queue, want) {
		t.Fatalf("second admin queue = %v, want %v", view.Queue, want)
	}
}

func TestExistingInstallBehavesLikeFresh(t *testing.T) {
	// No onboarding.json, but the settings were changed before the upgrade.
	settingsDir := t.TempDir()
	changed := settings.Default()
	changed.UpdateCheckDisabled = true
	if err := settings.NewStore(settingsDir).SaveSettings(changed); err != nil {
		t.Fatal(err)
	}
	router, _ := newOnboardingRouterWithSettings(t, filepath.Join(t.TempDir(), "users.json"), t.TempDir(), settingsDir)
	cookie, _ := sessionFor(t, router, "admin", usersAdminPassword)

	view := getOnboarding(t, router, cookie)
	if view.Setup.Done {
		t.Fatal("existing install without onboarding.json must not count as set up")
	}
	if state := itemState(view, "updates"); state != "done" {
		t.Fatalf("updates item = %q, want done from the changed settings", state)
	}
	if state := itemState(view, "theme"); state != "" {
		t.Fatalf("theme item = %q, want open", state)
	}
	if want := []string{"setup", "explore"}; !slices.Equal(view.Queue, want) {
		t.Fatalf("admin queue = %v, want %v", view.Queue, want)
	}
}

// corruptOnboardingFile is an onboarding.json that is not valid JSON.
const corruptOnboardingFile = `{"setup_done": tru`

func writeCorruptOnboarding(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "onboarding.json")
	if err := os.WriteFile(path, []byte(corruptOnboardingFile), 0640); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCorruptFileGetStaysReadOnly(t *testing.T) {
	dir := t.TempDir()
	router, manager := newOnboardingTestRouter(t, filepath.Join(t.TempDir(), "users.json"), dir)
	cookie, _ := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})
	path := writeCorruptOnboarding(t, dir)

	view := getOnboarding(t, router, cookie)
	if !slices.Contains(view.Queue, "welcome") {
		t.Fatalf("queue = %v, want the welcome computed in memory", view.Queue)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != corruptOnboardingFile {
		t.Fatalf("GET rewrote the corrupt file: %q", after)
	}
}

// TestFirstGetWithoutChangelogStoresNothing: while the changelog cannot be read
// the first GET answers with the starting state in memory only, so no
// baseline with an empty list is stored. The next GET with a readable changelog
// seeds the highlights of older minors as seen.
func TestFirstGetWithoutChangelogStoresNothing(t *testing.T) {
	onboardingDir := t.TempDir()
	stateDir := t.TempDir()
	router, manager := newOnboardingRouterWithState(t, filepath.Join(t.TempDir(), "users.json"), onboardingDir, t.TempDir(), stateDir)
	cookie, _ := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})

	view := getOnboarding(t, router, cookie)
	if len(view.Explore.Items) != 0 {
		t.Fatalf("explore items = %v, want none without a changelog", view.Explore.Items)
	}
	if _, err := os.Stat(filepath.Join(onboardingDir, "onboarding.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("first GET without changelog wrote onboarding.json (stat err %v)", err)
	}

	for name, content := range map[string]string{
		"changelog.json":          exploreChangelog,
		"installed-manifest.json": `{"version":"v0.10.0","components":{"dashboard":"v0.10.0"}}`,
	} {
		if err := os.WriteFile(filepath.Join(stateDir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	view = getOnboarding(t, router, cookie)
	if len(view.Explore.Items) == 0 {
		t.Fatal("explore items empty with a readable changelog")
	}
	seen := onboarding.NewStore(onboardingDir).Load().Users["reader"].Seen
	if !slices.Equal(seen, []string{"h150"}) {
		t.Fatalf("stored seen = %v, want the highlights of older minors", seen)
	}
}

func TestCorruptFileMeWelcomeFinishes(t *testing.T) {
	dir := t.TempDir()
	router, manager := newOnboardingTestRouter(t, filepath.Join(t.TempDir(), "users.json"), dir)
	cookie, csrf := loginWithRoles(t, router, manager, "reader", []string{auth.RoleViewLogs})
	writeCorruptOnboarding(t, dir)

	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", `{"welcomed":true}`, cookie, csrf, true), http.StatusOK)

	view := getOnboarding(t, router, cookie)
	if !view.User.Welcomed {
		t.Fatalf("welcomed not stored after PUT on a corrupt file: %+v", view.User)
	}
	if slices.Contains(view.Queue, "welcome") {
		t.Fatalf("welcome still queued after finishing it: %v", view.Queue)
	}
	data, err := os.ReadFile(filepath.Join(dir, "onboarding.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored onboarding.Progress
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatalf("file not rewritten as valid JSON: %v", err)
	}
	if stored.Since.IsZero() {
		t.Fatal("since not set when the corrupt file was replaced")
	}
}

func TestGuestMeStoresNothing(t *testing.T) {
	dir := t.TempDir()
	router, _ := newOnboardingTestRouter(t, filepath.Join(t.TempDir(), "users.json"), dir)
	cookie, csrf := guestSession(t, router)

	body := `{"seen_add":["intro"],"welcomed":true,"queue":["theme"],"run":{"mode":"full","from":"start","index":1}}`
	wantUsersStatus(t, usersCall(router, http.MethodPut, "/api/v1/onboarding/me", body, cookie, csrf, true), http.StatusOK)

	data, err := os.ReadFile(filepath.Join(dir, "onboarding.json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "guest-") {
		t.Fatalf("guest progress stored: %s", data)
	}
}

func TestExploreItemCarriesTextAndDetails(t *testing.T) {
	dir := t.TempDir()
	changelog := `{"schema_version":1,"components":[{"id":"dashboard","label":"Dashboard","version":"v0.10.0","releases":[
  {"version":"v0.10.0","groups":[{"type":"feat","entries":[
    {"text":"Checklist","pr":192,"breaking":false,"highlight":true,
     "i18n":{"de":"Checkliste"},
     "details":{"text":{"en":"Longer text","de":"Laengerer Text"},"doc":"docs/checklist.md"},
     "tour":{"steps":[{"target":"checklist","device":"any","title":{"en":"C"},"text":{"en":"C"}}]}}]}]}]}]}`
	files := map[string]string{
		"changelog.json":          changelog,
		"installed-manifest.json": `{"version":"v0.10.0","components":{"dashboard":"v0.10.0"}}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	router, _ := newOnboardingRouterWithState(t, filepath.Join(t.TempDir(), "users.json"), t.TempDir(), t.TempDir(), dir)
	cookie, _ := sessionFor(t, router, "admin", usersAdminPassword)
	items := getOnboarding(t, router, cookie).Explore.Items
	if len(items) != 1 {
		t.Fatalf("explore items = %+v, want one", items)
	}
	item := items[0]
	if item.ID != "h192" || item.Version != "v0.10.0" || item.PR != 192 || item.Text != "Checklist" {
		t.Fatalf("item = %+v, want id h192, version v0.10.0, pr 192, text Checklist", item)
	}
	if item.I18n["de"] != "Checkliste" {
		t.Fatalf("i18n = %v, want de Checkliste", item.I18n)
	}
	if item.Details == nil || item.Details.Text["en"] != "Longer text" || item.Details.Doc != "docs/checklist.md" {
		t.Fatalf("details = %+v, want the longer text and doc", item.Details)
	}
	if item.Tour == nil || len(item.Tour.Steps) != 1 {
		t.Fatalf("tour = %+v, want the checklist step", item.Tour)
	}
}

func TestTourIsStaleWhenAnOpenEntryIsUnknown(t *testing.T) {
	targets := map[string]bool{"known": true}
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	stale := onboardingTourFor(user, piHas(), &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any", Open: []string{"gone"}},
	}}, targets, anyTourCondition)
	if stale == nil || !stale.Stale {
		t.Fatalf("tour = %+v, want stale for an unknown open entry", stale)
	}
	fresh := onboardingTourFor(user, piHas(), &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any", Open: []string{"known"}},
	}}, targets, anyTourCondition)
	if fresh == nil || fresh.Stale {
		t.Fatalf("tour = %+v, want not stale when every open entry is known", fresh)
	}
}

func TestTourLimitedWhenPermissionsHideEveryStep(t *testing.T) {
	needsAutomations := &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any", Need: auth.RoleAutomations},
	}}
	without := auth.User{Roles: []string{auth.RoleViewOverview}}
	with := auth.User{Roles: []string{auth.RoleViewOverview, auth.RoleViewAutomations, auth.RoleAutomations}}
	if item := (onboardingExploreItem{Tour: onboardingTourFor(without, piHas(), needsAutomations, nil, anyTourCondition), TourLimited: tourLimitedFor(without, piHas(), needsAutomations)}); item.Tour != nil || !item.TourLimited {
		t.Fatalf("item = %+v, want no tour and limited for a user without the role", item)
	}
	if tourLimitedFor(with, piHas(), needsAutomations) {
		t.Fatal("limited for a user with the role, want not limited")
	}
	if tourLimitedFor(without, piHas(), nil) {
		t.Fatal("limited without a tour, want not limited")
	}
	exempt := &versions.HighlightTour{Exempt: "Only the backend changed"}
	if tourLimitedFor(without, piHas(), exempt) {
		t.Fatal("limited for an exempt tour, want not limited")
	}
}

// replacementEntry builds an explore item and its unfiltered source tour the
// way onboardingExplore does.
func replacementEntry(id string, pr int, user auth.User, tour *versions.HighlightTour, targets map[string]bool) (onboardingExploreItem, *versions.HighlightTour) {
	return onboardingExploreItem{ID: id, PR: pr, Tour: onboardingTourFor(user, piHas(), tour, targets, anyTourCondition)}, tour
}

func TestReplacementPointsAtTheAllowedStep(t *testing.T) {
	targets := map[string]bool{"known": true}
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	staleItem, staleSource := replacementEntry("h10", 10, user, &versions.HighlightTour{
		Steps:      []versions.TourStep{{Target: "gone", Device: "any"}},
		ReplacedBy: &versions.TourReplacement{PR: 20, Step: 2},
	}, targets)
	newItem, newSource := replacementEntry("h20", 20, user, &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any"},
		{Target: "known", Device: "any"},
	}}, targets)
	items := []onboardingExploreItem{staleItem, newItem}
	resolveReplacements(items, []*versions.HighlightTour{staleSource, newSource}, user, piHas())
	if items[0].Tour.Replacement == nil || *items[0].Tour.Replacement != (onboardingReplacement{ID: "h20", Index: 1}) {
		t.Fatalf("replacement = %+v, want h20 at index 1", items[0].Tour.Replacement)
	}

	// The first step needs a right the user lacks, so the walk starts at index 0.
	newItem, newSource = replacementEntry("h20", 20, user, &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any", Need: auth.RoleUserManagement},
		{Target: "known", Device: "any"},
	}}, targets)
	staleItem, staleSource = replacementEntry("h10", 10, user, staleSource, targets)
	items = []onboardingExploreItem{staleItem, newItem}
	resolveReplacements(items, []*versions.HighlightTour{staleSource, newSource}, user, piHas())
	if items[0].Tour.Replacement == nil || *items[0].Tour.Replacement != (onboardingReplacement{ID: "h20", Index: 0}) {
		t.Fatalf("replacement = %+v, want h20 at index 0", items[0].Tour.Replacement)
	}
}

func TestReplacementNeedsAnAllowedStep(t *testing.T) {
	targets := map[string]bool{"known": true}
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	staleTour := &versions.HighlightTour{
		Steps:      []versions.TourStep{{Target: "gone", Device: "any"}},
		ReplacedBy: &versions.TourReplacement{PR: 20, Step: 2},
	}
	// The named step needs a right the user lacks.
	staleItem, staleSource := replacementEntry("h10", 10, user, staleTour, targets)
	newItem, newSource := replacementEntry("h20", 20, user, &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "known", Device: "any"},
		{Target: "known", Device: "any", Need: auth.RoleUserManagement},
	}}, targets)
	items := []onboardingExploreItem{staleItem, newItem}
	resolveReplacements(items, []*versions.HighlightTour{staleSource, newSource}, user, piHas())
	if items[0].Tour.Replacement != nil {
		t.Fatalf("replacement = %+v, want none when the step is not allowed", items[0].Tour.Replacement)
	}

	// The replacement highlight is stale itself.
	newItem, newSource = replacementEntry("h20", 20, user, &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "gone", Device: "any"},
	}}, targets)
	staleItem, staleSource = replacementEntry("h10", 10, user, staleTour, targets)
	items = []onboardingExploreItem{staleItem, newItem}
	resolveReplacements(items, []*versions.HighlightTour{staleSource, newSource}, user, piHas())
	if items[0].Tour.Replacement != nil {
		t.Fatalf("replacement = %+v, want none when the replacement is stale", items[0].Tour.Replacement)
	}

	// No listed highlight has the PR.
	staleItem, staleSource = replacementEntry("h10", 10, user, staleTour, targets)
	items = []onboardingExploreItem{staleItem}
	resolveReplacements(items, []*versions.HighlightTour{staleSource}, user, piHas())
	if items[0].Tour.Replacement != nil {
		t.Fatalf("replacement = %+v, want none without a listed PR 20", items[0].Tour.Replacement)
	}
}

func TestTourStepWithWhenCompanionIsMarkedUnmetWithoutAPairedCompanion(t *testing.T) {
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	tour := &versions.HighlightTour{Steps: []versions.TourStep{
		{Target: "companion", Device: "any"},
		{Target: "companion-http", Device: "any", When: "companion"},
	}}
	unpaired := onboardingTourFor(user, piHas(), tour, nil, tourConditions{})
	if unpaired == nil || len(unpaired.Steps) != 2 || unpaired.Steps[0].Unmet || !unpaired.Steps[1].Unmet {
		t.Fatalf("unpaired tour = %+v, want both steps with only the second unmet", unpaired)
	}
	paired := onboardingTourFor(user, piHas(), tour, nil, tourConditions{Companion: true})
	if paired == nil || len(paired.Steps) != 2 || paired.Steps[1].Unmet {
		t.Fatalf("paired tour = %+v, want both steps met", paired)
	}
	if tourLimitedFor(user, piHas(), tour) {
		t.Fatal("limited by a when condition, want only permissions to limit")
	}
}
