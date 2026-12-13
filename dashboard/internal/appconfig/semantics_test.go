package appconfig_test

import (
	"encoding/json"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

func semanticsDocument(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	document := validDocument()
	if mutate != nil {
		mutate(document)
	}
	raw, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestValidateSemantics(t *testing.T) {
	dashboard := func(document map[string]any) map[string]any {
		return document["dashboard"].(map[string]any)
	}
	shelly := func(document map[string]any) map[string]any {
		return document["services"].(map[string]any)["shelly"].(map[string]any)
	}
	cases := []struct {
		name    string
		mutate  func(map[string]any)
		wantKey string
		params  map[string]any
	}{
		{"nur cert_file", func(d map[string]any) {
			dashboard(d)["tls"] = map[string]any{"cert_file": "/etc/energy-node-dashboard/cert.pem", "key_file": ""}
		}, "error.config_rejected.tls_pair", nil},
		{"nur key_file", func(d map[string]any) {
			dashboard(d)["tls"] = map[string]any{"cert_file": "", "key_file": "/etc/energy-node-dashboard/key.pem"}
		}, "error.config_rejected.tls_pair", nil},
		{"node_device_id falsch", func(d map[string]any) {
			dashboard(d)["node_device_id"] = "x"
		}, "error.config_rejected.node_device_id", nil},
		{"service_id falsch", func(d map[string]any) {
			shelly(d)["service_id"] = "x"
		}, "error.config_rejected.service_id", map[string]any{"service": "shelly"}},
		{"dashboard.port belegt vom Companion", func(d map[string]any) {
			dashboard(d)["port"] = 8081
		}, "error.config_rejected.companion_port", nil},
		{"dashboard.port 8081 bei eingeschaltetem Companion", func(d map[string]any) {
			dashboard(d)["port"] = 8081
			dashboard(d)["companion_enabled"] = true
		}, "error.config_rejected.companion_port", nil},
		{"Webhook auf dem Dashboard-Port", func(d map[string]any) {
			shelly(d)["webhook_enabled"] = true
			shelly(d)["webhook_port"] = 8080
		}, "error.config_rejected.webhook_port", nil},
		{"Webhook ohne webhook_port trifft den Standardport 8082", func(d map[string]any) {
			dashboard(d)["port"] = 8082
			shelly(d)["webhook_enabled"] = true
		}, "error.config_rejected.webhook_port", nil},
		{"Webhook auf Port 8081", func(d map[string]any) {
			shelly(d)["webhook_enabled"] = true
			shelly(d)["webhook_port"] = 8081
		}, "error.config_rejected.webhook_port", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := appconfig.ValidateSemantics(semanticsDocument(t, tc.mutate))
			typed, ok := uierror.From(err)
			if !ok {
				t.Fatalf("err = %v, want *uierror.Error", err)
			}
			if typed.Key != tc.wantKey {
				t.Fatalf("key = %q, want %q", typed.Key, tc.wantKey)
			}
			for name, want := range tc.params {
				if typed.Params[name] != want {
					t.Fatalf("params[%s] = %v, want %v", name, typed.Params[name], want)
				}
			}
		})
	}

	valid := map[string]func(map[string]any){
		"Vorlage": nil,
		"beide TLS-Felder": func(d map[string]any) {
			dashboard(d)["tls"] = map[string]any{"cert_file": "/a.pem", "key_file": "/a.key"}
		},
		"Webhook aus auf 8081": func(d map[string]any) { shelly(d)["webhook_enabled"] = false; shelly(d)["webhook_port"] = 8081 },
		"Companion aus, Port 8081": func(d map[string]any) {
			dashboard(d)["port"] = 8081
			dashboard(d)["companion_enabled"] = false
		},
		"ha_nina mit eigener ID": func(d map[string]any) {
			d["services"].(map[string]any)["ha_nina"] = map[string]any{"service_id": "ha_nina"}
		},
	}
	for name, mutate := range valid {
		if err := appconfig.ValidateSemantics(semanticsDocument(t, mutate)); err != nil {
			t.Fatalf("%s abgelehnt: %v", name, err)
		}
	}
}
