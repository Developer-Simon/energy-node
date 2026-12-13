package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// mqttPasswordPath ist mqtt.password_file der Vorlage config.json.
const mqttPasswordPath = "/etc/energy-node/mqtt.pw"

// brokerEnv ist ein Router mit einer config.json-Kopie, einem Datenverzeichnis
// und dem Legacy-Credential-Store im selben Verzeichnis.
type brokerEnv struct {
	router      http.Handler
	manager     *auth.Manager
	configPath  string
	dataDir     string
	credentials *mqttclient.CredentialStore
	ledger      *RestartLedger
}

func newBrokerEnv(t *testing.T) *brokerEnv {
	t.Helper()
	dataDir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.json")
	template, err := os.ReadFile(filepath.Join("..", "appconfig", "energy-node.config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, template, 0o664); err != nil {
		t.Fatal(err)
	}
	manager, err := auth.NewManager(filepath.Join(dataDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	env := &brokerEnv{
		manager:     manager,
		configPath:  configPath,
		dataDir:     dataDir,
		credentials: mqttclient.NewCredentialStore(dataDir),
		ledger:      NewRestartLedger(),
	}
	env.router = NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(dataDir), nil, nil, nil, nil, nil, RouterDependencies{
		Auth:            manager,
		DataDir:         dataDir,
		AppConfigPath:   configPath,
		MQTTCredentials: env.credentials,
		RestartLedger:   env.ledger,
	})
	return env
}

// brokerPasswords ersetzt das Schreiben und Lesen des Broker-Passworts durch
// eine Map, damit kein Test /etc berührt. writes merkt die Ziele.
type brokerPasswords struct {
	files  map[string]string
	writes []string
}

func fakeBrokerPasswords(t *testing.T, initial map[string]string) *brokerPasswords {
	t.Helper()
	fake := &brokerPasswords{files: map[string]string{}}
	for path, value := range initial {
		fake.files[path] = value
	}
	oldWrite, oldRead := writeBrokerPassword, readBrokerPassword
	t.Cleanup(func() { writeBrokerPassword, readBrokerPassword = oldWrite, oldRead })
	writeBrokerPassword = func(_ context.Context, _ SystemActionExecutor, _, target, password string) error {
		if password == "" {
			return fs.ErrInvalid
		}
		fake.writes = append(fake.writes, target)
		fake.files[target] = password
		return nil
	}
	readBrokerPassword = func(path string) (string, error) {
		value, ok := fake.files[path]
		if !ok {
			return "", fs.ErrNotExist
		}
		return value, nil
	}
	return fake
}

// captureMQTTTests ersetzt den Verbindungstest und sammelt, was er wählen würde.
func captureMQTTTests(t *testing.T) *[]mqttclient.Config {
	t.Helper()
	old := mqttTestConnection
	t.Cleanup(func() { mqttTestConnection = old })
	var dialed []mqttclient.Config
	mqttTestConnection = func(cfg mqttclient.Config, _ time.Duration) mqttclient.TestResult {
		dialed = append(dialed, cfg)
		return mqttclient.TestResult{OK: true}
	}
	return &dialed
}

func sendMQTT(t *testing.T, router http.Handler, method, path, body string, cookie *http.Cookie, csrf string, https bool) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if https {
		request.Header.Set("X-Forwarded-Proto", "https")
	}
	if csrf != "" {
		request.Header.Set("X-CSRF-Token", csrf)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func readJSONDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func restartPending(t *testing.T, recorder *httptest.ResponseRecorder) []string {
	t.Helper()
	var response struct {
		RestartPending []string `json:"restart_pending"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("restart_pending: %v in %s", err, recorder.Body.String())
	}
	return response.RestartPending
}

func expectStatus(t *testing.T, recorder *httptest.ResponseRecorder, want int) {
	t.Helper()
	if recorder.Code != want {
		t.Fatalf("status %d, want %d: %s", recorder.Code, want, recorder.Body.String())
	}
}

func fileBytes(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestMQTTBrokerPutWritesHostPortAndUserOnly(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	cookie, csrf := loginAsAdmin(t, env.router)
	before := readJSONDocument(t, env.configPath)

	recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", `{"host":"broker.local","port":8883,"username":"neu"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)

	after := readJSONDocument(t, env.configPath)
	mqttAfter := after["mqtt"].(map[string]any)
	if mqttAfter["host"] != "broker.local" || mqttAfter["port"] != float64(8883) || mqttAfter["username"] != "neu" {
		t.Fatalf("mqtt section = %#v", mqttAfter)
	}
	mqttBefore := before["mqtt"].(map[string]any)
	if mqttAfter["password_file"] != mqttBefore["password_file"] {
		t.Fatalf("password_file changed without a password: %v", mqttAfter["password_file"])
	}
	for key, value := range before {
		if key != "mqtt" && !reflect.DeepEqual(value, after[key]) {
			t.Fatalf("field %q changed", key)
		}
	}
	pending := restartPending(t, recorder)
	for _, name := range configImpactAllNames(after) {
		if !slices.Contains(pending, name) {
			t.Fatalf("restart_pending %v lacks %q", pending, name)
		}
	}
	if !slices.Contains(pending, "dashboard") {
		t.Fatalf("restart_pending %v lacks dashboard", pending)
	}
	revisions, _ := os.ReadDir(filepath.Join(env.dataDir, "revisions", "system-config"))
	if len(revisions) != 1 {
		t.Fatalf("revisions = %d, want 1", len(revisions))
	}
}

func TestMQTTBrokerPutWithPasswordWritesFileAndRestartsEverything(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	cookie, csrf := loginAsAdmin(t, env.router)
	// Dieselben Werte wie in der Vorlage: config.json bleibt gleich, das
	// Passwort ist neu, also müssen Dashboard und Dienste trotzdem neu starten.
	body := `{"host":"127.0.0.1","port":1883,"username":"energynode_client","password":"neu-geheim"}`

	recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if passwords.files[mqttPasswordPath] != "neu-geheim" {
		t.Fatalf("password file not written")
	}
	if strings.Contains(recorder.Body.String(), "neu-geheim") {
		t.Fatal("response leaked the password")
	}
	pending := restartPending(t, recorder)
	if !slices.Contains(pending, "dashboard") || len(pending) < 2 {
		t.Fatalf("restart_pending = %v, want dashboard and all services", pending)
	}
}

func TestMQTTBrokerPutWithoutPasswordLeavesPasswordFileAlone(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	cookie, csrf := loginAsAdmin(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", `{"host":"broker.local","port":1883,"username":""}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if len(passwords.writes) != 0 || passwords.files[mqttPasswordPath] != "alt" {
		t.Fatalf("password touched without a password: writes %v", passwords.writes)
	}
}

func TestMQTTBrokerPutFillsEmptyPasswordFileWithDefault(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, nil)
	cookie, csrf := loginAsAdmin(t, env.router)
	empty := documentWith(t, env.configPath, func(doc map[string]any) {
		doc["mqtt"].(map[string]any)["password_file"] = ""
	})
	if err := os.WriteFile(env.configPath, []byte(empty), 0o664); err != nil {
		t.Fatal(err)
	}

	body := `{"host":"127.0.0.1","port":1883,"username":"energynode_client","password":"neu"}`
	recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if passwords.files[mqttDefaultPasswordFile] != "neu" {
		t.Fatalf("default password file not written: %v", passwords.writes)
	}
	if got := readJSONDocument(t, env.configPath)["mqtt"].(map[string]any)["password_file"]; got != mqttDefaultPasswordFile {
		t.Fatalf("password_file = %v, want %s", got, mqttDefaultPasswordFile)
	}
}

func TestMQTTBrokerPutRestoresOldPasswordWhenSavingFails(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	cookie, csrf := loginAsAdmin(t, env.router)
	before := fileBytes(t, env.configPath)
	// Ein Datei an Stelle des Revisionsordners lässt das Speichern scheitern,
	// nachdem das Passwort schon geschrieben ist.
	if err := os.WriteFile(filepath.Join(env.dataDir, "revisions"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	body := `{"host":"127.0.0.1","port":1883,"username":"energynode_client","password":"neu"}`
	recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusInternalServerError)
	if !strings.Contains(recorder.Body.String(), "revision_failed") {
		t.Fatalf("code: %s", recorder.Body.String())
	}
	if passwords.files[mqttPasswordPath] != "alt" {
		t.Fatalf("old password not restored, file holds %d bytes", len(passwords.files[mqttPasswordPath]))
	}
	if fileBytes(t, env.configPath) != before {
		t.Fatal("config.json changed although saving failed")
	}
}

func TestMQTTBrokerPutRejectsInvalidValuesBeforeWriting(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	cookie, csrf := loginAsAdmin(t, env.router)
	before := fileBytes(t, env.configPath)
	tooLong := strings.Repeat("x", mqttPasswordMaxBytes+1)
	cases := map[string]string{
		"empty host":       `{"host":"","port":1883,"username":""}`,
		"port zero":        `{"host":"broker","port":0,"username":""}`,
		"port too high":    `{"host":"broker","port":65536,"username":""}`,
		"host with space":  `{"host":"bad host","port":1883,"username":""}`,
		"host with slash":  `{"host":"a/b","port":1883,"username":""}`,
		"username control": `{"host":"broker","port":1883,"username":"ab\u0001c"}`,
		"password too big": `{"host":"broker","port":1883,"username":"","password":"` + tooLong + `"}`,
	}
	for name, body := range cases {
		recorder := sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, cookie, csrf, true)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400: %s", name, recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "xxxxxxxxxx") {
			t.Fatalf("%s: response echoed the password", name)
		}
	}
	if len(passwords.writes) != 0 || fileBytes(t, env.configPath) != before {
		t.Fatal("a rejected request wrote something")
	}
}

func TestMQTTBrokerPutRejectsMissingPermissions(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	adminCookie, adminCSRF := loginAsAdmin(t, env.router)
	// Der Gast meldet sich über HTTPS an, damit die Rollenprüfung greift und
	// nicht schon das fehlende Cookie.
	guestLogin := sendMQTT(t, env.router, http.MethodPost, "/api/v1/auth/guest", "", nil, "", true)
	expectStatus(t, guestLogin, http.StatusOK)
	guestCookie := guestLogin.Result().Cookies()[0]
	restrictedCookie, restrictedCSRF := loginWithRoles(t, env.router, env.manager, "henry", []string{auth.RoleHTTPLogin, auth.RoleMQTTConfig})
	body := `{"host":"broker.local","port":1883,"username":""}`
	before := fileBytes(t, env.configPath)

	cases := map[string]*httptest.ResponseRecorder{
		"guest":             sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, guestCookie, "", true),
		"no system_actions": sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, restrictedCookie, restrictedCSRF, true),
		"no https":          sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, adminCookie, adminCSRF, false),
		"no csrf":           sendMQTT(t, env.router, http.MethodPut, "/api/v1/mqtt/broker", body, adminCookie, "", true),
	}
	for name, recorder := range cases {
		if recorder.Code != http.StatusForbidden {
			// Ohne HTTPS-Kopf greift die Anmeldung vor requireHTTPS: das
			// HTTPS-Cookie kommt über HTTP nicht an, also 401.
			if name == "no https" && recorder.Code == http.StatusUnauthorized {
				continue
			}
			t.Fatalf("%s: status %d, want 403 or 401: %s", name, recorder.Code, recorder.Body.String())
		}
	}
	if fileBytes(t, env.configPath) != before {
		t.Fatal("a forbidden request changed config.json")
	}
}

