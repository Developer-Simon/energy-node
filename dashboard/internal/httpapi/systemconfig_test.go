package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/localize"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// newSystemConfigTestRouter folgt newMQTTTestRouter aus mqtt_test.go:
// derselbe Bootstrap-Admin ("admin"/"secret"), der zugleich die Rolle
// system_actions haelt, und derselbe Router-Konstruktor.
func newSystemConfigTestRouter(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	return newSystemConfigTestRouterWith(t, nil)
}

func newSystemConfigTestRouterWith(t *testing.T, executor SystemActionExecutor) (http.Handler, string, string) {
	t.Helper()
	return newSystemConfigTestRouterDeps(t, RouterDependencies{SystemActions: executor})
}

// newSystemConfigTestRouterDeps baut den Router wie newSystemConfigTestRouterWith,
// übernimmt aber die übrigen Abhängigkeiten aus extra.
func newSystemConfigTestRouterDeps(t *testing.T, extra RouterDependencies) (http.Handler, string, string) {
	t.Helper()
	dataDir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.json")
	template, err := os.ReadFile(filepath.Join("..", "appconfig", "energy-node.config.json"))
	if err != nil {
		t.Fatalf("Vorlage lesen: %v", err)
	}
	if err := os.WriteFile(configPath, template, 0o664); err != nil {
		t.Fatal(err)
	}
	manager, err := auth.NewManager(filepath.Join(dataDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	extra.Auth = manager
	extra.DataDir = dataDir
	extra.AppConfigPath = configPath
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(dataDir), nil, nil, nil, nil, nil, extra)
	return router, configPath, dataDir
}

// newSystemConfigLiveRouter liefert den Router mit Nachlader und einem Recorder
// für die Live-Übernahme. Die Liste enthält jede übernommene Konfiguration.
func newSystemConfigLiveRouter(t *testing.T, reloader ConfigReloader) (http.Handler, string, *[]appconfig.Config) {
	t.Helper()
	var applied []appconfig.Config
	router, configPath, _ := newSystemConfigTestRouterDeps(t, RouterDependencies{
		ConfigReloader:  reloader,
		ApplyLiveConfig: func(cfg appconfig.Config) { applied = append(applied, cfg) },
	})
	return router, configPath, &applied
}

func putSystemConfig(t *testing.T, router http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	cookie, csrfToken := loginAsAdmin(t, router)
	request := httptest.NewRequest(http.MethodPut, "/api/v1/system/config", strings.NewReader(body))
	request.AddCookie(cookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-CSRF-Token", csrfToken)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

// documentWith liefert die Vorlage mit einer geaenderten Stelle, als
// JSON-Text fuer den Request-Body.
func documentWith(t *testing.T, configPath string, mutate func(map[string]any)) string {
	t.Helper()
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	mutate(document)
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestSystemConfigGetReturnsFileWithoutSecrets(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	cookie, _ := loginAsAdmin(t, router)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config", nil)
	request.AddCookie(cookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Config struct {
			MQTT struct {
				PasswordFile string `json:"password_file"`
			} `json:"mqtt"`
		} `json:"config"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("Antwort entpacken: %v", err)
	}
	if payload.Config.MQTT.PasswordFile != "/etc/energy-node/mqtt.pw" {
		t.Fatalf("password_file = %q, erwartet den Pfad aus der Datei", payload.Config.MQTT.PasswordFile)
	}
	if strings.Contains(recorder.Body.String(), `"password"`) {
		t.Fatal("die Antwort enthaelt ein password-Feld")
	}
	_ = configPath
}

func TestSystemConfigSchemaIsServed(t *testing.T) {
	router, _, _ := newSystemConfigTestRouter(t)
	// Nicht rollengeschuetzt: ein Gast-Login reicht, wie bei GET des Dokuments.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config/schema", nil)
	request.AddCookie(loginAsGuest(t, router))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET schema status %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type %q, want application/json", got)
	}
	var schema struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &schema); err != nil {
		t.Fatalf("Schema entpacken: %v", err)
	}
	if schema.Type != "object" {
		t.Fatalf("schema.type = %q, want object", schema.Type)
	}
	for _, section := range []string{"schema_version", "mqtt", "paths", "dashboard"} {
		if _, ok := schema.Properties[section]; !ok {
			t.Fatalf("Schema beschreibt %q nicht", section)
		}
	}
}

func TestSystemConfigSchemaRejectsPut(t *testing.T) {
	router, _, _ := newSystemConfigTestRouter(t)
	request := httptest.NewRequest(http.MethodPut, "/api/v1/system/config/schema", strings.NewReader("{}"))
	request.AddCookie(loginAsGuest(t, router))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT schema status %d, want 405", recorder.Code)
	}
}

func TestSystemConfigPutRejectedForGuest(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	before, _ := os.ReadFile(configPath)

	guestCookie := loginAsGuest(t, router)
	request := httptest.NewRequest(http.MethodPut, "/api/v1/system/config", strings.NewReader(string(before)))
	request.AddCookie(guestCookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code == http.StatusOK {
		t.Fatalf("Gast-PUT status %d, erwartet Ablehnung", recorder.Code)
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != string(before) {
		t.Fatal("die Datei wurde trotz Ablehnung geaendert")
	}
}

func TestSystemConfigPutRejectedWithoutHTTPSAndWithoutCSRF(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	body, _ := os.ReadFile(configPath)
	cookie, csrfToken := loginAsAdmin(t, router)

	// Ohne X-Forwarded-Proto erkennt authMiddleware das Admin-Cookie gar
	// nicht erst - der Weg ueber HTTP ist damit durchgehend gesperrt.
	insecure := httptest.NewRequest(http.MethodPut, "/api/v1/system/config", strings.NewReader(string(body)))
	insecure.AddCookie(cookie)
	insecure.Header.Set("X-CSRF-Token", csrfToken)
	insecureRecorder := httptest.NewRecorder()
	router.ServeHTTP(insecureRecorder, insecure)
	if insecureRecorder.Code == http.StatusOK {
		t.Fatalf("PUT ueber HTTP status %d, erwartet Ablehnung", insecureRecorder.Code)
	}

	noCSRF := httptest.NewRequest(http.MethodPut, "/api/v1/system/config", strings.NewReader(string(body)))
	noCSRF.AddCookie(cookie)
	noCSRF.Header.Set("X-Forwarded-Proto", "https")
	noCSRFRecorder := httptest.NewRecorder()
	router.ServeHTTP(noCSRFRecorder, noCSRF)
	if noCSRFRecorder.Code != http.StatusForbidden {
		t.Fatalf("PUT ohne CSRF status %d, erwartet 403", noCSRFRecorder.Code)
	}
}

func TestSystemConfigPutRejectsPathOutsideAllowlist(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	before, _ := os.ReadFile(configPath)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["mqtt"].(map[string]any)["password_file"] = "/etc/shadow"
	})

	recorder := putSystemConfig(t, router, body)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, erwartet 400: %s", recorder.Code, recorder.Body.String())
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != string(before) {
		t.Fatal("die Datei wurde trotz abgelehntem Pfad geaendert")
	}
}

func TestSystemConfigPutRejectsAHalfTLSPair(t *testing.T) {
	router, configPath, dataDir := newSystemConfigTestRouter(t)
	before, _ := os.ReadFile(configPath)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["dashboard"].(map[string]any)["tls"] = map[string]any{"cert_file": "/etc/energy-node-dashboard/cert.pem", "key_file": ""}
	})

	recorder := putSystemConfig(t, router, body)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, erwartet 400: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Code       string `json:"code"`
		MessageKey string `json:"message_key"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Code != "config_rejected" || response.MessageKey != "error.config_rejected.tls_pair" {
		t.Fatalf("code %q, message_key %q", response.Code, response.MessageKey)
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != string(before) {
		t.Fatal("die Datei wurde trotz halbem TLS-Paar geaendert")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "revisions", "system-config")); err == nil {
		t.Fatal("eine Revision wurde trotz Ablehnung geschrieben")
	}
}

func TestSystemConfigPutRejectsSchemaViolation(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	before, _ := os.ReadFile(configPath)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["dashboard"].(map[string]any)["port"] = "8080"
	})

	recorder := putSystemConfig(t, router, body)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, erwartet 400: %s", recorder.Code, recorder.Body.String())
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != string(before) {
		t.Fatal("die Datei wurde trotz Schemaverletzung geaendert")
	}
}

func TestSystemConfigPutWritesAndKeepsRevision(t *testing.T) {
	router, configPath, dataDir := newSystemConfigTestRouter(t)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["logging"].(map[string]any)["level"] = "DEBUG"
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d, erwartet 200: %s", recorder.Code, recorder.Body.String())
	}

	written, _ := os.ReadFile(configPath)
	if !strings.Contains(string(written), "DEBUG") {
		t.Fatal("der neue Wert steht nicht in der Datei")
	}
	revisions, err := os.ReadDir(filepath.Join(dataDir, "revisions", "system-config"))
	if err != nil {
		t.Fatalf("Revisionsverzeichnis: %v", err)
	}
	if len(revisions) != 1 {
		t.Fatalf("%d Revisionen, erwartet 1", len(revisions))
	}
}

func TestSystemConfigPutReportsRestartRequiredFields(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)

	logLevelBody := documentWith(t, configPath, func(document map[string]any) {
		document["logging"].(map[string]any)["level"] = "DEBUG"
	})
	var payload struct {
		RestartRequired []string `json:"restart_required"`
	}
	recorder := putSystemConfig(t, router, logLevelBody)
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.RestartRequired) != 0 {
		t.Fatalf("restart_required = %v, erwartet leer", payload.RestartRequired)
	}

	hostBody := documentWith(t, configPath, func(document map[string]any) {
		document["mqtt"].(map[string]any)["host"] = "broker.local"
	})
	recorder = putSystemConfig(t, router, hostBody)
	payload.RestartRequired = nil
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(payload.RestartRequired, "dashboard") {
		t.Fatalf("restart_required = %v, erwartet dashboard (mqtt startet alle Dienste neu)", payload.RestartRequired)
	}
}

