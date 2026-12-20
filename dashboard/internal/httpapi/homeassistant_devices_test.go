package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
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
	return router, manager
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
