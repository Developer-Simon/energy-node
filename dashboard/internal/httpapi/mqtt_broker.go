package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// mqttDefaultPasswordFile ist der Pfad, unter dem der Helfer das Broker-Passwort
// ablegt, wenn config.json keinen mqtt.password_file setzt.
const mqttDefaultPasswordFile = "/etc/energy-node/mqtt.pw"

// mqttPasswordMaxBytes ist die Obergrenze, die der Helfer akzeptiert.
const mqttPasswordMaxBytes = 1024

// mqttTestTimeout ist das feste Zeitlimit des Verbindungstests.
const mqttTestTimeout = 10 * time.Second

// Passwort-Zugriff und Verbindungstest laufen über Variablen, damit Tests
// weder /etc beschreiben noch einen echten Broker anfassen.
var (
	writeBrokerPassword = func(ctx context.Context, exec SystemActionExecutor, dataDir, target, password string) error {
		return systemactions.WriteMQTTPassword(ctx, helperExecutor{exec: exec}, dataDir, target, password)
	}
	readBrokerPassword = func(path string) (string, error) {
		data, err := os.ReadFile(path)
		return string(data), err
	}
	mqttTestConnection = mqttclient.TestConnection
)

// helperExecutor reicht den Helfer weiter. Ohne Executor (Entwicklungs- und
// Testläufe) meldet er einen Fehler statt zu paniken.
type helperExecutor struct {
	exec SystemActionExecutor
}

func (h helperExecutor) Execute(ctx context.Context, action systemactions.Action) error {
	if h.exec == nil {
		return errors.New("Systemhelfer ist nicht verfügbar")
	}
	return h.exec.Execute(ctx, action)
}

// centralBroker ist die zentrale Broker-Verbindung aus config.json. Das Passwort
// steht in der Datei unter mqtt.password_file. Es geht nie in eine Antwort,
// sondern nur in den Verbindungstest.
type centralBroker struct {
	Host         string
	Port         int
	Username     string
	PasswordFile string
	Password     string
}

// loadCentralBroker liest config.json bei jedem Aufruf neu, damit eine Änderung
// ohne Neustart der Anfrage sichtbar ist. Ohne Pfad (Entwicklungs- und
// Testläufe) gilt base.
func loadCentralBroker(configPath string, base mqttclient.Config) (centralBroker, error) {
	if configPath == "" {
		port, _ := strconv.Atoi(base.Port)
		return centralBroker{Host: base.Host, Port: port, Username: base.Username, Password: base.Password}, nil
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return centralBroker{}, err
	}
	cfg, err := appconfig.Parse(raw)
	if err != nil {
		return centralBroker{}, err
	}
	broker := centralBroker{
		Host:         cfg.MQTT.Host,
		Port:         cfg.MQTT.Port,
		Username:     cfg.MQTT.Username,
		PasswordFile: cfg.MQTT.PasswordFile,
	}
	if broker.PasswordFile != "" {
		if secret, readErr := readBrokerPassword(broker.PasswordFile); readErr == nil {
			broker.Password = strings.TrimRight(secret, " \t\r\n")
		}
	}
	return broker, nil
}

// brokerRequest ist der Körper von PUT /api/v1/mqtt/broker und POST
// /api/v1/mqtt/test. Ein leeres oder fehlendes Passwort heißt: unverändert.
type brokerRequest struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// brokerChange ist eine Änderung der zentralen Verbindung.
type brokerChange struct {
	Host     string
	Port     int
	Username string
	Password string
}

// mqttBrokerEnv bündelt, was die schreibenden Broker-Routen brauchen.
type mqttBrokerEnv struct {
	configPath string
	dataDir    string
	executor   SystemActionExecutor
	ledger     *RestartLedger
	// featureSet entscheidet, ob PUT /api/v1/mqtt/broker auf diesem Knoten
	// angeboten wird (Funktion broker_edit).
	featureSet features.Set
}