func TestSystemConfigPutReloadsOnlyTheChangedService(t *testing.T) {
	reloader := &recordingReloader{}
	router, configPath, _ := newSystemConfigLiveRouter(t, reloader)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["services"].(map[string]any)["shelly"].(map[string]any)["poll_interval_s"] = 30
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(reloader.calls, []string{"shelly"}) {
		t.Fatalf("Reloader-Aufrufe %v, erwartet [shelly]", reloader.calls)
	}
	if !strings.Contains(recorder.Body.String(), `"restart_required":[]`) {
		t.Fatalf("restart_required nicht leer: %s", recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"reloaded":{"shelly":"ok"}`) {
		t.Fatalf("reloaded nicht wie erwartet: %s", recorder.Body.String())
	}
}

func TestSystemConfigPutReloadsAlthoughARestartIsNeeded(t *testing.T) {
	reloader := &recordingReloader{}
	router, configPath, _ := newSystemConfigLiveRouter(t, reloader)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["services"].(map[string]any)["shelly"].(map[string]any)["poll_interval_s"] = 30
		document["dashboard"].(map[string]any)["port"] = 8090
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if !reflect.DeepEqual(reloader.calls, []string{"shelly"}) {
		t.Fatalf("Reloader-Aufrufe %v, erwartet [shelly]", reloader.calls)
	}
	if !strings.Contains(recorder.Body.String(), `"restart_required":["dashboard"]`) {
		t.Fatalf("restart_required = %s, erwartet [dashboard]", recorder.Body.String())
	}
}

func TestSystemConfigPutReportsAFailedReloadAndKeepsTheFile(t *testing.T) {
	reloader := &recordingReloader{err: errors.New("broker down")}
	router, configPath, _ := newSystemConfigLiveRouter(t, reloader)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["services"].(map[string]any)["shelly"].(map[string]any)["poll_interval_s"] = 30
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"reloaded":{"shelly":"broker down"}`) {
		t.Fatalf("reloaded enthält den Fehler nicht: %s", recorder.Body.String())
	}
	written := readJSONFile(t, configPath)
	if got := written["services"].(map[string]any)["shelly"].(map[string]any)["poll_interval_s"]; got != float64(30) {
		t.Fatalf("poll_interval_s %v, erwartet 30 in der Datei", got)
	}
}

func TestSystemConfigPutAppliesLiveValues(t *testing.T) {
	router, configPath, applied := newSystemConfigLiveRouter(t, nil)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["dashboard"].(map[string]any)["node_poll_interval_s"] = 30
		document["logging"].(map[string]any)["level"] = "DEBUG"
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	if len(*applied) != 1 {
		t.Fatalf("ApplyLiveConfig %d-mal aufgerufen, erwartet 1", len(*applied))
	}
	cfg := (*applied)[0]
	if cfg.Dashboard.NodePollIntervalS != 30 || cfg.Logging.Level != "DEBUG" {
		t.Fatalf("übernommen Takt %v Level %q, erwartet 30 und DEBUG", cfg.Dashboard.NodePollIntervalS, cfg.Logging.Level)
	}
}

func TestSystemConfigPutDoesNotApplyWhenWritingFails(t *testing.T) {
	reloader := &recordingReloader{}
	router, configPath, applied := newSystemConfigLiveRouter(t, reloader)
	readOnlyConfigDir(t, configPath)
	body := documentWith(t, configPath, func(document map[string]any) {
		document["services"].(map[string]any)["shelly"].(map[string]any)["poll_interval_s"] = 30
		document["dashboard"].(map[string]any)["node_poll_interval_s"] = 30
	})

	recorder := putSystemConfig(t, router, body)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, erwartet 500: %s", recorder.Code, recorder.Body.String())
	}
	if len(*applied) != 0 || len(reloader.calls) != 0 {
		t.Fatalf("übernommen %d, nachgeladen %v, erwartet nichts", len(*applied), reloader.calls)
	}
}