func writeLegacyBroker(t *testing.T, env *brokerEnv, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.dataDir, "mqtt-legacy.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMQTTLegacyAdoptTakesValuesAndPasswordAndRemovesBothFiles(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	if err := env.credentials.Save(mqttclient.Credentials{Password: "legacy-pw"}); err != nil {
		t.Fatal(err)
	}
	writeLegacyBroker(t, env, `{"host":"alt.local","port":1884,"username":"legacy","tls":false}`)
	cookie, csrf := loginAsAdmin(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"adopt"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	mqttAfter := readJSONDocument(t, env.configPath)["mqtt"].(map[string]any)
	if mqttAfter["host"] != "alt.local" || mqttAfter["port"] != float64(1884) || mqttAfter["username"] != "legacy" {
		t.Fatalf("mqtt section = %#v", mqttAfter)
	}
	if passwords.files[mqttPasswordPath] != "legacy-pw" {
		t.Fatal("legacy password not adopted")
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "mqtt-legacy.json")); !os.IsNotExist(err) {
		t.Fatal("mqtt-legacy.json still there")
	}
	if _, err := env.credentials.Load(); err == nil {
		t.Fatal("legacy credentials still there")
	}
	if !slices.Contains(restartPending(t, recorder), "dashboard") {
		t.Fatal("dashboard not marked for restart")
	}
}

