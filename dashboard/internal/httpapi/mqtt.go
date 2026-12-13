package httpapi

import (
	"log"
	"net/http"
	"strconv"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energydiscovery"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// ResolveMQTTConfig liefert die Broker-Verbindung, mit der das Dashboard
// läuft. Die Quelle ist config.json. Eine beim Einspielen aus einer alten
// Version gewanderte Verbindung (mqtt-legacy.json) hat Vorrang: sie übernimmt
// Host, Port, Benutzer, Passwort, Client-ID und TLS, alles andere kommt aus
// base. Eine kaputte mqtt-legacy.json hält den Start nicht auf: sie wird
// protokolliert und die Verbindung aus config.json gilt. Exportiert, damit
// cmd/dashboard/main.go für den ersten Connect() dieselbe effektive Config
// baut, die GET /api/v1/mqtt meldet.
func ResolveMQTTConfig(dataDir string, credentials *mqttclient.CredentialStore, base mqttclient.Config) (mqttclient.Config, string, error) {
	legacy, ok, err := settings.LoadLegacyBroker(dataDir)
	if err != nil {
		log.Printf("energy-node-dashboard: mqtt-legacy.json ignoriert: %v", err)
		base.Source = "config"
		return base, "config", nil
	}
	if !ok {
		base.Source = "config"
		return base, "config", nil
	}
	password := ""
	if credentials != nil {
		if creds, credErr := credentials.Load(); credErr == nil {
			password = creds.Password
		}
	}
	cfg := base
	cfg.Host = legacy.Host
	cfg.Port = strconv.Itoa(legacy.Port)
	cfg.Username = legacy.Username
	cfg.Password = password
	if legacy.ClientID != "" {
		cfg.ClientID = legacy.ClientID
	}
	cfg.TLS = legacy.TLS
	cfg.TLSInsecure = legacy.TLSInsecure
	cfg.Source = "legacy"
	return cfg, "legacy", nil
}

func requireRole(w http.ResponseWriter, r *http.Request, manager *auth.Manager, role, code, key, message string) bool {
	if manager == nil {
		writeError(w, http.StatusNotImplemented, "authentication_unavailable", "Anmeldung ist nicht konfiguriert")
		return false
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if !auth.HasRole(user, role) {
		writeErrorKey(w, http.StatusForbidden, code, key, nil, message)
		return false
	}
	return true
}

func requireHTTPS(w http.ResponseWriter, r *http.Request) bool {
	if !requestTrusted(r) {
		writeError(w, http.StatusForbidden, "secure_connection_required", "Diese Aktion ist nur über HTTPS verfügbar")
		return false
	}
	return true
}

func requireCSRF(w http.ResponseWriter, r *http.Request, manager *auth.Manager) bool {
	cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
	if err != nil || manager == nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
		writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
		return false
	}
	return true
}

// mqttBrokerView ist die zentrale Verbindung ohne Passwort.
type mqttBrokerView struct {
	Host               string `json:"host"`
	Port               int    `json:"port"`
	Username           string `json:"username"`
	PasswordConfigured bool   `json:"password_configured"`
}

// mqttLegacyView ist die alte, gewanderte Verbindung ohne Passwort.
type mqttLegacyView struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	TLS      bool   `json:"tls"`
}

type mqttConfigResponse struct {
	Broker              mqttBrokerView                   `json:"broker"`
	Source              string                           `json:"source"`
	Legacy              *mqttLegacyView                  `json:"legacy"`
	PublishEnergyDevice bool                             `json:"publish_energy_device"`
	PublishChainSensors bool                             `json:"publish_chain_sensors"`
	SimulationActive    bool                             `json:"simulation_active"`
	Metrics             map[string]bool                  `json:"metrics"`
	EnergySensors       map[string]bool                  `json:"energy_sensors"`
	EnergySensorOptions []energydiscovery.OptionalSensor `json:"energy_sensor_options"`
}

// legacyBrokerView liefert die alte Verbindung, wenn sie lesbar ist. Sonst nil.
func legacyBrokerView(dataDir string) *mqttLegacyView {
	legacy, ok, err := settings.LoadLegacyBroker(dataDir)
	if err != nil || !ok {
		return nil
	}
	return &mqttLegacyView{Host: legacy.Host, Port: legacy.Port, Username: legacy.Username, TLS: legacy.TLS}
}

