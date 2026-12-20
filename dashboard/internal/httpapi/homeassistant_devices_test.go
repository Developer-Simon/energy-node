package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// haDevicesFixture is a catalog with a heat pump switch that rule r1 switches,
// a grid meter with an energy role and a lamp that nothing uses.
func haDevicesFixture() hasource.Catalog {
	return hasource.Catalog{
		Initialized: true,
		Devices: []hasource.CatalogDevice{
			{Key: "ha:wp", Name: "Wärmepumpe", Entities: []hasource.CatalogEntity{
				{ID: "reg-wp", EntityID: "switch.wp_sperre", Name: "Sperre", Domain: "switch", Taken: true},
			}},
			{Key: "ha:netz", Name: "Netz", Entities: []hasource.CatalogEntity{
				{ID: "reg-netz", EntityID: "sensor.netz", Name: "Netz", Domain: "sensor", Taken: true},
			}},
			{Key: "ha:lampe", Name: "Lampe", Entities: []hasource.CatalogEntity{
				{ID: "reg-lampe", EntityID: "light.lampe", Name: "Lampe", Domain: "light", Taken: true},
			}},
		},
	}
}

// haDevicesRouter builds an authenticated add-on router with the Home Assistant
// source, a rule file with r1 (uses the heat pump switch) and r2 (no Home
// Assistant), and an energy assignment of the grid meter.
func haDevicesRouter(t *testing.T, source HASource) (http.Handler, *auth.Manager) {
	t.Helper()
	router, manager, _ := haDevicesRouterDir(t, source)
	return router, manager
}

// haDevicesRouterDir is haDevicesRouter and also returns the config directory,
// so a test can read the rule file that the handler saves.
func haDevicesRouterDir(t *testing.T, source HASource) (http.Handler, *auth.Manager, string) {
	t.Helper()
	dir := t.TempDir()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	rules := `{"rules":[
		{"id":"r1","name":"Wärmepumpe sperren","enabled":true,"conditions":[{"type":"threshold","topic":"mqtt/pv"}],"actions":[{"type":"publish","topic":"ha/switch.wp_sperre/set","payload":"ON"}]},
		{"id":"r2","name":"Anderes","enabled":true,"conditions":[{"type":"threshold","topic":"mqtt/other"}],"actions":[]}
	],"scenarios":[]}`
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.json"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "automation_rules.schema.json"), []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(dir)
	if err := store.SaveEnergy(settings.EnergyConfig{Assignments: map[string]energy.Assignment{
		"ha/reg-netz": {Role: energy.RolePV},
	}}); err != nil {
		t.Fatal(err)
	}
	set := features.Build(features.Inputs{Form: features.FormAddon, DeviceSource: "ha"})
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(dir), store, nil, nil, nil, nil, nil,
		RouterDependencies{Auth: manager, FeatureSet: set, HASource: source})
	return router, manager, dir
}

func TestHADevicesGetNeedsViewDevices(t *testing.T) {
	router, manager := haDevicesRouter(t, &fakeHASource{catalog: haDevicesFixture()})
	cookie, _ := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewOverview})

	for _, path := range []string{"/api/v1/homeassistant/devices", "/api/v1/homeassistant/devices/summary"} {
		recorder := usersCall(router, http.MethodGet, path, "", cookie, "", true)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s without view_devices: status %d, want 403: %s", path, recorder.Code, recorder.Body.String())
		}
	}
}