func TestSystemConfigSchemaFollowsTheLanguage(t *testing.T) {
	router, _, _ := newSystemConfigTestRouter(t)
	session := loginAsGuest(t, router)
	keys := regexp.MustCompile(`"[A-Za-z_]+":`)
	var source bytes.Buffer
	if err := json.Compact(&source, appconfig.Schema()); err != nil {
		t.Fatal(err)
	}
	wantKeys := keys.FindAllString(source.String(), -1)
	for lang, want := range map[string]string{"de": "Broker-Host", "en": "Broker host"} {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config/schema", nil)
		request.AddCookie(session)
		request.AddCookie(&http.Cookie{Name: localize.CookieName, Value: lang})
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d", lang, recorder.Code)
		}
		var body bytes.Buffer
		if err := json.Compact(&body, recorder.Body.Bytes()); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if !strings.Contains(body.String(), `"title":"`+want+`"`) {
			t.Errorf("%s: schema lacks %q", lang, want)
		}
		if got := keys.FindAllString(body.String(), -1); !reflect.DeepEqual(got, wantKeys) {
			t.Errorf("%s: keys or key order changed", lang)
		}
	}
}

// installingExecutor steht fuer apply-app-config: es merkt sich die
// gestagete Datei zum Aufrufzeitpunkt.
type installingExecutor struct {
	stagedPath string
	staged     string
	calls      []systemactions.Action
	err        error
}