// validateBrokerFields prüft Host, Port, Benutzer und Passwort. Der erste
// Rückgabewert ist der Katalogschlüssel der Meldung, leer heißt gültig. Die
// Meldung nennt nie den Passwortinhalt.
func validateBrokerFields(host string, port int, username, password string) (string, string) {
	if host == "" {
		return "error.mqtt_rejected.host_empty", "Host darf nicht leer sein"
	}
	if strings.ContainsFunc(host, brokerHostForbidden) {
		return "error.mqtt_rejected.host", "Host darf keine Leerzeichen, Steuerzeichen oder Schrägstriche enthalten"
	}
	if port < 1 || port > 65535 {
		return "error.mqtt_rejected.port_range", "Port muss zwischen 1 und 65535 liegen"
	}
	if strings.ContainsFunc(username, unicode.IsControl) {
		return "error.mqtt_rejected.username", "Benutzername darf keine Steuerzeichen enthalten"
	}
	if len(password) > mqttPasswordMaxBytes {
		return "error.mqtt_rejected.password_length", "Passwort darf höchstens 1024 Bytes lang sein"
	}
	return "", ""
}

func brokerHostForbidden(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || r == '/'
}

// brokerDocument setzt Host, Port und Benutzer in config.json. Wird ein
// Passwort geschrieben, setzt es außerdem mqtt.password_file. Alle anderen
// Felder bleiben unverändert.
func brokerDocument(raw []byte, change brokerChange, passwordFile string) (map[string]any, []byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil || doc == nil {
		return nil, nil, errors.New("config.json ist kein gültiges Objekt")
	}
	section, _ := doc["mqtt"].(map[string]any)
	if section == nil {
		section = map[string]any{}
	}
	section["host"] = change.Host
	section["port"] = change.Port
	section["username"] = change.Username
	if passwordFile != "" {
		section["password_file"] = passwordFile
	}
	doc["mqtt"] = section
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return doc, append(encoded, '\n'), nil
}

// passwordRestartTargets liefert alle Dienste, die ein neues Passwort erst nach
// einem Neustart verwenden. Deaktivierte Dienste bleiben draußen.
func passwordRestartTargets(document map[string]any) []string {
	disabled := disabledConfigServices(document)
	var names []string
	for _, name := range configImpactAllNames(document) {
		if !disabled[name] {
			names = append(names, name)
		}
	}
	return names
}

// applyBrokerChange schreibt die zentrale Verbindung. Ist ein Passwort dabei,
// wird es zuerst an mqtt.password_file geschrieben. Scheitert das Speichern von
// config.json danach, kommt das alte Passwort zurück, sofern es lesbar war.
// Der Zielpfad kommt nie aus der Anfrage, sondern aus der bestehenden config.json.
func applyBrokerChange(ctx context.Context, env mqttBrokerEnv, change brokerChange) error {
	raw, err := os.ReadFile(env.configPath)
	if err != nil {
		return &saveError{Status: http.StatusInternalServerError, Code: "config_unreadable", Err: err}
	}
	current, err := appconfig.Parse(raw)
	if err != nil {
		return &saveError{Status: http.StatusInternalServerError, Code: "config_unreadable", Err: err}
	}
	passwordFile := ""
	if change.Password != "" {
		passwordFile = current.MQTT.PasswordFile
		if passwordFile == "" {
			passwordFile = mqttDefaultPasswordFile
		}
	}
	doc, body, err := brokerDocument(raw, change, passwordFile)
	if err != nil {
		return &saveError{Status: http.StatusInternalServerError, Code: "config_unreadable", Err: err}
	}

	oldPassword := ""
	if change.Password != "" {
		if old, readErr := readBrokerPassword(passwordFile); readErr == nil {
			oldPassword = old
		}
		if err := writeBrokerPassword(ctx, env.executor, env.dataDir, passwordFile, change.Password); err != nil {
			return &saveError{Status: http.StatusInternalServerError, Code: "mqtt_password_failed", Err: err}
		}
	}

	_, err = saveSystemConfig(ctx, systemConfigDeps{
		Path:     env.configPath,
		DataDir:  env.dataDir,
		Executor: env.executor,
		Ledger:   env.ledger,
	}, body)
	if err != nil {
		if oldPassword != "" {
			if restoreErr := writeBrokerPassword(ctx, env.executor, env.dataDir, passwordFile, oldPassword); restoreErr != nil {
				return &saveError{Status: http.StatusInternalServerError, Code: "mqtt_password_restore_failed", Err: restoreErr}
			}
		}
		return err
	}
	// Die Dienste lesen das Passwort nur beim Start. Ein neues Passwort braucht
	// deshalb einen Neustart, auch wenn config.json sonst gleich geblieben ist.
	if change.Password != "" {
		env.ledger.Add(passwordRestartTargets(doc)...)
	}
	return nil
}

