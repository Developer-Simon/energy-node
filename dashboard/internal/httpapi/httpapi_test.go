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
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/dataflow"
	"github.com/Developer-Simon/energy-node-dashboard/internal/diagnostics"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/localize"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/runtimecache"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/shellypresets"
	"github.com/Developer-Simon/energy-node-dashboard/internal/storagehealth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/tinytuya"
)

type fakeTinyTuyaProbe struct{}

type recordingTinyTuyaProbe struct {
	request tinytuya.CloudRequest
}

type failingTinyTuyaProbe struct{}

func (failingTinyTuyaProbe) Devices(context.Context, tinytuya.CloudRequest) ([]tinytuya.Device, error) {
	return nil, errors.New("Tuya Cloud: Code 28841002: IoT Core service subscription has expired")
}

func (failingTinyTuyaProbe) Status(context.Context, tinytuya.StatusRequest) (tinytuya.StatusResult, error) {
	return tinytuya.StatusResult{}, errors.New("status failed")
}

type recordingCommandPublisher struct {
	topic   string
	payload string
	err     error
}

type fakeStorageHealthProvider struct {
	report storagehealth.Report
	err    error
}

type fakeMQTTStatusProvider struct {
	status mqttclient.Status
}

type fakeDeviceReloader struct {
	err   error
	calls int
}

func (provider fakeStorageHealthProvider) Check(context.Context) (storagehealth.Report, error) {
	return provider.report, provider.err
}

func (provider fakeMQTTStatusProvider) Status() mqttclient.Status {
	return provider.status
}

func (reloader *fakeDeviceReloader) Reload() error {
	reloader.calls++
	return reloader.err
}

func (publisher *recordingCommandPublisher) Publish(topic, payload string) error {
	publisher.topic = topic
	publisher.payload = payload
	return publisher.err
}

func (probe *recordingTinyTuyaProbe) Devices(_ context.Context, request tinytuya.CloudRequest) ([]tinytuya.Device, error) {
	probe.request = request
	return []tinytuya.Device{{DeviceID: "device-1"}}, nil
}

func (probe *recordingTinyTuyaProbe) Status(context.Context, tinytuya.StatusRequest) (tinytuya.StatusResult, error) {
	return tinytuya.StatusResult{}, nil
}

func (fakeTinyTuyaProbe) Devices(context.Context, tinytuya.CloudRequest) ([]tinytuya.Device, error) {
	return []tinytuya.Device{{DeviceID: "device-1", Name: "Testgerät", LocalKey: "local-key", IP: "192.0.2.10", Version: 3.3}}, nil
}

func (fakeTinyTuyaProbe) Status(context.Context, tinytuya.StatusRequest) (tinytuya.StatusResult, error) {
	return tinytuya.StatusResult{
		DPS: []tinytuya.DPS{{ID: "1", Type: "bool", Value: true}},
		Raw: map[string]any{"dps": map[string]any{"1": true}},
	}, nil
}

func TestTopicsEndpointReturnsKnownTopics(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "battery"},
		Entity: registry.EntityInfo{UniqueID: "battery-soc", StateTopic: "outstation/battery/state", AvailabilityTopic: "outstation/battery/status"},
	})
	reg.UpdateState("outstation/battery/state", []byte(`{"soc":50}`), false, time.Now())

	router := NewRouter(reg, config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/topics", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d", recorder.Code)
	}
	var topics []string
	if err := json.NewDecoder(recorder.Body).Decode(&topics); err != nil {
		t.Fatal(err)
	}
	if len(topics) != 2 || topics[0] != "outstation/battery/state" || topics[1] != "outstation/battery/status" {
		t.Fatalf("unexpected topics: %#v", topics)
	}
}

func TestDevicesEndpointUsesRegistryETag(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node-temp", StateTopic: "state/node/temp"},
	})
	router := NewRouter(reg, nil, nil)
	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil))
	if first.Code != http.StatusOK || first.Header().Get("ETag") == "" {
		t.Fatalf("first devices response status=%d etag=%q", first.Code, first.Header().Get("ETag"))
	}
	secondRequest := httptest.NewRequest(http.MethodGet, "/api/v1/devices", nil)
	secondRequest.Header.Set("If-None-Match", first.Header().Get("ETag"))
	second := httptest.NewRecorder()
	router.ServeHTTP(second, secondRequest)
	if second.Code != http.StatusNotModified {
		t.Fatalf("conditional devices response status=%d, want %d", second.Code, http.StatusNotModified)
	}
}

func TestDiagnosticsRulesAndHealthEndpoints(t *testing.T) {
	router := NewRouter(registry.New(), nil, nil)

	rules := httptest.NewRecorder()
	router.ServeHTTP(rules, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/rules", nil))
	if rules.Code != http.StatusOK || !strings.Contains(rules.Body.String(), "DiscoveryMismatch") || !strings.Contains(rules.Body.String(), "DiscoveryRetained") {
		t.Fatalf("rules response %d: %s", rules.Code, rules.Body.String())
	}

	health := httptest.NewRecorder()
	router.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics/health", nil))
	if health.Code != http.StatusOK || health.Body.String() != "[]\n" {
		t.Fatalf("health response %d: %s", health.Code, health.Body.String())
	}

	post := httptest.NewRecorder()
	router.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/v1/diagnostics/rules", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST rules status %d, want 405", post.Code)
	}
}

func TestRuntimeCacheStatusIsExposedByHealthAndAPI(t *testing.T) {
	cache := runtimecache.NewStore(t.TempDir())
	if err := cache.Load(); err != nil {
		t.Fatal(err)
	}
	router := NewRouterWithTinyTuyaAndPublisherAndRuntimeCache(registry.New(), nil, nil, nil, nil, nil, cache)

	health := httptest.NewRecorder()
	router.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health status %d", health.Code)
	}
	var healthBody struct {
		Status       string              `json:"status"`
		RuntimeCache runtimecache.Status `json:"runtime_cache"`
	}
	if err := json.NewDecoder(health.Body).Decode(&healthBody); err != nil {
		t.Fatal(err)
	}
	if healthBody.Status != "ok" || !healthBody.RuntimeCache.Loaded {
		t.Fatalf("health body = %#v", healthBody)
	}

	status := httptest.NewRecorder()
	router.ServeHTTP(status, httptest.NewRequest(http.MethodGet, "/api/v1/runtime-cache", nil))
	if status.Code != http.StatusOK {
		t.Fatalf("runtime cache status %d", status.Code)
	}
	var statusBody runtimecache.Status
	if err := json.NewDecoder(status.Body).Decode(&statusBody); err != nil {
		t.Fatal(err)
	}
	if !statusBody.Loaded {
		t.Fatalf("runtime cache body = %#v", statusBody)
	}
}

func TestEntityCommandEndpointPublishesTogglePayload(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest("POST", "/api/v1/entities/shelly_relay/command", nil))
	if first.Code != 200 || publisher.topic != "shelly/relay/0/set" || publisher.payload != "ON" {
		t.Fatalf("first command status %d, topic %q, payload %q", first.Code, publisher.topic, publisher.payload)
	}

	reg.UpdateState("state/shelly/relay", []byte("ON"), false, time.Now())
	second := httptest.NewRecorder()
	router.ServeHTTP(second, httptest.NewRequest("POST", "/api/v1/entities/shelly_relay/command", nil))
	if second.Code != 200 || publisher.payload != "OFF" {
		t.Fatalf("second command status %d, payload %q", second.Code, publisher.payload)
	}
	reg.UpdateState("state/shelly/relay", []byte("OFF"), false, time.Now())
	explicit := httptest.NewRecorder()
	router.ServeHTTP(explicit, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", strings.NewReader(`{"payload":"ON"}`)))
	if explicit.Code != http.StatusOK || publisher.payload != "ON" {
		t.Fatalf("explicit command status %d, payload %q", explicit.Code, publisher.payload)
	}
	detail := httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest("GET", "/api/v1/devices/shelly", nil))
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"command_actions"`) || strings.Count(detail.Body.String(), `"result":"published"`) != 3 {
		t.Fatalf("command history missing from detail response %d: %s", detail.Code, detail.Body.String())
	}
}

func TestEntityCommandEndpointReturnsPendingStatusAndRejectsConcurrentCommand(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first command status %d", first.Code)
	}
	var firstBody map[string]string
	if err := json.NewDecoder(first.Body).Decode(&firstBody); err != nil {
		t.Fatal(err)
	}
	if firstBody["status"] != "pending" || firstBody["pending_deadline"] == "" {
		t.Fatalf("first command body = %#v, want status=pending with a pending_deadline", firstBody)
	}

	// The entity must not yet report the commanded value as confirmed.
	entity := reg.Snapshot()[0].Entities[0]
	if entity.HasValue || !entity.Pending {
		t.Fatalf("entity after publish = %#v, want no confirmed value yet and pending=true", entity)
	}

	// A second write while the first is still pending must be rejected
	// (P1.3: protection against re-triggering during a pending write).
	second := httptest.NewRecorder()
	router.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if second.Code != http.StatusConflict {
		t.Fatalf("second command status %d, want %d", second.Code, http.StatusConflict)
	}

	reg.UpdateState("state/shelly/relay", []byte("ON"), false, time.Now())
	entity = reg.Snapshot()[0].Entities[0]
	if entity.Pending || entity.Value != "ON" || entity.LastCommandResult != "success" {
		t.Fatalf("entity after confirmation = %#v", entity)
	}

	// Now that the first command resolved, a new one is accepted again.
	third := httptest.NewRecorder()
	router.ServeHTTP(third, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if third.Code != http.StatusOK {
		t.Fatalf("third command status %d", third.Code)
	}
}

func TestEntityCommandTimeoutFallsBackWithoutClaimingSuccess(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	sent := httptest.NewRecorder()
	router.ServeHTTP(sent, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if sent.Code != http.StatusOK {
		t.Fatalf("command status %d", sent.Code)
	}

	// Simulate the periodic sweep (see cmd/dashboard/main.go) firing after
	// the pending deadline without any MQTT confirmation ever arriving.
	if changes := reg.ExpirePendingCommands(time.Now().Add(entityCommandPendingTimeout + time.Second)); len(changes) != 1 {
		t.Fatalf("expected one timed-out entity, got %d", len(changes))
	}

	entity := reg.Snapshot()[0].Entities[0]
	if entity.Pending || entity.HasValue || entity.LastCommandResult != "timeout" {
		t.Fatalf("entity after timeout = %#v, want pending=false, no confirmed value, last_command_result=timeout", entity)
	}

	// The entity is no longer blocked, so a fresh command is accepted.
	retry := httptest.NewRecorder()
	router.ServeHTTP(retry, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if retry.Code != http.StatusOK {
		t.Fatalf("retry command status %d", retry.Code)
	}
}

func TestEntityCommandEndpointPublishesValidatedNumberPayload(t *testing.T) {
	minimum, maximum, step := 10.0, 30.0, 5.0
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_interval", Component: "number", CommandTopic: "node/interval/set", MinValue: &minimum, MaxValue: &maximum, Step: &step},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	success := httptest.NewRecorder()
	router.ServeHTTP(success, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_interval/command", strings.NewReader(`{"value":25}`)))
	if success.Code != http.StatusOK || publisher.topic != "node/interval/set" || publisher.payload != "25" {
		t.Fatalf("number command status %d, topic %q, payload %q", success.Code, publisher.topic, publisher.payload)
	}

	invalid := httptest.NewRecorder()
	router.ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_interval/command", strings.NewReader(`{"value":27}`)))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid number command status %d, want %d", invalid.Code, http.StatusBadRequest)
	}
}

func TestEntityCommandEndpointValidatesSelectOption(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_mode", Component: "select", CommandTopic: "node/mode/set", Options: []string{"Automatik", "Laden"}},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	valid := httptest.NewRecorder()
	router.ServeHTTP(valid, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_mode/command", strings.NewReader(`{"payload":"Laden"}`)))
	if valid.Code != http.StatusOK || publisher.payload != "Laden" {
		t.Fatalf("select command status %d, payload %q", valid.Code, publisher.payload)
	}

	invalid := httptest.NewRecorder()
	router.ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_mode/command", strings.NewReader(`{"payload":"Turbo"}`)))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("unknown select option status %d, want %d", invalid.Code, http.StatusBadRequest)
	}
}

func TestEntityCommandEndpointValidatesText(t *testing.T) {
	minimum, maximum := 1.0, 5.0
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_label", Component: "text", CommandTopic: "node/label/set", MinValue: &minimum, MaxValue: &maximum, Pattern: "^[a-z]+$"},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	cases := []struct {
		body string
		want int
	}{
		{`{"payload":"abc"}`, http.StatusOK},
		{`{"payload":""}`, http.StatusBadRequest},
		{`{"payload":"abcdef"}`, http.StatusBadRequest},
		{`{"payload":"ABC"}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_label/command", strings.NewReader(tc.body)))
		if recorder.Code != tc.want {
			t.Fatalf("text command %s status %d, want %d", tc.body, recorder.Code, tc.want)
		}
	}

	// An unsupported (non-RE2) pattern is not enforced, only the length is checked.
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_look", Component: "text", CommandTopic: "node/look/set", MinValue: &minimum, MaxValue: &maximum, Pattern: "(?<=x)"},
	})
	lookahead := httptest.NewRecorder()
	router.ServeHTTP(lookahead, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_look/command", strings.NewReader(`{"payload":"abc"}`)))
	if lookahead.Code != http.StatusOK {
		t.Fatalf("non-RE2 pattern command status %d, want %d", lookahead.Code, http.StatusOK)
	}
}

func TestEntityCommandEndpointRendersCommandTemplate(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_display", Component: "text", CommandTopic: "node/display/set", CommandTemplate: `{"display": "{{ value }}"}`},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_display/command", strings.NewReader(`{"payload":"Sag \"Hallo\""}`)))
	if recorder.Code != http.StatusOK || publisher.payload != `{"display": "Sag \"Hallo\""}` {
		t.Fatalf("templated command status %d, payload %q", recorder.Code, publisher.payload)
	}
}

