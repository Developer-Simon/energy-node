package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// Devices of the Home Assistant source have IDs like ha/<key>. The browser
// sends the slash as %2F, and the routes must hand the whole ID on.
func slashIDRouter() (http.Handler, *recordingCommandPublisher) {
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "ha/dev1", Name: "Wallbox"},
		Entity: registry.EntityInfo{UniqueID: "ha/ent1", Component: "switch", StateTopic: "ha/switch.wallbox", CommandTopic: "ha/switch.wallbox/set", PayloadOn: "on", PayloadOff: "off"},
	})
	publisher := &recordingCommandPublisher{}
	return NewRouterWithTinyTuyaAndPublisher(reg, nil, nil, nil, nil, publisher), publisher
}

var slashForms = []string{"ha%2Fdev1", "ha/dev1"}

func TestDeviceDetailWithSlashInID(t *testing.T) {
	router, _ := slashIDRouter()
	for _, id := range slashForms {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices/"+id, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", id, recorder.Code, recorder.Body.String())
		}
	}
}

func TestDeviceDiagnosticsWithSlashInID(t *testing.T) {
	router, _ := slashIDRouter()
	for _, id := range slashForms {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/devices/"+id+"/diagnostics", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body %s", id, recorder.Code, recorder.Body.String())
		}
	}
}

func TestEntityCommandWithSlashInID(t *testing.T) {
	router, publisher := slashIDRouter()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/entities/ha%2Fent1/command", strings.NewReader(`{"payload":"on"}`)))
	if recorder.Code != http.StatusOK || publisher.topic != "ha/switch.wallbox/set" {
		t.Fatalf("status %d, topic %q, body %s", recorder.Code, publisher.topic, recorder.Body.String())
	}
}

func TestDevicePrefsWithSlashInID(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	router := NewRouter(devicePrefsTestRegistry(), config.NewManager(t.TempDir()), store)

	for _, id := range slashForms {
		request := httptest.NewRequest(http.MethodPut, "/api/v1/device/prefs/"+id, strings.NewReader(`{"icon":"mdi:raspberry-pi"}`))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200 (%s)", id, recorder.Code, recorder.Body.String())
		}
	}
	byID, err := store.DevicePrefsByID()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := byID["ha/dev1"]; !ok {
		t.Fatalf("stored = %#v, want an entry under ha/dev1", byID)
	}

	// A real sub path is still refused.
	sub := httptest.NewRecorder()
	router.ServeHTTP(sub, httptest.NewRequest(http.MethodPut, "/api/v1/device/prefs/ha/dev1/extra", strings.NewReader(`{}`)))
	if sub.Code != http.StatusNotFound {
		t.Fatalf("sub path status %d, want 404", sub.Code)
	}
}

func TestSplitDevicePath(t *testing.T) {
	cases := []struct {
		in   string
		id   string
		tail string
	}{
		{"ha/abc", "ha/abc", ""},
		{"ha/abc/activity", "ha/abc", "activity"},
		{"ha/abc/discovery-delete/preview", "ha/abc", "discovery-delete/preview"},
		{"mqtt/abc/ignore", "mqtt/abc", "ignore"},
		{"shelly", "shelly", ""},
		{"shelly/ignore", "shelly", "ignore"},
		{"ha/", "", ""},
	}
	for _, c := range cases {
		id, tail := splitDevicePath(c.in)
		if id != c.id || strings.Join(tail, "/") != c.tail {
			t.Errorf("splitDevicePath(%q) = %q, %q, want %q, %q", c.in, id, strings.Join(tail, "/"), c.id, c.tail)
		}
	}
}