func TestMQTTLegacyAdoptWithoutLegacyPasswordKeepsCentralOne(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "zentral"})
	writeLegacyBroker(t, env, `{"host":"alt.local","port":1884,"username":"legacy"}`)
	cookie, csrf := loginAsAdmin(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"adopt"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if len(passwords.writes) != 0 || passwords.files[mqttPasswordPath] != "zentral" {
		t.Fatal("central password changed without a legacy password")
	}
}

func TestMQTTLegacyAdoptRefusesTLSWithoutChanges(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	writeLegacyBroker(t, env, `{"host":"tls.local","port":8883,"username":"legacy","tls":true}`)
	cookie, csrf := loginAsAdmin(t, env.router)
	before := fileBytes(t, env.configPath)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"adopt"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusConflict)
	if !strings.Contains(recorder.Body.String(), "mqtt_legacy_tls") {
		t.Fatalf("code: %s", recorder.Body.String())
	}
	if fileBytes(t, env.configPath) != before || len(passwords.writes) != 0 {
		t.Fatal("TLS refusal changed something")
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "mqtt-legacy.json")); err != nil {
		t.Fatal("legacy file removed on refusal")
	}
}

func TestMQTTLegacyDiscardRemovesFilesAndMarksDashboard(t *testing.T) {
	env := newBrokerEnv(t)
	passwords := fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "alt"})
	if err := env.credentials.Save(mqttclient.Credentials{Password: "legacy-pw"}); err != nil {
		t.Fatal(err)
	}
	writeLegacyBroker(t, env, `{"host":"alt.local","port":1884,"username":"legacy"}`)
	cookie, csrf := loginAsAdmin(t, env.router)
	before := fileBytes(t, env.configPath)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"discard"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if fileBytes(t, env.configPath) != before || len(passwords.writes) != 0 {
		t.Fatal("discard changed the central connection")
	}
	if _, err := os.Stat(filepath.Join(env.dataDir, "mqtt-legacy.json")); !os.IsNotExist(err) {
		t.Fatal("mqtt-legacy.json still there")
	}
	if _, err := env.credentials.Load(); err == nil {
		t.Fatal("legacy credentials still there")
	}
	if !slices.Contains(restartPending(t, recorder), "dashboard") {
		t.Fatal("dashboard not marked for restart")
	}
}

