package httpapi

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energydiscovery"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

func testBase() mqttclient.Config {
	return mqttclient.Config{
		Host:              "127.0.0.1",
		Port:              "1883",
		Username:          "energynode_client",
		Password:          "geheim",
		ClientID:          "energy-node-dashboard",
		CleanSession:      true,
		KeepaliveSeconds:  30,
		ConnectTimeoutSec: 10,
		DiscoveryPrefix:   "homeassistant",
		Source:            "config",
	}
}

func TestResolveMQTTConfigUsesConfigWithoutStoredSettings(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	cfg, source, err := ResolveMQTTConfig(store, nil, testBase())
	if err != nil {
		t.Fatalf("ResolveMQTTConfig: %v", err)
	}
	if source != "config" || cfg.Source != "config" {
		t.Fatalf("source = %q / %q, erwartet \"config\"", source, cfg.Source)
	}
	if cfg.Host != "127.0.0.1" || cfg.Username != "energynode_client" || cfg.Password != "geheim" {
		t.Fatalf("Basis nicht uebernommen: %+v", cfg)
	}
}

func TestResolveMQTTConfigStoredSettingsWinCompletely(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	stored := settings.DefaultMQTT()
	stored.Enabled = true
	stored.Host = "broker.local"
	stored.Port = 8883
	stored.Username = "aus-settings"
	if err := store.SaveMQTT(stored); err != nil {
		t.Fatalf("SaveMQTT: %v", err)
	}
	cfg, source, err := ResolveMQTTConfig(store, nil, testBase())
	if err != nil {
		t.Fatalf("ResolveMQTTConfig: %v", err)
	}
	if source != "settings" || cfg.Host != "broker.local" || cfg.Username != "aus-settings" {
		t.Fatalf("settings gewinnen nicht vollstaendig: %+v (source %q)", cfg, source)
	}
}

func newMQTTTestRouter(t *testing.T, store *settings.Store, credentials *mqttclient.CredentialStore, statusProvider mqttclient.StatusProvider) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), store, nil, nil, nil, nil, nil, RouterDependencies{
		Auth: manager, MQTT: statusProvider, MQTTCredentials: credentials,
	})
	return router, manager
}

