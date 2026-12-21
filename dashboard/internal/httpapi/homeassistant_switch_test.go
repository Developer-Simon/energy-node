package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haswitch"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

const haSwitchStatusPath = "/api/v1/homeassistant/switch"

// switchFixture is an add-on router with the switch deps. The config file has
// the given extra top-level members, inserted after schema_version. The
// registry holds one MQTT switch, the Home Assistant snapshot is switchSnapshot,
// and the clock is *clock.
type switchFixture struct {
	router  http.Handler
	manager *auth.Manager
	dataDir string
	deps    *HASwitchDeps
	clock   *time.Time
}

// switchSnapshot is the Home Assistant side of the MQTT switch in the registry.
func switchSnapshot() hasource.Snapshot {
	return hasource.Snapshot{
		Devices: []hasource.Device{{
			ID: "ha-wp", Name: "Shelly WP",
			Identifiers: [][]any{{"mqtt", "shelly_wp"}},
		}},
		Entities: []hasource.Entity{{
			ID: "reg-wp-switch", EntityID: "switch.shelly_wp", DeviceID: "ha-wp",
			Platform: "mqtt", UniqueID: "shelly_wp_switch", Name: "Schalter",
		}},
	}
}

func newSwitchFixture(t *testing.T, extra string) switchFixture {
	t.Helper()
	dataDir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.json")
	body := strings.Replace(envTestConfig("127.0.0.1"), `"schema_version": 2,`, `"schema_version": 2, `+extra, 1)
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	settingsFn := func() backup.Settings { return backup.DefaultSettings() }
	backupDeps := &BackupDeps{
		DataDir:  dataDir,
		Sources:  backup.Sources{DataDir: dataDir, DevicesDir: t.TempDir()},
		Settings: settingsFn,
		Jobs:     &backup.Jobs{},
	}
	reg := registry.New()
	reg.UpsertEntity(registry.Discovery{
		Device: registry.DeviceInfo{ID: "mqtt/shelly_wp", Name: "Shelly WP"},
		Entity: registry.EntityInfo{
			UniqueID: "mqtt/shelly_wp_switch", Name: "Schalter", Component: "switch",
			StateTopic: "mqtt/tele/wp/state", CommandTopic: "mqtt/cmnd/wp/POWER",
			PayloadOn: "ON", PayloadOff: "OFF",
		},
	})
	clock := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	set := features.Build(features.Inputs{Form: features.FormAddon, DeviceSource: "mqtt"})
	deps := &HASwitchDeps{
		Registry:      reg,
		Backup:        backupDeps,
		AppConfigPath: configPath,
		FeatureSet:    set,
		Now:           func() time.Time { return clock },
		ReadSnapshot: func(context.Context, string, string) (hasource.Snapshot, error) {
			return switchSnapshot(), nil
		},
	}
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil,
		RouterDependencies{
			Auth:          manager,
			FeatureSet:    set,
			Backup:        backupDeps,
			AppConfigPath: configPath,
			HASwitch:      deps,
		})
	return switchFixture{router: router, manager: manager, dataDir: dataDir, deps: deps, clock: &clock}
}

// switchStatus is the answer of GET /api/v1/homeassistant/switch.
type switchStatus struct {
	Source        string `json:"source"`
	Offered       bool   `json:"offered"`
	Dismissed     bool   `json:"dismissed"`
	Failed        string `json:"failed"`
	BrokerMissing bool   `json:"broker_missing"`
	MaySwitch     bool   `json:"may_switch"`
	MayStay       bool   `json:"may_stay"`
}

