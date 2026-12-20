package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
)

func TestExchangeConfigOnlyInTheAddon(t *testing.T) {
	dir := t.TempDir()
	passwordFile := filepath.Join(dir, "exchange.pw")
	if err := os.WriteFile(passwordFile, []byte("geheim\n"), 0o600); err != nil {
		t.Fatalf("write password: %v", err)
	}
	section := &appconfig.MQTTSection{
		Host:         "broker.example",
		Port:         8883,
		Username:     "austausch",
		PasswordFile: passwordFile,
	}
	base := mqttclient.Config{
		Host:            "localhost",
		Port:            "1883",
		ClientID:        "energy-node-dashboard",
		DiscoveryPrefix: "homeassistant",
	}

	t.Run("addon with section", func(t *testing.T) {
		var warnings []string
		logf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
		cfg := appconfig.Config{Exchange: section}

		got, ok, err := exchangeConfig(features.FormAddon, cfg, base, logf)
		if err != nil {
			t.Fatalf("exchangeConfig: %v", err)
		}
		if !ok {
			t.Fatal("ok = false, want true")
		}
		if got.Host != "broker.example" || got.Port != "8883" || got.Username != "austausch" || got.Password != "geheim" {
			t.Errorf("connection = %s:%s user %q pw %q, want broker.example:8883 austausch geheim", got.Host, got.Port, got.Username, got.Password)
		}
		if got.ClientID != "energy-node-dashboard-exchange" {
			t.Errorf("ClientID = %q, want energy-node-dashboard-exchange", got.ClientID)
		}
		if got.DiscoveryPrefix != "homeassistant" {
			t.Errorf("DiscoveryPrefix = %q, want homeassistant", got.DiscoveryPrefix)
		}
		if len(warnings) != 0 {
			t.Errorf("warnings = %v, want none", warnings)
		}
	})

	t.Run("pi with section is ignored with a warning", func(t *testing.T) {
		var warnings []string
		logf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }
		cfg := appconfig.Config{Exchange: section}

		_, ok, err := exchangeConfig(features.FormPi, cfg, base, logf)
		if err != nil {
			t.Fatalf("exchangeConfig: %v", err)
		}
		if ok {
			t.Error("ok = true, want false")
		}
		if len(warnings) != 1 {
			t.Errorf("warnings = %v, want exactly one", warnings)
		}
	})

	t.Run("addon without section", func(t *testing.T) {
		var warnings []string
		logf := func(format string, args ...any) { warnings = append(warnings, fmt.Sprintf(format, args...)) }

		_, ok, err := exchangeConfig(features.FormAddon, appconfig.Config{}, base, logf)
		if err != nil {
			t.Fatalf("exchangeConfig: %v", err)
		}
		if ok {
			t.Error("ok = true, want false")
		}
		if len(warnings) != 0 {
			t.Errorf("warnings = %v, want none", warnings)
		}
	})
}

func TestHAExchangeConfigFallsBackToMQTT(t *testing.T) {
	mqttCfg := mqttclient.Config{Host: "localhost", Port: "1883", Username: "node", ClientID: "energy-node-dashboard", AddressPrefix: "mqtt/"}
	exchangeCfg := mqttclient.Config{Host: "broker.example", Port: "8883", Username: "austausch", ClientID: "energy-node-dashboard-exchange", AddressPrefix: "mqtt/"}

	t.Run("without exchange section the mqtt values", func(t *testing.T) {
		got := haExchangeConfig(appconfig.Config{}, mqttCfg, mqttclient.Config{}, false)
		if got.Host != "localhost" || got.Port != "1883" || got.Username != "node" || got.ClientID != "energy-node-dashboard" {
			t.Errorf("connection = %s:%s user %q client %q, want the mqtt values", got.Host, got.Port, got.Username, got.ClientID)
		}
		if got.AddressPrefix != "" {
			t.Errorf("AddressPrefix = %q, want none", got.AddressPrefix)
		}
	})

	t.Run("with exchange section its values", func(t *testing.T) {
		got := haExchangeConfig(appconfig.Config{}, mqttCfg, exchangeCfg, true)
		if got.Host != "broker.example" || got.Port != "8883" || got.Username != "austausch" || got.ClientID != "energy-node-dashboard-exchange" {
			t.Errorf("connection = %s:%s user %q client %q, want the exchange values", got.Host, got.Port, got.Username, got.ClientID)
		}
		if got.AddressPrefix != "" {
			t.Errorf("AddressPrefix = %q, want none", got.AddressPrefix)
		}
	})
}
