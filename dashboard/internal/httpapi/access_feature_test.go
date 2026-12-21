package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/netmgr"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// newFeatureTestRouter builds an authenticated router whose node offers the
// given feature set.
func newFeatureTestRouter(t *testing.T, set features.Set) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	// The network routes exist only with a network client, the feature gate
	// must still answer them first.
	client := netmgr.NewClient(nil, "/usr/local/bin/energy-node-dashboard-system-action", t.TempDir())
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: manager, Network: client, FeatureSet: set})
	return router, manager
}

func addonFeatureSet() features.Set {
	return features.Build(features.Inputs{Form: features.FormAddon})
}

// wantFeatureMissing checks the answer of a route whose feature the node lacks.
func wantFeatureMissing(t *testing.T, body []byte, code int) {
	t.Helper()
	if code != http.StatusNotFound {
		t.Fatalf("status %d, want 404: %s", code, body)
	}
	var answer struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Code != "feature_not_available" {
		t.Fatalf("code %q, want feature_not_available", answer.Code)
	}
}

func TestMissingFeatureAnswers404BeforeTheViewGate(t *testing.T) {
	router, manager := newFeatureTestRouter(t, addonFeatureSet())
	cookie, _ := loginWithRoles(t, router, manager, "nora", nil)

	recorder := usersCall(router, http.MethodGet, "/api/v1/network/status", "", cookie, "", true)
	wantFeatureMissing(t, recorder.Body.Bytes(), recorder.Code)
}

func TestPiKeepsEveryRoute(t *testing.T) {
	available := availablePatterns(features.Default())
	if len(available) != len(routeTable) {
		t.Fatalf("available %d patterns, routeTable has %d", len(available), len(routeTable))
	}
	for pattern := range routeTable {
		// These two exist only in the add-on, where Home Assistant login runs.
		if pattern == "/api/v1/homeassistant/roles" || pattern == "/api/v1/homeassistant/accounts/" {
			continue
		}
		// The device selection exists only where the device source is Home Assistant.
		if pattern == "/api/v1/homeassistant/devices" || pattern == "/api/v1/homeassistant/devices/summary" {
			continue
		}
		// The switch to Home Assistant exists only in the add-on.
		if pattern == "/api/v1/homeassistant/switch" || pattern == "/api/v1/homeassistant/switch/stay" ||
			pattern == "/api/v1/homeassistant/switch/check" || pattern == "/api/v1/homeassistant/switch/preview" ||
			pattern == "/api/v1/homeassistant/switch/back" {
			continue
		}
		if !available[pattern] {
			t.Errorf("pattern %s is missing on the Pi form", pattern)
		}
	}
}

func TestEveryRouteFeatureIsKnown(t *testing.T) {
	known := features.Default().Map()
	for pattern, access := range routeTable {
		if access.feature == "" {
			continue
		}
		if _, ok := known[string(access.feature)]; !ok {
			t.Errorf("pattern %s names unknown feature %q", pattern, access.feature)
		}
	}
}

func TestBrokerWriteNeedsBrokerEdit(t *testing.T) {
	router, manager := newFeatureTestRouter(t, addonFeatureSet())
	cookie, csrf := loginWithRoles(t, router, manager, "nora", nil)

	put := usersCall(router, http.MethodPut, "/api/v1/mqtt/broker", `{"host":"10.0.0.2","port":1883}`, cookie, csrf, true)
	wantFeatureMissing(t, put.Body.Bytes(), put.Code)

	get := usersCall(router, http.MethodGet, "/api/v1/mqtt/broker", "", cookie, csrf, true)
	if get.Code == http.StatusNotFound {
		t.Fatalf("GET /api/v1/mqtt/broker answered 404: %s", get.Body.String())
	}
}

func TestDiscoveryDeleteNeedsFeature(t *testing.T) {
	router, manager := newFeatureTestRouter(t, addonFeatureSet())
	cookie, csrf := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewOverview})

	recorder := usersCall(router, http.MethodPost, "/api/v1/devices/sensor.x/discovery-delete", `{"confirm":true}`, cookie, csrf, true)
	wantFeatureMissing(t, recorder.Body.Bytes(), recorder.Code)
}

// Ignorieren hängt nicht am Löschen der Discovery: es geht auch im Add-on.
func TestIgnoreWorksWithoutDiscoveryDelete(t *testing.T) {
	auth.SetFeatureCheck(func(f string) bool { return addonFeatureSet().FormAllows(features.Feature(f)) })
	t.Cleanup(func() { auth.SetFeatureCheck(nil) })
	router, manager := newFeatureTestRouter(t, addonFeatureSet())
	cookie, csrf := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery})

	ignore := usersCall(router, http.MethodPost, "/api/v1/devices/sensor.x/ignore", "", cookie, csrf, true)
	if ignore.Code == http.StatusForbidden {
		t.Fatalf("ignore is forbidden: %s", ignore.Body.String())
	}
	preview := usersCall(router, http.MethodGet, "/api/v1/devices/sensor.x/discovery-delete/preview", "", cookie, csrf, true)
	wantFeatureMissing(t, preview.Body.Bytes(), preview.Code)
}

// fakeHASource stands in for the Home Assistant device source in the router tests.
type fakeHASource struct {
	catalog   hasource.Catalog
	decisions map[string]haselect.Decision
}

// Catalog returns the catalog. An ignored device has no taken entity, as the
// real source computes it from the saved decisions.
func (f *fakeHASource) Catalog(context.Context) (hasource.Catalog, error) {
	out := hasource.Catalog{Initialized: f.catalog.Initialized}
	for _, device := range f.catalog.Devices {
		device.Entities = append([]hasource.CatalogEntity(nil), device.Entities...)
		if d, ok := f.decisions[device.Key]; ok && d.State == haselect.StateIgnored {
			for i := range device.Entities {
				device.Entities[i].Taken = false
			}
		}
		out.Devices = append(out.Devices, device)
	}
	return out, nil
}

func (f *fakeHASource) Summary() hasource.Summary {
	return hasource.Summary{Initialized: true, Total: 1, Taken: 1}
}

func (f *fakeHASource) Status() hasource.Status {
	return hasource.Status{Connected: true}
}

func (f *fakeHASource) Apply(changes map[string]haselect.Decision) error {
	if f.decisions == nil {
		f.decisions = map[string]haselect.Decision{}
	}
	for key, d := range changes {
		f.decisions[key] = d
	}
	return nil
}

func TestHADevicesRoutesOnlyWithHASource(t *testing.T) {
	paths := []string{"/api/v1/homeassistant/devices", "/api/v1/homeassistant/devices/summary"}
	for _, set := range []features.Set{features.Default(), features.Build(features.Inputs{Form: features.FormAddon})} {
		manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
		if err != nil {
			t.Fatal(err)
		}
		router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil,
			RouterDependencies{Auth: manager, FeatureSet: set, HASource: &fakeHASource{}})
		cookie, _ := loginWithRoles(t, router, manager, "nora", []string{auth.RoleViewDevices})
		for _, path := range paths {
			recorder := usersCall(router, http.MethodGet, path, "", cookie, "", true)
			wantFeatureMissing(t, recorder.Body.Bytes(), recorder.Code)
		}
	}
}