func TestEntityCommandEndpointButtonPublishesWithoutPending(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node"},
		Entity: registry.EntityInfo{UniqueID: "node_restart", Component: "button", CommandTopic: "node/restart/set", PayloadPress: "RESTART"},
	})
	publisher := &recordingCommandPublisher{}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher)

	for index := 0; index < 2; index++ {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/entities/node_restart/command", nil))
		if recorder.Code != http.StatusOK || publisher.payload != "RESTART" {
			t.Fatalf("button press %d status %d, payload %q", index, recorder.Code, publisher.payload)
		}
		if !strings.Contains(recorder.Body.String(), `"status":"published"`) {
			t.Fatalf("button press %d response %s, want status published", index, recorder.Body.String())
		}
	}
	if entity := reg.Snapshot()[0].Entities[0]; entity.Pending {
		t.Fatalf("button entity is pending after press, want not pending")
	}
}

func TestEntityCommandHistoryRecordsPublishErrorsAndIsBounded(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})

	failingPublisher := &recordingCommandPublisher{err: errors.New("broker unavailable")}
	router := NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, failingPublisher)
	failure := httptest.NewRecorder()
	router.ServeHTTP(failure, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if failure.Code != http.StatusBadGateway {
		t.Fatalf("publish failure status %d, want %d", failure.Code, http.StatusBadGateway)
	}
	detail := httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/v1/devices/shelly", nil))
	if !strings.Contains(detail.Body.String(), `"result":"error"`) || !strings.Contains(detail.Body.String(), "broker unavailable") {
		t.Fatalf("publish failure missing from history: %s", detail.Body.String())
	}

	successfulPublisher := &recordingCommandPublisher{}
	router = NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, successfulPublisher)
	for index := 0; index < maxCommandActionsPerDevice+3; index++ {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("command %d status %d", index, recorder.Code)
		}
		// Confirm the command via a live MQTT state message so the next
		// iteration doesn't hit the pending-command conflict (409).
		reg.UpdateState("state/shelly/relay", []byte(successfulPublisher.payload), false, time.Now())
	}
	detail = httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/v1/devices/shelly", nil))
	var response deviceDetailResponse
	if err := json.NewDecoder(detail.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if len(response.CommandActions) != maxCommandActionsPerDevice {
		t.Fatalf("got %d command actions, want %d", len(response.CommandActions), maxCommandActionsPerDevice)
	}
}

func TestEnergyEndpointAggregatesKnownPowerEntities(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "inverter"},
		Entity: registry.EntityInfo{UniqueID: "pv_total_power", ObjectID: "total_power", Name: "PV Gesamtleistung", StateTopic: "state/pv", UnitOfMeasurement: "W"},
	})
	reg.UpdateState("state/pv", []byte("420"), false, time.Now().UTC())

	recorder := httptest.NewRecorder()
	router := NewRouter(reg, nil, nil)
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/energy", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Values map[string]float64 `json:"values"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Values["pv"] != 420 {
		t.Fatalf("PV value = %v, want 420", response.Values["pv"])
	}
}

func TestStorageHealthEndpointReturnsReportAndChecksMethod(t *testing.T) {
	provider := fakeStorageHealthProvider{report: storagehealth.Report{
		Available: true,
		Device:    "/dev/mmcblk0",
		Medium:    "MMC/eMMC",
		Source:    "Linux-Sysfs",
	}}
	router := NewRouterWithStorageHealth(registry.New(), nil, nil, nil, nil, nil, provider)

	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, httptest.NewRequest("GET", "/api/v1/health/storage", nil))
	if getRecorder.Code != 200 {
		t.Fatalf("GET status %d: %s", getRecorder.Code, getRecorder.Body.String())
	}
	var report storagehealth.Report
	if err := json.NewDecoder(getRecorder.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	if !report.Available || report.Device != "/dev/mmcblk0" {
		t.Fatalf("unexpected storage health report: %#v", report)
	}

	postRecorder := httptest.NewRecorder()
	router.ServeHTTP(postRecorder, httptest.NewRequest("POST", "/api/v1/health/storage", nil))
	if postRecorder.Code != 405 {
		t.Fatalf("POST status %d, want 405", postRecorder.Code)
	}

	healthRecorder := httptest.NewRecorder()
	router.ServeHTTP(healthRecorder, httptest.NewRequest("GET", "/api/v1/health", nil))
	if healthRecorder.Code != 200 || !strings.Contains(healthRecorder.Body.String(), `"storage"`) || !strings.Contains(healthRecorder.Body.String(), `"medium":"MMC/eMMC"`) {
		t.Fatalf("health summary does not contain storage status: %d %s", healthRecorder.Code, healthRecorder.Body.String())
	}
}

func TestStorageHealthEndpointReportsUnsupportedMedium(t *testing.T) {
	provider := fakeStorageHealthProvider{report: storagehealth.Report{
		Reason: "Das Medium stellt keine verwertbaren Gesundheitsdaten bereit.",
	}}
	router := NewRouterWithStorageHealth(registry.New(), nil, nil, nil, nil, nil, provider)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/health/storage", nil))
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), `"available":false`) || !strings.Contains(recorder.Body.String(), "keine verwertbaren Gesundheitsdaten") {
		t.Fatalf("unexpected unsupported response %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestDiscoveryEndpointReturnsSortedRegistryAndErrors(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device:          registry.DeviceInfo{ID: "node"},
		Entity:          registry.EntityInfo{UniqueID: "node_temp", StateTopic: "state/node/temp"},
		DiscoveryTopic:  "homeassistant/sensor/node/temp/config",
		DiscoverySource: "mqtt",
		DiscoveryQoS:    1,
	})
	reg.RecordDiscoveryError("homeassistant/sensor/node/bad/config", "{", "invalid character", true, 1, "mqtt", time.Now().UTC())

	recorder := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/discovery", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "node_temp") || !strings.Contains(recorder.Body.String(), "discovery_errors") {
		t.Fatalf("discovery response %d: %s", recorder.Code, recorder.Body.String())
	}

	post := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/v1/discovery", nil))
	if post.Code != http.StatusMethodNotAllowed || !strings.Contains(post.Body.String(), `"code":"method_not_allowed"`) {
		t.Fatalf("POST discovery response %d: %s", post.Code, post.Body.String())
	}
}

func TestDeviceDetailReloadAndHealthUseRuntimeDependencies(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node", Name: "Node"},
		Entity: registry.EntityInfo{UniqueID: "node_temp", ObjectID: "temperature", StateTopic: "state/node/temp"},
	})
	startedAt := time.Date(2026, 8, 2, 10, 0, 0, 0, time.UTC)
	now := startedAt.Add(90 * time.Second)
	reloader := &fakeDeviceReloader{}
	router := NewRouterWithDependencies(reg, nil, nil, nil, nil, nil, nil, nil, RouterDependencies{
		MQTT:      fakeMQTTStatusProvider{status: mqttclient.Status{Connected: true}},
		Reloader:  reloader,
		StartedAt: startedAt,
		Now:       func() time.Time { return now },
		Version:   "v0.1.7-dev-new-charts.42",
	})

	detail := httptest.NewRecorder()
	router.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, "/api/v1/devices/node", nil))
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"id":"node"`) || !strings.Contains(detail.Body.String(), `"warnings"`) {
		t.Fatalf("device detail response %d: %s", detail.Code, detail.Body.String())
	}

	reload := httptest.NewRecorder()
	router.ServeHTTP(reload, httptest.NewRequest(http.MethodPost, "/api/v1/devices/node/reload", nil))
	if reload.Code != http.StatusOK || reloader.calls != 1 || !strings.Contains(reload.Body.String(), `"scope":"all_devices"`) {
		t.Fatalf("reload response %d, calls=%d: %s", reload.Code, reloader.calls, reload.Body.String())
	}

	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/devices/missing", nil))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"code":"device_not_found"`) {
		t.Fatalf("missing device response %d: %s", missing.Code, missing.Body.String())
	}

	health := httptest.NewRecorder()
	router.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"uptime_seconds":90`) || !strings.Contains(health.Body.String(), `"connected":true`) || !strings.Contains(health.Body.String(), `"version":"v0.1.7-dev-new-charts.42"`) {
		t.Fatalf("health response %d: %s", health.Code, health.Body.String())
	}
	if strings.Contains(health.Body.String(), "services_version") {
		t.Fatalf("health still reports services_version: %s", health.Body.String())
	}
}

func TestHealthVersionDefaultsToDev(t *testing.T) {
	reg := registry.New()
	router := NewRouterWithDependencies(reg, nil, nil, nil, nil, nil, nil, nil, RouterDependencies{})

	health := httptest.NewRecorder()
	router.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"version":"dev"`) {
		t.Fatalf("health response %d: %s", health.Code, health.Body.String())
	}
}

func TestHealthReportsServiceLiveness(t *testing.T) {
	a := nodeagent.New(nodeagent.Options{NodeID: "energy_node"})
	a.SetServiceCatalog([]string{"apsystems"}, map[string]appconfig.ServicePoll{"apsystems": {PollIntervalS: 60, DiagnosticPollMultiplier: 10}})
	h := handleHealth(nil, nil, nil, a, nil, time.Now(), "test", features.FormPi, time.Now)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode health body: %v", err)
	}
	node, ok := body["node"].(map[string]any)
	if !ok {
		t.Fatalf("no node in health: %s", rec.Body)
	}
	services := node["services"].([]any)
	if len(services) != 1 || services[0].(map[string]any)["state"] != "configured" {
		t.Fatalf("services = %v", services)
	}
}

