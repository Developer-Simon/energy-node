package httpapi

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

const configImpactBasePath = "../appconfig/energy-node.config.json"

// configImpactAllServices ist die Liste aus dem Brief fuer "ALL".
var configImpactAllServices = []string{"apsystems", "automation", "battery_soc", "dashboard", "shelly", "trucki", "tuya"}

// configImpactSixServices sind alle Dienste ohne das Dashboard.
var configImpactSixServices = []string{"apsystems", "automation", "battery_soc", "shelly", "trucki", "tuya"}

// setConfigImpactPath setzt einen Wert unter dem Pfad path, fehlende
// Abschnitte werden angelegt.
func setConfigImpactPath(document map[string]any, value any, path ...string) {
	node := document
	for _, key := range path[:len(path)-1] {
		next, ok := node[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			node[key] = next
		}
		node = next
	}
	node[path[len(path)-1]] = value
}

func TestConfigChanges(t *testing.T) {
	cases := []struct {
		name           string
		previousMutate func(map[string]any)
		mutate         func(map[string]any)
		restart        []string
		reload         []string
		live           bool
	}{
		{
			name:   "unverändert",
			mutate: func(map[string]any) {},
		},
		{
			name: "mqtt.host",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "10.0.0.5", "mqtt", "host")
			},
			restart: configImpactAllServices,
		},
		{
			name: "paths.runtime_dir",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "/run/energy-node", "paths", "runtime_dir")
			},
			restart: configImpactAllServices,
		},
		{
			name: "dashboard.node_device_id",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "other_node", "dashboard", "node_device_id")
			},
			restart: configImpactAllServices,
		},
		{
			name: "dashboard.port",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 8081, "dashboard", "port")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.companion_enabled",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, false, "dashboard", "companion_enabled")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.bind_address",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "127.0.0.1", "dashboard", "bind_address")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.tls.cert_file",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "/etc/ssl/cert.pem", "dashboard", "tls", "cert_file")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.client_id",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "other-client", "dashboard", "client_id")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.node_device_name",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "Andere Bezeichnung", "dashboard", "node_device_name")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.system_action_helper",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "/usr/local/sbin/other", "dashboard", "system_action_helper")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.mosquitto_bridge_target",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "/etc/mosquitto/other.conf", "dashboard", "mosquitto_bridge_target")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.sweep_interval_seconds",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 900, "dashboard", "sweep_interval_seconds")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "tailscale.bin",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "/usr/bin/tailscale", "tailscale", "bin")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "tinytuya.probe_timeout_s",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 45, "tinytuya", "probe_timeout_s")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.zukunft (unbekannt)",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 1, "dashboard", "zukunft")
			},
			restart: []string{"dashboard"},
		},
		{
			name: "dashboard.node_poll_interval_s",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 120, "dashboard", "node_poll_interval_s")
			},
			live: true,
		},
		{
			name: "dashboard.node_diagnostic_poll_multiplier",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 5, "dashboard", "node_diagnostic_poll_multiplier")
			},
			live: true,
		},
		{
			name: "dashboard.log_level",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "debug", "dashboard", "log_level")
			},
		},
		{
			name: "dashboard.device_identifier",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "other-identifier", "dashboard", "device_identifier")
			},
		},
		{
			name: "logging.level",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "DEBUG", "logging", "level")
			},
			reload: configImpactSixServices,
			live:   true,
		},
		{
			name: "logging.level mit services.ha_nina",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "DEBUG", "logging", "level")
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina"}, "services", "ha_nina")
			},
			restart: []string{"ha_nina"},
			reload:  configImpactSixServices,
			live:    true,
		},
		{
			name: "services.ha_nina.poll_interval_s und logging.level",
			previousMutate: func(d map[string]any) {
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina", "poll_interval_s": 25, "diagnostic_poll_multiplier": 7}, "services", "ha_nina")
			},
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "DEBUG", "logging", "level")
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina", "poll_interval_s": 30, "diagnostic_poll_multiplier": 7}, "services", "ha_nina")
			},
			restart: []string{"ha_nina"},
			reload:  configImpactSixServices,
			live:    true,
		},
		{
			name: "services.ha_nina.poll_interval_s und diagnostic_poll_multiplier",
			previousMutate: func(d map[string]any) {
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina", "poll_interval_s": 25, "diagnostic_poll_multiplier": 7}, "services", "ha_nina")
			},
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina", "poll_interval_s": 30, "diagnostic_poll_multiplier": 5}, "services", "ha_nina")
			},
			restart: []string{"ha_nina"},
			live:    true,
		},
		{
			name: "services.shelly.poll_interval_s",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 15, "services", "shelly", "poll_interval_s")
			},
			reload: []string{"shelly"},
			live:   true,
		},
		{
			name: "services.shelly.http_timeout_s",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 9, "services", "shelly", "http_timeout_s")
			},
			reload: []string{"shelly"},
		},
		{
			name: "services.shelly.service_id",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "shelly2", "services", "shelly", "service_id")
			},
			restart: []string{"shelly"},
		},
		{
			name: "services.shelly.webhook_enabled",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, true, "services", "shelly", "webhook_enabled")
			},
			restart: []string{"shelly"},
		},
		{
			name: "services.shelly.webhook_port",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 9100, "services", "shelly", "webhook_port")
			},
			restart: []string{"shelly"},
		},
		{
			name: "services.shelly.poll_interval_s und dashboard.port",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 15, "services", "shelly", "poll_interval_s")
				setConfigImpactPath(d, 8081, "dashboard", "port")
			},
			restart: []string{"dashboard"},
			reload:  []string{"shelly"},
			live:    true,
		},
		{
			name: "services.shelly.webhook_port und poll_interval_s",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, 9100, "services", "shelly", "webhook_port")
				setConfigImpactPath(d, 15, "services", "shelly", "poll_interval_s")
			},
			restart: []string{"shelly"},
			reload:  []string{"shelly"},
			live:    true,
		},
		{
			name: "mqtt.host mit services.ha_nina in beiden Dokumenten",
			previousMutate: func(d map[string]any) {
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina"}, "services", "ha_nina")
			},
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "10.0.0.5", "mqtt", "host")
				setConfigImpactPath(d, map[string]any{"service_id": "ha_nina"}, "services", "ha_nina")
			},
			restart: []string{"apsystems", "automation", "battery_soc", "dashboard", "ha_nina", "shelly", "trucki", "tuya"},
		},
		{
			name: "mqtt.host mit installed_services.trucki = false",
			mutate: func(d map[string]any) {
				setConfigImpactPath(d, "10.0.0.5", "mqtt", "host")
				setConfigImpactPath(d, false, "installed_services", "trucki")
			},
			restart: []string{"apsystems", "automation", "battery_soc", "dashboard", "shelly", "tuya"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := documentWith(t, configImpactBasePath, tc.mutate)
			previousMutate := tc.previousMutate
			if previousMutate == nil {
				previousMutate = func(map[string]any) {}
			}
			previous := documentWith(t, configImpactBasePath, previousMutate)
			got := configChanges([]byte(previous), []byte(next))
			checkConfigImpact(t, got, tc.restart, tc.reload, tc.live)
		})
	}
}