// handleMQTTConfig liefert die Broker-Verbindung nur lesend: die zentrale aus
// config.json, die aktive Quelle und die alte Verbindung, falls vorhanden. GET
// verlangt nur eine angemeldete Sitzung. Das Passwort steht nie in der Antwort.
// Schreiben läuft über PUT /api/v1/mqtt/broker und POST /api/v1/mqtt/legacy.
func handleMQTTConfig(store *settings.Store, dataDir, configPath string, credentials *mqttclient.CredentialStore, base mqttclient.Config, energySensorOptions func() []energydiscovery.OptionalSensor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, source, err := ResolveMQTTConfig(dataDir, credentials, base)
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
				return
			}
			central, err := loadCentralBroker(configPath, base)
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "config_unreadable", err)
				return
			}
			stored, err := store.LoadMQTT()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
				return
			}
			options := []energydiscovery.OptionalSensor{}
			if energySensorOptions != nil {
				options = append(options, energySensorOptions()...)
			}
			writeJSON(w, mqttConfigResponse{
				Broker: mqttBrokerView{
					Host:               central.Host,
					Port:               central.Port,
					Username:           central.Username,
					PasswordConfigured: central.Password != "",
				},
				Source:              source,
				Legacy:              legacyBrokerView(dataDir),
				PublishEnergyDevice: stored.PublishEnergyDevice,
				PublishChainSensors: stored.PublishChainSensors,
				SimulationActive:    stored.SimulationActive,
				Metrics:             stored.Metrics,
				EnergySensors:       stored.EnergySensors,
				EnergySensorOptions: options,
			})
		default:
			methodNotAllowed(w, http.MethodGet)
		}
	}
}

// handleMQTTEnergyDevice flips MQTTConfig.publish_energy_device in
// mqtt.json, and MQTTConfig.publish_chain_sensors when the body carries it.
// It is deliberately separate from PUT /api/v1/mqtt/broker: the HA energy device is
// (un)published on every broker connect regardless of whether the
// dashboard-managed connection is enabled at all (see cmd/dashboard/main.go),
// so these switches must be usable without supplying a full, valid broker
// configuration. publish_energy_device is always required here; an absent
// publish_chain_sensors leaves the stored value unchanged.
func handleMQTTEnergyDevice(store *settings.Store, authManager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			methodNotAllowed(w, http.MethodPut)
			return
		}
		if !requireRole(w, r, authManager, auth.RoleMQTTConfig, "mqtt_config_forbidden", "error.mqtt_config_forbidden.settings", "Für MQTT-Einstellungen fehlt die Berechtigung") {
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		// energy_sensors fehlt im Body: die gespeicherte Map bleibt stehen.
		var body struct {
			PublishEnergyDevice bool            `json:"publish_energy_device"`
			PublishChainSensors *bool           `json:"publish_chain_sensors"`
			EnergySensors       map[string]bool `json:"energy_sensors"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		stored, err := store.LoadMQTT()
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
			return
		}
		stored.PublishEnergyDevice = body.PublishEnergyDevice
		if body.PublishChainSensors != nil {
			stored.PublishChainSensors = *body.PublishChainSensors
		}
		if body.EnergySensors != nil {
			stored.EnergySensors = body.EnergySensors
		}
		if err := store.SaveMQTT(stored); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		writeJSON(w, map[string]any{
			"publish_energy_device": body.PublishEnergyDevice,
			"publish_chain_sensors": stored.PublishChainSensors,
			"energy_sensors":        stored.EnergySensors,
		})
	}
}

// handleMQTTNodeSettings persists the two node-broadcast controls of the
// MQTT tab into mqtt.json: MQTTConfig.simulation_active (the retained
// outstation/<node>/settings/simulation_active/set desired state) and
// MQTTConfig.metrics (the per-metric publish toggles). Like
// handleMQTTEnergyDevice it is deliberately separate from PUT /api/v1/mqtt/broker
// so the switches work without supplying a full, valid broker config. When
// simulation_active is part of the request the resolved state is published
// straight away via NodeSettingsPublisher; the per-connect publish in
// cmd/dashboard/main.go covers everything else.
func handleMQTTNodeSettings(store *settings.Store, authManager *auth.Manager, publisher NodeSettingsPublisher) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !requireRole(w, r, authManager, auth.RoleMQTTConfig, "mqtt_config_forbidden", "error.mqtt_config_forbidden.settings", "Für MQTT-Einstellungen fehlt die Berechtigung") {
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		var body struct {
			SimulationActive *bool           `json:"simulation_active"`
			Metrics          map[string]bool `json:"metrics"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		stored, err := store.LoadMQTT()
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
			return
		}
		if body.SimulationActive != nil {
			stored.SimulationActive = *body.SimulationActive
		}
		if body.Metrics != nil {
			// Assign the freshly decoded map rather than mutating the one the
			// in-memory config cache may still hold (map-aliasing caution).
			stored.Metrics = body.Metrics
		}
		if err := store.SaveMQTT(stored); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		if publisher != nil && body.SimulationActive != nil {
			publisher.PublishNodeSimulation(stored.SimulationActive)
		}
		writeJSON(w, map[string]any{"simulation_active": stored.SimulationActive, "metrics": stored.Metrics})
	}
}

func handleMQTTStatus(statusProvider mqttclient.StatusProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if statusProvider == nil {
			writeErrorKey(w, http.StatusServiceUnavailable, "mqtt_unavailable", "error.mqtt_unavailable.client", nil, "MQTT-Client ist nicht verfügbar")
			return
		}
		writeJSON(w, statusProvider.Status())
	}
}