func (e *installingExecutor) Execute(_ context.Context, action systemactions.Action) error {
	e.calls = append(e.calls, action)
	data, _ := os.ReadFile(e.stagedPath)
	e.staged = string(data)
	return e.err
}

// readOnlyConfigDir macht das Verzeichnis der config.json so unbeschreibbar
// wie /etc/energy-node mit 0755 fuer die Dienstgruppe. Als root greift das
// nicht, dann ueberspringt der Test.
func readOnlyConfigDir(t *testing.T, configPath string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("als root blockiert chmod 0555 nichts")
	}
	dir := filepath.Dir(configPath)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func TestSystemConfigPutUsesHelperWhenDirectWriteIsDenied(t *testing.T) {
	executor := &installingExecutor{}
	router, configPath, dataDir := newSystemConfigTestRouterWith(t, executor)
	executor.stagedPath = filepath.Join(dataDir, systemactions.StagedAppConfigName)
	readOnlyConfigDir(t, configPath)

	body := documentWith(t, configPath, func(doc map[string]any) {})
	recorder := putSystemConfig(t, router, body)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", recorder.Code, recorder.Body.String())
	}
	if len(executor.calls) != 1 || executor.calls[0] != systemactions.ApplyAppConfig {
		t.Fatalf("calls = %v, want [apply-app-config]", executor.calls)
	}
	if executor.staged != body {
		t.Fatalf("gestagete Datei weicht vom Request-Body ab")
	}
	if _, err := os.Stat(executor.stagedPath); !os.IsNotExist(err) {
		t.Fatalf("Staging-Datei nicht aufgeraeumt (%v)", err)
	}
}