func TestConfigChangesWithoutValidPrevious(t *testing.T) {
	valid := documentWith(t, configImpactBasePath, func(map[string]any) {})
	cases := []struct {
		name     string
		previous []byte
		next     []byte
	}{
		{name: "altes Dokument fehlt", previous: nil, next: []byte(valid)},
		{name: "altes Dokument kaputt", previous: []byte("{kaputt"), next: []byte(valid)},
		{name: "neues Dokument kaputt", previous: []byte(valid), next: []byte("{kaputt")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := configChanges(tc.previous, tc.next)
			checkConfigImpact(t, got, configImpactAllServices, nil, true)
		})
	}
}
func checkConfigImpact(t *testing.T, got configImpact, restart, reload []string, live bool) {
	t.Helper()
	if !slices.Equal(got.Restart, restart) {
		t.Errorf("Restart = %v, want %v", got.Restart, restart)
	}
	if !slices.Equal(got.Reload, reload) {
		t.Errorf("Reload = %v, want %v", got.Reload, reload)
	}
	if got.Live != live {
		t.Errorf("Live = %v, want %v", got.Live, live)
	}
}

// configImpactFixtureRow ist eine Zeile aus dashboard/test/fixtures/config-impact.json:
// der Wert unter path wird geaendert, targets sind die Neustartziele.
type configImpactFixtureRow struct {
	Field   string   `json:"field"`
	Path    []string `json:"path"`
	Value   any      `json:"value"`
	Targets []string `json:"targets"`
}

// TestConfigImpactFixture prueft jede Zeile der Fixture, die auch die
// Systemseite im Browser-Test nutzt, damit beide Seiten nicht auseinanderlaufen.
func TestConfigImpactFixture(t *testing.T) {
	raw, err := os.ReadFile("../../test/fixtures/config-impact.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []configImpactFixtureRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	// Dieselbe Grundlage wie in system-model.test.mjs: ein HA-Dienst und installed_services.
	base := func(d map[string]any) {
		setConfigImpactPath(d, map[string]any{"service_id": "ha_nina", "poll_interval_s": 25, "diagnostic_poll_multiplier": 7, "http_timeout_s": 2.5}, "services", "ha_nina")
		setConfigImpactPath(d, true, "installed_services", "shelly")
		setConfigImpactPath(d, false, "installed_services", "trucki")
		setConfigImpactPath(d, true, "installed_services", "tailscale")
	}
	previous := documentWith(t, configImpactBasePath, base)
	for _, row := range rows {
		t.Run(row.Field, func(t *testing.T) {
			next := documentWith(t, configImpactBasePath, func(d map[string]any) {
				base(d)
				setConfigImpactPath(d, row.Value, row.Path...)
			})
			got := configChanges([]byte(previous), []byte(next))
			if !slices.Equal(got.Restart, row.Targets) {
				t.Errorf("Restart = %v, want %v", got.Restart, row.Targets)
			}
		})
	}
}