// writeBrokerError übersetzt einen Fehler aus applyBrokerChange oder
// saveSystemConfig in die Antwort.
func writeBrokerError(w http.ResponseWriter, err error) {
	var saveErr *saveError
	if errors.As(err, &saveErr) {
		writeErrorDetail(w, saveErr.Status, saveErr.Code, saveErr.Err)
		return
	}
	writeErrorDetail(w, http.StatusInternalServerError, "config_not_writable", err)
}

// legacyPassword liest das Passwort der alten Verbindung. Fehlt die Datei,
// bleibt es leer und das zentrale Passwort gilt weiter.
func legacyPassword(credentials *mqttclient.CredentialStore) (string, error) {
	if credentials == nil {
		return "", nil
	}
	creds, err := credentials.Load()
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return creds.Password, nil
}

// handleMQTTBroker setzt Host, Port und Benutzer der zentralen Verbindung. Das
// Passwort ist optional. Antwort ist die Liste der ausstehenden Neustarts.
func handleMQTTBroker(env mqttBrokerEnv, authManager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			methodNotAllowed(w, http.MethodPut)
			return
		}
		if !env.featureSet.Has(features.BrokerEdit) {
			featureMissing(w, r)
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireRole(w, r, authManager, auth.RoleMQTTConfig, "mqtt_config_forbidden", "error.mqtt_config_forbidden.settings", "Für MQTT-Einstellungen fehlt die Berechtigung") {
			return
		}
		if !requireRole(w, r, authManager, auth.RoleSystemActions, "forbidden", "error.forbidden.system_config", "Konfiguration darf nur mit Systemrechten geändert werden") {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		var body brokerRequest
		if err := decodeBody(r, &body); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		if key, message := validateBrokerFields(body.Host, body.Port, body.Username, body.Password); key != "" {
			writeErrorKey(w, http.StatusBadRequest, "mqtt_rejected", key, nil, message)
			return
		}
		change := brokerChange{Host: body.Host, Port: body.Port, Username: body.Username, Password: body.Password}
		if err := applyBrokerChange(r.Context(), env, change); err != nil {
			writeBrokerError(w, err)
			return
		}
		writeJSON(w, map[string]any{"restart_pending": env.ledger.Pending()})
	}
}