func TestDeviceReloadReportsReloadFailure(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{Device: registry.DeviceInfo{ID: "node"}, Entity: registry.EntityInfo{UniqueID: "temp"}})
	reloader := &fakeDeviceReloader{err: errors.New("broker unavailable")}
	router := NewRouterWithDependencies(reg, nil, nil, nil, nil, nil, nil, nil, RouterDependencies{Reloader: reloader})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/devices/node/reload", nil))
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), `"code":"reload_failed"`) {
		t.Fatalf("reload failure response %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestEnergyRolesEndpointUpdatesAggregation(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "meter"},
		Entity: registry.EntityInfo{UniqueID: "custom_power", Name: "Leistung", StateTopic: "state/custom", UnitOfMeasurement: "W"},
	})
	reg.UpdateState("state/custom", []byte("125"), false, time.Now().UTC())
	store := settings.NewStore(t.TempDir())
	router := NewRouter(reg, nil, store)

	request := httptest.NewRequest("PUT", "/api/v1/energy/roles", strings.NewReader(`{"assignments":{"custom_power":{"role":"load","invert":true}}}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("roles status %d: %s", recorder.Code, recorder.Body.String())
	}

	energyRecorder := httptest.NewRecorder()
	router.ServeHTTP(energyRecorder, httptest.NewRequest("GET", "/api/v1/energy", nil))
	var response struct {
		Values map[string]float64 `json:"values"`
	}
	if err := json.NewDecoder(energyRecorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Values["load"] != -125 {
		t.Fatalf("load value = %v, want -125", response.Values["load"])
	}
}

func TestEnergyEndpointIncludesBalance(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "inverter"},
		Entity: registry.EntityInfo{UniqueID: "pv_total_power", ObjectID: "total_power", Name: "PV", StateTopic: "state/pv", UnitOfMeasurement: "W"},
	})
	reg.UpdateState("state/pv", []byte("620"), false, time.Now().UTC())

	recorder := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/energy", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Balance struct {
			LoadTotal float64 `json:"load_total"`
		} `json:"balance"`
		Interpretation struct {
			GapMode string `json:"gap_mode"`
		} `json:"interpretation"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Interpretation.GapMode != "unknown_consumer" {
		t.Fatalf("gap_mode = %q, want unknown_consumer default", response.Interpretation.GapMode)
	}
	// No "load" role assigned, so auto mode falls back to the calculated
	// load - with nothing else in the snapshot that equals the pv value.
	if response.Balance.LoadTotal != 620 {
		t.Fatalf("balance.load_total = %v, want 620", response.Balance.LoadTotal)
	}
}

func TestEnergyRolesPutWithoutInterpretationKeepsTheStoredOne(t *testing.T) {
	reg := registry.New()
	store := settings.NewStore(t.TempDir())
	router := NewRouter(reg, nil, store)

	interpretationRequest := httptest.NewRequest("PUT", "/api/v1/energy/interpretation", strings.NewReader(`{"gap_mode":"diagnostic","load_mode":"measured","gap_tolerance_mode":"absolute","gap_tolerance_w":10,"gap_tolerance_percent":2}`))
	interpretationRequest.Header.Set("Content-Type", "application/json")
	interpretationRecorder := httptest.NewRecorder()
	router.ServeHTTP(interpretationRecorder, interpretationRequest)
	if interpretationRecorder.Code != 200 {
		t.Fatalf("interpretation put status %d: %s", interpretationRecorder.Code, interpretationRecorder.Body.String())
	}

	rolesRequest := httptest.NewRequest("PUT", "/api/v1/energy/roles", strings.NewReader(`{"assignments":{"custom_power":{"role":"load"}}}`))
	rolesRequest.Header.Set("Content-Type", "application/json")
	rolesRecorder := httptest.NewRecorder()
	router.ServeHTTP(rolesRecorder, rolesRequest)
	if rolesRecorder.Code != 200 {
		t.Fatalf("roles put status %d: %s", rolesRecorder.Code, rolesRecorder.Body.String())
	}
	var rolesResponse settings.EnergyConfig
	if err := json.NewDecoder(rolesRecorder.Body).Decode(&rolesResponse); err != nil {
		t.Fatal(err)
	}
	if rolesResponse.Interpretation.GapMode != energy.GapModeDiagnostic || rolesResponse.Interpretation.LoadMode != energy.LoadModeMeasured {
		t.Fatalf("roles PUT reset the stored interpretation: %#v", rolesResponse.Interpretation)
	}

	stored, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if stored.Interpretation.GapMode != energy.GapModeDiagnostic {
		t.Fatalf("stored interpretation = %#v, want diagnostic to survive the roles PUT", stored.Interpretation)
	}
}

func TestEnergyInterpretationEndpointRoundTrips(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(registry.New(), nil, store)

	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest("GET", "/api/v1/energy/interpretation", nil))
	if get.Code != 200 || !strings.Contains(get.Body.String(), `"unknown_consumer"`) {
		t.Fatalf("GET interpretation = %d: %s", get.Code, get.Body.String())
	}

	put := httptest.NewRequest("PUT", "/api/v1/energy/interpretation", strings.NewReader(`{"gap_mode":"diagnostic","load_mode":"calculated","gap_tolerance_mode":"percent","gap_tolerance_w":25,"gap_tolerance_percent":3}`))
	put.Header.Set("Content-Type", "application/json")
	putRecorder := httptest.NewRecorder()
	router.ServeHTTP(putRecorder, put)
	if putRecorder.Code != 200 {
		t.Fatalf("PUT interpretation = %d: %s", putRecorder.Code, putRecorder.Body.String())
	}

	getAfter := httptest.NewRecorder()
	router.ServeHTTP(getAfter, httptest.NewRequest("GET", "/api/v1/energy/interpretation", nil))
	var value energy.Interpretation
	if err := json.NewDecoder(getAfter.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	if value.GapMode != energy.GapModeDiagnostic || value.LoadMode != energy.LoadModeCalculated || value.GapTolerancePercent != 3 {
		t.Fatalf("interpretation after PUT = %#v", value)
	}

	invalid := httptest.NewRequest("PUT", "/api/v1/energy/interpretation", strings.NewReader(`{"gap_mode":"bogus"}`))
	invalid.Header.Set("Content-Type", "application/json")
	invalidRecorder := httptest.NewRecorder()
	router.ServeHTTP(invalidRecorder, invalid)
	if invalidRecorder.Code != 400 {
		t.Fatalf("PUT with unknown gap_mode = %d, want 400: %s", invalidRecorder.Code, invalidRecorder.Body.String())
	}
}

func TestStaticHistoryRecorderAssetIsServed(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(registry.New(), nil, nil).ServeHTTP(recorder, httptest.NewRequest("GET", "/static/js/history/history-recorder.js", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, marker := range []string{"HistoryStore.writeRaw", "dashboardHistorizer", "DOMContentLoaded", "setInterval(collect, config.intervalSeconds * 1000)", "dashboard-history-updated"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("history-recorder asset does not contain %q", marker)
		}
	}
}

func TestStaticHistoryAssetIsServed(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(registry.New(), nil, nil).ServeHTTP(recorder, httptest.NewRequest("GET", "/static/js/history/history.js", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d: %s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, marker := range []string{"historyPanel", "dashboard-history-updated", "window.dashboardHistorizer.config"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("history asset does not contain %q", marker)
		}
	}
}

func TestTinyTuyaEndpointsUseProbeAndDoNotEchoCloudSecret(t *testing.T) {
	router := NewRouterWithTinyTuya(registry.New(), nil, nil, fakeTinyTuyaProbe{}, nil)
	devices := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v1/tiny-tuya/devices", strings.NewReader(`{"region":"eu","access_id":"id","access_secret":"secret-value"}`))
	router.ServeHTTP(devices, request)
	if devices.Code != 200 || strings.Contains(devices.Body.String(), "secret-value") {
		t.Fatalf("devices status %d or secret leaked: %s", devices.Code, devices.Body.String())
	}
	status := httptest.NewRecorder()
	router.ServeHTTP(status, httptest.NewRequest("POST", "/api/v1/tiny-tuya/status", strings.NewReader(`{"device_id":"device-1","local_key":"local-key","ip":"192.0.2.10","version":3.3}`)))
	if status.Code != 200 || !strings.Contains(status.Body.String(), `"id":"1"`) {
		t.Fatalf("status response %d: %s", status.Code, status.Body.String())
	}
}

func TestTinyTuyaCloudErrorIncludesToolOutput(t *testing.T) {
	router := NewRouterWithTinyTuya(registry.New(), nil, nil, failingTinyTuyaProbe{}, nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("POST", "/api/v1/tiny-tuya/devices", strings.NewReader(`{"region":"eu","access_id":"id","access_secret":"secret"}`)))
	if recorder.Code != 502 || !strings.Contains(recorder.Body.String(), `"tool_output":"Tuya Cloud: Code 28841002`) {
		t.Fatalf("diagnostic response %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestTinyTuyaCredentialsAreSavedRedactedAndReused(t *testing.T) {
	probe := &recordingTinyTuyaProbe{}
	store := tinytuya.NewCredentialStore(t.TempDir())
	router := NewRouterWithTinyTuya(registry.New(), nil, nil, probe, store)

	save := httptest.NewRecorder()
	router.ServeHTTP(save, httptest.NewRequest("POST", "/api/v1/tiny-tuya/credentials", strings.NewReader(`{"region":"eu","access_id":"access-id","access_secret":"secret-value"}`)))
	if save.Code != 200 || strings.Contains(save.Body.String(), "secret-value") || strings.Contains(save.Body.String(), "access-id") {
		t.Fatalf("save response %d leaked credentials: %s", save.Code, save.Body.String())
	}

	metadata := httptest.NewRecorder()
	router.ServeHTTP(metadata, httptest.NewRequest("GET", "/api/v1/tiny-tuya/credentials", nil))
	if metadata.Code != 200 || !strings.Contains(metadata.Body.String(), `"configured":true`) || strings.Contains(metadata.Body.String(), "secret-value") || strings.Contains(metadata.Body.String(), "access-id") {
		t.Fatalf("metadata response %d leaked credentials: %s", metadata.Code, metadata.Body.String())
	}

	devices := httptest.NewRecorder()
	router.ServeHTTP(devices, httptest.NewRequest("POST", "/api/v1/tiny-tuya/devices", strings.NewReader(`{}`)))
	if devices.Code != 200 || probe.request.AccessSecret != "secret-value" || probe.request.AccessID != "access-id" || probe.request.Region != "eu" {
		t.Fatalf("stored credentials were not reused: status %d, request %#v", devices.Code, probe.request)
	}
}

func TestTinyTuyaDevicesReusesStoredSecretWhenAccessIDStillPresent(t *testing.T) {
	probe := &recordingTinyTuyaProbe{}
	store := tinytuya.NewCredentialStore(t.TempDir())
	router := NewRouterWithTinyTuya(registry.New(), nil, nil, probe, store)

	save := httptest.NewRecorder()
	router.ServeHTTP(save, httptest.NewRequest("POST", "/api/v1/tiny-tuya/credentials", strings.NewReader(`{"region":"eu","access_id":"access-id","access_secret":"secret-value"}`)))
	if save.Code != 200 {
		t.Fatalf("save response %d: %s", save.Code, save.Body.String())
	}

	// The Access ID field is still populated (autofill or a leftover from an
	// earlier query) but the secret was cleared - the stored secret must be used.
	devices := httptest.NewRecorder()
	router.ServeHTTP(devices, httptest.NewRequest("POST", "/api/v1/tiny-tuya/devices", strings.NewReader(`{"region":"eu","access_id":"access-id"}`)))
	if devices.Code != 200 || probe.request.AccessSecret != "secret-value" || probe.request.AccessID != "access-id" {
		t.Fatalf("stored secret was not reused: status %d, request %#v", devices.Code, probe.request)
	}

	// A genuinely different Access ID without a secret is still rejected.
	rejected := httptest.NewRecorder()
	router.ServeHTTP(rejected, httptest.NewRequest("POST", "/api/v1/tiny-tuya/devices", strings.NewReader(`{"region":"eu","access_id":"other-id"}`)))
	if rejected.Code != 400 {
		t.Fatalf("mismatched Access ID should be rejected, got %d: %s", rejected.Code, rejected.Body.String())
	}
}

func TestTinyTuyaConfigureSavesValidatedDevice(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tuya_devices.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tuya_devices.schema.json"), []byte(`{"type":"array","minItems":1,"items":{"type":"object","required":["id","name","device_id","local_key","ip","datapoints"],"additionalProperties":false,"properties":{"id":{"type":"string","minLength":1},"name":{"type":"string","minLength":1},"device_id":{"type":"string","minLength":1},"local_key":{"type":"string","minLength":1},"ip":{"type":"string","minLength":1},"version":{"type":"number","minimum":3},"device_type":{"type":"string","minLength":1},"datapoints":{"type":"object","required":["switch"],"properties":{"switch":{"type":"string","minLength":1}}}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager := config.NewManager(dir)
	router := NewRouterWithTinyTuya(registry.New(), manager, nil, fakeTinyTuyaProbe{}, nil)
	request := httptest.NewRequest("POST", "/api/v1/tiny-tuya/configure", strings.NewReader(`{"id":"tuya_test","name":"Testgerät","device_id":"device-1","local_key":"local-key","ip":"192.0.2.10","version":3.3,"device_type":"valve","datapoints":{"switch":"1"}}`))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("configure status %d: %s", recorder.Code, recorder.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(dir, "tuya_devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "local-key") || !strings.Contains(string(data), "tuya_test") {
		t.Fatalf("saved device is incomplete: %s", data)
	}
	if strings.Contains(recorder.Body.String(), "local-key") {
		t.Fatalf("response exposed local key: %s", recorder.Body.String())
	}
}

func TestConfigurationSchemaEndpoint(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devices.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(`{"type":"array","items":{"type":"object"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/configurations/devices/schema", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), `"type":"array"`) {
		t.Fatalf("schema was not returned: %s", recorder.Body.String())
	}
}

func TestConfigurationSchemaServesUnparsableSchemaUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devices.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	broken := `{"type":"array","title":"Devices"` // cut off
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()))
	request := httptest.NewRequest("GET", "/api/v1/configurations/devices/schema", nil)
	request.AddCookie(&http.Cookie{Name: localize.CookieName, Value: "de"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != 200 || recorder.Body.String() != broken {
		t.Fatalf("got %d %q, want the file unchanged", recorder.Code, recorder.Body.String())
	}
}

func TestShellyPresetsEndpointReturnsPresetsAndChecksMethod(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shelly_presets.schema.json"), []byte(`{"type":"array","items":{"type":"object","required":["id","name","properties"],"properties":{"id":{"type":"string"},"name":{"type":"string"},"properties":{"type":"object"}}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shelly_presets.json"), []byte(`[{"id":"shelly_1_gen1","name":"Shelly 1 (Gen1)","properties":{"generation":1,"switch_channels":1}}]`), 0600); err != nil {
		t.Fatal(err)
	}
	store := shellypresets.NewStore(filepath.Join(dir, "shelly_presets.json"))
	router := NewRouterWithDependencies(registry.New(), nil, nil, nil, nil, nil, nil, nil, RouterDependencies{ShellyPresets: store})

	getRecorder := httptest.NewRecorder()
	router.ServeHTTP(getRecorder, httptest.NewRequest("GET", "/api/v1/shelly/presets", nil))
	if getRecorder.Code != 200 || !strings.Contains(getRecorder.Body.String(), `"id":"shelly_1_gen1"`) {
		t.Fatalf("GET status %d: %s", getRecorder.Code, getRecorder.Body.String())
	}

	postRecorder := httptest.NewRecorder()
	router.ServeHTTP(postRecorder, httptest.NewRequest("POST", "/api/v1/shelly/presets", nil))
	if postRecorder.Code != 405 {
		t.Fatalf("POST status %d, want 405", postRecorder.Code)
	}
}

func TestShellyPresetsEndpointReturnsServiceUnavailableWithoutStore(t *testing.T) {
	router := NewRouterWithDependencies(registry.New(), nil, nil, nil, nil, nil, nil, nil, RouterDependencies{})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/shelly/presets", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("got status %d, want 503: %s", recorder.Code, recorder.Body.String())
	}
}

func TestConfigurationReloadEndpointInvokesServiceReload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devices.json"), []byte(`[{"id":"one"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(`{"type":"array"}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager := config.NewManager(dir)
	reloaded := false
	manager.SetReloadFunc(func(name string, data []byte) error {
		if name != "devices" || string(data) != `[{"id":"one"}]` {
			t.Fatalf("unexpected reload callback: %s %s", name, data)
		}
		reloaded = true
		return nil
	})

	recorder := httptest.NewRecorder()
	NewRouter(registry.New(), manager, settings.NewStore(t.TempDir())).ServeHTTP(
		recorder,
		httptest.NewRequest("POST", "/api/v1/configurations/devices/reload", nil),
	)
	if recorder.Code != 200 || !reloaded {
		t.Fatalf("reload status %d, callback invoked=%v: %s", recorder.Code, reloaded, recorder.Body.String())
	}
}

func TestLayoutRevisionEndpoints(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	if err := store.SaveLayout(settings.Layout{Pages: []settings.Page{{ID: "first", Name: "First", Order: 0, Groups: []settings.Group{}}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveLayout(settings.Layout{Pages: []settings.Page{{ID: "second", Name: "Second", Order: 0, Groups: []settings.Group{}}}}); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)
	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest("GET", "/api/v1/layout/revisions", nil))
	if list.Code != 200 {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	var revisions []settings.Revision
	if err := json.NewDecoder(list.Body).Decode(&revisions); err != nil || len(revisions) != 1 {
		t.Fatalf("revisions %#v, err %v", revisions, err)
	}
	read := httptest.NewRecorder()
	router.ServeHTTP(read, httptest.NewRequest("GET", "/api/v1/layout/revisions/"+revisions[0].Name, nil))
	if read.Code != 200 || !strings.Contains(read.Body.String(), "first") {
		t.Fatalf("read status %d: %s", read.Code, read.Body.String())
	}
	restore := httptest.NewRecorder()
	restoreRequest := httptest.NewRequest("POST", "/api/v1/layout/restore", strings.NewReader(`{"revision":"`+revisions[0].Name+`"}`))
	restoreRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(restore, restoreRequest)
	if restore.Code != 200 || !strings.Contains(restore.Body.String(), "first") {
		t.Fatalf("restore status %d: %s", restore.Code, restore.Body.String())
	}
}

func TestDeviceMapEndpoints(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)

	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest("GET", "/api/v1/device/map", nil))
	if get.Code != 200 {
		t.Fatalf("get status %d: %s", get.Code, get.Body.String())
	}

	put := httptest.NewRecorder()
	body := `{"version":1,"nodes":[{"device_id":"node-a","x":12.5,"y":-3}],"view":{"snap_to_grid":true,"show_grid":true,"grid_size":20,"edge_style":"elbow"}}`
	putRequest := httptest.NewRequest("PUT", "/api/v1/device/map", strings.NewReader(body))
	putRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(put, putRequest)
	if put.Code != 200 {
		t.Fatalf("put status %d: %s", put.Code, put.Body.String())
	}

	get2 := httptest.NewRecorder()
	router.ServeHTTP(get2, httptest.NewRequest("GET", "/api/v1/device/map", nil))
	var deviceMap settings.DeviceMap
	if err := json.NewDecoder(get2.Body).Decode(&deviceMap); err != nil {
		t.Fatal(err)
	}
	if len(deviceMap.Nodes) != 1 || deviceMap.Nodes[0].DeviceID != "node-a" || deviceMap.Nodes[0].X != 12.5 {
		t.Fatalf("device-map after PUT = %#v", deviceMap)
	}
	wantView := settings.DeviceMapView{SnapToGrid: true, ShowGrid: true, GridSize: 20, EdgeStyle: "elbow", Layers: settings.DefaultDeviceMapLayers(), WiringTypes: settings.DefaultDeviceMapWiringTypes()}
	if deviceMap.View != wantView {
		t.Fatalf("device-map view after PUT = %#v, want %#v", deviceMap.View, wantView)
	}
}

// relationTestRouterWith builds a router over the given discoveries, with the
// device map store and registry the relation tests inspect.
func relationTestRouterWith(t *testing.T, discoveries []registry.Discovery) (http.Handler, *settings.Store, *registry.Registry) {
	t.Helper()
	store := settings.NewStore(t.TempDir())
	reg := registry.New()
	for _, discovery := range discoveries {
		reg.UpsertEntity(discovery)
	}
	return NewRouter(reg, config.NewManager(t.TempDir()), store), store, reg
}

// relationTestRouter registers the devices child-a and parent-b without any
// via_device link.
func relationTestRouter(t *testing.T) (http.Handler, *settings.Store, *registry.Registry) {
	t.Helper()
	return relationTestRouterWith(t, []registry.Discovery{
		{Device: registry.DeviceInfo{ID: "child-a", Name: "Child A"}, Entity: registry.EntityInfo{UniqueID: "child_a_entity"}},
		{Device: registry.DeviceInfo{ID: "parent-b", Name: "Parent B"}, Entity: registry.EntityInfo{UniqueID: "parent_b_entity"}},
	})
}

// relationTestRouterWithVia registers the devices a, b and c. viaDevice maps a
// device ID to its discovery via_device parent.
func relationTestRouterWithVia(t *testing.T, viaDevice map[string]string) (http.Handler, *settings.Store, *registry.Registry) {
	t.Helper()
	var discoveries []registry.Discovery
	for _, id := range []string{"a", "b", "c"} {
		discoveries = append(discoveries, registry.Discovery{Device: registry.DeviceInfo{ID: id, Name: id, ViaDevice: viaDevice[id]}, Entity: registry.EntityInfo{UniqueID: id + "_entity"}})
	}
	return relationTestRouterWith(t, discoveries)
}

func postRelationRaw(router http.Handler, childID, parentID string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v1/device/map/relations", strings.NewReader(
		`{"child_id":"`+childID+`","parent_id":"`+parentID+`"}`,
	))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	return recorder
}

// postRelation creates a relation and fails the test unless it is accepted
// with 201. It returns the stored relation.
func postRelation(t *testing.T, router http.Handler, childID, parentID string) settings.RelationOverride {
	t.Helper()
	created := postRelationRaw(router, childID, parentID)
	if created.Code != http.StatusCreated {
		t.Fatalf("create relation status %d: %s", created.Code, created.Body.String())
	}
	var override settings.RelationOverride
	if err := json.NewDecoder(created.Body).Decode(&override); err != nil || override.ID == "" {
		t.Fatalf("decode created relation: %v, body %s", err, created.Body.String())
	}
	return override
}

func TestDeviceMapRelationsEndpoints(t *testing.T) {
	router, _, reg := relationTestRouterWith(t, []registry.Discovery{
		{Device: registry.DeviceInfo{ID: "child", Name: "Child", ViaDevice: "parent"}, Entity: registry.EntityInfo{UniqueID: "child_entity"}},
		{Device: registry.DeviceInfo{ID: "parent", Name: "Parent"}, Entity: registry.EntityInfo{UniqueID: "parent_entity"}},
		{Device: registry.DeviceInfo{ID: "other", Name: "Other"}, Entity: registry.EntityInfo{UniqueID: "other_entity"}},
	})

	override := postRelation(t, router, "other", "parent")

	parentView, ok := reg.Get("parent")
	if !ok {
		t.Fatal("parent device missing from registry")
	}
	foundOverrideChild := false
	for _, relation := range parentView.Relations {
		if relation.Kind == "child" && relation.ID == "other" {
			foundOverrideChild = true
		}
	}
	if !foundOverrideChild {
		t.Fatalf("registry was not updated live after POST relations: %#v", parentView.Relations)
	}

	if cycle := postRelationRaw(router, "parent", "other"); cycle.Code != http.StatusBadRequest {
		t.Fatalf("cyclic relation status %d: %s, want 400", cycle.Code, cycle.Body.String())
	}

	if unknown := postRelationRaw(router, "does-not-exist", "parent"); unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown device relation status %d: %s, want 404", unknown.Code, unknown.Body.String())
	}

	if selfRef := postRelationRaw(router, "parent", "parent"); selfRef.Code != http.StatusBadRequest {
		t.Fatalf("self-referencing relation status %d: %s, want 400", selfRef.Code, selfRef.Body.String())
	}

	deleteRecorder := httptest.NewRecorder()
	router.ServeHTTP(deleteRecorder, httptest.NewRequest("DELETE", "/api/v1/device/map/relations/"+override.ID, nil))
	if deleteRecorder.Code != http.StatusNoContent {
		t.Fatalf("delete relation status %d: %s", deleteRecorder.Code, deleteRecorder.Body.String())
	}

	getAfterDelete := httptest.NewRecorder()
	router.ServeHTTP(getAfterDelete, httptest.NewRequest("GET", "/api/v1/device/map", nil))
	var deviceMap settings.DeviceMap
	if err := json.NewDecoder(getAfterDelete.Body).Decode(&deviceMap); err != nil {
		t.Fatal(err)
	}
	if len(deviceMap.Edges) != 0 {
		t.Fatalf("edges after delete = %#v, want none", deviceMap.Edges)
	}

	parentAfterDelete, _ := reg.Get("parent")
	for _, relation := range parentAfterDelete.Relations {
		if relation.Kind == "child" && relation.ID == "other" {
			t.Fatal("registry still reports the deleted override relation")
		}
	}
}

func TestDeviceMapRelationReverse(t *testing.T) {
	router, store, _ := relationTestRouter(t)
	created := postRelation(t, router, "child-a", "parent-b")
	value, _ := store.LoadDeviceMap()
	value.EdgeProps = []settings.DeviceMapEdgeProp{{ParentID: "parent-b", ChildID: "child-a", Type: "energy", Direction: "fixed_down"}}
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/relations/"+created.ID+"/reverse", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	saved, _ := store.LoadDeviceMap()
	if saved.Edges[0].ChildID != "parent-b" || saved.Edges[0].ParentID != "child-a" || saved.Edges[0].ID != created.ID {
		t.Errorf("edge = %+v", saved.Edges[0])
	}
	if saved.EdgeProps[0].ParentID != "child-a" || saved.EdgeProps[0].Direction != "fixed_up" {
		t.Errorf("props = %+v", saved.EdgeProps[0])
	}
}

func TestDeviceMapRelationReverseRejectsACycle(t *testing.T) {
	// Discovery: a haengt unter c, c unter b. Die manuelle Kante a -> b
	// (Kind a, Eltern b) ist erlaubt. Umgedreht hinge b unter a, und a
	// stammt ueber c schon von b ab: Kreis.
	router, store, _ := relationTestRouterWithVia(t, map[string]string{"a": "c", "c": "b"})
	created := postRelation(t, router, "a", "b")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/relations/"+created.ID+"/reverse", nil))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "relation_cycle") {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body)
	}
	saved, _ := store.LoadDeviceMap()
	if saved.Edges[0].ChildID != "a" || saved.Edges[0].ParentID != "b" {
		t.Errorf("a rejected reverse must not be saved: %+v", saved.Edges[0])
	}
}

func TestDeviceMapRelationReverseUnknownAndGroup(t *testing.T) {
	router, store, _ := relationTestRouter(t)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/relations/nope/reverse", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}

	value, _ := store.LoadDeviceMap()
	value.Edges = append(value.Edges, settings.RelationOverride{ID: "relation-group-feed", ChildID: "group:g", ParentID: "parent-b", Kind: "via_device"})
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	groupRecorder := httptest.NewRecorder()
	router.ServeHTTP(groupRecorder, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/relations/relation-group-feed/reverse", nil))
	if groupRecorder.Code != http.StatusBadRequest || !strings.Contains(groupRecorder.Body.String(), "relation_group_reverse") {
		t.Fatalf("group feed status = %d, body = %s", groupRecorder.Code, groupRecorder.Body)
	}
}

func TestRelationsAcceptAGroupFeedAndKeepItOutOfTheRegistry(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{Device: registry.DeviceInfo{ID: "netz"}, Entity: registry.EntityInfo{UniqueID: "netz_p"}})
	reg.UpsertEntity(registry.Discovery{Device: registry.DeviceInfo{ID: "wallbox"}, Entity: registry.EntityInfo{UniqueID: "wallbox_p"}})
	store := settings.NewStore(t.TempDir())
	if err := store.SaveEnergy(settings.EnergyConfig{Assignments: map[string]energy.Assignment{}, Groups: map[string]energy.Group{"garage": {Label: "Garage", Members: energy.GroupMembers{Devices: []string{"wallbox"}, Groups: []string{}}}}}); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(reg, nil, store)
	post := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/relations", strings.NewReader(body)))
		return recorder
	}
	if rec := post(`{"child_id":"group:garage","parent_id":"netz"}`); rec.Code != http.StatusCreated {
		t.Fatalf("group feed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := post(`{"child_id":"group:fehlt","parent_id":"netz"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown group: %d", rec.Code)
	}
	if rec := post(`{"child_id":"wallbox","parent_id":"group:garage"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("group as parent must be a membership, not a relation: %d", rec.Code)
	}
	if rec := post(`{"child_id":"netz","parent_id":"wallbox"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "relation_cycle") {
		t.Fatalf("cycle through the group membership not detected: %d %s", rec.Code, rec.Body.String())
	}
	for _, device := range reg.Snapshot() {
		for _, relation := range device.Relations {
			if strings.HasPrefix(relation.ID, "group:") {
				t.Fatalf("registry got a group relation: %+v", relation)
			}
		}
	}
}

func TestDeviceMapRevisionEndpoints(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	if err := store.SaveDeviceMap(settings.DeviceMap{Nodes: []settings.DeviceMapNode{{DeviceID: "first", X: 1, Y: 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDeviceMap(settings.DeviceMap{Nodes: []settings.DeviceMapNode{{DeviceID: "second", X: 2, Y: 2}}}); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)
	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest("GET", "/api/v1/device/map/revisions", nil))
	if list.Code != 200 {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	var revisions []settings.Revision
	if err := json.NewDecoder(list.Body).Decode(&revisions); err != nil || len(revisions) != 1 {
		t.Fatalf("revisions %#v, err %v", revisions, err)
	}
	restore := httptest.NewRecorder()
	restoreRequest := httptest.NewRequest("POST", "/api/v1/device/map/restore", strings.NewReader(`{"revision":"`+revisions[0].Name+`"}`))
	restoreRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(restore, restoreRequest)
	if restore.Code != 200 || !strings.Contains(restore.Body.String(), "first") {
		t.Fatalf("restore status %d: %s", restore.Code, restore.Body.String())
	}
}

func TestDeviceMapRestoreKeepsCurrentView(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	if err := store.SaveDeviceMap(settings.DeviceMap{Nodes: []settings.DeviceMapNode{{DeviceID: "first", X: 1, Y: 1}}, View: settings.DeviceMapView{ShowGrid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDeviceMap(settings.DeviceMap{Nodes: []settings.DeviceMapNode{{DeviceID: "second", X: 2, Y: 2}}, View: settings.DeviceMapView{ShowGrid: false}}); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.DeviceMapRevisions()
	if err != nil || len(revisions) == 0 {
		t.Fatalf("revisions %#v, err %v", revisions, err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)
	restore := httptest.NewRecorder()
	restoreRequest := httptest.NewRequest("POST", "/api/v1/device/map/restore", strings.NewReader(`{"revision":"`+revisions[len(revisions)-1].Name+`"}`))
	restoreRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(restore, restoreRequest)
	if restore.Code != 200 {
		t.Fatalf("restore status %d: %s", restore.Code, restore.Body.String())
	}
	var saved settings.DeviceMap
	if err := json.Unmarshal(restore.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.View.ShowGrid {
		t.Fatalf("restore must keep the current view (show_grid false): %+v", saved.View)
	}
	if len(saved.Nodes) != 1 || saved.Nodes[0].DeviceID != "first" {
		t.Fatalf("restore must bring back the revision nodes: %+v", saved.Nodes)
	}
}

func TestLiveUpdateIntervalFollowsSettingsStore(t *testing.T) {
	if got, want := liveUpdateInterval(nil), time.Duration(settings.Default().LiveUpdateIntervalSeconds)*time.Second; got != want {
		t.Fatalf("nil store interval = %v, want %v", got, want)
	}

	store := settings.NewStore(t.TempDir())
	if got, want := liveUpdateInterval(store), 3*time.Second; got != want {
		t.Fatalf("fresh store interval = %v, want %v", got, want)
	}

	value, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	value.LiveUpdateIntervalSeconds = 10
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	if got, want := liveUpdateInterval(store), 10*time.Second; got != want {
		t.Fatalf("configured store interval = %v, want %v", got, want)
	}
}

func TestTopicSamplesEndpointReturnsLastPayloadPerTopic(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "battery"},
		Entity: registry.EntityInfo{UniqueID: "battery-soc", StateTopic: "outstation/battery/state", AvailabilityTopic: "outstation/battery/status"},
	})
	reg.UpdateState("outstation/battery/state", []byte(`{"soc":50}`), false, time.Now())

	router := NewRouter(reg, config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/topics/samples", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d", recorder.Code)
	}
	var samples []registry.TopicSample
	if err := json.NewDecoder(recorder.Body).Decode(&samples); err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 {
		t.Fatalf("unexpected samples: %#v", samples)
	}
	if samples[0].Topic != "outstation/battery/state" || samples[0].Payload != `{"soc":50}` {
		t.Fatalf("state sample = %#v", samples[0])
	}
	if samples[1].Topic != "outstation/battery/status" || samples[1].Payload != "" {
		t.Fatalf("availability sample = %#v", samples[1])
	}

	// The plain /api/v1/topics route must stay untouched by the new one.
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/topics", nil))
	if recorder.Code != 200 {
		t.Fatalf("/api/v1/topics broke: status %d", recorder.Code)
	}
}

func TestTopicSamplesEndpointRejectsOtherMethods(t *testing.T) {
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("POST", "/api/v1/topics/samples", nil))
	if recorder.Code != 405 {
		t.Fatalf("got status %d, want 405", recorder.Code)
	}
}

func TestTopicSamplesEndpointFiltersWithTopicParameter(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "battery"},
		Entity: registry.EntityInfo{UniqueID: "battery-soc", StateTopic: "outstation/battery/state"},
	})
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "inverter"},
		Entity: registry.EntityInfo{UniqueID: "inv-power", StateTopic: "outstation/inverter/power"},
	})
	reg.UpdateState("outstation/battery/state", []byte(`{"soc":50}`), false, time.Now())

	router := NewRouter(reg, config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/topics/samples?topic=outstation/battery/state", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d", recorder.Code)
	}
	var samples []registry.TopicSample
	if err := json.NewDecoder(recorder.Body).Decode(&samples); err != nil {
		t.Fatal(err)
	}
	if len(samples) != 1 {
		t.Fatalf("expected exactly one sample, got %d: %#v", len(samples), samples)
	}
	if samples[0].Topic != "outstation/battery/state" || samples[0].Payload != `{"soc":50}` {
		t.Fatalf("sample = %#v", samples[0])
	}
}