func loginAsAdmin(t *testing.T, router http.Handler) (*http.Cookie, string) {
	t.Helper()
	loginRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"secret"}`))
	loginRequest.Header.Set("Content-Type", "application/json")
	loginRequest.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, loginRequest)
	if recorder.Code != http.StatusOK {
		t.Fatalf("admin login status %d: %s", recorder.Code, recorder.Body.String())
	}
	var session struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	return recorder.Result().Cookies()[0], session.CSRFToken
}

func loginAsGuest(t *testing.T, router http.Handler) *http.Cookie {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/auth/guest", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("guest login status %d: %s", recorder.Code, recorder.Body.String())
	}
	return recorder.Result().Cookies()[0]
}

func TestMQTTConfigRejectsPut(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	body := `{"enabled":true,"host":"broker","port":1883,"client_id":"dashboard","tls":false,"tls_insecure":false,"keepalive_seconds":30,"clean_session":true,"discovery_prefix":"homeassistant","connect_timeout_seconds":10}`
	adminCookie, csrfToken := loginAsAdmin(t, router)

	// Schreiben läuft nicht mehr über PUT /api/v1/mqtt: GET bleibt, PUT ist
	// abgelehnt, auch mit gültiger Sitzung, HTTPS und CSRF-Token.
	request := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt", strings.NewReader(body))
	request.AddCookie(adminCookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-CSRF-Token", csrfToken)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("admin PUT status %d, want 405: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || stored.Host == "broker" {
		t.Fatalf("mqtt.json was changed by a rejected PUT: %#v (err=%v)", stored, err)
	}
}

func TestMQTTConfigGetNeverLeaksPassword(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	credentials := mqttclient.NewCredentialStore(t.TempDir())
	if err := credentials.Save(mqttclient.Credentials{Password: "top-secret"}); err != nil {
		t.Fatal(err)
	}
	router, _ := newMQTTTestRouter(t, store, credentials, nil)
	guestCookie := loginAsGuest(t, router)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt", nil)
	request.AddCookie(guestCookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "top-secret") {
		t.Fatal("GET /api/v1/mqtt leaked the broker password")
	}
	var response mqttConfigResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if !response.PasswordConfigured {
		t.Fatal("password_configured = false despite a saved password")
	}
}

func TestMQTTCredentialsRouteIsGone(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	credentials := mqttclient.NewCredentialStore(t.TempDir())
	if err := credentials.Save(mqttclient.Credentials{Password: "s3cret"}); err != nil {
		t.Fatal(err)
	}
	router, _ := newMQTTTestRouter(t, store, credentials, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		request := httptest.NewRequest(method, "/api/v1/mqtt/credentials", strings.NewReader(`{"password":"other"}`))
		request.AddCookie(adminCookie)
		request.Header.Set("X-Forwarded-Proto", "https")
		request.Header.Set("X-CSRF-Token", csrfToken)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		// Ohne Route fällt der Pfad auf die Übersichtsseite ("/") zurück. Die
		// entfernte Route antwortete immer mit JSON.
		if strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s /api/v1/mqtt/credentials still answered as JSON: %d %s", method, recorder.Code, recorder.Body.String())
		}
	}
	if creds, err := credentials.Load(); err != nil || creds.Password != "s3cret" {
		t.Fatalf("stored password changed through the removed route: %#v (err=%v)", creds, err)
	}
}

func TestMQTTTestEndpointReportsFailureWithoutTouchingProductionConnection(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	// Port 1 on loopback is reserved and nothing listens there, so this
	// fails fast (connection refused) instead of waiting out a timeout.
	request := httptest.NewRequest(http.MethodPost, "/api/v1/mqtt/test", strings.NewReader(`{"host":"127.0.0.1","port":1,"client_id":"dashboard","connect_timeout_seconds":2}`))
	request.AddCookie(adminCookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-CSRF-Token", csrfToken)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("test endpoint status %d: %s", recorder.Code, recorder.Body.String())
	}
	var result mqttclient.TestResult
	if err := json.NewDecoder(recorder.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.OK {
		t.Fatal("expected the connection test against a closed port to fail")
	}
	if result.ErrorCode == "" {
		t.Fatal("expected a non-empty error_code")
	}
}

func TestMQTTReconnectRouteIsGone(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/mqtt/reconnect", nil)
	request.AddCookie(adminCookie)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-CSRF-Token", csrfToken)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if strings.HasPrefix(recorder.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("reconnect still answered as JSON: %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestMQTTStatusReturnsProviderStatus(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	statusProvider := &fakeMQTTStatusProvider{status: mqttclient.Status{Connected: true, BrokerAddress: "broker:1883", Source: "settings"}}
	router, _ := newMQTTTestRouter(t, store, nil, statusProvider)
	guestCookie := loginAsGuest(t, router)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt/status", nil)
	request.AddCookie(guestCookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status GET code %d: %s", recorder.Code, recorder.Body.String())
	}
	var status mqttclient.Status
	if err := json.NewDecoder(recorder.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if !status.Connected || status.BrokerAddress != "broker:1883" {
		t.Fatalf("got status %#v, want the fake provider's status echoed back", status)
	}
}

func TestMQTTStatusReportsFailedFirstConnectAndStartsWithoutBroker(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	client := mqttclient.NewWithContext(context.Background(), mqttclient.Config{
		Host:              "127.0.0.1",
		Port:              strconv.Itoa(port),
		ClientID:          "energy-node-dashboard-test",
		CleanSession:      true,
		KeepaliveSeconds:  30,
		ConnectTimeoutSec: 1,
		DiscoveryPrefix:   "homeassistant",
		Source:            "config",
	}, registry.New(), nil)
	t.Cleanup(client.Close)

	if client.StartConnecting() {
		t.Fatal("StartConnecting() = true against a closed port, want false")
	}
	if err := client.PublishRetained("outstation/energy_node/state", "{}"); err == nil {
		t.Fatal("PublishRetained() without a connection returned nil, want an error")
	}

	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, client)
	guestCookie := loginAsGuest(t, router)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt/status", nil)
	request.AddCookie(guestCookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status GET code %d: %s", recorder.Code, recorder.Body.String())
	}
	var status mqttclient.Status
	if err := json.NewDecoder(recorder.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if status.Connected {
		t.Fatalf("status.Connected = true, want false without a broker: %#v", status)
	}
	if status.LastError == "" {
		t.Fatalf("status.LastError empty, want the failed connect reason: %#v", status)
	}
}

func TestResolveMQTTConfigCarriesAvailabilityTopic(t *testing.T) {
	base := testBase()
	base.AvailabilityTopic = "outstation/energy_node/status/online"

	// Zweig "config" (nichts gespeichert)
	cfg, _, err := ResolveMQTTConfig(settings.NewStore(t.TempDir()), nil, base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AvailabilityTopic != base.AvailabilityTopic {
		t.Fatalf("config branch dropped AvailabilityTopic: %q", cfg.AvailabilityTopic)
	}

	// Zweig "settings"
	store := settings.NewStore(t.TempDir())
	stored := settings.DefaultMQTT()
	stored.Enabled = true
	stored.Host = "broker.local"
	if err := store.SaveMQTT(stored); err != nil {
		t.Fatal(err)
	}
	cfg, _, err = ResolveMQTTConfig(store, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AvailabilityTopic != base.AvailabilityTopic {
		t.Fatalf("settings branch dropped AvailabilityTopic: %q", cfg.AvailabilityTopic)
	}
}

func TestMQTTConfigGetIncludesPublishEnergyDevice(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	guestCookie := loginAsGuest(t, router)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt", nil)
	req.AddCookie(guestCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/mqtt = %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got, ok := body["publish_energy_device"]
	if !ok {
		t.Fatalf("response has no publish_energy_device key: %s", rec.Body.String())
	}
	if got != true {
		t.Fatalf("publish_energy_device = %v, want true (the default)", got)
	}
}

func TestMQTTEnergyDevicePUTTogglesIndependentlyOfEnabled(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrf := loginAsAdmin(t, router)

	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt/energy-device", strings.NewReader(body))
		req.AddCookie(adminCookie)
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-CSRF-Token", csrf)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	if rec := put(`{"publish_energy_device":false}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT false = %d: %s", rec.Code, rec.Body.String())
	}
	stored, err := store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if stored.PublishEnergyDevice {
		t.Fatal("PublishEnergyDevice = true after PUT false")
	}
	if stored.Enabled {
		t.Fatal("toggling the energy device must not enable the dashboard-managed connection")
	}

	if rec := put(`{"publish_energy_device":true}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT true = %d: %s", rec.Code, rec.Body.String())
	}
	stored, err = store.LoadMQTT()
	if err != nil {
		t.Fatal(err)
	}
	if !stored.PublishEnergyDevice {
		t.Fatal("PublishEnergyDevice = false after PUT true")
	}
	if stored.Enabled {
		t.Fatal("still must not be enabled")
	}
}

type fakeNodeSim struct {
	lastActive bool
	called     bool
}

func (f *fakeNodeSim) PublishNodeSimulation(active bool) { f.lastActive = active; f.called = true }

func newNodeSettingsTestRouter(t *testing.T, store *settings.Store, sim NodeSettingsPublisher) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), store, nil, nil, nil, nil, nil, RouterDependencies{
		Auth: manager, NodeSimulation: sim,
	})
	return router, manager
}

func TestMQTTNodeSettingsPublishesSimulation(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	sim := &fakeNodeSim{}
	router, _ := newNodeSettingsTestRouter(t, store, sim)
	adminCookie, csrf := loginAsAdmin(t, router)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/mqtt/node-settings", strings.NewReader(`{"simulation_active":true}`))
	req.AddCookie(adminCookie)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if !sim.called || !sim.lastActive {
		t.Fatalf("PublishNodeSimulation(true) not called (called=%v active=%v)", sim.called, sim.lastActive)
	}
	stored, _ := store.LoadMQTT()
	if !stored.SimulationActive {
		t.Fatal("SimulationActive not persisted")
	}
}

func TestMQTTNodeSettingsSavesMetrics(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newNodeSettingsTestRouter(t, store, &fakeNodeSim{})
	adminCookie, csrf := loginAsAdmin(t, router)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/mqtt/node-settings", strings.NewReader(`{"metrics":{"cpu_temp":false}}`))
	req.AddCookie(adminCookie)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-CSRF-Token", csrf)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	stored, _ := store.LoadMQTT()
	if stored.MetricEnabled("cpu_temp") {
		t.Fatal("cpu_temp still enabled")
	}
}

func TestMQTTEnergyDevicePUTRejectsInsecureRequest(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	guestCookie := loginAsGuest(t, router)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt/energy-device", strings.NewReader(`{"publish_energy_device":true}`))
	req.AddCookie(guestCookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("guest PUT over plain HTTP unexpectedly succeeded: %d", rec.Code)
	}
}

func TestMQTTEnergyDeviceStoresEnergySensorsAndKeepsThemWhenOmitted(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	put := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt/energy-device", strings.NewReader(body))
		request.AddCookie(adminCookie)
		request.Header.Set("X-Forwarded-Proto", "https")
		request.Header.Set("X-CSRF-Token", csrfToken)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	if recorder := put(`{"publish_energy_device":true,"energy_sensors":{"wallbox":false}}`); recorder.Code != http.StatusOK {
		t.Fatalf("PUT with energy_sensors status %d: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || stored.EnergySensors["wallbox"] != false || len(stored.EnergySensors) != 1 {
		t.Fatalf("energy_sensors not stored: %#v (err=%v)", stored.EnergySensors, err)
	}

	recorder := put(`{"publish_energy_device":false}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT without energy_sensors status %d: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || stored.EnergySensors["wallbox"] != false || stored.PublishEnergyDevice {
		t.Fatalf("PUT without energy_sensors must keep the map: %#v (err=%v)", stored, err)
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if _, ok := response["energy_sensors"]; !ok {
		t.Fatalf("response lacks energy_sensors: %v", response)
	}
}

func TestMQTTEnergyDeviceSetsAndKeepsChainSensorFlag(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	put := func(body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt/energy-device", strings.NewReader(body))
		request.AddCookie(adminCookie)
		request.Header.Set("X-Forwarded-Proto", "https")
		request.Header.Set("X-CSRF-Token", csrfToken)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	if recorder := put(`{"publish_energy_device":true,"publish_chain_sensors":true}`); recorder.Code != http.StatusOK {
		t.Fatalf("PUT chain true status %d: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || !stored.PublishChainSensors {
		t.Fatalf("PublishChainSensors not set to true (err=%v)", err)
	}

	// Absent field: the stored value stays.
	recorder := put(`{"publish_energy_device":true}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT without chain flag status %d: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || !stored.PublishChainSensors {
		t.Fatalf("absent publish_chain_sensors must keep the stored true (err=%v)", err)
	}
	var response map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response["publish_chain_sensors"] != true {
		t.Fatalf("response publish_chain_sensors = %v, want true", response["publish_chain_sensors"])
	}

	if recorder := put(`{"publish_energy_device":true,"publish_chain_sensors":false}`); recorder.Code != http.StatusOK {
		t.Fatalf("PUT chain false status %d: %s", recorder.Code, recorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || stored.PublishChainSensors {
		t.Fatalf("PublishChainSensors not set to false (err=%v)", err)
	}
}

func TestMQTTConfigGetListsEnergySensorOptions(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), store, nil, nil, nil, nil, nil, RouterDependencies{
		Auth: manager,
		EnergySensorOptions: func() []energydiscovery.OptionalSensor {
			return []energydiscovery.OptionalSensor{{Key: "wallbox", Role: "wallbox"}}
		},
	})
	guestCookie := loginAsGuest(t, router)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt", nil)
	request.AddCookie(guestCookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Options []struct {
			Key string `json:"key"`
		} `json:"energy_sensor_options"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if len(response.Options) != 1 || response.Options[0].Key != "wallbox" {
		t.Fatalf("energy_sensor_options = %+v", response.Options)
	}
}

func TestMQTTConfigPublishChainSensorsGetAndPut(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router, _ := newMQTTTestRouter(t, store, nil, nil)
	adminCookie, csrfToken := loginAsAdmin(t, router)

	guestCookie := loginAsGuest(t, router)
	get := httptest.NewRequest(http.MethodGet, "/api/v1/mqtt", nil)
	get.AddCookie(guestCookie)
	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, get)
	var before map[string]any
	if err := json.Unmarshal(getRecorder.Body.Bytes(), &before); err != nil {
		t.Fatal(err)
	}
	if before["publish_chain_sensors"] != false {
		t.Fatalf("publish_chain_sensors = %v, want false by default", before["publish_chain_sensors"])
	}

	// Den Kettensensor-Schalter setzt die Energiegerät-Route, PUT /api/v1/mqtt
	// nimmt keine Schreibvorgänge mehr an.
	body := `{"publish_energy_device":false,"publish_chain_sensors":true}`
	put := httptest.NewRequest(http.MethodPut, "/api/v1/mqtt/energy-device", strings.NewReader(body))
	put.AddCookie(adminCookie)
	put.Header.Set("X-Forwarded-Proto", "https")
	put.Header.Set("X-CSRF-Token", csrfToken)
	putRecorder := httptest.NewRecorder()
	router.ServeHTTP(putRecorder, put)
	if putRecorder.Code != http.StatusOK {
		t.Fatalf("PUT publish_chain_sensors status %d: %s", putRecorder.Code, putRecorder.Body.String())
	}
	if stored, err := store.LoadMQTT(); err != nil || !stored.PublishChainSensors {
		t.Fatalf("publish_chain_sensors not stored: %#v (err=%v)", stored, err)
	}
}
