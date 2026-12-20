package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/chainwatch"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/sun"
)

func TestValidateNodeDeviceID(t *testing.T) {
	if err := validateNodeDeviceID("energy_node", "/etc/energy-node/config.json"); err != nil {
		t.Fatalf("energy_node must be accepted, got %v", err)
	}
	for _, bad := range []string{"energy-node", "", "node", "Energy Node"} {
		err := validateNodeDeviceID(bad, "/etc/energy-node/config.json")
		if err == nil {
			t.Fatalf("validateNodeDeviceID(%q) = nil, want an error", bad)
		}
		if !strings.Contains(err.Error(), "energy_node") || !strings.Contains(err.Error(), "/etc/energy-node/config.json") {
			t.Fatalf("error for %q lacks the id or the config path: %v", bad, err)
		}
	}
}

func TestNodeAgentOptionsFromConfig(t *testing.T) {
	cfg, err := appconfig.Load(filepath.Join("..", "..", "internal", "appconfig", "energy-node.config.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := nodeagent.New(nodeagent.Options{
		NodeID:                   cfg.Dashboard.NodeDeviceID,
		NodeName:                 cfg.Dashboard.NodeDeviceName,
		DiscoveryPrefix:          "homeassistant",
		PollIntervalS:            cfg.Dashboard.NodePollIntervalS,
		DiagnosticPollMultiplier: cfg.Dashboard.NodeDiagnosticPollMultiplier,
	})
	if a.PollInterval() != 60*time.Second {
		t.Fatalf("PollInterval = %v, want 60s", a.PollInterval())
	}
	if a.DiagnosticInterval() != 600*time.Second {
		t.Fatalf("DiagnosticInterval = %v, want 600s", a.DiagnosticInterval())
	}
	msgs := a.DiscoveryMessages(nil)
	if len(msgs) == 0 || msgs[0].Topic[:14] != "homeassistant/" {
		t.Fatalf("unexpected discovery messages: %+v", msgs)
	}
}

func TestBuildBalancePayloadContainsBalanceAndInterpretation(t *testing.T) {
	reg := registry.New()
	resolver := energy.NewResolver(nil)
	payload, _, err := buildBalancePayload(reg, resolver, time.Unix(1754730000, 0))
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["at"].(float64) != 1754730000 {
		t.Fatalf("at = %v", decoded["at"])
	}
	balance := decoded["balance"].(map[string]any)
	if _, ok := balance["load_total"]; !ok {
		t.Fatal("balance.load_total missing")
	}
	interp := decoded["interpretation"].(map[string]any)
	if interp["gap_mode"] != "unknown_consumer" {
		t.Fatalf("interpretation.gap_mode = %v", interp["gap_mode"])
	}
}