// handleMQTTLegacy übernimmt (adopt) oder verwirft (discard) eine alte, aus
// einer früheren Version gewanderte Verbindung.
func handleMQTTLegacy(env mqttBrokerEnv, authManager *auth.Manager, credentials *mqttclient.CredentialStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireRole(w, r, authManager, auth.RoleMQTTConfig, "mqtt_config_forbidden", "error.mqtt_config_forbidden.settings", "Für MQTT-Einstellungen fehlt die Berechtigung") {
			return
		}
		if !requireRole(w, r, authManager, auth.RoleSystemActions, "forbidden", "error.forbidden.system_config", "Konfiguration darf nur mit Systemrechten geändert werden") {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		var body struct {
			Action string `json:"action"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		legacy, found, loadErr := settings.LoadLegacyBroker(env.dataDir)

		switch body.Action {
		case "discard":
			if !found && loadErr == nil {
				writeErrorKey(w, http.StatusNotFound, "mqtt_legacy_missing", "error.mqtt_legacy_missing", nil, "Es gibt keine alte Broker-Verbindung mehr")
				return
			}
			if err := settings.RemoveLegacyBroker(env.dataDir); err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
				return
			}
			env.ledger.Add(restartTargetDashboard)
		case "adopt":
			if loadErr != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", loadErr)
				return
			}
			if !found {
				writeErrorKey(w, http.StatusNotFound, "mqtt_legacy_missing", "error.mqtt_legacy_missing", nil, "Es gibt keine alte Broker-Verbindung mehr")
				return
			}
			if legacy.TLS {
				writeErrorKey(w, http.StatusConflict, "mqtt_legacy_tls", "error.mqtt_legacy_tls", nil, "Die Dienste können noch keine verschlüsselte Verbindung. Dieser Broker lässt sich deshalb nicht für alle übernehmen")
				return
			}
			password, pwErr := legacyPassword(credentials)
			if pwErr != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", pwErr)
				return
			}
			if key, message := validateBrokerFields(legacy.Host, legacy.Port, legacy.Username, password); key != "" {
				writeErrorKey(w, http.StatusBadRequest, "mqtt_rejected", key, nil, message)
				return
			}
			change := brokerChange{Host: legacy.Host, Port: legacy.Port, Username: legacy.Username, Password: password}
			if err := applyBrokerChange(r.Context(), env, change); err != nil {
				writeBrokerError(w, err)
				return
			}
			if err := settings.RemoveLegacyBroker(env.dataDir); err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "mqtt_invalid", err)
				return
			}
			// Das laufende Dashboard hängt noch an der alten Verbindung.
			env.ledger.Add(restartTargetDashboard)
		default:
			writeErrorKey(w, http.StatusBadRequest, "mqtt_rejected", "error.mqtt_rejected.action", nil, "Aktion muss adopt oder discard sein")
			return
		}
		writeJSON(w, map[string]any{"restart_pending": env.ledger.Pending()})
	}
}

// mayUseCentralPassword sagt, ob der Verbindungstest ohne Passwort im Body das
// zentrale Passwort verwenden darf. Das ist der Fall für Nutzer mit
// system_actions und für genau die zentrale Verbindung. Ein frei gewählter Host
// bekommt das Passwort nie.
func mayUseCentralPassword(r *http.Request, body brokerRequest, central centralBroker) bool {
	if user, ok := auth.UserFromContext(r.Context()); ok && auth.HasRole(user, auth.RoleSystemActions) {
		return true
	}
	return body.Host == central.Host && body.Port == central.Port && body.Username == central.Username
}

// handleMQTTTest prüft eine Verbindung, bevor sie gespeichert wird. Die Route
// braucht mqtt_config. Die Verbindung ist fest: kein TLS, kein Client-ID-Wechsel.
func handleMQTTTest(configPath string, base mqttclient.Config, authManager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !requireRole(w, r, authManager, auth.RoleMQTTConfig, "mqtt_config_forbidden", "error.mqtt_config_forbidden.test", "Für den Verbindungstest fehlt die Berechtigung") {
			return
		}
		if !requireHTTPS(w, r) {
			return
		}
		if !requireCSRF(w, r, authManager) {
			return
		}
		var body brokerRequest
		if err := decodeBody(r, &body); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "mqtt_rejected", err)
			return
		}
		if key, message := validateBrokerFields(body.Host, body.Port, body.Username, body.Password); key != "" {
			writeErrorKey(w, http.StatusBadRequest, "mqtt_rejected", key, nil, message)
			return
		}
		central, err := loadCentralBroker(configPath, base)
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "config_unreadable", err)
			return
		}
		password := body.Password
		if password == "" && mayUseCentralPassword(r, body, central) {
			password = central.Password
		}
		result := mqttTestConnection(mqttclient.Config{
			Host:            body.Host,
			Port:            strconv.Itoa(body.Port),
			Username:        body.Username,
			Password:        password,
			DiscoveryPrefix: "homeassistant",
		}, mqttTestTimeout)
		writeJSON(w, result)
	}
}