func TestSystemConfigPutDoesNotCallHelperWhenDirectWriteWorks(t *testing.T) {
	executor := &installingExecutor{}
	router, configPath, _ := newSystemConfigTestRouterWith(t, executor)

	recorder := putSystemConfig(t, router, documentWith(t, configPath, func(doc map[string]any) {}))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body %s", recorder.Code, recorder.Body.String())
	}
	if len(executor.calls) != 0 {
		t.Fatalf("Helper darf nicht laufen, calls = %v", executor.calls)
	}
}

func TestSystemConfigPutReportsHelperFailureAndLeavesNoStagingFile(t *testing.T) {
	executor := &installingExecutor{err: errors.New("exit status 65")}
	router, configPath, dataDir := newSystemConfigTestRouterWith(t, executor)
	executor.stagedPath = filepath.Join(dataDir, systemactions.StagedAppConfigName)
	readOnlyConfigDir(t, configPath)

	recorder := putSystemConfig(t, router, documentWith(t, configPath, func(doc map[string]any) {}))

	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "config_not_writable") {
		t.Fatalf("status = %d, body %s, want 500 config_not_writable", recorder.Code, recorder.Body.String())
	}
	if _, err := os.Stat(executor.stagedPath); !os.IsNotExist(err) {
		t.Fatalf("Staging-Datei nach Helper-Fehler nicht aufgeraeumt (%v)", err)
	}
}

func TestSystemConfigPutWithoutExecutorKeepsConfigNotWritable(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouter(t)
	readOnlyConfigDir(t, configPath)

	recorder := putSystemConfig(t, router, documentWith(t, configPath, func(doc map[string]any) {}))

	if recorder.Code != http.StatusInternalServerError || !strings.Contains(recorder.Body.String(), "config_not_writable") {
		t.Fatalf("status = %d, body %s, want 500 config_not_writable", recorder.Code, recorder.Body.String())
	}
}

func TestSystemConfigPutDoesNotCallHelperForNonPermissionErrors(t *testing.T) {
	executor := &installingExecutor{}
	dataDir := t.TempDir()
	// Elternpfad ist eine Datei: der direkte Schreibversuch scheitert mit
	// ENOTDIR, nicht mit einem Rechtefehler.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeSystemConfig(context.Background(), filepath.Join(blocker, "config.json"), dataDir, []byte(`{}`), executor)
	if err == nil {
		t.Fatal("erwartet Fehler")
	}
	if len(executor.calls) != 0 {
		t.Fatalf("Helper darf bei Nicht-Rechtefehler nicht laufen, calls = %v", executor.calls)
	}
}

func TestRuntimeDirChangeRequiresRestart(t *testing.T) {
	previous := []byte(`{"paths":{"devices_dir":"/d","data_dir":"/e"}}`)
	next := []byte(`{"paths":{"devices_dir":"/d","data_dir":"/e","runtime_dir":"/mnt/ssd/runtime"}}`)
	impact := configChanges(previous, next)
	if !reflect.DeepEqual(impact.Restart, []string{"dashboard"}) {
		t.Fatalf("Restart = %v, erwartet [dashboard]", impact.Restart)
	}
}

