package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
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
		Sources:  backup.Sources{DataDir: dataDir, DevicesDir: t.TempDir(), AppConfigPath: configPath},
		Settings: settingsFn,
		Location: &backup.SystemLocation{DataDir: dataDir, Settings: settingsFn},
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

const (
	haSwitchJobPath  = "/api/v1/homeassistant/switch"
	haSwitchBackPath = "/api/v1/homeassistant/switch/back"
	switchJobBody    = `{"devices":{"ha-wp":{"state":"taken"}}}`
)

// switchRights are the roles of the write paths of the switch.
var switchRights = []string{auth.RoleViewDevices, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery}

// blockingExec holds StopServices until release is closed.
type blockingExec struct{ release chan struct{} }

func (e blockingExec) Execute(_ context.Context, action systemactions.Action) error {
	if action == systemactions.StopServices {
		<-e.release
	}
	return nil
}

// waitSwitchIdle waits until no job runs.
func waitSwitchIdle(jobs *backup.Jobs) {
	deadline := time.Now().Add(10 * time.Second)
	for jobs.Status().Running && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
}

// stagedAppConfig returns the configuration that the exec stage saw.
func stagedAppConfig(t *testing.T, exec *stagingExec) map[string]any {
	t.Helper()
	if len(exec.applied) != 1 {
		t.Fatalf("ApplyAppConfig ran %d times, want 1", len(exec.applied))
	}
	var cfg map[string]any
	if err := json.Unmarshal(exec.applied[0], &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

// storeSwitchArchive writes a real ha_switch archive to the switch store and returns its id.
func storeSwitchArchive(t *testing.T, f switchFixture) string {
	t.Helper()
	store, err := backup.NewStore(filepath.Join(f.dataDir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	areas := make(map[backup.Area]bool)
	for _, a := range haSwitchAreas() {
		areas[a] = true
	}
	opts := backup.CreateOptions{Areas: areas, Trigger: haSwitchTrigger, NodeVersion: "test"}
	info, err := store.Add(backup.Info{Trigger: haSwitchTrigger, Place: "system", Areas: haSwitchAreas()}, haSwitchKeep, func(w io.Writer) error {
		_, err := backup.Create(context.Background(), f.deps.Backup.Sources, opts, w)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return info.ID
}

func TestSwitchStartWithoutTakenDeviceIsRejected(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", switchRights)
	if recorder := postCheck(t, f, cookie, csrf); recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	for _, body := range []string{`{"devices":{}}`, `{"devices":{"ha-wp":{"state":"ignored"}}}`} {
		recorder := usersCall(f.router, http.MethodPost, haSwitchJobPath, body, cookie, csrf, true)
		if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "ha_switch_no_devices") {
			t.Fatalf("body %s: status %d, want 400 ha_switch_no_devices: %s", body, recorder.Code, recorder.Body.String())
		}
	}
	if job := f.deps.Backup.Jobs.Status(); job.ID != "" {
		t.Fatalf("a job started without a taken device: %+v", job)
	}
}

func TestSwitchRunStagesAndRestarts(t *testing.T) {
	f := newSwitchFixture(t, "")
	writeSwitchFile(t, filepath.Join(f.dataDir, "energy.json"), `{"groups": [{"ref": "mqtt/shelly_wp"}]}`)
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", switchRights)
	exec := &stagingExec{dataDir: f.dataDir}
	f.deps.Backup.Exec = exec

	if recorder := postCheck(t, f, cookie, csrf); recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder := usersCall(f.router, http.MethodPost, haSwitchJobPath, switchJobBody, cookie, csrf, true)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("switch: status %d, want 202: %s", recorder.Code, recorder.Body.String())
	}
	waitSwitchIdle(f.deps.Backup.Jobs)

	if job := f.deps.Backup.Jobs.Status(); job.Error != "" {
		t.Fatalf("job failed: %s", job.Error)
	}
	want := []systemactions.Action{systemactions.StopServices, systemactions.ApplyAppConfig, systemactions.RestartDashboard}
	if got := exec.recorded(); !slices.Equal(got, want) {
		t.Fatalf("actions %v, want %v", got, want)
	}
	staging := filepath.Join(f.dataDir, "backup-pending", "staging")
	if _, err := os.Stat(filepath.Join(staging, "data", "ha_selection.json")); err != nil {
		t.Fatalf("ha_selection.json missing in staging: %v", err)
	}
	energy := readSwitchFile(t, filepath.Join(staging, "data", "energy.json"))
	if strings.Contains(energy, "mqtt/shelly_wp") || !strings.Contains(energy, "ha/ha-wp") {
		t.Fatalf("energy.json not rewritten to Home Assistant: %s", energy)
	}
	marker, _, pending, err := haswitch.ReadMarker(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !pending || marker.Target != "ha" {
		t.Fatalf("marker pending %v target %q, want a pending switch to ha", pending, marker.Target)
	}
	if cfg := stagedAppConfig(t, exec); cfg["device_source"] != "ha" {
		t.Fatalf("staged device_source %v, want ha", cfg["device_source"])
	}
}

func TestSwitchRunFailsBeforeRestart(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", switchRights)
	f.deps.Backup.Exec = &recordingExec{fail: map[systemactions.Action]error{systemactions.StopServices: errors.New("systemd busy")}}
	original := readSwitchFile(t, f.deps.AppConfigPath)

	if recorder := postCheck(t, f, cookie, csrf); recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := usersCall(f.router, http.MethodPost, haSwitchJobPath, switchJobBody, cookie, csrf, true); recorder.Code != http.StatusAccepted {
		t.Fatalf("switch: status %d, want 202: %s", recorder.Code, recorder.Body.String())
	}
	waitSwitchIdle(f.deps.Backup.Jobs)

	if job := f.deps.Backup.Jobs.Status(); job.Error == "" {
		t.Fatal("job has no error although StopServices failed")
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, "backup-pending")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup-pending exists after a failure before the restart: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, haSwitchStagingDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("switch staging exists after a failure: %v", err)
	}
	if _, _, pending, err := haswitch.ReadMarker(f.dataDir); err != nil || pending {
		t.Fatalf("marker pending %v err %v, want no marker", pending, err)
	}
	if got := readSwitchFile(t, f.deps.AppConfigPath); got != original {
		t.Fatal("configuration changed although the switch failed before the restart")
	}
}

func TestSwitchBusy(t *testing.T) {
	f := newSwitchFixture(t, "")
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", switchRights)
	release := make(chan struct{})
	f.deps.Backup.Exec = blockingExec{release: release}
	defer func() {
		close(release)
		waitSwitchIdle(f.deps.Backup.Jobs)
	}()

	if recorder := postCheck(t, f, cookie, csrf); recorder.Code != http.StatusOK {
		t.Fatalf("check: status %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := usersCall(f.router, http.MethodPost, haSwitchJobPath, switchJobBody, cookie, csrf, true); recorder.Code != http.StatusAccepted {
		t.Fatalf("first switch: status %d, want 202: %s", recorder.Code, recorder.Body.String())
	}
	recorder := usersCall(f.router, http.MethodPost, haSwitchJobPath, switchJobBody, cookie, csrf, true)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "backup_busy") {
		t.Fatalf("second switch: status %d, want 409 backup_busy: %s", recorder.Code, recorder.Body.String())
	}
}

func TestSwitchBackRestoresArchive(t *testing.T) {
	f := newSwitchFixture(t, `"device_source": "ha",`)
	cookie, csrf := loginWithRoles(t, f.router, f.manager, "nora", switchRights)
	archive := storeSwitchArchive(t, f)
	if err := haswitch.SaveState(f.dataDir, haswitch.State{Version: 1, SwitchedAt: *f.clock, Archive: archive, Devices: 1}); err != nil {
		t.Fatal(err)
	}
	exec := &stagingExec{dataDir: f.dataDir}
	f.deps.Backup.Exec = exec

	recorder := usersCall(f.router, http.MethodPost, haSwitchBackPath, "", cookie, csrf, true)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("back: status %d, want 202: %s", recorder.Code, recorder.Body.String())
	}
	waitSwitchIdle(f.deps.Backup.Jobs)

	if job := f.deps.Backup.Jobs.Status(); job.Error != "" {
		t.Fatalf("job failed: %s", job.Error)
	}
	want := []systemactions.Action{systemactions.StopServices, systemactions.ApplyAppConfig, systemactions.RestartDashboard}
	if got := exec.recorded(); !slices.Equal(got, want) {
		t.Fatalf("actions %v, want %v", got, want)
	}
	marker, _, pending, err := haswitch.ReadMarker(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !pending || marker.Target != "mqtt" {
		t.Fatalf("marker pending %v target %q, want a pending switch to mqtt", pending, marker.Target)
	}
	if _, ok := stagedAppConfig(t, exec)["device_source"]; ok {
		t.Fatal("staged configuration still has device_source after the way back")
	}
	if _, err := os.Stat(filepath.Join(f.dataDir, "backup-pending", "pending.json")); err != nil {
		t.Fatalf("pending.json missing: %v", err)
	}
}

// writeSwitchFile writes body to path, creating the directories.
func writeSwitchFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// readSwitchFile returns the content of path.
func readSwitchFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