func TestMQTTLegacyWithoutFileReturnsNotFound(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, nil)
	cookie, csrf := loginAsAdmin(t, env.router)
	for _, action := range []string{"adopt", "discard"} {
		recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"`+action+`"}`, cookie, csrf, true)
		expectStatus(t, recorder, http.StatusNotFound)
	}
}

func TestMQTTLegacyDiscardRemovesABrokenFile(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, nil)
	writeLegacyBroker(t, env, `{kaputt`)
	cookie, csrf := loginAsAdmin(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"discard"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusOK)
	if _, err := os.Stat(filepath.Join(env.dataDir, "mqtt-legacy.json")); !os.IsNotExist(err) {
		t.Fatal("broken mqtt-legacy.json not removed")
	}
}

func TestMQTTLegacyRejectsUnknownAction(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, nil)
	writeLegacyBroker(t, env, `{"host":"alt.local","port":1884,"username":""}`)
	cookie, csrf := loginAsAdmin(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/legacy", `{"action":"merge"}`, cookie, csrf, true)
	expectStatus(t, recorder, http.StatusBadRequest)
}

func TestMQTTConfigGetNeverLeaksPasswordAndShowsBothBrokers(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "top-secret"})
	guestCookie := loginAsGuest(t, env.router)
	writeLegacyBroker(t, env, `{"host":"alt.local","port":1884,"username":"legacy","tls":false}`)

	recorder := sendMQTT(t, env.router, http.MethodGet, "/api/v1/mqtt", "", guestCookie, "", false)
	expectStatus(t, recorder, http.StatusOK)
	if strings.Contains(recorder.Body.String(), "top-secret") {
		t.Fatal("GET /api/v1/mqtt leaked the broker password")
	}
	var response struct {
		Broker struct {
			Host               string `json:"host"`
			Port               int    `json:"port"`
			PasswordConfigured bool   `json:"password_configured"`
		} `json:"broker"`
		Source string `json:"source"`
		Legacy *struct {
			Host string `json:"host"`
		} `json:"legacy"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Broker.Host != "127.0.0.1" || response.Broker.Port != 1883 || !response.Broker.PasswordConfigured {
		t.Fatalf("broker = %+v", response.Broker)
	}
	if response.Source != "legacy" || response.Legacy == nil || response.Legacy.Host != "alt.local" {
		t.Fatalf("source %q, legacy %+v", response.Source, response.Legacy)
	}
}

