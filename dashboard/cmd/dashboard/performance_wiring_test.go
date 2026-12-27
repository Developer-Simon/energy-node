package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

func TestPerformanceRatesPortRaisedToFloor(t *testing.T) {
	polls := map[string]appconfig.ServicePoll{"ha_nordpool": {PollIntervalS: 10}}
	units := map[string]string{"ha_nordpool": "energy-node-ha@nordpool.service"}
	polling := map[string]bool{"ha_nordpool": true}
	floors := map[string]float64{"ha_nordpool": 900}

	rates := performanceRates(5, 3, nil, polls, units, polling, floors)
	if got := rates.Services["ha_nordpool"]; got != 900 {
		t.Fatalf("Services[ha_nordpool] = %v, want 900 (rate 10 raised to floor 900)", got)
	}
	if len(rates.Ports) != 1 || rates.Ports[0] != "ha_nordpool" {
		t.Fatalf("Ports = %v, want [ha_nordpool]", rates.Ports)
	}
}

func TestPerformanceRatesPortWithoutBlockOrRate(t *testing.T) {
	units := map[string]string{"ha_nordpool": "energy-node-ha@nordpool.service", "ha_nina": "energy-node-ha@nina.service"}
	polls := map[string]appconfig.ServicePoll{"ha_nina": {PollIntervalS: 60}}
	polling := map[string]bool{"ha_nordpool": true}
	floors := map[string]float64{"ha_nordpool": 900, "ha_nina": 900}

	rates := performanceRates(5, 3, nil, polls, units, polling, floors)
	for _, id := range []string{"ha_nordpool", "ha_nina"} {
		if _, ok := rates.Services[id]; ok {
			t.Fatalf("Services[%s] set, want it left out: %v", id, rates.Services)
		}
	}
	if len(rates.Ports) != 0 {
		t.Fatalf("Ports = %v, want none", rates.Ports)
	}
}

func TestPerformanceRatesOwnServiceWithoutRateGetsTen(t *testing.T) {
	units := map[string]string{"shelly": "shelly-rpc.service"}
	rates := performanceRates(5, 3, nil, nil, units, nil, nil)
	if got := rates.Services["shelly"]; got != 10 {
		t.Fatalf("Services[shelly] = %v, want 10", got)
	}
}

func TestPerformanceRatesReadsRulesAndLive(t *testing.T) {
	rules := []byte(`{"settings":{"tick_interval_s":20,"regulator_interval_s":30}}`)
	rates := performanceRates(5, 7, rules, nil, nil, nil, nil)
	if rates.LiveUpdateS != 7 || rates.TickS != 20 || rates.RegulatorS != 30 || rates.NodeS != 5 {
		t.Fatalf("rates = %+v", rates)
	}
}

func TestPerformanceOwnerPorts(t *testing.T) {
	units := map[string]string{"ha_nordpool": "energy-node-ha@nordpool.service", "shelly": "shelly-rpc.service"}
	reg := registry.New()
	cases := []struct {
		topic      string
		wantID     string
		wantDevice string
	}{
		{"ha_nordpool/1/x", "ha_nordpool", ""},
		{"ha_unbekannt/1/x", "", ""},
		{"homeassistant/sensor/x", "", ""},
	}
	for _, tc := range cases {
		id, device := performanceOwner(tc.topic, reg, units, "energy_node")
		if id != tc.wantID || device != tc.wantDevice {
			t.Errorf("performanceOwner(%q) = %q, %q; want %q, %q", tc.topic, id, device, tc.wantID, tc.wantDevice)
		}
	}
}