func getSwitchStatus(t *testing.T, router http.Handler, cookie *http.Cookie) switchStatus {
	t.Helper()
	recorder := usersCall(router, http.MethodGet, haSwitchStatusPath, "", cookie, "", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET switch: status %d: %s", recorder.Code, recorder.Body.String())
	}
	var status switchStatus
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestSwitchGetOffersOnMQTT(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, _ := loginWithRoles(t, f.router, f.manager, "nora", []string{
		auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery,
	})

	status := getSwitchStatus(t, f.router, cookie)
	if status.Source != "mqtt" || !status.Offered {
		t.Fatalf("source %q offered %v, want mqtt and offered", status.Source, status.Offered)
	}
	if status.BrokerMissing {
		t.Fatal("broker_missing is true without an exchange section")
	}
	if !status.MaySwitch || !status.MayStay {
		t.Fatalf("may_switch %v may_stay %v, want both true", status.MaySwitch, status.MayStay)
	}
	if status.Dismissed || status.Failed != "" {
		t.Fatalf("dismissed %v failed %q, want the empty state", status.Dismissed, status.Failed)
	}
}

func TestSwitchGetBrokerMissing(t *testing.T) {
	// The exchange points at the same host and port as mqtt: the init script
	// set mqtt only when the Mosquitto add-on exists, so the broker is missing.
	exchange := `"exchange": {"host": "127.0.0.1", "port": 1883, "username": "x", "password_file": "/etc/energy-node/exchange.pw"},`
	f := newSwitchFixture(t, exchange)
	cookie, _ := loginWithRoles(t, f.router, f.manager, "nora", []string{auth.RoleViewDevices})

	if status := getSwitchStatus(t, f.router, cookie); !status.BrokerMissing {
		t.Fatal("broker_missing is false although mqtt and exchange share host and port")
	}

	other := `"exchange": {"host": "10.0.0.9", "port": 1883, "username": "x", "password_file": "/etc/energy-node/exchange.pw"},`
	g := newSwitchFixture(t, other)
	cookie, _ = loginWithRoles(t, g.router, g.manager, "nora", []string{auth.RoleViewDevices})
	if status := getSwitchStatus(t, g.router, cookie); status.BrokerMissing {
		t.Fatal("broker_missing is true although the exchange has another host")
	}
}

func TestSwitchGetNeedsViewDevices(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, _ := loginWithRoles(t, f.router, f.manager, "nora", []string{auth.RoleViewOverview})

	recorder := usersCall(f.router, http.MethodGet, haSwitchStatusPath, "", cookie, "", true)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status %d without view_devices, want 403", recorder.Code)
	}
}

func TestSwitchNeedsRights(t *testing.T) {
	const stay = "/api/v1/homeassistant/switch/stay"
	cases := []struct {
		name  string
		roles []string
		csrf  bool
		want  int
	}{
		{"view only", []string{auth.RoleViewDevices}, true, http.StatusForbidden},
		{"backup import without discovery", []string{auth.RoleViewDevices, auth.RoleBackupImport}, true, http.StatusForbidden},
		{"discovery without csrf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery}, false, http.StatusForbidden},
		{"discovery with csrf", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery}, true, http.StatusNoContent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSwitchFixture(t, "")
			cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", tc.roles)
			if !tc.csrf {
				csrf = ""
			}
			recorder := usersCall(f.router, http.MethodPost, stay, "", cookie, csrf, true)
			if recorder.Code != tc.want {
				t.Fatalf("stay: status %d, want %d: %s", recorder.Code, tc.want, recorder.Body.String())
			}
			if tc.want == http.StatusNoContent {
				state, err := haswitch.LoadState(f.dataDir)
				if err != nil {
					t.Fatal(err)
				}
				if !state.Dismissed {
					t.Fatal("stay did not set dismissed")
				}
			}
		})
	}
}

const (
	haSwitchCheckPath   = "/api/v1/homeassistant/switch/check"
	haSwitchPreviewPath = "/api/v1/homeassistant/switch/preview"
)

// checkAnswer is the answer of POST /api/v1/homeassistant/switch/check.
type checkAnswer struct {
	Catalog struct {
		Devices []struct {
			Key      string `json:"key"`
			Previous bool   `json:"previous"`
		} `json:"devices"`
	} `json:"catalog"`
	Selection map[string]haselect.Decision `json:"selection"`
}

func postCheck(t *testing.T, f switchFixture, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	t.Helper()
	return usersCall(f.router, http.MethodPost, haSwitchCheckPath, "", cookie, csrf, true)
}