func TestBuildBalancePayloadContainsCategories(t *testing.T) {
	reg := registry.New()
	resolver := energy.NewResolver(nil)
	payload, _, err := buildBalancePayload(reg, resolver, time.Unix(1754730000, 0))
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Categories map[string]float64 `json:"categories"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Categories == nil {
		t.Fatal("categories missing from balance payload")
	}
}

func TestDesiredOptionalSensorsFollowsSourcesAndCategories(t *testing.T) {
	snapshot := energy.Snapshot{
		Sources: map[energy.Role][]string{
			energy.RoleWallbox:          {"sensor.wallbox"},
			energy.Role("custom:sauna"): {"sensor.sauna"},
		},
		Categories: map[string]energy.Category{
			"sauna": {Label: "Sauna", Base: energy.CategoryConsumer},
			"leer":  {Label: "Leer", Base: energy.CategoryConsumer},
		},
	}
	var keys []string
	for _, s := range desiredOptionalSensors(snapshot, false) {
		keys = append(keys, s.Key)
	}
	if strings.Join(keys, ",") != "wallbox,custom_sauna" {
		t.Fatalf("keys = %v", keys)
	}
}

func TestDesiredOptionalSensorsAddsChainSensorsWhenWanted(t *testing.T) {
	snapshot := energy.Snapshot{
		Chains: []energy.ChainState{{ID: "a", Label: "Balkon"}, {ID: "b"}},
	}
	var keys []string
	for _, s := range desiredOptionalSensors(snapshot, false) {
		keys = append(keys, s.Key)
	}
	if len(keys) != 0 {
		t.Fatalf("keys without chain sensors = %v", keys)
	}
	keys = nil
	for _, s := range desiredOptionalSensors(snapshot, true) {
		keys = append(keys, s.Key)
	}
	if strings.Join(keys, ",") != "chain_a_efficiency,chain_a_loss,chain_a_loss_energy,chain_b_efficiency,chain_b_loss,chain_b_loss_energy" {
		t.Fatalf("keys = %v", keys)
	}
}

func TestChainInfosFollowsTheCountingPointRole(t *testing.T) {
	cfg := settings.EnergyConfig{
		Assignments: map[string]energy.Assignment{
			"plug": {Role: energy.RoleBattery},
			"ac":   {Role: energy.RoleGrid},
			"wb":   {Role: energy.RoleWallbox},
		},
		Chains: map[string]energy.Chain{
			"zweig":  {Label: "Zweig", Points: []string{"wb", "ac"}, Counting: "wb"},
			"akku":   {Label: "Akku", Points: []string{"plug", "ac"}, Counting: "plug"},
			"ohne":   {Label: "Ohne", Points: []string{"ac", "wb"}},
			"grid_x": {Label: "Netz", Points: []string{"ac", "wb"}, Counting: "ac"},
		},
	}
	infos := chainInfos(cfg)
	if len(infos) != 4 {
		t.Fatalf("got %d chains, want 4", len(infos))
	}
	want := []struct {
		id      string
		storage bool
	}{{"akku", true}, {"grid_x", false}, {"ohne", false}, {"zweig", false}}
	for i, w := range want {
		if infos[i].ID != w.id || infos[i].Storage != w.storage {
			t.Errorf("infos[%d] = {%s %v}, want {%s %v}", i, infos[i].ID, infos[i].Storage, w.id, w.storage)
		}
	}
	if infos[2].Chain.Label != "Ohne" {
		t.Errorf("chain of %s lost its label", infos[2].ID)
	}
}

func TestHoldsFromEnv(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(key string) string { return values[key] }
	}
	if got := holdsFromEnv(env(nil)); got != chainwatch.DefaultHolds {
		t.Fatalf("unset: got %+v, want DefaultHolds", got)
	}
	if got := holdsFromEnv(env(map[string]string{"ENERGY_NODE_CHAIN_HOLD_SECONDS": "kaputt"})); got != chainwatch.DefaultHolds {
		t.Fatalf("unreadable: got %+v, want DefaultHolds", got)
	}
	want := 30 * time.Second
	got := holdsFromEnv(env(map[string]string{"ENERGY_NODE_CHAIN_HOLD_SECONDS": "30"}))
	if got != (chainwatch.Holds{Drift: want, Frozen: want, Contradiction: want, Unit: want, Clear: want}) {
		t.Fatalf("30 s: got %+v, want all five at 30 s", got)
	}
}

// The location notice needs learning switched on, a readable rules document,
// no location in it and a PV plant.
func TestLocationMissing(t *testing.T) {
	pv := map[string]energy.Assignment{"pv": {Role: energy.RolePV}}
	grid := map[string]energy.Assignment{"grid": {Role: energy.RoleGridImport}}
	withLocation := autolearn.Doc{Location: &sun.Location{Lat: 52.52, Lon: 13.405}}
	tests := []struct {
		name        string
		patternsOn  bool
		docOK       bool
		doc         autolearn.Doc
		assignments map[string]energy.Assignment
		want        bool
	}{
		{"all conditions hold", true, true, autolearn.Doc{}, pv, true},
		{"learning switched off", false, true, autolearn.Doc{}, pv, false},
		{"rules unreadable", true, false, autolearn.Doc{}, pv, false},
		{"location set", true, true, withLocation, pv, false},
		{"no PV plant", true, true, autolearn.Doc{}, grid, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := locationMissing(tt.patternsOn, tt.docOK, tt.doc, tt.assignments); got != tt.want {
				t.Errorf("locationMissing = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStartupMigratesAfterABackupApply(t *testing.T) {
	root := t.TempDir()
	src := backup.Sources{
		DataDir:       filepath.Join(root, "data"),
		DevicesDir:    filepath.Join(root, "devices"),
		AppConfigPath: filepath.Join(root, "config.json"),
	}
	if err := os.MkdirAll(src.DataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, "stage")
	if err := os.MkdirAll(filepath.Join(stage, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	archived := `{"enabled": true, "host": "10.0.0.5", "port": 1883, "client_id": "dashboard",
		"username": "old", "tls": false, "tls_insecure": false, "keepalive_seconds": 30,
		"clean_session": true, "discovery_prefix": "homeassistant", "connect_timeout_seconds": 10}`
	if err := os.WriteFile(filepath.Join(stage, "data", "mqtt.json"), []byte(archived), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := backup.WritePending(src.DataDir, stage, backup.Pending{Areas: map[backup.Area]bool{backup.AreaSettings: true}}); err != nil {
		t.Fatal(err)
	}

	runBackupApply(src, func() error { return nil })

	cfg := appconfig.Config{MQTT: appconfig.MQTTSection{Host: "broker.central", Port: 1883, Username: "energynode_client"}}
	prepareMQTT(src.DataDir, cfg)

	legacy, err := os.ReadFile(filepath.Join(src.DataDir, "mqtt-legacy.json"))
	if err != nil {
		t.Fatalf("mqtt-legacy.json fehlt nach dem Start: %v", err)
	}
	if !strings.Contains(string(legacy), "10.0.0.5") {
		t.Fatalf("mqtt-legacy.json enthält nicht den fremden Host: %s", legacy)
	}
}

func TestCompanionPort(t *testing.T) {
	off := false
	cases := []struct {
		name    string
		env     string
		enabled *bool
		want    string
	}{
		{"ohne Umgebung und ohne Schalter", "", nil, "8081"},
		{"Schalter aus", "", &off, "0"},
		{"Umgebung gewinnt gegen Schalter aus", "18201", &off, "18201"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg appconfig.Config
			cfg.Dashboard.CompanionEnabled = tc.enabled
			if got := companionPort(tc.env, cfg); got != tc.want {
				t.Fatalf("companionPort(%q) = %q, want %q", tc.env, got, tc.want)
			}
		})
	}
}

func TestLoadFeatureSetHASourceOnlyInAddon(t *testing.T) {
	env := func(form string) func(string) string {
		return func(key string) string {
			if key == features.EnvVar {
				return form
			}
			return ""
		}
	}
	haCfg := appconfig.Config{DeviceSource: "ha"}
	if _, err := loadFeatureSet(env("pi"), haCfg); err == nil {
		t.Error("pi with device_source ha: want error, got nil")
	}
	if _, err := loadFeatureSet(env("compose"), haCfg); err == nil {
		t.Error("compose with device_source ha: want error, got nil")
	}
	set, err := loadFeatureSet(env("addon"), haCfg)
	if err != nil {
		t.Fatalf("addon with device_source ha: %v", err)
	}
	if !set.Has(features.HASource) {
		t.Error("addon with device_source ha: Has(HASource) = false, want true")
	}
}