func TestHADevicesGetAnnotatesUsage(t *testing.T) {
	router, manager := haDevicesRouter(t, &fakeHASource{catalog: haDevicesFixture()})
	cookie, _ := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewDevices})

	recorder := usersCall(router, http.MethodGet, "/api/v1/homeassistant/devices", "", cookie, "", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		Status  hasource.Status  `json:"status"`
		MayEdit bool             `json:"may_edit"`
		Catalog hasource.Catalog `json:"catalog"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.MayEdit {
		t.Fatal("may_edit is true without delete_device_discovery")
	}
	usage := map[string][]hasource.Usage{}
	for _, device := range answer.Catalog.Devices {
		for _, entity := range device.Entities {
			usage[entity.EntityID] = entity.Usage
		}
	}
	wantRule := []hasource.Usage{{Kind: "rule", ID: "r1", Name: "Wärmepumpe sperren"}}
	if !reflect.DeepEqual(usage["switch.wp_sperre"], wantRule) {
		t.Fatalf("heat pump usage %+v, want %+v", usage["switch.wp_sperre"], wantRule)
	}
	wantRole := []hasource.Usage{{Kind: "energy_role", Name: string(energy.RolePV)}}
	if !reflect.DeepEqual(usage["sensor.netz"], wantRole) {
		t.Fatalf("grid meter usage %+v, want %+v", usage["sensor.netz"], wantRole)
	}
	if len(usage["light.lampe"]) != 0 {
		t.Fatalf("lamp usage %+v, want none", usage["light.lampe"])
	}
}

func TestHomeAssistantReportsSource(t *testing.T) {
	source := &fakeHASource{catalog: haDevicesFixture()}
	cases := []struct {
		name       string
		set        features.Set
		wantSource string
		selection  bool
	}{
		{"addon with ha source", features.Build(features.Inputs{Form: features.FormAddon, DeviceSource: "ha"}), "ha", true},
		{"addon with mqtt source", features.Build(features.Inputs{Form: features.FormAddon}), "mqtt", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
			if err != nil {
				t.Fatal(err)
			}
			router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil,
				RouterDependencies{Auth: manager, FeatureSet: tc.set, HASource: source})
			cookie, _ := loginWithRoles(t, router, manager, "nora", nil)

			recorder := usersCall(router, http.MethodGet, "/api/v1/homeassistant", "", cookie, "", true)
			if recorder.Code != http.StatusOK {
				t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
			}
			var answer map[string]json.RawMessage
			if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
				t.Fatal(err)
			}
			var got string
			if err := json.Unmarshal(answer["source"], &got); err != nil || got != tc.wantSource {
				t.Fatalf("source %s, want %q", answer["source"], tc.wantSource)
			}
			_, hasSelection := answer["selection"]
			if hasSelection != tc.selection {
				t.Fatalf("selection present %v, want %v", hasSelection, tc.selection)
			}
		})
	}
}

// ruleEnabledIn reads the rule file in dir and returns the enabled flag of the
// rule with the given ID.
func ruleEnabledIn(t *testing.T, dir, id string) bool {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "automation_rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Rules []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	for _, rule := range root.Rules {
		if rule.ID == id {
			return rule.Enabled
		}
	}
	t.Fatalf("rule %s not in the rule file", id)
	return false
}

func TestHADevicesPutNeedsRightAndCSRF(t *testing.T) {
	router, manager, dir := haDevicesRouterDir(t, &fakeHASource{catalog: haDevicesFixture()})
	body := `{"devices":{"ha:wp":{"state":"ignored"}}}`
	path := "/api/v1/homeassistant/devices"

	cookie, csrf := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewDevices})
	recorder := usersCall(router, http.MethodPut, path, body, cookie, csrf, true)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("PUT with view_devices only: status %d, want 403: %s", recorder.Code, recorder.Body.String())
	}

	cookie, csrf = loginWithRoles(t, router, manager, "olaf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery})
	recorder = usersCall(router, http.MethodPut, path, body, cookie, "", true)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("PUT without CSRF token: status %d, want 403: %s", recorder.Code, recorder.Body.String())
	}
	if !ruleEnabledIn(t, dir, "r1") {
		t.Fatal("a refused PUT switched rule r1 off")
	}
}

func TestHADevicesPutDisablesRules(t *testing.T) {
	router, manager, dir := haDevicesRouterDir(t, &fakeHASource{catalog: haDevicesFixture()})
	cookie, csrf := loginWithRoles(t, router, manager, "olaf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery})

	recorder := usersCall(router, http.MethodPut, "/api/v1/homeassistant/devices",
		`{"devices":{"ha:wp":{"state":"ignored"}}}`, cookie, csrf, true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		DisabledRules  []autolearn.RuleRef `json:"disabled_rules"`
		ReenabledRules []autolearn.RuleRef `json:"reenabled_rules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := []autolearn.RuleRef{{ID: "r1", Name: "Wärmepumpe sperren"}}
	if !reflect.DeepEqual(answer.DisabledRules, want) {
		t.Fatalf("disabled_rules %+v, want %+v", answer.DisabledRules, want)
	}
	if ruleEnabledIn(t, dir, "r1") {
		t.Fatal("rule r1 is still enabled")
	}
	if !ruleEnabledIn(t, dir, "r2") {
		t.Fatal("rule r2 was changed")
	}
}

func TestHADevicesPutReenablesRules(t *testing.T) {
	router, manager, dir := haDevicesRouterDir(t, &fakeHASource{catalog: haDevicesFixture()})
	cookie, csrf := loginWithRoles(t, router, manager, "olaf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery})
	path := "/api/v1/homeassistant/devices"

	if recorder := usersCall(router, http.MethodPut, path, `{"devices":{"ha:wp":{"state":"ignored"}}}`, cookie, csrf, true); recorder.Code != http.StatusOK {
		t.Fatalf("switch off: status %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder := usersCall(router, http.MethodPut, path,
		`{"devices":{"ha:wp":{"state":"taken"}},"reenable_rules":["r1"]}`, cookie, csrf, true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status %d: %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		ReenabledRules []autolearn.RuleRef `json:"reenabled_rules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := []autolearn.RuleRef{{ID: "r1", Name: "Wärmepumpe sperren"}}
	if !reflect.DeepEqual(answer.ReenabledRules, want) {
		t.Fatalf("reenabled_rules %+v, want %+v", answer.ReenabledRules, want)
	}
	if !ruleEnabledIn(t, dir, "r1") {
		t.Fatal("rule r1 is still disabled")
	}
}

func TestHADevicesPutUnknownKey(t *testing.T) {
	router, manager, _ := haDevicesRouterDir(t, &fakeHASource{catalog: haDevicesFixture()})
	cookie, csrf := loginWithRoles(t, router, manager, "olaf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery})

	recorder := usersCall(router, http.MethodPut, "/api/v1/homeassistant/devices",
		`{"devices":{"ha:unbekannt":{"state":"taken"}}}`, cookie, csrf, true)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400: %s", recorder.Code, recorder.Body.String())
	}
	var answer struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Code != "unknown_device" {
		t.Fatalf("code %q, want unknown_device", answer.Code)
	}
}