func TestAutomationRulesPutRequiresAuth(t *testing.T) {
	// Setup: create temp directories and seed config
	configDir := t.TempDir()
	authDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(configDir, "automation_rules.json"), []byte(`{"version":1,"settings":{},"rules":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}

	// Create auth manager
	authManager, err := auth.NewManager(filepath.Join(authDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}

	// Build router with auth manager (use NewAuthenticatedRouter to include authMiddleware)
	configManager := config.NewManager(configDir)
	router := NewAuthenticatedRouter(registry.New(), configManager, settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: authManager})

	// Test: PUT without session cookie should return 401
	req := httptest.NewRequest(http.MethodPut, "/api/v1/configurations/automation_rules", strings.NewReader(`{"version":1,"settings":{},"rules":[]}`))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestAutomationRulesPutAllowsGuestWithCSRF(t *testing.T) {
	// Setup: create temp directories and seed config
	configDir := t.TempDir()
	authDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(configDir, "automation_rules.json"), []byte(`{"version":1,"settings":{},"rules":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}

	// Create auth manager and guest session
	authManager, err := auth.NewManager(filepath.Join(authDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := authManager.SetGuestRoles("admin", []string{auth.RoleViewAutomations, auth.RoleOperateAutomations, auth.RoleAutomations}); err != nil {
		t.Fatal(err)
	}
	guestSession, err := authManager.ContinueAsGuest()
	if err != nil {
		t.Fatal(err)
	}

	// Build router with auth manager (use NewAuthenticatedRouter to include authMiddleware)
	configManager := config.NewManager(configDir)
	router := NewAuthenticatedRouter(registry.New(), configManager, settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: authManager})

	// Test: PUT with guest session + correct CSRF header should succeed (200)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/configurations/automation_rules", strings.NewReader(`{"version":1,"settings":{},"rules":[]}`))
	req.AddCookie(&http.Cookie{Name: "energy_node_guest_session", Value: guestSession.CookieValue()})
	req.Header.Set("X-CSRF-Token", guestSession.CSRFToken)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

type recordingPublisher struct {
	topic   string
	payload string
	err     error
	calls   int
}

func (p *recordingPublisher) Publish(topic, payload string) error {
	p.calls++
	p.topic = topic
	p.payload = payload
	return p.err
}

// postAutomationTest builds the same authenticated router the tests for
// PUT /api/v1/configurations/automation_rules use (guest session, cookie,
// X-CSRF-Token from /api/v1/auth/guest) and POSTs body to
// /api/v1/automations/test with a valid CSRF header.
func postAutomationTest(t *testing.T, publisher CommandPublisher, body string) *httptest.ResponseRecorder {
	t.Helper()
	authDir := t.TempDir()
	authManager, err := auth.NewManager(filepath.Join(authDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := authManager.SetGuestRoles("admin", []string{auth.RoleViewAutomations, auth.RoleOperateAutomations, auth.RoleAutomations}); err != nil {
		t.Fatal(err)
	}
	guestSession, err := authManager.ContinueAsGuest()
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, publisher, nil, nil, RouterDependencies{Auth: authManager})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/automations/test", strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "energy_node_guest_session", Value: guestSession.CookieValue()})
	req.Header.Set("X-CSRF-Token", guestSession.CSRFToken)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

// postAutomationTestWithoutCSRF is postAutomationTest without the
// X-CSRF-Token header, to exercise the CSRF rejection path.
func postAutomationTestWithoutCSRF(t *testing.T, publisher CommandPublisher, body string) *httptest.ResponseRecorder {
	t.Helper()
	authDir := t.TempDir()
	authManager, err := auth.NewManager(filepath.Join(authDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := authManager.SetGuestRoles("admin", []string{auth.RoleViewAutomations, auth.RoleOperateAutomations, auth.RoleAutomations}); err != nil {
		t.Fatal(err)
	}
	guestSession, err := authManager.ContinueAsGuest()
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, publisher, nil, nil, RouterDependencies{Auth: authManager})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/automations/test", strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "energy_node_guest_session", Value: guestSession.CookieValue()})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

// getAuthSessionAsGuest follows the same guest-session setup and fetches
// GET /api/v1/auth/session, returning the raw JSON body.
func getAuthSessionAsGuest(t *testing.T) []byte {
	t.Helper()
	authDir := t.TempDir()
	authManager, err := auth.NewManager(filepath.Join(authDir, "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := authManager.SetGuestRoles("admin", []string{auth.RoleViewAutomations, auth.RoleAutomations, auth.RoleViewDeviceMap, auth.RoleEditDeviceMap, auth.RoleEditDeviceMapView}); err != nil {
		t.Fatal(err)
	}
	guestSession, err := authManager.ContinueAsGuest()
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: authManager})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "energy_node_guest_session", Value: guestSession.CookieValue()})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	return recorder.Body.Bytes()
}

func TestAutomationTestRejectsGet(t *testing.T) {
	publisher := &recordingPublisher{}
	handler := handleAutomationTest(publisher, nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automations/test", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("erwartet 405, bekommen %d", recorder.Code)
	}
	if publisher.calls != 0 {
		t.Fatalf("es darf nichts publiziert werden, es gab aber %d Aufrufe", publisher.calls)
	}
}

func TestAutomationTestRequiresAuthentication(t *testing.T) {
	publisher := &recordingPublisher{}
	handler := handleAutomationTest(publisher, nil)
	recorder := httptest.NewRecorder()
	body := strings.NewReader(`{"rule_id":"r1","action_index":0}`)
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/automations/test", body))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("erwartet 401, bekommen %d", recorder.Code)
	}
	if publisher.calls != 0 {
		t.Fatalf("es darf nichts publiziert werden, es gab aber %d Aufrufe", publisher.calls)
	}
}

func TestAutomationTestPublishesToTheFixedTopic(t *testing.T) {
	publisher := &recordingPublisher{}
	response := postAutomationTest(t, publisher, `{"rule_id":"r1","action_index":2}`)
	if response.Code != http.StatusOK {
		t.Fatalf("erwartet 200, bekommen %d (%s)", response.Code, response.Body.String())
	}
	if publisher.topic != "outstation/automation/test/set" {
		t.Fatalf("falsches Topic: %q", publisher.topic)
	}
	var sent struct {
		RuleID      string `json:"rule_id"`
		ActionIndex int    `json:"action_index"`
	}
	if err := json.Unmarshal([]byte(publisher.payload), &sent); err != nil {
		t.Fatalf("Payload ist kein JSON: %v", err)
	}
	if sent.RuleID != "r1" || sent.ActionIndex != 2 {
		t.Fatalf("falsche Nutzlast: %q", publisher.payload)
	}
}

func TestAutomationTestRejectsAMissingActionIndex(t *testing.T) {
	publisher := &recordingPublisher{}
	response := postAutomationTest(t, publisher, `{"rule_id":"r1"}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("erwartet 400, bekommen %d", response.Code)
	}
	if publisher.calls != 0 {
		t.Fatalf("es darf nichts publiziert werden, es gab aber %d Aufrufe", publisher.calls)
	}
}

func TestAutomationTestRejectsANegativeActionIndex(t *testing.T) {
	publisher := &recordingPublisher{}
	response := postAutomationTest(t, publisher, `{"rule_id":"r1","action_index":-1}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("erwartet 400, bekommen %d", response.Code)
	}
	if publisher.calls != 0 {
		t.Fatalf("es darf nichts publiziert werden, es gab aber %d Aufrufe", publisher.calls)
	}
}

func TestAutomationTestRejectsAMissingCSRFToken(t *testing.T) {
	publisher := &recordingPublisher{}
	response := postAutomationTestWithoutCSRF(t, publisher, `{"rule_id":"r1","action_index":0}`)
	if response.Code != http.StatusForbidden {
		t.Fatalf("erwartet 403, bekommen %d", response.Code)
	}
	if publisher.calls != 0 {
		t.Fatalf("es darf nichts publiziert werden, es gab aber %d Aufrufe", publisher.calls)
	}
}

func TestAuthSessionReportsTheAutomationsRole(t *testing.T) {
	body := getAuthSessionAsGuest(t)
	var session map[string]any
	if err := json.Unmarshal(body, &session); err != nil {
		t.Fatalf("Sitzungsantwort ist kein JSON: %v", err)
	}
	if session["automations"] != true {
		t.Fatalf("Gäste haben laut auth.go:182-186 RoleAutomations, das Flag fehlt aber: %v", session)
	}
}

// TestAutomationNotificationEndpoint deckt die Route ab, die notifications.js
// seit dem last_message-Clobber pollt: sie liefert das {at, message}-Dokument
// bereits geparst aus dem last_event-State-Topic. Kein Automations-Geraet ->
// 404 (stiller Dauerzustand), Geraet ohne Ereignis oder mit Fremd-Payload ->
// 204.
func TestAutomationNotificationEndpoint(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{UniqueID: "automation_last_event", ObjectID: "last_event", StateTopic: "outstation/automation/last_event"},
	})

	// Geraet bekannt, noch kein Ereignis -> 204.
	empty := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(empty, httptest.NewRequest(http.MethodGet, "/api/v1/automation/notification", nil))
	if empty.Code != http.StatusNoContent {
		t.Fatalf("no event yet should 204, got %d: %s", empty.Code, empty.Body.String())
	}

	reg.UpdateState("outstation/automation/last_event", []byte(`{"at":100,"message":"info: Test"}`), false, time.Now().UTC())

	recorder := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automation/notification", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("notification response %d: %s", recorder.Code, recorder.Body.String())
	}
	var document struct {
		At      json.Number `json:"at"`
		Message string      `json:"message"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.At.String() != "100" || document.Message != "info: Test" {
		t.Fatalf("parsed document altered: %#v", document)
	}

	// Ein Fremd-Payload auf dem Topic (z. B. ein Availability-Wort) ist nichts,
	// woraus der Client einen Toast bauen kann -> 204 wie "noch kein Ereignis".
	reg.UpdateState("outstation/automation/last_event", []byte("online"), false, time.Now().UTC())
	foreign := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(foreign, httptest.NewRequest(http.MethodGet, "/api/v1/automation/notification", nil))
	if foreign.Code != http.StatusNoContent {
		t.Fatalf("foreign payload should 204, got %d: %s", foreign.Code, foreign.Body.String())
	}

	// Keine Automation auf dieser Instanz -> 404.
	missing := httptest.NewRecorder()
	NewRouter(registry.New(), nil, nil).ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/automation/notification", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("no automation service should 404, got %d: %s", missing.Code, missing.Body.String())
	}
}

// TestDeviceEndpointKeepsLastMessage haelt die Zusicherung fest, auf der der
// Automations-Tick (automations.page.js) steht: er liest den rohen,
// ungetemplateten MQTT-Payload aus last_message und holt ihn seit dem
// Serverlast-Spec ueber die Einzelgeraete-Route statt ueber die 448-KB-Liste.
// Faellt last_message hier weg, verstummt der Tick stillschweigend - der
// catch-Block im Browser schluckt den Fehler.
func TestDeviceEndpointKeepsLastMessage(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{UniqueID: "automation_last_event", ObjectID: "last_event", StateTopic: "outstation/automation/last_event"},
	})
	reg.UpdateState("outstation/automation/last_event", []byte(`{"at":100,"message":"info: Test"}`), false, time.Now().UTC())

	recorder := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices/automation", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("device response %d: %s", recorder.Code, recorder.Body.String())
	}

	var device struct {
		Entities []struct {
			ObjectID    string `json:"object_id"`
			LastMessage *struct {
				Payload string `json:"payload"`
			} `json:"last_message"`
		} `json:"entities"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &device); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, entity := range device.Entities {
		if entity.ObjectID != "last_event" {
			continue
		}
		found = true
		if entity.LastMessage == nil || entity.LastMessage.Payload != `{"at":100,"message":"info: Test"}` {
			t.Fatalf("last_message missing or altered: %#v", entity.LastMessage)
		}
	}
	if !found {
		t.Fatalf("last_event entity missing from single-device response: %s", recorder.Body.String())
	}

	missing := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/devices/gibtesnicht", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown device should 404, got %d: %s", missing.Code, missing.Body.String())
	}
}

