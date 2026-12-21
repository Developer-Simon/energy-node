package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haswitch"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

const haSwitchStatusPath = "/api/v1/homeassistant/switch"

// switchFixture is an add-on router with the switch deps. The config file has
// the given extra top-level members, inserted after schema_version.
type switchFixture struct {
	router  http.Handler
	manager *auth.Manager
	dataDir string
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
	set := features.Build(features.Inputs{Form: features.FormAddon, DeviceSource: "mqtt"})
	router := NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil,
		RouterDependencies{
			Auth:          manager,
			FeatureSet:    set,
			Backup:        backupDeps,
			AppConfigPath: configPath,
			HASwitch: &HASwitchDeps{
				Registry:      registry.New(),
				Backup:        backupDeps,
				AppConfigPath: configPath,
				FeatureSet:    set,
			},
		})
	return switchFixture{router: router, manager: manager, dataDir: dataDir}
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