func TestMQTTConfigGetReportsBrokenLegacyAsNull(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, nil)
	writeLegacyBroker(t, env, `{kaputt`)
	guestCookie := loginAsGuest(t, env.router)

	recorder := sendMQTT(t, env.router, http.MethodGet, "/api/v1/mqtt", "", guestCookie, "", false)
	expectStatus(t, recorder, http.StatusOK)
	var response struct {
		Source string          `json:"source"`
		Legacy json.RawMessage `json:"legacy"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Source != "config" || string(response.Legacy) != "null" {
		t.Fatalf("source %q, legacy %s", response.Source, response.Legacy)
	}
}

func TestResolveMQTTConfigBrokenLegacyFallsBackToConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mqtt-legacy.json"), []byte(`{kaputt`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, source, err := ResolveMQTTConfig(dir, nil, testBase())
	if err != nil {
		t.Fatalf("broken legacy file stopped the start: %v", err)
	}
	if source != "config" || cfg.Host != "127.0.0.1" {
		t.Fatalf("source %q, host %q", source, cfg.Host)
	}
}

func TestMQTTTestUsesCentralPasswordOnlyForPermittedTargets(t *testing.T) {
	env := newBrokerEnv(t)
	fakeBrokerPasswords(t, map[string]string{mqttPasswordPath: "top-secret"})
	dialed := captureMQTTTests(t)
	restrictedCookie, restrictedCSRF := loginWithRoles(t, env.router, env.manager, "henry", []string{auth.RoleHTTPLogin, auth.RoleMQTTConfig})
	adminCookie, adminCSRF := loginAsAdmin(t, env.router)

	type attempt struct {
		name         string
		cookie       *http.Cookie
		csrf         string
		body         string
		wantPassword string
	}
	attempts := []attempt{
		{"restricted user, other host", restrictedCookie, restrictedCSRF, `{"host":"fremd.example","port":1883,"username":"energynode_client"}`, ""},
		{"restricted user, central broker", restrictedCookie, restrictedCSRF, `{"host":"127.0.0.1","port":1883,"username":"energynode_client"}`, "top-secret"},
		{"restricted user, other user name", restrictedCookie, restrictedCSRF, `{"host":"127.0.0.1","port":1883,"username":"anders"}`, ""},
		{"admin, other host", adminCookie, adminCSRF, `{"host":"fremd.example","port":1883,"username":"energynode_client"}`, "top-secret"},
		{"explicit password wins", restrictedCookie, restrictedCSRF, `{"host":"fremd.example","port":1883,"username":"","password":"eigenes"}`, "eigenes"},
	}
	for _, a := range attempts {
		recorder := sendMQTT(t, env.router, http.MethodPost, "/api/v1/mqtt/test", a.body, a.cookie, a.csrf, true)
		expectStatus(t, recorder, http.StatusOK)
		last := (*dialed)[len(*dialed)-1]
		if last.Password != a.wantPassword {
			t.Fatalf("%s: dialed with password %q, want %q", a.name, last.Password, a.wantPassword)
		}
		if last.TLS || last.Port == "" {
			t.Fatalf("%s: TLS %t, port %q", a.name, last.TLS, last.Port)
		}
		if strings.Contains(recorder.Body.String(), "top-secret") {
			t.Fatalf("%s: response leaked the password", a.name)
		}
	}
}