func TestSystemConfigGetListsPendingRestarts(t *testing.T) {
	router, configPath, _ := newSystemConfigTestRouterDeps(t, RouterDependencies{RestartLedger: NewRestartLedger()})
	cookie, _ := loginAsAdmin(t, router)

	readPending := func() json.RawMessage {
		t.Helper()
		request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config", nil)
		request.AddCookie(cookie)
		request.Header.Set("X-Forwarded-Proto", "https")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("GET Status %d: %s", recorder.Code, recorder.Body.String())
		}
		var payload map[string]json.RawMessage
		if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return payload["restart_pending"]
	}

	if got := string(readPending()); got != "[]" {
		t.Fatalf("restart_pending ohne Änderung = %s, erwartet []", got)
	}

	body := documentWith(t, configPath, func(document map[string]any) {
		document["dashboard"].(map[string]any)["port"] = 18123
	})
	if recorder := putSystemConfig(t, router, body); recorder.Code != http.StatusOK {
		t.Fatalf("PUT Status %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := string(readPending()); got != `["dashboard"]` {
		t.Fatalf("restart_pending nach dashboard.port = %s, erwartet [\"dashboard\"]", got)
	}
}

func TestSystemConfigGetPendingIsEmptyListWithoutLedger(t *testing.T) {
	router, _, _ := newSystemConfigTestRouterDeps(t, RouterDependencies{})
	cookie, _ := loginAsAdmin(t, router)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config", nil)
	request.AddCookie(cookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if got := string(payload["restart_pending"]); got != "[]" {
		t.Fatalf("restart_pending ohne Ledger = %s, erwartet []", got)
	}
}

func getJSON(t *testing.T, router http.Handler, cookie *http.Cookie, target string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestSystemConfigGetReturnsPollFloors(t *testing.T) {
	router, _, _ := newSystemConfigTestRouterDeps(t, RouterDependencies{PollFloors: map[string]float64{"shelly": 2, "apsystems": 60}})
	cookie, _ := loginAsAdmin(t, router)
	recorder := getJSON(t, router, cookie, "/api/v1/system/config")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET Status %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		PollFloors map[string]float64 `json:"poll_floors"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(payload.PollFloors, map[string]float64{"shelly": 2, "apsystems": 60}) {
		t.Fatalf("poll_floors = %v", payload.PollFloors)
	}
}

func TestSystemConfigRevisionIsReadable(t *testing.T) {
	router, _, dataDir := newSystemConfigTestRouter(t)
	cookie, _ := loginAsAdmin(t, router)
	stored := []byte(`{"logging":{"level":"INFO"}}`)
	if err := writeSystemConfigRevision(dataDir, stored); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "revisions", "system-config"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("Revisionen: %v, %d", err, len(entries))
	}
	name := entries[0].Name()

	recorder := getJSON(t, router, cookie, "/api/v1/system/config/revisions/"+name)
	if recorder.Code != http.StatusOK {
		t.Fatalf("Status %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Config json.RawMessage `json:"config"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if string(payload.Config) != string(stored) {
		t.Fatalf("config = %s, erwartet %s", payload.Config, stored)
	}
}

func TestSystemConfigRevisionRejectsBadAndUnknownNames(t *testing.T) {
	router, _, dataDir := newSystemConfigTestRouter(t)
	cookie, _ := loginAsAdmin(t, router)
	if err := writeSystemConfigRevision(dataDir, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..%2Fconfig.json", "%2E%2E%2Fconfig.json", "config.json", "2026-12-13T10:00:00.000Z.txt", "nope.json"} {
		recorder := getJSON(t, router, cookie, "/api/v1/system/config/revisions/"+name)
		if recorder.Code == http.StatusOK {
			t.Fatalf("%s: Status 200, erwartet Ablehnung", name)
		}
		if strings.Contains(recorder.Body.String(), `"config"`) {
			t.Fatalf("%s: Inhalt ausgeliefert", name)
		}
	}
	// Gültiges Format, aber keine Datei.
	if recorder := getJSON(t, router, cookie, "/api/v1/system/config/revisions/2026-01-01T00:00:00.000Z.json"); recorder.Code != http.StatusNotFound {
		t.Fatalf("unbekannte Revision Status %d, erwartet 404", recorder.Code)
	}
	// Ein Pfad mit Traversal darf die config.json neben dem Revisionsordner nicht lesen.
	if recorder := getJSON(t, router, cookie, "/api/v1/system/config/revisions/../../config.json"); recorder.Code == http.StatusOK {
		t.Fatalf("Traversal Status %d", recorder.Code)
	}
}

func TestSystemConfigRevisionRequiresSystemRight(t *testing.T) {
	router, _, dataDir := newSystemConfigTestRouter(t)
	if err := writeSystemConfigRevision(dataDir, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(dataDir, "revisions", "system-config"))
	guest := loginAsGuest(t, router)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/system/config/revisions/"+entries[0].Name(), nil)
	request.AddCookie(guest)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("Gast Status %d, erwartet 403", recorder.Code)
	}
	anonymous := httptest.NewRecorder()
	router.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/api/v1/system/config/revisions/"+entries[0].Name(), nil))
	if anonymous.Code == http.StatusOK {
		t.Fatalf("ohne Anmeldung Status 200")
	}
}

func TestServicesStatusListsKnownServices(t *testing.T) {
	agent := nodeagent.New(nodeagent.Options{NodeID: "energy_node"})
	agent.SetServiceCatalog([]string{"shelly", "apsystems"}, nil)
	agent.ObserveLiveness("outstation/shelly/status/online", []byte("1"))
	agent.ObserveLiveness("outstation/shelly/settings/status", []byte(`{"last_update":1,"runtime_status":"ok","error_code":""}`))
	router, _, _ := newSystemConfigTestRouterDeps(t, RouterDependencies{NodeAgent: agent})
	cookie, _ := loginAsAdmin(t, router)

	recorder := getJSON(t, router, cookie, "/api/v1/system/services/status")
	if recorder.Code != http.StatusOK {
		t.Fatalf("Status %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload map[string]struct {
		Online        bool   `json:"online"`
		RuntimeStatus string `json:"runtime_status"`
		ErrorCode     string `json:"error_code"`
		ReceivedAt    string `json:"received_at"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload) != 1 {
		t.Fatalf("Einträge = %v, erwartet nur shelly", payload)
	}
	shelly := payload["shelly"]
	if !shelly.Online || shelly.RuntimeStatus != "ok" || shelly.ErrorCode != "" {
		t.Fatalf("shelly = %+v", shelly)
	}
	if _, err := time.Parse(time.RFC3339Nano, shelly.ReceivedAt); err != nil {
		t.Fatalf("received_at %q: %v", shelly.ReceivedAt, err)
	}
}

func TestSystemConfigGetReturnsPortTitles(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ha_forecast_solar.json", `{"service_id":"ha_forecast_solar","ha_port":{"title":{"de":"Solarprognose","en":"Solar forecast"}}}`)
	write("ha_nordpool.json", `{"service_id":"ha_nordpool","ha_port":{}}`)
	write("ha_broken.json", `{"service_id":"ha_broken","ha_port":`)
	write("shelly.json", `{"service_id":"shelly","ha_port":{"title":{"en":"Shelly"}}}`)
	previous := portManifestDir
	portManifestDir = dir
	t.Cleanup(func() { portManifestDir = previous })

	router, _, _ := newSystemConfigTestRouter(t)
	cookie, _ := loginAsAdmin(t, router)
	recorder := getJSON(t, router, cookie, "/api/v1/system/config")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		PortTitles map[string]map[string]string `json:"port_titles"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"ha_forecast_solar": {"de": "Solarprognose", "en": "Solar forecast"},
	}
	if !reflect.DeepEqual(payload.PortTitles, want) {
		t.Fatalf("port_titles = %v, want %v", payload.PortTitles, want)
	}
}

func TestSystemConfigGetPortTitlesWithoutManifestDir(t *testing.T) {
	previous := portManifestDir
	portManifestDir = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { portManifestDir = previous })

	router, _, _ := newSystemConfigTestRouter(t)
	cookie, _ := loginAsAdmin(t, router)
	recorder := getJSON(t, router, cookie, "/api/v1/system/config")
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		PortTitles map[string]map[string]string `json:"port_titles"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.PortTitles == nil || len(payload.PortTitles) != 0 {
		t.Fatalf("port_titles = %v, want empty object", payload.PortTitles)
	}
}
