package appconfig

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

// CompanionPort ist der Port, auf dem der Home Assistant Companion lauscht.
// Das Dashboard darf ihn weder als eigenen Port noch für die Aufwachmeldung
// belegen.
const CompanionPort = 8081

// DefaultWebhookPort ist der Schema-Standard von services.shelly.webhook_port.
const DefaultWebhookPort = 8082

// ValidateSemantics prüft beim Schreiben Zusammenhänge zwischen Feldern, die
// das Schema allein nicht ausdrückt. Fehlende Felder werden nicht geprüft.
// Wie bei ValidateSecretPaths trägt jede Ablehnung einen Katalogschlüssel.
func ValidateSemantics(data []byte) error {
	var document struct {
		Dashboard struct {
			Port             *int       `json:"port"`
			NodeDeviceID     *string    `json:"node_device_id"`
			TLS              TLSSection `json:"tls"`
			CompanionEnabled *bool      `json:"companion_enabled"`
		} `json:"dashboard"`
		Services map[string]struct {
			ServiceID      *string `json:"service_id"`
			WebhookEnabled *bool   `json:"webhook_enabled"`
			WebhookPort    *int    `json:"webhook_port"`
		} `json:"services"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("ungueltiges JSON: %w", err)
	}

	tls := document.Dashboard.TLS
	if (tls.CertFile == "") != (tls.KeyFile == "") {
		return uierror.New("error.config_rejected.tls_pair",
			"HTTPS braucht Zertifikat und Schlüssel", nil)
	}
	if id := document.Dashboard.NodeDeviceID; id != nil && *id != "energy_node" {
		return uierror.New("error.config_rejected.node_device_id",
			"Die Kennung des Geräts muss energy_node sein", nil)
	}

	names := make([]string, 0, len(document.Services))
	for name := range document.Services {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if id := document.Services[name].ServiceID; id != nil && *id != name {
			return uierror.New("error.config_rejected.service_id",
				fmt.Sprintf("Die Kennung von %s muss %s sein", name, name),
				map[string]any{"service": name})
		}
	}

	port := document.Dashboard.Port
	// Fehlt companion_enabled, ist der Companion an.
	companionOn := document.Dashboard.CompanionEnabled == nil || *document.Dashboard.CompanionEnabled
	if port != nil && *port == CompanionPort && companionOn {
		return uierror.New("error.config_rejected.companion_port",
			"Port 8081 gehört dem Home Assistant Companion", nil)
	}

	// Das Formular lässt Standardwerte beim Speichern weg, ein fehlender
	// webhook_port meint darum den Schema-Standard.
	shelly := document.Services["shelly"]
	if shelly.WebhookEnabled != nil && *shelly.WebhookEnabled {
		webhook := DefaultWebhookPort
		if shelly.WebhookPort != nil {
			webhook = *shelly.WebhookPort
		}
		if webhook == CompanionPort || (port != nil && webhook == *port) {
			return uierror.New("error.config_rejected.webhook_port",
				"Der Port der Aufwachmeldung ist schon belegt", nil)
		}
	}
	return nil
}