// TestDiscoverySummaryMatchesDiscovery bindet die neue Route an die alte: sie
// darf nur weglassen, nie widersprechen. /api/v1/discovery bleibt unveraendert
// - externe Nutzer und die Discovery-Löschvorschau im Modal brauchen es weiter.
func TestDiscoverySummaryMatchesDiscovery(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device:         registry.DeviceInfo{ID: "node", Name: "Node"},
		Entity:         registry.EntityInfo{UniqueID: "node_temp", ObjectID: "temperature", StateTopic: "state/node/temp"},
		DiscoveryTopic: "homeassistant/sensor/node/temp/config",
	})
	reg.UpsertEntity(registry.Discovery{
		Device:         registry.DeviceInfo{ID: "other", Name: "Other"},
		Entity:         registry.EntityInfo{UniqueID: "other_hum", ObjectID: "humidity", StateTopic: "state/other/hum"},
		DiscoveryTopic: "homeassistant/sensor/other/hum/config",
	})
	reg.RecordDiscoveryError("homeassistant/sensor/node/bad/config", "{", "invalid character", true, 1, "mqtt", time.Now().UTC())

	router := NewRouter(reg, nil, nil)

	full := httptest.NewRecorder()
	router.ServeHTTP(full, httptest.NewRequest(http.MethodGet, "/api/v1/discovery", nil))
	var discovery struct {
		Devices []struct {
			Entities []json.RawMessage `json:"entities"`
		} `json:"devices"`
		DiscoveryErrors []json.RawMessage   `json:"discovery_errors"`
		DuplicateIDs    map[string][]string `json:"duplicate_ids"`
	}
	if err := json.Unmarshal(full.Body.Bytes(), &discovery); err != nil {
		t.Fatal(err)
	}
	wantEntities := 0
	for _, device := range discovery.Devices {
		wantEntities += len(device.Entities)
	}

	summary := httptest.NewRecorder()
	router.ServeHTTP(summary, httptest.NewRequest(http.MethodGet, "/api/v1/discovery/summary", nil))
	if summary.Code != http.StatusOK {
		t.Fatalf("summary response %d: %s", summary.Code, summary.Body.String())
	}
	var got struct {
		DeviceCount     int                 `json:"device_count"`
		EntityCount     int                 `json:"entity_count"`
		DiscoveryErrors []json.RawMessage   `json:"discovery_errors"`
		DuplicateIDs    map[string][]string `json:"duplicate_ids"`
	}
	if err := json.Unmarshal(summary.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DeviceCount != len(discovery.Devices) || got.EntityCount != wantEntities {
		t.Fatalf("summary counts (%d, %d) do not match discovery (%d, %d)", got.DeviceCount, got.EntityCount, len(discovery.Devices), wantEntities)
	}
	if len(got.DiscoveryErrors) != len(discovery.DiscoveryErrors) {
		t.Fatalf("summary has %d discovery errors, discovery has %d", len(got.DiscoveryErrors), len(discovery.DiscoveryErrors))
	}
	if len(got.DuplicateIDs) != len(discovery.DuplicateIDs) {
		t.Fatalf("summary has %d duplicate ids, discovery has %d", len(got.DuplicateIDs), len(discovery.DuplicateIDs))
	}
	if strings.Contains(summary.Body.String(), "discovery_json") || strings.Contains(summary.Body.String(), `"devices"`) {
		t.Fatalf("summary must not carry device trees: %s", summary.Body.String())
	}

	post := httptest.NewRecorder()
	router.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/v1/discovery/summary", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST summary response %d: %s", post.Code, post.Body.String())
	}
}