func TestSwitchCheckMarksPrevious(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", []string{
		auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery,
	})
	recorder := postCheck(t, f, cookie, csrf)
	if recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	var answer checkAnswer
	if err := json.Unmarshal(recorder.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range answer.Catalog.Devices {
		if d.Key == "ha-wp" {
			found = true
			if !d.Previous {
				t.Fatal("the device that came over MQTT is not marked previous")
			}
		}
	}
	if !found {
		t.Fatalf("catalog has no ha-wp device: %s", recorder.Body.String())
	}
	if d := answer.Selection["ha-wp"]; d.State != haselect.StateTaken {
		t.Fatalf("selection state %q for the previous device, want taken", d.State)
	}
}

func TestSwitchCheckUnreachable(t *testing.T) {
	f := newSwitchFixture(t, "")
	f.deps.ReadSnapshot = func(context.Context, string, string) (hasource.Snapshot, error) {
		return hasource.Snapshot{}, errors.New("connection refused")
	}
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", []string{
		auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery,
	})
	recorder := postCheck(t, f, cookie, csrf)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "ha_switch_unreachable") {
		t.Fatalf("status %d, want 502 ha_switch_unreachable: %s", recorder.Code, recorder.Body.String())
	}
}

func TestSwitchPreviewWithoutCheck(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", []string{
		auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery,
	})
	recorder := usersCall(f.router, http.MethodPost, haSwitchPreviewPath, `{"devices":{}}`, cookie, csrf, true)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "ha_switch_no_session") {
		t.Fatalf("status %d, want 409 ha_switch_no_session: %s", recorder.Code, recorder.Body.String())
	}
}

func TestSwitchSessionExpires(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", []string{
		auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery,
	})
	if recorder := postCheck(t, f, cookie, csrf); recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	preview := func() *httptest.ResponseRecorder {
		return usersCall(f.router, http.MethodPost, haSwitchPreviewPath, `{"devices":{}}`, cookie, csrf, true)
	}

	*f.clock = f.clock.Add(14 * time.Minute)
	if recorder := preview(); recorder.Code != http.StatusOK {
		t.Fatalf("preview after 14 minutes: status %d, want 200: %s", recorder.Code, recorder.Body.String())
	}

	*f.clock = f.clock.Add(2 * time.Minute)
	if recorder := preview(); recorder.Code != http.StatusConflict {
		t.Fatalf("preview after 16 minutes: status %d, want 409", recorder.Code)
	}
}

func TestSwitchCheckAndPreviewNeedRights(t *testing.T) {
	cases := []struct {
		name  string
		roles []string
		csrf  bool
		want  int
	}{
		{"view only", []string{auth.RoleViewDevices}, true, http.StatusForbidden},
		{"backup import without discovery", []string{auth.RoleViewDevices, auth.RoleBackupImport}, true, http.StatusForbidden},
		{"discovery without backup import", []string{auth.RoleViewDevices, auth.RoleDeleteDeviceDiscovery}, true, http.StatusForbidden},
		{"both roles without csrf", []string{auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery}, false, http.StatusForbidden},
		{"both roles with csrf", []string{auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery}, true, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSwitchFixture(t, "")
			cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", tc.roles)
			if !tc.csrf {
				csrf = ""
			}
			check := usersCall(f.router, http.MethodPost, haSwitchCheckPath, "", cookie, csrf, true)
			if check.Code != tc.want {
				t.Fatalf("check: status %d, want %d: %s", check.Code, tc.want, check.Body.String())
			}
			preview := usersCall(f.router, http.MethodPost, haSwitchPreviewPath, `{"devices":{}}`, cookie, csrf, true)
			if tc.want == http.StatusForbidden {
				if preview.Code != http.StatusForbidden {
					t.Fatalf("preview: status %d, want 403: %s", preview.Code, preview.Body.String())
				}
				return
			}
			if preview.Code != http.StatusOK {
				t.Fatalf("preview after check: status %d, want 200: %s", preview.Code, preview.Body.String())
			}
		})
	}
}