// TestDiscoverySummaryUsesRegistryETag: die Route geht ueber
// writeVersionedJSON, damit die ETag-/304-Logik unveraendert mitkommt.
func TestDiscoverySummaryUsesRegistryETag(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "node", Name: "Node"},
		Entity: registry.EntityInfo{UniqueID: "node_temp", ObjectID: "temperature", StateTopic: "state/node/temp"},
	})
	router := NewRouter(reg, nil, nil)

	first := httptest.NewRecorder()
	router.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/api/v1/discovery/summary", nil))
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatalf("summary response carries no ETag: %v", first.Header())
	}

	conditional := httptest.NewRequest(http.MethodGet, "/api/v1/discovery/summary", nil)
	conditional.Header.Set("If-None-Match", etag)
	second := httptest.NewRecorder()
	router.ServeHTTP(second, conditional)
	if second.Code != http.StatusNotModified {
		t.Fatalf("conditional summary response %d, want 304: %s", second.Code, second.Body.String())
	}
}

// TestLayoutGetShipsCardCatalog: der Editor laedt /api/v1/layout ohnehin, ein
// zweiter Rundlauf fuer den Katalog waere unnoetig. PUT darf das Zusatzfeld
// nicht zurueckverlangen - es ist reine Ausgabe.
func TestLayoutGetShipsCardCatalog(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	// Erst speichern: LoadLayout gibt fuer ein fehlendes layout.json ein
	// leeres Layout *ohne* Normalisierung zurueck, version waere dann 0.
	if err := store.SaveLayout(settings.Layout{Version: 3, Pages: []settings.Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []settings.Group{{ID: "g", Name: "G", Items: []settings.Item{
			{ID: "band", Type: "energy_band", Span: "2", Visible: true},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/layout", nil))
	if recorder.Code != 200 {
		t.Fatalf("got status %d: %s", recorder.Code, recorder.Body.String())
	}
	var body struct {
		Version   int                          `json:"version"`
		CardTypes map[string]settings.CardType `json:"card_types"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Version != 3 {
		t.Fatalf("version = %d, want 3", body.Version)
	}
	band, ok := body.CardTypes["energy_band"]
	if !ok {
		t.Fatalf("card_types enthaelt energy_band nicht: %#v", body.CardTypes)
	}
	if band.MinSpan != 2 || band.MinWidth != "34rem" || band.DefaultSpan != "2" {
		t.Fatalf("energy_band = %#v", band)
	}
	// CardCatalog() statt CardTypeNames(): seit device:compact (Task 2 des
	// Geraetekachel-Plans) enthaelt der Katalog auch Darstellungsvarianten,
	// die kein eigener Item-Typ sind und darum in CardTypeNames() fehlen.
	if len(body.CardTypes) != len(settings.CardCatalog()) {
		t.Fatalf("card_types hat %d Eintraege, Katalog %d", len(body.CardTypes), len(settings.CardCatalog()))
	}
}

func TestSettingsRevisionEndpoints(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	first := settings.Default()
	first.HealthScoreThreshold = 30
	second := settings.Default()
	second.HealthScoreThreshold = 60
	if err := store.SaveSettings(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSettings(second); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)

	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest("GET", "/api/v1/settings/revisions", nil))
	if list.Code != 200 {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	var revisions []settings.Revision
	if err := json.NewDecoder(list.Body).Decode(&revisions); err != nil || len(revisions) != 1 {
		t.Fatalf("revisions %#v, err %v", revisions, err)
	}

	read := httptest.NewRecorder()
	router.ServeHTTP(read, httptest.NewRequest("GET", "/api/v1/settings/revisions/"+revisions[0].Name, nil))
	if read.Code != 200 || !strings.Contains(read.Body.String(), `"health_score_threshold":30`) {
		t.Fatalf("read status %d: %s", read.Code, read.Body.String())
	}

	restore := httptest.NewRecorder()
	restoreRequest := httptest.NewRequest("POST", "/api/v1/settings/restore", strings.NewReader(`{"revision":"`+revisions[0].Name+`"}`))
	restoreRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(restore, restoreRequest)
	if restore.Code != 200 || !strings.Contains(restore.Body.String(), `"health_score_threshold":30`) {
		t.Fatalf("restore status %d: %s", restore.Code, restore.Body.String())
	}

	// Ein unbekannter Revisionsname darf keine 500 werfen.
	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest("GET", "/api/v1/settings/revisions/does-not-exist.json", nil))
	if missing.Code != 404 {
		t.Fatalf("missing revision status %d, want 404: %s", missing.Code, missing.Body.String())
	}
}

func TestEnergyRevisionEndpointsDoNotShadowRolesRoute(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	if err := store.SaveEnergy(settings.EnergyConfig{Assignments: map[string]energy.Assignment{
		"sensor.pv": {Role: "pv", Scale: 1},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveEnergy(settings.EnergyConfig{Assignments: map[string]energy.Assignment{
		"sensor.grid": {Role: "grid", Scale: 1},
	}}); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), store)

	list := httptest.NewRecorder()
	router.ServeHTTP(list, httptest.NewRequest("GET", "/api/v1/energy/revisions", nil))
	if list.Code != 200 {
		t.Fatalf("list status %d: %s", list.Code, list.Body.String())
	}
	var revisions []settings.Revision
	if err := json.NewDecoder(list.Body).Decode(&revisions); err != nil || len(revisions) != 1 {
		t.Fatalf("revisions %#v, err %v", revisions, err)
	}

	restore := httptest.NewRecorder()
	restoreRequest := httptest.NewRequest("POST", "/api/v1/energy/restore", strings.NewReader(`{"revision":"`+revisions[0].Name+`"}`))
	restoreRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(restore, restoreRequest)
	if restore.Code != 200 || !strings.Contains(restore.Body.String(), "sensor.pv") {
		t.Fatalf("restore status %d: %s", restore.Code, restore.Body.String())
	}

	// Der neue Praefix-Handler darf die exakte roles-Route nicht verdraengen.
	roles := httptest.NewRecorder()
	router.ServeHTTP(roles, httptest.NewRequest("GET", "/api/v1/energy/roles", nil))
	if roles.Code != 200 {
		t.Fatalf("roles status %d, want 200: %s", roles.Code, roles.Body.String())
	}
}

func TestDiagnosticsReportsConfiguredDeviceMissing(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shelly_devices.json"), []byte(`[{"id":"batterie_spannung","name":"Shelly Uni"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shelly_devices.schema.json"), []byte(`{"type":"array"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router := NewRouterWithDependencies(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{StartedAt: time.Now().UTC().Add(-time.Hour)})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/diagnostics", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"rule_id":"ConfiguredDeviceMissing"`) {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestAutomationHistoryReturnsRuleEvents(t *testing.T) {
	dir := t.TempDir()
	body := `{"r1":[{"at":1,"result":"fired","test":false,"actions":[]}]}`
	if err := os.WriteFile(filepath.Join(dir, "automation_history.json"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	handler := handleAutomationHistory(dir)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automations/history/r1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", recorder.Code, recorder.Body.String())
	}
	var events []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &events); err != nil {
		t.Fatalf("Antwort ist kein JSON-Array: %v", err)
	}
	if len(events) != 1 || events[0]["result"] != "fired" {
		t.Fatalf("unerwarteter Inhalt: %s", recorder.Body.String())
	}
}

func TestAutomationHistoryReturnsEmptyForMissingFile(t *testing.T) {
	handler := handleAutomationHistory(t.TempDir())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automations/history/r1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	if strings.TrimSpace(recorder.Body.String()) != "[]" {
		t.Fatalf("body = %q, want []", recorder.Body.String())
	}
}

func TestAutomationHistoryReturnsEmptyForUnknownRule(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "automation_history.json"), []byte(`{"other":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	handler := handleAutomationHistory(dir)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automations/history/r1", nil))
	if strings.TrimSpace(recorder.Body.String()) != "[]" {
		t.Fatalf("body = %q, want []", recorder.Body.String())
	}
}

func TestAutomationHistoryRejectsCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "automation_history.json"), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := handleAutomationHistory(dir)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automations/history/r1", nil))
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", recorder.Code)
	}
}

func TestAutomationHistoryRejectsPost(t *testing.T) {
	handler := handleAutomationHistory(t.TempDir())
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/automations/history/r1", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", recorder.Code)
	}
}

func TestHealthNenntDieAustauschFaehigkeit(t *testing.T) {
	router := NewRouter(registry.New(), nil, nil)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var payload struct {
		Features map[string]int `json:"features"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if got := payload.Features["history_exchange"]; got != exchangeProtocolVersion {
		t.Fatalf("features.history_exchange = %d, want %d", got, exchangeProtocolVersion)
	}
}

func devicePrefsTestRegistry() *registry.Registry {
	reg := registry.New()
	for _, entity := range []registry.EntityInfo{
		{UniqueID: "node_temp", ObjectID: "temp", StateTopic: "node/temp"},
		{UniqueID: "node_uptime", ObjectID: "uptime", StateTopic: "node/uptime"},
	} {
		reg.UpsertEntity(registry.Discovery{
			Device: registry.DeviceInfo{ID: "node", Name: "Node"},
			Entity: entity,
		})
	}
	reg.UpdateState("node/temp", []byte("21"), false, time.Now())
	reg.UpdateState("node/uptime", []byte("12"), false, time.Now())
	return reg
}

func TestDeviceDetailCarriesDevicePrefs(t *testing.T) {
	reg := devicePrefsTestRegistry()
	store := settings.NewStore(t.TempDir())
	if _, err := store.SaveDevicePrefsEntry(settings.DevicePrefsEntry{
		DeviceID: "node", Icon: "mdi:raspberry-pi", FavoriteRefs: []string{"node_temp"}, PinFavorites: true,
	}); err != nil {
		t.Fatalf("SaveDevicePrefsEntry: %v", err)
	}

	recorder := httptest.NewRecorder()
	NewRouter(reg, config.NewManager(t.TempDir()), store).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices/node", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body.String())
	}
	var detail struct {
		IconName     string   `json:"icon_name"`
		FavoriteRefs []string `json:"favorite_refs"`
		PinFavorites bool     `json:"pin_favorites"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if detail.IconName != "energy-node:raspberry-pi" || !detail.PinFavorites {
		t.Errorf("detail = %#v, want the stored icon and pin flag", detail)
	}
	if len(detail.FavoriteRefs) != 1 || detail.FavoriteRefs[0] != "node_temp" {
		t.Errorf("FavoriteRefs = %#v, want the stored ref", detail.FavoriteRefs)
	}
}

func TestEventCacheRebuildsWhenDevicePrefsChange(t *testing.T) {
	reg := devicePrefsTestRegistry()
	store := settings.NewStore(t.TempDir())
	cache := &eventCache{}
	resolver := energy.NewResolver(nil)
	engine := diagnostics.NewEngine(reg, nil)

	first, _ := cache.bodies(reg, store, resolver, engine, reg.Version())
	if _, err := store.SaveDevicePrefsEntry(settings.DevicePrefsEntry{DeviceID: "node", FavoriteRefs: []string{"node_uptime"}}); err != nil {
		t.Fatalf("SaveDevicePrefsEntry: %v", err)
	}
	second, _ := cache.bodies(reg, store, resolver, engine, reg.Version())

	if string(first) == string(second) {
		t.Fatal("bodies returned the cached body although the preferences changed - clients would keep the stale row selection")
	}
}

func TestDeviceIconsEndpointServesTheCatalogue(t *testing.T) {
	recorder := httptest.NewRecorder()
	NewRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir())).
		ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/device/icons", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var icons []struct {
		Name   string `json:"name"`
		Label  string `json:"label"`
		Markup string `json:"markup"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &icons); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(icons) < 18 || icons[0].Markup == "" {
		t.Fatalf("icons = %#v, want the full catalogue with markup", icons)
	}
}

func TestDevicePrefsEndpointSavesAndReturnsTheDocument(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), store)

	body := strings.NewReader(`{"icon":"mdi:raspberry-pi","favorite_refs":["node_temp"],"pin_favorites":true}`)
	request := httptest.NewRequest(http.MethodPut, "/api/v1/device/prefs/node", body)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", recorder.Code, recorder.Body.String())
	}
	byID, err := store.DevicePrefsByID()
	if err != nil {
		t.Fatalf("DevicePrefsByID: %v", err)
	}
	if got := byID["node"]; got.Icon != "energy-node:raspberry-pi" || !got.PinFavorites {
		t.Fatalf("stored = %#v, want the posted record under the path's device id", got)
	}
}

func TestDevicePrefsEndpointRejectsBadIconAndWrongMethod(t *testing.T) {
	router := NewRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))

	bad := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/api/v1/device/prefs/node", strings.NewReader(`{"icon":"javascript:alert(1)"}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(bad, request)
	if bad.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for an icon name outside the catalogue pattern", bad.Code)
	}

	wrongMethod := httptest.NewRecorder()
	router.ServeHTTP(wrongMethod, httptest.NewRequest(http.MethodPost, "/api/v1/device/prefs/node", nil))
	if wrongMethod.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want 405", wrongMethod.Code)
	}
}

func TestDeviceDetailCarriesSuggestedIconWithoutStore(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "plug", Name: "Plug", Manufacturer: "Shelly", Model: "SNPL-00112EU"},
		Entity: registry.EntityInfo{UniqueID: "plug_power", ObjectID: "power", StateTopic: "plug/power"},
	})

	recorder := httptest.NewRecorder()
	NewRouter(reg, config.NewManager(t.TempDir()), nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices/plug", nil))

	var detail struct {
		IconName      string `json:"icon_name"`
		SuggestedIcon string `json:"suggested_icon"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode: %v (%s)", err, recorder.Body.String())
	}
	if detail.IconName != "" || detail.SuggestedIcon != "energy-node:plug-smart" {
		t.Errorf("detail = %#v, want no saved icon and the power-plug suggestion", detail)
	}
}

func TestConfigurationStatusEndpoint(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "battery_soc_devices.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "battery_soc_devices.schema.json"), []byte(`{"type":"array"}`), 0600); err != nil {
		t.Fatal(err)
	}
	agent := nodeagent.New(nodeagent.Options{NodeID: "energy_node"})
	agent.SetServiceCatalog([]string{"battery_soc"}, nil)
	agent.ObserveLiveness("outstation/battery_soc/settings/status", []byte(`{"runtime_status":"rejected","error_code":"charge_source_required","config_revision":"abc"}`))
	router := NewRouterWithDependencies(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()), nil, nil, nil, storagehealth.New(), nil, RouterDependencies{NodeAgent: agent})

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/configurations/battery_soc_devices/status", nil))
	if recorder.Code != 200 {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["runtime_status"] != "rejected" || got["error_code"] != "charge_source_required" || got["config_revision"] != "abc" || got["received"] != true {
		t.Fatalf("unexpected body %v", got)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/configurations/shelly_presets/status", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("unmapped name: status %d", recorder.Code)
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest("POST", "/api/v1/configurations/battery_soc_devices/status", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: status %d", recorder.Code)
	}
}

func TestEnergyRolesPatchManagesCategoriesAndGroups(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(registry.New(), nil, store)
	patch := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPatch, "/api/v1/energy/roles", strings.NewReader(body)))
		return recorder
	}
	if rec := patch(`{"categories":{"werkstatt":{"label":"Werkstatt","base":"consumer","color":"cat_1","icon":"mdi:home"}},"groups":{"garage":{"label":"Garage","members":{"devices":["wallbox"],"groups":[]}}}}`); rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"categories":{"legacy":{"label":"Alt","base":"consumer","color":"cat_2","icon":"mdi:ev-station"}}}`); rec.Code != 200 {
		t.Fatalf("a legacy mdi: category icon must be accepted, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"categories":{"bogus":{"label":"Bogus","base":"consumer","color":"cat_3","icon":"energy-node:nope"}}}`); rec.Code == 200 || !strings.Contains(rec.Body.String(), "category_icon_unknown") {
		t.Fatalf("an unknown category icon must be rejected, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"assignments":{"x":{"role":"custom:werkstatt"}}}`); rec.Code != 200 {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
	}
	rec := patch(`{"categories":{"werkstatt":null}}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "error.energy_roles_rejected.category_in_use") || !strings.Contains(rec.Body.String(), `"users":"x"`) {
		t.Fatalf("in use: %d %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"categories":{"bad":{"label":"B","base":"consumer","color":"cat_1","icon":"mdi:gibtsnicht"}}}`); !strings.Contains(rec.Body.String(), "category_icon_unknown") {
		t.Fatalf("icon: %d %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"groups":{"garage":null}}`); rec.Code != 200 {
		t.Fatalf("delete group: %d %s", rec.Code, rec.Body.String())
	}
	saved, _ := store.LoadEnergy()
	if _, ok := saved.Groups["garage"]; ok {
		t.Fatal("group not deleted")
	}
}

func TestDeletingAGroupRemovesItsFeedRelation(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	if err := store.SaveEnergy(settings.EnergyConfig{Assignments: map[string]energy.Assignment{}, Groups: map[string]energy.Group{"garage": {Label: "Garage", Members: energy.GroupMembers{Devices: []string{}, Groups: []string{}}}}}); err != nil {
		t.Fatal(err)
	}
	deviceMap := settings.NewDeviceMap()
	deviceMap.Edges = []settings.RelationOverride{{ID: "r1", ChildID: "group:garage", ParentID: "netz", Kind: "via_device", CreatedAt: time.Now().UTC()}}
	if err := store.SaveDeviceMap(deviceMap); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), nil, store)
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPatch, "/api/v1/energy/roles", strings.NewReader(`{"groups":{"garage":null}}`)))
	loaded, _ := store.LoadDeviceMap()
	if len(loaded.Edges) != 0 {
		t.Fatalf("feed relation of a deleted group survived: %+v", loaded.Edges)
	}
}

func TestEnergyRolesPutReplacesGroupsOnlyWhenSent(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(registry.New(), nil, store)
	put := func(body string) {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/api/v1/energy/roles", strings.NewReader(body)))
		if recorder.Code != 200 {
			t.Fatalf("put %s: %d %s", body, recorder.Code, recorder.Body.String())
		}
	}
	put(`{"assignments":{},"groups":{"a":{"label":"A","members":{"devices":[],"groups":[]}},"b":{"label":"B","members":{"devices":[],"groups":[]}}}}`)
	put(`{"assignments":{}}`)
	saved, _ := store.LoadEnergy()
	if len(saved.Groups) != 2 {
		t.Fatalf("a PUT without groups must keep them: %v", saved.Groups)
	}
	put(`{"assignments":{},"groups":{"a":{"label":"A","members":{"devices":[],"groups":[]}}}}`)
	saved, _ = store.LoadEnergy()
	if _, ok := saved.Groups["b"]; ok || len(saved.Groups) != 1 {
		t.Fatalf("a PUT with groups must replace them: %v", saved.Groups)
	}
}

func TestDeviceMapFlowsEndpoint(t *testing.T) {
	dir := t.TempDir()
	rules := `{"version":1,"settings":{},"rules":[{"id":"r1","name":"R1","enabled":true,` +
		`"conditions":[{"type":"balance_threshold","field":"pv","comparison":"above","threshold":1}],"actions":[]}]}`
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.json"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/device/map/flows", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	var graph dataflow.Graph
	if err := json.Unmarshal(response.Body.Bytes(), &graph); err != nil {
		t.Fatal(err)
	}
	if len(graph.Nodes) != 1 || graph.Nodes[0].VirtualID != "rule:r1" || len(graph.Edges) != 1 {
		t.Fatalf("graph = %+v", graph)
	}

	post := httptest.NewRecorder()
	router.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/api/v1/device/map/flows", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST status = %d", post.Code)
	}
}

func TestDeviceMapFlowsWithoutConfigurations(t *testing.T) {
	router := NewRouter(registry.New(), nil, settings.NewStore(t.TempDir()))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/device/map/flows", nil))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"nodes":[],"edges":[],"unresolved":[]}` {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
}

func TestCategoryReferencesListsRulesUsingTheCategory(t *testing.T) {
	dir := t.TempDir()
	rules := `{"version":1,"settings":{},"rules":[` +
		`{"id":"r1","name":"Sauna on","enabled":true,"conditions":[{"type":"balance_threshold","field":"custom:sauna","comparison":"above","threshold":1}],"actions":[]},` +
		`{"id":"r2","name":"Publish sauna","enabled":true,"conditions":[{"type":"balance_threshold","field":"pv","comparison":"above","threshold":1}],` +
		`"actions":[{"type":"publish","topic":"x/y","payload_source":"balance","field":"custom:sauna"}]},` +
		`{"id":"r3","name":"Other","enabled":true,"conditions":[{"type":"balance_threshold","field":"custom:boiler","comparison":"above","threshold":1}],"actions":[]}` +
		`]}`
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.json"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()))

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/energy/category-references?id=sauna", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	var body struct {
		Rules []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Rules) != 2 || body.Rules[0].ID != "r1" || body.Rules[1].ID != "r2" || body.Rules[0].Name != "Sauna on" {
		t.Fatalf("rules = %+v", body.Rules)
	}

	none := httptest.NewRecorder()
	router.ServeHTTP(none, httptest.NewRequest(http.MethodGet, "/api/v1/energy/category-references?id=garage", nil))
	if none.Code != http.StatusOK || strings.TrimSpace(none.Body.String()) != `{"rules":[]}` {
		t.Fatalf("unused category: status = %d, body = %s", none.Code, none.Body)
	}

	invalid := httptest.NewRecorder()
	router.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, "/api/v1/energy/category-references?id=Sauna", nil))
	if invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "invalid_category") {
		t.Fatalf("invalid id: status = %d, body = %s", invalid.Code, invalid.Body)
	}
}

func TestCategoryReferencesListsScenariosUsingTheCategory(t *testing.T) {
	dir := t.TempDir()
	rules := `{"version":1,"settings":{},"rules":[],"scenarios":[` +
		`{"id":"s1","name":"Wallbox start","enabled":true,"when":{"conditions":[{"type":"balance_threshold","field":"custom:wp","comparison":"above","threshold":1400}]},` +
		`"on_start":{"actions":[]},"while":{"mode":"none"},"on_end":{"actions":[]}},` +
		`{"id":"s2","name":"Regulate","enabled":true,"when":{"conditions":[{"type":"balance_threshold","field":"pv","comparison":"above","threshold":1}]},` +
		`"on_start":{"actions":[]},"while":{"mode":"regulate","regulator":{"output":{"topic":"x/limit/set","min":50,"max":800,"step":10,"decimals":0},` +
		`"direction":"consumer","target_w":30,"deadband_w":20,"gain":0.8,"base":{"source":"balance","field":"custom:wp"},"fallback":{"payload":"0"}}},` +
		`"on_end":{"actions":[]}},` +
		`{"id":"s3","name":"Other","enabled":true,"when":{"conditions":[{"type":"balance_threshold","field":"custom:boiler","comparison":"above","threshold":1}]},` +
		`"on_start":{"actions":[]},"while":{"mode":"none"},"on_end":{"actions":[]}}` +
		`]}`
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.json"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(registry.New(), config.NewManager(dir), settings.NewStore(t.TempDir()))

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/energy/category-references?id=wp", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
	var body struct {
		Rules []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Rules) != 2 || body.Rules[0].ID != "s1" || body.Rules[0].Name != "Wallbox start" || body.Rules[1].ID != "s2" || body.Rules[1].Name != "Regulate" {
		t.Fatalf("scenarios = %+v", body.Rules)
	}
}

func TestCategoryReferencesWithoutRulesFileIsEmpty(t *testing.T) {
	router := NewRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/energy/category-references?id=sauna", nil))
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != `{"rules":[]}` {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body)
	}
}

// The automations page reads the trigger history through this route instead of
// the device route's last_message: last_message is capped at 4096 bytes and is
// shared with the availability topic, so a long history arrived truncated and
// an availability "1" emptied the view.
func TestAutomationHistoryEndpointReturnsTheFullDocument(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{
			UniqueID: "automation_history", ObjectID: "history",
			StateTopic: "outstation/automation/history", AvailabilityTopic: "outstation/automation/status/online",
		},
	})
	get := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automation/history", nil))
		return recorder
	}

	if empty := get(); empty.Code != http.StatusNoContent {
		t.Fatalf("no history yet should 204, got %d: %s", empty.Code, empty.Body.String())
	}

	events := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		events = append(events, `{"at":1760000000.5,"result":"fired","reason":null,"test":false,"actions":[{"type":"publish","topic":"outstation/some/device/set","payload":"1","status":"published"}]}`)
	}
	document := `{"at":1760000000.5,"rule_count":1,"rules":{"rule-a":[` + strings.Join(events, ",") + `]}}`
	if len(document) <= 4096 {
		t.Fatalf("test document must exceed the last_message cap, is %d bytes", len(document))
	}
	reg.UpdateState("outstation/automation/history", []byte(document), true, time.Now().UTC())
	reg.UpdateAvailability("outstation/automation/status/online", []byte("1"), true, time.Now().UTC())

	recorder := get()
	if recorder.Code != http.StatusOK {
		t.Fatalf("history response %d: %s", recorder.Code, recorder.Body.String())
	}
	var parsed struct {
		Rules map[string][]json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("history body is not JSON: %v", err)
	}
	if got := len(parsed.Rules["rule-a"]); got != 40 {
		t.Fatalf("history lost entries: got %d, want 40", got)
	}

	// Ein Fremd-Payload ohne rules-Objekt ist kein Verlauf -> 204, damit der
	// Client seinen letzten Stand behaelt statt ihn zu leeren.
	reg.UpdateState("outstation/automation/history", []byte("1"), true, time.Now().UTC())
	if foreign := get(); foreign.Code != http.StatusNoContent {
		t.Fatalf("foreign payload should 204, got %d: %s", foreign.Code, foreign.Body.String())
	}

	missing := httptest.NewRecorder()
	NewRouter(registry.New(), nil, nil).ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/automation/history", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("no automation service should 404, got %d: %s", missing.Code, missing.Body.String())
	}
}

// The automations page reads the state document through its own route: the
// device route's last_message is capped at 4096 bytes and shared with the
// availability topic. Six rules already exceed the cap.
func TestAutomationStateEndpointReturnsTheFullDocument(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{
			UniqueID: "automation_state", ObjectID: "state",
			StateTopic: "outstation/automation/state", AvailabilityTopic: "outstation/automation/status/online",
		},
	})
	get := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automation/state", nil))
		return recorder
	}
	if empty := get(); empty.Code != http.StatusNoContent {
		t.Fatalf("no state yet should 204, got %d: %s", empty.Code, empty.Body.String())
	}

	rules := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		rules = append(rules, fmt.Sprintf(`"rule-%02d":{"enabled":true,"result":"conditions_not_met","reason":"Bedingung nicht erfuellt","fired_at":1760500000.1,"fire_count":12,"cooldown_remaining":0,"conditions":[{"met":true,"raw_met":true,"value":1234.5,"target":1000,"since":1760500000.1,"hold_remaining":0}],"actions":[{"topic":"shellies/wallbox/relay/0/command","payload":"on","blocked":false,"reason":null}]}`, i))
	}
	document := `{"at":1760500000.1,"online":true,"rules":{` + strings.Join(rules, ",") + `},"events":[],"rules_total":12,"rules_enabled":12,"rules_fired_total":144}`
	if len(document) <= 4096 {
		t.Fatalf("test document must exceed the last_message cap, is %d bytes", len(document))
	}
	reg.UpdateState("outstation/automation/state", []byte(document), true, time.Now().UTC())
	reg.UpdateAvailability("outstation/automation/status/online", []byte("online"), true, time.Now().UTC())

	recorder := get()
	if recorder.Code != http.StatusOK {
		t.Fatalf("state response %d: %s", recorder.Code, recorder.Body.String())
	}
	var parsed struct {
		Rules map[string]json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("state body is not JSON: %v", err)
	}
	if len(parsed.Rules) != 12 {
		t.Fatalf("state lost rules: got %d, want 12", len(parsed.Rules))
	}

	missing := httptest.NewRecorder()
	NewRouter(registry.New(), nil, nil).ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/api/v1/automation/state", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("no automation service should 404, got %d: %s", missing.Code, missing.Body.String())
	}
}

func TestAuthSessionReportsDeviceMapRoles(t *testing.T) {
	body := getAuthSessionAsGuest(t)
	var session map[string]any
	if err := json.Unmarshal(body, &session); err != nil {
		t.Fatalf("Sitzungsantwort ist kein JSON: %v", err)
	}
	if session["edit_device_map"] != true {
		t.Fatalf("Gäste haben RoleEditDeviceMap, das Flag fehlt aber: %v", session)
	}
	if session["edit_device_map_view"] != true {
		t.Fatalf("Gäste haben RoleEditDeviceMapView, das Flag fehlt aber: %v", session)
	}
}

func TestSessionReportsDeviceRights(t *testing.T) {
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	router := NewAuthenticatedRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: manager})
	cookie, _ := loginWithRoles(t, router, manager, "dora", []string{auth.RoleViewDevices, auth.RoleViewDeviceAnalysis})

	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	request.Header.Set("X-Forwarded-Proto", "https")
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("session status = %d, want 200 (%s)", recorder.Code, recorder.Body.String())
	}
	var session map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if session["view_device_analysis"] != true {
		t.Errorf("view_device_analysis = %v, want true", session["view_device_analysis"])
	}
	if session["edit_device_appearance"] != false {
		t.Errorf("edit_device_appearance = %v, want false", session["edit_device_appearance"])
	}
}

func TestDevicePrefsNeedDeviceAppearance(t *testing.T) {
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(t.TempDir())
	router := NewAuthenticatedRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), store, nil, nil, nil, nil, nil, RouterDependencies{Auth: manager})

	put := func(cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/device/prefs/node", strings.NewReader(`{"icon":"mdi:raspberry-pi"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Forwarded-Proto", "https")
		request.Header.Set("X-CSRF-Token", csrf)
		request.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	layoutCookie, layoutCSRF := loginWithRoles(t, router, manager, "lena", []string{auth.RoleViewDevices, auth.RoleEditLayout})
	denied := put(layoutCookie, layoutCSRF)
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), "device_prefs_forbidden") {
		t.Fatalf("edit_layout only: status %d body %s, want 403 device_prefs_forbidden", denied.Code, denied.Body.String())
	}

	appearanceCookie, appearanceCSRF := loginWithRoles(t, router, manager, "ada", []string{auth.RoleViewDevices, auth.RoleEditDeviceAppearance})
	allowed := put(appearanceCookie, appearanceCSRF)
	if allowed.Code != http.StatusOK {
		t.Fatalf("edit_device_appearance: status %d body %s, want 200", allowed.Code, allowed.Body.String())
	}
}

// The automations page reads the test result through its own route instead of
// the device route's last_message, which is empty for users without
// view_device_analysis. The document is returned raw, without a rules key.
func TestAutomationTestResultDocument(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{
			UniqueID: "automation_test_result", ObjectID: "test_result",
			StateTopic: "outstation/automation/test/result", AvailabilityTopic: "outstation/automation/status/online",
		},
	})
	document := `{"at":1760500000.1,"rule_id":"r1","action_index":0,"status":"published","topic":"shellies/wallbox/relay/0/command"}`
	reg.UpdateState("outstation/automation/test/result", []byte(document), true, time.Now().UTC())

	recorder := httptest.NewRecorder()
	NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/automation/test-result", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("test result response %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder.Body.String() != document {
		t.Fatalf("test result body = %s, want the raw document %s", recorder.Body.String(), document)
	}
}

// The state and history documents must carry a rules object, otherwise the
// route answers 204 and the page keeps what it last showed.
func TestAutomationDocumentRoutesRequireRulesObject(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{
			UniqueID: "automation_state", ObjectID: "state",
			StateTopic: "outstation/automation/state", AvailabilityTopic: "outstation/automation/status/online",
		},
	})
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "automation", Name: "Automation"},
		Entity: registry.EntityInfo{
			UniqueID: "automation_history", ObjectID: "history",
			StateTopic: "outstation/automation/history", AvailabilityTopic: "outstation/automation/status/online",
		},
	})
	reg.UpdateState("outstation/automation/state", []byte(`{"at":1760500000.1,"online":true}`), true, time.Now().UTC())
	reg.UpdateState("outstation/automation/history", []byte(`{"at":1760500000.1,"rules":null}`), true, time.Now().UTC())

	for _, path := range []string{"/api/v1/automation/state", "/api/v1/automation/history"} {
		recorder := httptest.NewRecorder()
		NewRouter(reg, nil, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusNoContent {
			t.Fatalf("%s without a rules object should 204, got %d: %s", path, recorder.Code, recorder.Body.String())
		}
	}
}

// card_refs sind die Zeilen der Kompaktkarte. Sie kommen aus den Registry-Daten
// vor dem Entfernen der Analyse-Daten und bleiben deshalb auch fuer Nutzer ohne
// device_analysis-Recht erhalten.
func TestDeviceDetailCarriesCardRefs(t *testing.T) {
	reg := deviceAnalysisRegistry(t, deviceAnalysisMismatchDiscovery)
	router := deviceAnalysisRouter(t, reg)
	for _, user := range []*auth.User{viewOnlyUser, analysisUser} {
		body := decodeDeviceAnalysisBody(t, deviceAnalysisGET(t, router, "/api/v1/devices/shelly", user, ""))
		refs, ok := body["card_refs"].([]any)
		if !ok || len(refs) != 1 || refs[0] != "shelly_relay" {
			t.Fatalf("user %s: card_refs = %#v, want [shelly_relay]", user.Username, body["card_refs"])
		}
	}
}

type commandObservation struct {
	at       time.Time
	uniqueID string
	payload  string
}

func TestEntityCommandObserverSeesOnlySuccessfulCommands(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})
	publisher := &recordingCommandPublisher{}
	var observed []commandObservation
	router := NewRouterWithDependencies(reg, nil, nil, nil, nil, publisher, nil, nil, RouterDependencies{
		CommandObserver: func(at time.Time, uniqueID, payload string) {
			observed = append(observed, commandObservation{at: at, uniqueID: uniqueID, payload: payload})
		},
	})

	success := httptest.NewRecorder()
	router.ServeHTTP(success, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", strings.NewReader(`{"payload":"ON"}`)))
	if success.Code != http.StatusOK {
		t.Fatalf("success status %d: %s", success.Code, success.Body.String())
	}
	if len(observed) != 1 {
		t.Fatalf("observer calls after success = %d, want 1", len(observed))
	}
	if observed[0].uniqueID != "shelly_relay" || observed[0].payload != "ON" || observed[0].at.IsZero() {
		t.Fatalf("observation = %#v, want shelly_relay, ON and a timestamp", observed[0])
	}

	// The entity is still pending, so a second command is rejected with a
	// conflict and must not reach the observer.
	conflict := httptest.NewRecorder()
	router.ServeHTTP(conflict, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", strings.NewReader(`{"payload":"OFF"}`)))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status %d, want %d", conflict.Code, http.StatusConflict)
	}
	if len(observed) != 1 {
		t.Fatalf("observer calls after conflict = %d, want still 1", len(observed))
	}
}

func TestEntityCommandObserverSkippedWhenPublishFails(t *testing.T) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "shelly"},
		Entity: registry.EntityInfo{UniqueID: "shelly_relay", Component: "switch", StateTopic: "state/shelly/relay", CommandTopic: "shelly/relay/0/set", PayloadOn: "ON", PayloadOff: "OFF"},
	})
	publisher := &recordingCommandPublisher{err: errors.New("broker unavailable")}
	calls := 0
	router := NewRouterWithDependencies(reg, nil, nil, nil, nil, publisher, nil, nil, RouterDependencies{
		CommandObserver: func(time.Time, string, string) { calls++ },
	})

	failure := httptest.NewRecorder()
	router.ServeHTTP(failure, httptest.NewRequest(http.MethodPost, "/api/v1/entities/shelly_relay/command", nil))
	if failure.Code != http.StatusBadGateway {
		t.Fatalf("publish failure status %d, want %d", failure.Code, http.StatusBadGateway)
	}
	if calls != 0 {
		t.Fatalf("observer calls after failed publish = %d, want 0", calls)
	}
}

func TestHealthCarriesIssuesAndLevel(t *testing.T) {
	disconnected := fakeMQTTStatusProvider{status: mqttclient.Status{Connected: false}}
	h := handleHealth(nil, nil, disconnected, nil, nil, time.Now(), "test", features.FormPi, time.Now)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	var body struct {
		Status string `json:"status"`
		Level  string `json:"level"`
		Issues []struct {
			Key string `json:"key"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode health body: %v", err)
	}
	if body.Level != "bad" || body.Status != "degraded" {
		t.Fatalf("level=%q status=%q, want bad/degraded: %s", body.Level, body.Status, rec.Body)
	}
	if len(body.Issues) == 0 || body.Issues[0].Key != "mqtt_disconnected" {
		t.Fatalf("issues = %+v, want mqtt_disconnected first", body.Issues)
	}

	connected := fakeMQTTStatusProvider{status: mqttclient.Status{Connected: true}}
	h = handleHealth(nil, nil, connected, nil, nil, time.Now(), "test", features.FormPi, time.Now)
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode health body: %v", err)
	}
	var ok struct {
		Status string `json:"status"`
		Level  string `json:"level"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ok); err != nil {
		t.Fatal(err)
	}
	if ok.Level != "ok" || ok.Status != "ok" {
		t.Fatalf("level=%q status=%q, want ok/ok: %s", ok.Level, ok.Status, rec.Body)
	}
	if string(raw["issues"]) != "[]" {
		t.Fatalf("issues = %s, want []", raw["issues"])
	}
}

func TestHealthNamesTheForm(t *testing.T) {
	reg := registry.New()
	piRouter := NewRouterWithDependencies(reg, nil, nil, nil, nil, nil, nil, nil, RouterDependencies{})
	rec := httptest.NewRecorder()
	piRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if !strings.Contains(rec.Body.String(), `"form":"pi"`) {
		t.Fatalf("health without a feature set: %s", rec.Body.String())
	}

	addonRouter := NewRouterWithDependencies(reg, nil, nil, nil, nil, nil, nil, nil, RouterDependencies{
		FeatureSet: features.Build(features.Inputs{Form: features.FormAddon}),
	})
	rec = httptest.NewRecorder()
	addonRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if !strings.Contains(rec.Body.String(), `"form":"addon"`) {
		t.Fatalf("health with the add-on set: %s", rec.Body.String())
	}
}
