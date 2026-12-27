// Package httpapi wires the /api/v1/* HTTP handlers of the dashboard plus
// (from Phase 1 on) the server-side overview page at "/".
package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/basepath"
	"github.com/Developer-Simon/energy-node-dashboard/internal/companion"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/dataflow"
	"github.com/Developer-Simon/energy-node-dashboard/internal/devicefilter"
	"github.com/Developer-Simon/energy-node-dashboard/internal/deviceiconname"
	"github.com/Developer-Simon/energy-node-dashboard/internal/diagnostics"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energydiscovery"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/example"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/netmgr"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/onboarding"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/runtimecache"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/shellypresets"
	"github.com/Developer-Simon/energy-node-dashboard/internal/storagehealth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
	"github.com/Developer-Simon/energy-node-dashboard/internal/tailscale"
	"github.com/Developer-Simon/energy-node-dashboard/internal/tinytuya"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
	"github.com/Developer-Simon/energy-node-dashboard/internal/updatecheck"
	"github.com/Developer-Simon/energy-node-dashboard/internal/versions"
	"github.com/Developer-Simon/energy-node-dashboard/internal/webui"
)

type CommandPublisher interface {
	Publish(topic, payload string) error
}

type DeviceReloader interface {
	Reload() error
}

type DeviceActioner interface {
	IgnoreDevice(deviceID string) error
	UnignoreDevice(deviceID string) error
	DeleteDeviceDiscovery(deviceID string) error
}

type SystemActionExecutor interface {
	Execute(context.Context, systemactions.Action) error
}

// NodeSettingsPublisher pushes the retained node broadcast state
// (outstation/<node>/settings/simulation_active/set) whenever the MQTT tab
// changes it. It is implemented by a small adapter around
// *mqttclient.Client in cmd/dashboard/main.go and faked in tests.
type NodeSettingsPublisher interface {
	PublishNodeSimulation(active bool)
}

const maxCommandActionsPerDevice = 12

type CommandAction struct {
	At       time.Time `json:"at"`
	User     string    `json:"user,omitempty"`
	EntityID string    `json:"entity_id"`
	Topic    string    `json:"topic"`
	Payload  string    `json:"payload"`
	Result   string    `json:"result"`
	Error    string    `json:"error,omitempty"`
}

type commandHistory struct {
	mu      sync.RWMutex
	entries map[string][]CommandAction
}

func newCommandHistory() *commandHistory {
	return &commandHistory{entries: make(map[string][]CommandAction)}
}

func (h *commandHistory) add(deviceID string, action CommandAction) {
	if h == nil || deviceID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	entries := append(h.entries[deviceID], action)
	if len(entries) > maxCommandActionsPerDevice {
		entries = entries[len(entries)-maxCommandActionsPerDevice:]
	}
	h.entries[deviceID] = entries
}

func (h *commandHistory) forDevice(deviceID string) []CommandAction {
	if h == nil {
		return []CommandAction{}
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	return append([]CommandAction(nil), h.entries[deviceID]...)
}

const (
	secureSessionCookie = "energy_node_session"
	guestSessionCookie  = "energy_node_guest_session"
)

type RouterDependencies struct {
	// FeatureSet sagt, welche Funktionen dieser Knoten anbietet. Der Nullwert
	// heisst: wie die Pi-Form mit allen Funktionen.
	FeatureSet features.Set
	// StorageFallback liefert den Ausweichmodus der Laufzeitdaten, "" solange
	// das Datenlaufwerk genutzt wird. Der Befund storage_drive_missing haengt daran.
	StorageFallback func() string
	// PerformanceStatus liefert den Befund performance_over_budget. Er haengt am
	// Knoten NodeDeviceID.
	PerformanceStatus diagnostics.PerformanceStatus
	NodeDeviceID      string
	MQTT              mqttclient.StatusProvider
	MQTTCredentials   *mqttclient.CredentialStore
	Reloader          DeviceReloader
	ConfigReloader    ConfigReloader
	ApplyLiveConfig   func(appconfig.Config)
	// RestartLedger merkt die Dienste mit ausstehendem Neustart, geteilt mit PerformanceDeps.
	RestartLedger *RestartLedger
	Auth          *auth.Manager
	// HASource liefert die Geraeteauswahl der Quelle Home Assistant. nil heisst:
	// die Routen unter /api/v1/homeassistant/devices fehlen.
	HASource HASource
	// Ingress schaltet die Anmeldung über Home Assistant ein (Add-on). nil heisst: aus.
	Ingress            *IngressOptions
	SystemActions      SystemActionExecutor
	DeviceFilter       *devicefilter.Store
	DeviceActions      DeviceActioner
	StartedAt          time.Time
	Now                func() time.Time
	ShellyPresets      *shellypresets.Store
	BridgeCredentials  *mqttclient.CredentialStore
	MQTTBridgeWatcher  BridgeWatcher
	SystemStatusRunner systemactions.OutputRunner
	// ServiceStatus liefert den Dienststatus für die Bridge. nil heißt systemd über SystemStatusRunner.
	ServiceStatus systemactions.ServiceStatus
	DataDir       string
	// AutomationHistoryDir ist der Ort des Automations-Verlaufs (runtime_dir oder devices_dir).
	// Leer heisst: das Geraeteverzeichnis des Konfigurationsmanagers.
	AutomationHistoryDir string
	AppConfigPath        string
	BridgeTargetPath     string
	Tailscale            *tailscale.Client
	// Network liefert die Routen unter /api/v1/network. nil heisst "nicht
	// verfuegbar": die Routen fehlen dann ganz (404), etwa ohne System-Action-Helper.
	Network  *netmgr.Client
	Resolver *energy.Resolver
	// EnergyStats liefert /api/v1/energy/stats. nil heisst "nicht
	// verfuegbar" (501), etwa in Tests ohne Datenverzeichnis.
	EnergyStats *energystats.Service
	// ChainMonitor liefert die Messketten-Diagnose und erlaubt, das Lernen
	// eines Paares zurueckzusetzen. nil heisst "nicht verfuegbar".
	ChainMonitor interface {
		Relearn(a, b string)
		Prune(map[string]energy.Chain)
		AllFindings() []energy.ChainFinding
		LearningOn() bool
	}
	// ChainSuggest liefert die Messketten-Vorschlaege und speichert das
	// Verwerfen eines Paares. nil heisst "nicht verfuegbar" (501).
	ChainSuggest chainSuggester
	// AutomationFindings liefert die Regelprüfung und das Ignorieren eines
	// Befunds. nil heisst "nicht verfuegbar" (501).
	AutomationFindings automationFindingSource
	// AutomationSuggestions liefert die Vorschlaege der Automationen und das
	// Verwerfen, Zurueckstellen und Rueckgaengigmachen. nil heisst 501.
	AutomationSuggestions automationSuggestionSource
	// LearnedValues liefert die gelernten Werte fuer GET /api/v1/automations/learned.
	// nil heisst 501.
	LearnedValues learnedValueSource
	// LearnedSeason liefert die Wochen fuer den Jahresverlauf der gelernten
	// Werte. nil heisst: kein Jahresverlauf.
	LearnedSeason learnedSeasonSource
	// Monitoring liefert Meldungen, Quittungen und Lernwerte fuer die
	// Ueberwachung (GET /api/v1/monitoring). nil heisst 501.
	Monitoring *MonitoringDeps
	// LearnHA holt fehlende Minuten- und 5-Minuten-Werte fuer die Lernfunktionen
	// beim Companion ab (learnrec.HASync). nil heisst: kein Abgleich.
	LearnHA learnPeer
	// HistorySampler fuellt den Ringpuffer der Verlaufsvermittlung einmal
	// pro Minute mit role:grid und den Szenario-Ausgaben. nil heisst: nur
	// der Browser schreibt in den Puffer.
	HistorySampler *historyexchange.Sampler
	// HAHistory bekommt den Austausch im selben Prozess. nil heisst: kein Peer im Prozess.
	HAHistory interface {
		Attach(historyexchange.Exchange)
	}
	// ServiceLogs liefert /api/v1/system/logs. nil heisst "nicht verfuegbar":
	// die Routen fehlen dann ganz (404), etwa ohne System-Action-Helper.
	ServiceLogs ServiceLogReader
	// Features ist die Funktionsliste des Knotens (features.Build, Map), die
	// die Seiten nach Form und installed_services ausblenden. nil heisst "alles
	// an" (features.Default).
	Features map[string]bool
	// ServiceInstalled ist dieselbe Auswahl als Funktion, fuer den Health-
	// Befund service_down: nicht installierte Dienste melden nichts. main.go
	// fuellt sie ueber Config.ServiceInstalled; nil heisst "alles installiert".
	ServiceInstalled func(id string) bool
	// InstallerStateDir ist das Zustandsverzeichnis von Installer und Updater
	// (installed-manifest.json, selection.json, changelog.json), aus dem die
	// Versionsseite liest. Leer heisst versions.DefaultStateDir.
	InstallerStateDir string
	// DpkgStatusPath und OSReleasePath ersetzen fuer Demo und Smoke-Test die
	// Dateien der Systemkarte der Versionsseite. Leer heisst die Vorgabe aus
	// internal/versions.
	DpkgStatusPath string
	OSReleasePath  string
	// LocaltimePath ist der Link, dessen Ziel die Zeitzone nennt. Leer heisst
	// /etc/localtime. Die Demo setzt ihn ueber ENERGY_NODE_LOCALTIME.
	LocaltimePath string
	// DebianVersionPath und KernelReleasePath ersetzen die Dateien mit dem
	// Punkt-Release und dem laufenden Kernel. Leer heisst die Vorgabe.
	DebianVersionPath string
	KernelReleasePath string
	// Version ist die aus dashboard/VERSION plus Branch-Suffix gebaute
	// Versionskennung (siehe main.buildVersion), leer bzw. "dev" ausserhalb
	// von Release-Builds.
	Version string
	// AdminAuthWarningKey is the catalog key for the admin auth warning message
	// displayed on the login page when the admin password cannot be read at startup
	// (see main.go). The service starts anyway - fail-closed applies to config.json
	// itself, not to a single password file which would otherwise be unrecoverable
	// without SSH access.
	AdminAuthWarningKey string
	// MQTTBase ist die Verbindung aus config.json, die Quelle der Broker-Verbindung
	// (eine gewanderte mqtt-legacy.json hat Vorrang).
	MQTTBase mqttclient.Config
	// EnergySensorOptions liefert alle optionalen Energie-Sensoren, die zu
	// den Rollen und Kategorien der Anlage passen, ungefiltert (fuer
	// GET /api/v1/mqtt). nil heisst leere Liste.
	EnergySensorOptions func() []energydiscovery.OptionalSensor
	// NodeAgent publiziert den Pi-Knoten als HA-Geraet und haelt die
	// zuletzt gelesene Systemtelemetrie. Der Health-Endpunkt (Task 6/7)
	// liest daraus; hier nur durchgereicht.
	NodeAgent *nodeagent.Agent
	// PollFloors nennt je Dienst die kleinste erlaubte Abfrageperiode aus
	// den Manifesten. GET /api/v1/system/config liefert sie als poll_floors.
	PollFloors map[string]float64
	// NodeSimulation publiziert den retained simulation_active-Sollzustand,
	// wenn der MQTT-Tab ihn umschaltet.
	NodeSimulation NodeSettingsPublisher
	// Redeploy serves the Re-Deploy screen locally (Plan D of the
	// installer spec). Nil in tests that do not need it -- the router
	// simply does not register the route.
	Redeploy http.Handler
	// UpdatesChecker asks GitHub whether a newer release exists (see
	// internal/updatecheck). Nil disables /api/v1/updates/check; the
	// background loop in main.go is what actually calls it periodically.
	UpdatesChecker *updatecheck.Checker
	// UpdatesCache holds the last check's result, shared between the
	// on-demand endpoint and the periodic background check. Nil disables
	// both update routes.
	UpdatesCache *updatecheck.Cache
	// UpdaterJobDir is the updater's job directory (updaterjob.DefaultDir on a
	// node). Empty disables /api/v1/updates/progress.
	UpdaterJobDir string
	// StepTitle names a bootstrap step in the request's language (the shared
	// installer catalogs, step.<id>). Nil leaves step titles empty.
	StepTitle func(r *http.Request, stepID string) string
	// UpdateInstaller installs the offered update and reports its progress
	// (internal/updateinstall). Nil disables POST /api/v1/updates/install.
	UpdateInstaller UpdateInstaller
	// Companion ist der Pruefkanal zur Home-Assistant-Companion-Integration
	// (Port 8081). nil heisst: die Companion-Routen antworten 501.
	Companion *companion.Hub
	// CompanionFingerprint ist der Fingerabdruck des Companion-Zertifikats,
	// an den der Kopplungsnachweis gebunden ist.
	CompanionFingerprint string
	// Onboarding speichert den Fortschritt der Einrichtungsführung. Nil
	// heisst: die Onboarding-Routen sind nicht verfügbar.
	Onboarding *onboarding.Store
	// TourTargets liefert die data-tour-Ziele der eingebetteten Web-UI (siehe
	// webui.TourTargets). Nil heisst: keine Tour gilt als veraltet.
	TourTargets func() map[string]bool
	// Backup liefert die Routen unter /api/v1/backup/. Nil heisst: die Routen fehlen.
	Backup *BackupDeps
	// Storage liefert die Routen unter /api/v1/storage/. Nil heisst: die Routen fehlen.
	Storage *StorageDeps
	// HASwitch liefert die Routen unter /api/v1/homeassistant/switch. Nil heisst: die Routen fehlen.
	HASwitch *HASwitchDeps
	// Learning liefert GET /api/v1/learning/status und POST /api/v1/learning/reset.
	// Nil heisst: 501, wie bei den Energie-Statistiken.
	Learning *LearningDeps
	// Performance liefert GET /api/v1/performance. Nil heisst: 501, wie bei den Energie-Statistiken.
	Performance *PerformanceDeps
	// EventStreams nimmt den Hub des /api/v1/events-Stroms auf, damit die
	// Leistungsmessung die Zahl der Verbindungen zaehlt. Nil heisst: keiner.
	EventStreams *EventStreams
	// CommandObserver erhaelt jeden erfolgreich veroeffentlichten Schaltbefehl
	// (Zeitpunkt, Unique-ID, Payload). Nil heisst: kein Beobachter. Abgelehnte
	// Befehle erreichen ihn nicht.
	CommandObserver func(at time.Time, uniqueID, payload string)
}

// NewRouter builds the HTTP mux for the dashboard. Later phases extend this
// function rather than introducing a second routing entry point.
func NewRouter(reg *registry.Registry, configs *config.Manager, store *settings.Store) *http.ServeMux {
	return NewRouterWithTinyTuyaAndPublisher(reg, configs, store, nil, nil, nil)
}

func NewRouterWithTinyTuya(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore) *http.ServeMux {
	return NewRouterWithTinyTuyaAndPublisher(reg, configs, store, probe, credentialStore, nil)
}

func NewRouterWithTinyTuyaAndPublisher(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher) *http.ServeMux {
	return NewRouterWithStorageHealth(reg, configs, store, probe, credentialStore, publisher, storagehealth.New())
}

func NewRouterWithTinyTuyaAndPublisherAndRuntimeCache(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, cache runtimecache.StatusProvider) *http.ServeMux {
	return NewRouterWithTinyTuyaAndPublisherAndRuntimeCacheAndStorage(reg, configs, store, probe, credentialStore, publisher, cache, storagehealth.New())
}

func NewRouterWithTinyTuyaAndPublisherAndRuntimeCacheAndStorage(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, cache runtimecache.StatusProvider, storageProvider storagehealth.Provider) *http.ServeMux {
	return NewRouterWithStorageHealthAndRuntimeCache(reg, configs, store, probe, credentialStore, publisher, storageProvider, cache)
}

func NewRouterWithStorageHealth(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, storageProvider storagehealth.Provider) *http.ServeMux {
	return NewRouterWithStorageHealthAndRuntimeCache(reg, configs, store, probe, credentialStore, publisher, storageProvider, nil)
}

func NewRouterWithStorageHealthAndRuntimeCache(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, storageProvider storagehealth.Provider, cache runtimecache.StatusProvider) *http.ServeMux {
	return NewRouterWithDependencies(reg, configs, store, probe, credentialStore, publisher, storageProvider, cache, RouterDependencies{})
}

func NewAuthenticatedRouter(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, storageProvider storagehealth.Provider, cache runtimecache.StatusProvider, dependencies RouterDependencies) http.Handler {
	localUsers := dependencies.FeatureSet.Has(features.LocalUsers)
	handler := authMiddleware(dependencies.Auth, store, dependencies.AdminAuthWarningKey, localUsers, NewRouterWithDependencies(reg, configs, store, probe, credentialStore, publisher, storageProvider, cache, dependencies))
	if dependencies.Ingress != nil {
		handler = ingressAuth(dependencies.Auth, *dependencies.Ingress, handler)
	}
	return handler
}

func NewRouterWithDependencies(reg *registry.Registry, configs *config.Manager, store *settings.Store, probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore, publisher CommandPublisher, storageProvider storagehealth.Provider, cache runtimecache.StatusProvider, dependencies RouterDependencies) *http.ServeMux {
	g := &guardedMux{mux: http.NewServeMux(), features: dependencies.FeatureSet}
	commands := newCommandHistory()
	engine := diagnostics.NewEngine(reg, store)
	engine.SetConfigManager(configs)
	engine.SetStartedAt(dependencies.StartedAt)
	if dependencies.ServiceStatus == nil {
		dependencies.ServiceStatus = systemactions.SystemdStatus{Runner: dependencies.SystemStatusRunner}
	}
	if dependencies.StorageFallback != nil {
		engine.SetStorageFallback(dependencies.StorageFallback)
	}
	if dependencies.PerformanceStatus != nil {
		engine.SetPerformance(dependencies.PerformanceStatus, dependencies.NodeDeviceID)
	}
	now := dependencies.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	g.HandleFunc("/api/v1/health", handleHealth(cache, storageProvider, dependencies.MQTT, dependencies.NodeAgent, dependencies.ServiceInstalled, dependencies.StartedAt, dependencies.Version, dependencies.FeatureSet.Form(), now))
	g.HandleFunc("/api/v1/runtime-cache", handleRuntimeCache(cache))
	g.Handle("/static/", webui.Static())
	g.Handle("/i18n/", webui.I18nScript())
	if dependencies.Redeploy != nil {
		g.Handle("/redeploy/", requireRoleGate(dependencies.Auth, auth.RoleUpdateSettings, "update_settings_forbidden", "error.update_settings_forbidden", "Für den Installer fehlt die Berechtigung update_settings", dependencies.Redeploy))
	}
	stateDir := dependencies.InstallerStateDir
	if stateDir == "" {
		stateDir = versions.DefaultStateDir
	}
	g.HandleFunc("/api/v1/versions", handleVersions(stateDir, dependencies.Version, versions.SystemSources{
		DpkgStatus: dependencies.DpkgStatusPath, OSRelease: dependencies.OSReleasePath,
		DebianVersion: dependencies.DebianVersionPath, KernelRelease: dependencies.KernelReleasePath, StateDir: stateDir,
	}))
	g.HandleFunc("/api/v1/changelog", handleChangelog(stateDir))
	g.HandleFunc("/api/v1/changelog/highlights", handleChangelogHighlights(stateDir))
	if dependencies.UpdatesCache != nil {
		g.HandleFunc("/api/v1/updates/status", handleUpdatesStatus(dependencies.Auth, dependencies.UpdatesCache))
		g.HandleFunc("/api/v1/updates/check", handleUpdatesCheck(dependencies.Auth, dependencies.UpdatesChecker, dependencies.UpdatesCache, dependencies.Version))
	}
	if dependencies.UpdaterJobDir != "" {
		g.HandleFunc("/api/v1/updates/progress", handleUpdatesProgress(dependencies.UpdaterJobDir, dependencies.StepTitle, dependencies.UpdateInstaller))
	}
	if dependencies.UpdateInstaller != nil {
		g.HandleFunc("/api/v1/updates/install", handleUpdatesInstall(dependencies.Auth, dependencies.UpdateInstaller))
	}
	g.HandleFunc("/api/v1/devices", handleDevices(reg))
	g.HandleFunc("/api/v1/devices/switches", handleDeviceSwitches(reg))
	g.HandleFunc("/api/v1/devices/ignored", handleIgnoredDevices(dependencies.DeviceFilter))
	engine.SetIgnoredStore(dependencies.DeviceFilter)
	if dependencies.ChainMonitor != nil {
		engine.SetChainFindings(dependencies.ChainMonitor.AllFindings)
	}
	g.HandleFunc("/api/v1/devices/", handleDevice(reg, engine, store, dependencies.Reloader, now, commands, configs, dependencies.Auth, dependencies.DeviceFilter, dependencies.DeviceActions, dependencies.FeatureSet))
	g.HandleFunc("/api/v1/discovery", handleDiscovery(reg))
	// /api/v1/discovery ist ohne Schraegstrich registriert, hat also keinen
	// Unterrouter, mit dem diese Route kollidieren koennte.
	g.HandleFunc("/api/v1/discovery/summary", handleDiscoverySummary(reg))
	g.HandleFunc("/api/v1/entities/", handleEntityCommand(reg, publisher, commands, dependencies.CommandObserver))
	g.HandleFunc("/api/v1/topics", handleTopics(reg))
	g.HandleFunc("/api/v1/topics/samples", handleTopicSamples(reg))
	g.HandleFunc("/api/v1/automation/notification", handleAutomationNotification(reg))
	g.HandleFunc("/api/v1/automation/history", handleAutomationDocument(reg, "history", "rules", "error.automation_not_found.no_history_topic", "Automations-Dienst ohne history-Topic"))
	g.HandleFunc("/api/v1/automation/state", handleAutomationDocument(reg, "state", "rules", "error.automation_not_found.no_state_topic", "Automations-Dienst ohne state-Topic"))
	g.HandleFunc("/api/v1/automation/test-result", handleAutomationDocument(reg, "test_result", "", "error.automation_not_found.no_test_result_topic", "Automations-Dienst ohne test_result-Topic"))
	resolver := dependencies.Resolver
	if resolver == nil {
		resolver = energy.NewResolver(nil)
	}
	if store != nil {
		if value, err := store.LoadEnergy(); err == nil {
			applyEnergyConfig(resolver, value)
		}
	}
	g.HandleFunc("/api/v1/events", handleEventsWithStreams(reg, store, resolver, engine, dependencies.EnergyStats, dependencies.EventStreams))
	g.HandleFunc("/api/v1/performance", handlePerformance(store, dependencies.Performance, now))
	g.HandleFunc("/api/v1/performance/apply", handlePerformanceApply(dependencies.Performance, now))
	g.HandleFunc("/api/v1/performance/rollback", handlePerformanceRollback(dependencies.Performance, now))
	g.HandleFunc("/api/v1/energy", handleEnergy(reg, resolver))
	g.HandleFunc("/api/v1/energy/roles", handleEnergyRoles(store, resolver, dependencies.Auth, reg))
	g.HandleFunc("/api/v1/energy/chains", handleEnergyChains(store, resolver, dependencies.Auth, reg, dependencies.ChainMonitor))
	g.HandleFunc("/api/v1/energy/chains/", handleEnergyChains(store, resolver, dependencies.Auth, reg, dependencies.ChainMonitor))
	g.HandleFunc("/api/v1/energy/chain-suggestions", handleEnergyChainSuggestions(store, resolver, dependencies.ChainSuggest))
	g.HandleFunc("/api/v1/energy/chain-suggestions/dismiss", handleEnergyChainSuggestionDismiss(dependencies.Auth, dependencies.ChainSuggest))
	g.HandleFunc("/api/v1/automations/findings", handleAutomationFindings(dependencies.AutomationFindings))
	g.HandleFunc("/api/v1/automations/findings/ignore", handleAutomationFindingIgnore(dependencies.Auth, dependencies.AutomationFindings))
	g.HandleFunc("/api/v1/automations/findings/preview", handleAutomationFindingsPreview(dependencies.Auth, dependencies.AutomationFindings))
	suggestionDeviceExists := func(device string) bool {
		if dependencies.DeviceFilter != nil && dependencies.DeviceFilter.IsIgnored(device) {
			return false
		}
		_, ok := reg.Get(device)
		return ok
	}
	g.HandleFunc("/api/v1/automations/suggestions", handleAutomationSuggestions(dependencies.Learning, dependencies.AutomationSuggestions, suggestionDeviceExists))
	g.HandleFunc("/api/v1/automations/suggestions/", handleAutomationSuggestionAction(dependencies.Auth, dependencies.AutomationSuggestions))
	g.HandleFunc("/api/v1/automations/learned", handleAutomationLearned(dependencies.Learning, dependencies.LearnedValues, suggestionDeviceExists, dependencies.LearnedSeason))
	g.HandleFunc("/api/v1/monitoring", handleMonitoring(dependencies.Monitoring))
	g.HandleFunc("/api/v1/monitoring/ack", handleMonitoringAck(dependencies.Auth, dependencies.Monitoring))
	g.HandleFunc("/api/v1/monitoring/forecast", handleMonitoringForecast(dependencies.Monitoring))
	g.HandleFunc("/api/v1/learning/status", handleLearningStatus(dependencies.Learning))
	g.HandleFunc("/api/v1/learning/reset", handleLearningReset(dependencies.Auth, dependencies.Learning))
	g.HandleFunc("/api/v1/energy/interpretation", handleEnergyInterpretation(store, resolver, dependencies.Auth))
	g.HandleFunc("/api/v1/energy/stats", handleEnergyStats(dependencies.EnergyStats))
	g.HandleFunc("/api/v1/energy/stats/hours", handleEnergyStatsHours(dependencies.EnergyStats))
	g.HandleFunc("/api/v1/energy/stats/chains", handleEnergyChainStats(dependencies.EnergyStats))
	g.HandleFunc("/api/v1/energy/efficiency", handleEnergyEfficiency(dependencies.EnergyStats, learningOnFunc(dependencies.ChainMonitor)))
	g.HandleFunc("/api/v1/history/entities", handleHistoryEntities(reg, store, configs))
	exchange := newHistoryExchange(recordedExchangeSeries(reg, store, configs, resolver))
	if dependencies.HistorySampler != nil {
		dependencies.HistorySampler.Attach(exchange.buffer)
	}
	// Nil-Pruefung am Zeiger: ein nil *Sync im Interface waere nicht nil.
	if dependencies.EnergyStats != nil && dependencies.EnergyStats.Sync != nil {
		exchange.attachStats(dependencies.EnergyStats.Sync)
	}
	if dependencies.LearnHA != nil {
		exchange.attachLearn(dependencies.LearnHA)
	}
	if dependencies.HAHistory != nil {
		dependencies.HAHistory.Attach(exchange)
	}
	exchange.routes(g)
	g.HandleFunc("/api/v1/diagnostics", handleDiagnostics(engine))
	g.HandleFunc("/api/v1/diagnostics/rules", handleDiagnosticRules(engine))
	g.HandleFunc("/api/v1/diagnostics/health", handleDiagnosticHealth(engine))
	g.HandleFunc("/api/v1/health/storage", handleStorageHealth(storageProvider))
	g.HandleFunc("/api/v1/shelly/presets", handleShellyPresets(dependencies.ShellyPresets))
	if dependencies.Auth != nil {
		g.HandleFunc("/api/v1/auth/login", handleAuthLogin(dependencies.Auth))
		g.HandleFunc("/api/v1/auth/guest", handleAuthGuest(dependencies.Auth))
		g.HandleFunc("/api/v1/auth/session", handleAuthSession(dependencies.Auth))
		g.HandleFunc("/api/v1/auth/logout", handleAuthLogout(dependencies.Auth))
		g.HandleFunc("/api/v1/users", handleUsers(dependencies.Auth, dependencies.Companion))
		g.HandleFunc("/api/v1/users/", handleUserSub(dependencies.Auth, dependencies.Companion))
		g.HandleFunc("/api/v1/homeassistant", handleHomeAssistant(dependencies.Auth, dependencies.Companion, dependencies.FeatureSet, dependencies.HASource))
		if dependencies.HASource != nil {
			g.HandleFunc("/api/v1/homeassistant/devices", handleHADevices(dependencies.Auth, dependencies.HASource, configs, store))
			g.HandleFunc("/api/v1/homeassistant/devices/summary", handleHADeviceSummary(dependencies.HASource))
		}
		g.HandleFunc("/api/v1/homeassistant/roles", handleHARoles(dependencies.Auth))
		g.HandleFunc("/api/v1/homeassistant/accounts/", handleHomeAssistantAccount(dependencies.Auth))
		g.HandleFunc("/api/v1/user-sessions", handleUserSessions(dependencies.Auth))
		g.HandleFunc("/api/v1/user-sessions/", handleUserSessions(dependencies.Auth))
		g.HandleFunc("/api/v1/companion/", handleCompanion(dependencies.Auth, dependencies.Companion, dependencies.CompanionFingerprint))
		if dependencies.Onboarding != nil {
			// Der Beispiel-Zustand wird pro Anfrage gelesen, weil er sich ändert.
			exampleState := func() (exists, active bool) {
				note, err := example.LoadNote(dependencies.DataDir)
				exists = err == nil && note != nil
				return exists, example.Active(dependencies.DataDir, store)
			}
			onboardingFeatures := dependencies.FeatureSet.Map()
			var tourTargets map[string]bool
			if dependencies.TourTargets != nil {
				tourTargets = dependencies.TourTargets()
			}
			g.HandleFunc("/api/v1/onboarding", handleOnboarding(dependencies.Auth, dependencies.Onboarding, store, onboardingFeatures, stateDir, tourTargets, exampleState))
			g.HandleFunc("/api/v1/onboarding/", handleOnboarding(dependencies.Auth, dependencies.Onboarding, store, onboardingFeatures, stateDir, tourTargets, exampleState))
		}
	}
	if dependencies.SystemActions != nil {
		g.HandleFunc("/api/v1/system/restart-dashboard", handleSystemAction(dependencies.Auth, dependencies.SystemActions, systemactions.RestartDashboard))
		g.HandleFunc("/api/v1/system/reboot", handleSystemAction(dependencies.Auth, dependencies.SystemActions, systemactions.Reboot))
		g.HandleFunc("/api/v1/system/poweroff", handleSystemAction(dependencies.Auth, dependencies.SystemActions, systemactions.Poweroff))
		g.HandleFunc("/api/v1/system/services/restart", handleServicesRestart(dependencies.Auth, dependencies.SystemActions, dependencies.RestartLedger))
	}
	if dependencies.ServiceLogs != nil {
		g.HandleFunc("/api/v1/system/logs", handleServiceLogs(dependencies.Auth, dependencies.ServiceLogs))
		g.HandleFunc("/api/v1/system/logs/units", handleServiceLogUnits(dependencies.Auth))
	}
	if storageDeps := dependencies.Storage; storageDeps != nil {
		g.HandleFunc("/api/v1/storage/status", storageDeps.handleStatus(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/recheck", storageDeps.handleRecheck(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/drives", storageDeps.handleDrives(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/setup", storageDeps.handleSetup(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/fallback", storageDeps.handleFallback(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/remove", storageDeps.handleRemove(dependencies.Auth))
		g.HandleFunc("/api/v1/storage/replace", storageDeps.handleReplace(dependencies.Auth))
	}
	if backupDeps := dependencies.Backup; backupDeps != nil {
		g.HandleFunc("/api/v1/backup/status", backupDeps.handleStatus(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/settings", backupDeps.handleSettings(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/archives", backupDeps.handleArchives(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/archives/", backupDeps.handleArchive(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/job", backupDeps.handleJob(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/import", backupDeps.handleImport(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/import/unlock", backupDeps.handleImportUnlock(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/import/apply", backupDeps.handleImportApply(dependencies.Auth))
		g.HandleFunc("/api/v1/backup/import/result", backupDeps.handleImportResult(dependencies.Auth))
	}
	if haSwitch := dependencies.HASwitch; haSwitch != nil && haSwitch.Backup != nil {
		g.HandleFunc("/api/v1/homeassistant/switch", haSwitch.handleRoot(dependencies.Auth))
		g.HandleFunc("/api/v1/homeassistant/switch/stay", haSwitch.handleStay(dependencies.Auth))
		g.HandleFunc("/api/v1/homeassistant/switch/check", haSwitch.handleCheck(dependencies.Auth))
		g.HandleFunc("/api/v1/homeassistant/switch/preview", haSwitch.handlePreview(dependencies.Auth))
		g.HandleFunc("/api/v1/homeassistant/switch/back", haSwitch.handleBack(dependencies.Auth))
	}
	if dependencies.AppConfigPath != "" {
		g.HandleFunc("/api/v1/system/config", handleSystemConfig(dependencies.AppConfigPath, dependencies.DataDir, dependencies.Auth, dependencies.ConfigReloader, dependencies.SystemActions, dependencies.ApplyLiveConfig, dependencies.RestartLedger, dependencies.PollFloors))
		g.HandleFunc("/api/v1/system/config/schema", handleSystemConfigSchema())
		g.HandleFunc("/api/v1/system/config/revisions/", handleSystemConfigRevision(dependencies.DataDir, dependencies.Auth))
	}
	g.HandleFunc("/api/v1/system/services/status", handleServicesStatus(dependencies.NodeAgent))
	g.HandleFunc("/api/v1/system/timezone", handleSystemTimezone(dependencies.Auth, dependencies.SystemActions, dependencies.RestartLedger, dependencies.LocaltimePath, dependencies.AppConfigPath))
	if configs != nil {
		g.HandleFunc("/api/v1/configurations", handleConfigurations(configs))
		g.HandleFunc("/api/v1/configurations/", handleConfiguration(configs, dependencies.Auth, dependencies.NodeAgent))
		g.HandleFunc("/api/v1/automations/test", handleAutomationTest(publisher, dependencies.Auth))
		historyDir := dependencies.AutomationHistoryDir
		if historyDir == "" {
			historyDir = configs.Dir()
		}
		g.HandleFunc("/api/v1/automations/history/", handleAutomationHistory(historyDir))
		g.HandleFunc("/api/v1/energy/category-references", handleCategoryReferences(configs))
	}
	if store != nil {
		g.HandleFunc("/api/v1/layout", handleLayout(store))
		g.HandleFunc("/api/v1/layout/", handleLayoutRevision(store))
		g.HandleFunc("/api/v1/settings", handleSettings(store))
		g.HandleFunc("/api/v1/settings/", handleSettingsRevision(store))
		g.HandleFunc("/api/v1/energy/", handleEnergyRevision(store, resolver, dependencies.Auth))
		if deviceMap, err := store.LoadDeviceMap(); err == nil {
			applyRelationOverrides(reg, deviceMap)
			applySubDeviceLabels(resolver, deviceMap)
		}
		g.HandleFunc("/api/v1/device/map", handleDeviceMap(store, dependencies.Auth))
		g.HandleFunc("/api/v1/device/map/", handleDeviceMapSub(store, reg, configs, resolver, dependencies.Auth))
		g.HandleFunc("/api/v1/device/icons", handleDeviceIcons())
		g.HandleFunc("/api/v1/device/prefs", handleDevicePrefs(store))
		g.HandleFunc("/api/v1/device/prefs/", handleDevicePrefsEntry(store, dependencies.Auth))
		g.HandleFunc("/api/v1/mqtt", handleMQTTConfig(store, dependencies.DataDir, dependencies.AppConfigPath, dependencies.MQTTCredentials, dependencies.MQTTBase, dependencies.EnergySensorOptions))
		brokerEnv := mqttBrokerEnv{configPath: dependencies.AppConfigPath, dataDir: dependencies.DataDir, executor: dependencies.SystemActions, ledger: dependencies.RestartLedger, featureSet: dependencies.FeatureSet}
		g.HandleFunc("/api/v1/mqtt/broker", handleMQTTBroker(brokerEnv, dependencies.Auth))
		g.HandleFunc("/api/v1/mqtt/legacy", handleMQTTLegacy(brokerEnv, dependencies.Auth, dependencies.MQTTCredentials))
		g.HandleFunc("/api/v1/mqtt/energy-device", handleMQTTEnergyDevice(store, dependencies.Auth))
		g.HandleFunc("/api/v1/mqtt/node-settings", handleMQTTNodeSettings(store, dependencies.Auth, dependencies.NodeSimulation))
		g.HandleFunc("/api/v1/example/stop", handleExampleStop(dependencies.DataDir, configs, store, dependencies.Auth, dependencies.NodeSimulation))
		g.HandleFunc("/api/v1/mqtt/test", handleMQTTTest(dependencies.AppConfigPath, dependencies.MQTTBase, dependencies.Auth))
		g.HandleFunc("/api/v1/mqtt/status", handleMQTTStatus(dependencies.MQTT))

		bridgeTargetPath := dependencies.BridgeTargetPath
		if bridgeTargetPath == "" {
			bridgeTargetPath = defaultBridgeTargetPath
		}
		bridgeApplyState := newBridgeApplyState()
		g.HandleFunc("/api/v1/mqtt/bridge", handleBridgeConfig(store, dependencies.BridgeCredentials, dependencies.Auth, dependencies.MQTTBridgeWatcher))
		g.HandleFunc("/api/v1/mqtt/bridge/credentials", handleBridgeCredentials(dependencies.BridgeCredentials, dependencies.Auth))
		g.HandleFunc("/api/v1/mqtt/bridge/apply", handleBridgeApply(store, dependencies.BridgeCredentials, dependencies.Auth, dependencies.SystemActions, dependencies.MQTTBridgeWatcher, dependencies.DataDir, bridgeApplyState))
		g.HandleFunc("/api/v1/mqtt/bridge/restart", handleBridgeRestart(dependencies.Auth, dependencies.SystemActions))
		g.HandleFunc("/api/v1/mqtt/bridge/status", handleBridgeStatus(store, dependencies.BridgeCredentials, dependencies.MQTTBridgeWatcher, dependencies.ServiceStatus, bridgeTargetPath, bridgeApplyState))
		g.HandleFunc("/api/v1/mqtt/bridge/", handleBridgeSub(store, dependencies.Auth, dependencies.MQTTBridgeWatcher))
	}
	g.HandleFunc("/api/v1/tiny-tuya/devices", handleTinyTuyaDevices(probe, credentialStore))
	g.HandleFunc("/api/v1/tiny-tuya/status", handleTinyTuyaStatus(probe))
	g.HandleFunc("/api/v1/tiny-tuya/configure", handleTinyTuyaConfigure(configs))
	g.HandleFunc("/api/v1/tiny-tuya/credentials", handleTinyTuyaCredentials(credentialStore))
	if dependencies.Tailscale != nil {
		tailscaleActionState := newTailscaleActionState()
		g.HandleFunc("/api/v1/tailscale/status", handleTailscaleStatus(dependencies.Tailscale, tailscaleActionState))
		g.HandleFunc("/api/v1/tailscale/prereqs", handleTailscalePrereqs(dependencies.Tailscale))
		g.HandleFunc("/api/v1/tailscale/login", handleTailscaleLogin(dependencies.Auth, dependencies.SystemActions, tailscaleActionState))
		g.HandleFunc("/api/v1/tailscale/logout", handleTailscaleLogout(dependencies.Auth, dependencies.SystemActions, tailscaleActionState))
		g.HandleFunc("/api/v1/tailscale/restart", handleTailscaleRestart(dependencies.Auth, dependencies.SystemActions, tailscaleActionState))
	}
	if dependencies.Network != nil {
		g.HandleFunc("/api/v1/network/status", handleNetworkStatus(dependencies.Auth, dependencies.Network))
		g.HandleFunc("/api/v1/network/wifi/scan", handleNetworkScan(dependencies.Auth, dependencies.Network))
		g.HandleFunc("/api/v1/network/wifi/connect", handleNetworkConnect(dependencies.Auth, dependencies.Network))
		g.HandleFunc("/api/v1/network/wifi/forget", handleNetworkForget(dependencies.Auth, dependencies.Network))
		g.HandleFunc("/api/v1/network/settings", handleNetworkSettings(dependencies.Auth, dependencies.Network))
		g.HandleFunc("/api/v1/network/hotspot-secret", handleHotspotSecret(dependencies.Auth, dependencies.Network))
	}
	var setupPending func() bool
	if dependencies.Onboarding != nil {
		setupPending = func() bool { return !dependencies.Onboarding.Load().SetupDone }
	}
	exampleActive := func() bool { return example.Active(dependencies.DataDir, store) }
	var companionPaired func() bool
	if dependencies.Auth != nil {
		companionPaired = func() bool { return dependencies.Auth.CompanionStatus().Paired }
	}
	g.HandleFunc("/", webui.OverviewWithOnboarding(reg, configs, store, dependencies.DeviceFilter, engine, dependencies.Features, setupPending, exampleActive, companionPaired))
	return g.ServeMux()
}

func authMiddleware(manager *auth.Manager, store *settings.Store, adminAuthWarningKey string, localUsers bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if manager == nil || strings.HasPrefix(r.URL.Path, "/static/") || strings.HasPrefix(r.URL.Path, "/i18n/") || strings.HasPrefix(r.URL.Path, "/api/v1/auth/") || strings.HasPrefix(r.URL.Path, companionPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		secureRequest := isSecureRequest(r)
		cookie, err := r.Cookie(sessionCookieName(secureRequest))
		if err == nil {
			if session, ok := manager.Session(cookie.Value); ok && companionSessionAllowed(session, r) {
				trusted := manager.Trusted(session, secureRequest)
				ctx := auth.WithUser(r.Context(), auth.EffectiveUser(session, trusted))
				ctx = auth.WithWithheld(ctx, auth.Withheld(session, trusted))
				ctx = auth.WithTrusted(ctx, trusted)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}
		if r.URL.Path == "/" && r.Method == http.MethodGet {
			webui.Login(!secureRequest, store, adminAuthWarningKey, manager.CompanionStatus().Paired, manager.GuestAccessEnabled(), localUsers).ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		http.Error(w, "Anmeldung erforderlich", http.StatusUnauthorized)
	})
}

func handleAuthLogin(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		var request struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := decodeBody(r, &request); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
			return
		}
		secureRequest := isSecureRequest(r)
		session, err := manager.Login(request.Username, request.Password, secureRequest)
		if errors.Is(err, auth.ErrInvalidCredentials) {
			writeError(w, http.StatusUnauthorized, "invalid_credentials", "Benutzername oder Passwort ist ungültig")
			return
		}
		if errors.Is(err, auth.ErrInsecureLoginNotAllowed) {
			writeErrorKey(w, http.StatusForbidden, "secure_login_required", "error.secure_login_required.account", nil, "Für dieses Konto ist die Anmeldung nur über HTTPS möglich.")
			return
		}
		if errors.Is(err, auth.ErrHomeAssistantUnavailable) {
			writeErrorKey(w, http.StatusServiceUnavailable, "ha_unavailable", "error.ha_unavailable", nil, "Home Assistant ist gerade nicht erreichbar. Lokale Konten funktionieren weiter.")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "login_failed", "Anmeldung konnte nicht gespeichert werden")
			return
		}
		setSessionCookie(w, r, session)
		writeAuthSession(w, session, secureRequest, manager.MinPasswordLength())
	}
}

func handleAuthGuest(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		session, err := manager.ContinueAsGuest()
		if errors.Is(err, auth.ErrGuestAccessDisabled) {
			writeErrorKey(w, http.StatusForbidden, "guest_access_disabled", "error.guest_access_disabled", nil, "Gastzugang ist abgeschaltet")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "guest_login_failed", "Gastzugang konnte nicht angelegt werden")
			return
		}
		setSessionCookie(w, r, session)
		writeAuthSession(w, session, isSecureRequest(r), manager.MinPasswordLength())
	}
}

func handleAuthSession(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
		if err != nil {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		session, ok := manager.Session(cookie.Value)
		if !ok || !companionSessionAllowed(session, r) {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		writeAuthSession(w, session, manager.Trusted(session, isSecureRequest(r)), manager.MinPasswordLength())
	}
}

// companionSessionAllowed reports whether a session may serve this request. A
// companion session counts only on the companion port, elsewhere it is no
// session at all.
func companionSessionAllowed(session auth.Session, r *http.Request) bool {
	return session.Via != auth.ViaCompanion || isCompanionRequest(r)
}

func handleAuthLogout(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		secureRequest := isSecureRequest(r)
		if cookie, err := r.Cookie(sessionCookieName(secureRequest)); err == nil {
			manager.Logout(cookie.Value)
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookieName(secureRequest), Value: "", Path: basepath.CookiePath(r), MaxAge: -1, HttpOnly: true, Secure: secureRequest, SameSite: http.SameSiteLaxMode})
		writeJSON(w, map[string]string{"status": "logged_out"})
	}
}

// requireRoleGate gates a whole mounted sub-handler behind one role, plus a
// valid CSRF token on every state-changing method. It exists for /redeploy/,
// which is a *larger* privilege than any single action -- it triggers a
// root-privileged bootstrap run -- and must therefore never be reachable for a
// guest session, which authMiddleware alone would happily let through (a guest
// has a valid session, just no privilege). GET stays token-free so the screen
// itself and its SSE stream load exactly like every other read-only route.
func requireRoleGate(manager *auth.Manager, role, code, key, message string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if manager == nil {
			writeError(w, http.StatusNotImplemented, "authentication_unavailable", "Anmeldung ist nicht konfiguriert")
			return
		}
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		if !auth.HasRole(user, role) {
			writeErrorKey(w, http.StatusForbidden, code, key, nil, message)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// The mounted screen is the installer's own frontend, which
			// carries its one token in X-Installer-Token rather than in
			// the dashboard's X-CSRF-Token; accept either carrier so the
			// screen can satisfy this gate without a second header.
			token := r.Header.Get("X-CSRF-Token")
			if token == "" {
				token = r.Header.Get("X-Installer-Token")
			}
			cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
			if err != nil || !manager.ValidateCSRF(cookie.Value, token) {
				writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// SessionCSRFToken returns the CSRF token of the session a request carries, or
// "" when there is none. The mounted installer screen sends the token its page
// was rendered with in X-Installer-Token, which requireRoleGate accepts
// as the CSRF carrier; rendering the page with this value is what lets the
// screen's own POSTs (prepare, run, cancel) pass that gate.
func SessionCSRFToken(manager *auth.Manager) func(*http.Request) string {
	return func(r *http.Request) string {
		if manager == nil {
			return ""
		}
		cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
		if err != nil {
			return ""
		}
		session, ok := manager.Session(cookie.Value)
		if !ok {
			return ""
		}
		return session.CSRFToken
	}
}

func handleSystemAction(manager *auth.Manager, executor SystemActionExecutor, action systemactions.Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		if manager == nil {
			writeError(w, http.StatusNotImplemented, "system_actions_unavailable", "Systemaktionen sind nicht konfiguriert")
			return
		}
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		if !auth.HasRole(user, auth.RoleSystemActions) {
			writeError(w, http.StatusForbidden, "system_actions_forbidden", "Für Systemaktionen fehlt die Berechtigung")
			return
		}
		cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
		if err != nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
			writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
			return
		}
		if err := executor.Execute(r.Context(), action); err != nil {
			if errors.Is(err, systemactions.ErrBusy) {
				writeError(w, http.StatusConflict, "system_action_busy", "Eine Systemaktion läuft bereits")
				return
			}
			writeError(w, http.StatusInternalServerError, "system_action_failed", "Systemaktion konnte nicht gestartet werden")
			return
		}
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, map[string]string{"action": string(action), "status": "accepted"})
	}
}

// requireCheckUpdatesRole is the read-only counterpart of the role check in
// handleSystemAction: GET-only, no CSRF, gated behind RoleCheckUpdates
// instead of RoleSystemActions since it only reveals a version comparison,
// never anything that touches the node. install_updates passes too, so an
// installer can see what it is about to install.
func requireCheckUpdatesRole(w http.ResponseWriter, r *http.Request, manager *auth.Manager) bool {
	if manager == nil {
		writeError(w, http.StatusNotImplemented, "check_updates_unavailable", "Anmeldung ist nicht konfiguriert")
		return false
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if !auth.HasRole(user, auth.RoleCheckUpdates) && !auth.HasRole(user, auth.RoleInstallUpdates) {
		writeError(w, http.StatusForbidden, "check_updates_forbidden", "Für die Update-Prüfung fehlt die Berechtigung")
		return false
	}
	return true
}

// handleUpdatesStatus returns the last cached check result, if any, without
// making a GitHub request itself -- cheap enough for the masthead badge to
// call on every page load.
func handleUpdatesStatus(manager *auth.Manager, cache *updatecheck.Cache) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if !requireCheckUpdatesRole(w, r, manager) {
			return
		}
		result, has := cache.Get()
		if !has {
			writeJSON(w, map[string]bool{"checked": false})
			return
		}
		writeJSON(w, result)
	}
}

// handleUpdatesCheck forces a live GitHub check (the "Jetzt prüfen" button),
// and updates the shared cache so the next status read reflects it too.
func handleUpdatesCheck(manager *auth.Manager, checker *updatecheck.Checker, cache *updatecheck.Cache, version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if !requireCheckUpdatesRole(w, r, manager) {
			return
		}
		if checker == nil {
			writeError(w, http.StatusNotImplemented, "updates_check_unavailable", "Update-Prüfung ist nicht konfiguriert")
			return
		}
		result, err := checker.Check(r.Context(), version)
		if err != nil {
			writeError(w, http.StatusBadGateway, "updates_check_failed", "Prüfung auf GitHub fehlgeschlagen")
			return
		}
		cache.Set(result)
		writeJSON(w, result)
	}
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, session auth.Session) {
	maxAge := int(time.Until(session.ExpiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{Name: sessionCookieName(secure), Value: session.CookieValue(), Path: basepath.CookiePath(r), MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
}

func sessionCookieName(secure bool) string {
	if secure {
		return secureSessionCookie
	}
	return guestSessionCookie
}

func isSecureRequest(r *http.Request) bool {
	forwardedProto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return r.TLS != nil || strings.EqualFold(forwardedProto, "https")
}

// requestTrusted reports whether the request may use HTTPS-only actions. The
// authMiddleware stores the answer of Manager.Trusted in the context. Without
// that entry, the request counts as trusted only over HTTPS.
func requestTrusted(r *http.Request) bool {
	if trusted, ok := auth.TrustedFromContext(r.Context()); ok {
		return trusted
	}
	return isSecureRequest(r)
}

// writeAuthSession answers with the permissions that apply to this request:
// roles and flags come from auth.EffectiveUser, so a restricted session or a
// request that is not trusted never reports an HTTPS-only role as granted.
// trusted is the answer of Manager.Trusted, which is HTTPS or a companion
// session with the HTTP opt-in. minPasswordLength is the current minimum for
// new passwords, so the forms can show it.
func writeAuthSession(w http.ResponseWriter, session auth.Session, trusted bool, minPasswordLength int) {
	w.Header().Set("Cache-Control", "no-store")
	user := auth.EffectiveUser(session, trusted)
	withheld := auth.Withheld(session, trusted)
	if withheld == nil {
		withheld = []string{}
	}
	writeJSON(w, map[string]any{
		"username":                user.Username,
		"display_name":            user.DisplayName,
		"trusted":                 trusted,
		"source":                  user.Source,
		"via":                     session.Via,
		"guest":                   user.Guest,
		"roles":                   user.Roles,
		"restricted":              session.Restricted,
		"withheld":                withheld,
		"system_actions":          auth.HasRole(user, auth.RoleSystemActions),
		"delete_device_discovery": auth.HasRole(user, auth.RoleDeleteDeviceDiscovery),
		"edit_setup":              auth.HasRole(user, auth.RoleEditSetup),
		"setup_tiny_tuya":         auth.HasRole(user, auth.RoleSetupTinyTuya),
		"mqtt_config":             auth.HasRole(user, auth.RoleMQTTConfig),
		"automations":             auth.HasRole(user, auth.RoleAutomations),
		"edit_layout":             auth.HasRole(user, auth.RoleEditLayout),
		"view_device_analysis":    auth.HasRole(user, auth.RoleViewDeviceAnalysis),
		"edit_device_appearance":  auth.HasRole(user, auth.RoleEditDeviceAppearance),
		"edit_energy":             auth.HasRole(user, auth.RoleEditEnergy),
		"edit_device_map":         auth.HasRole(user, auth.RoleEditDeviceMap),
		"edit_device_map_view":    auth.HasRole(user, auth.RoleEditDeviceMapView),
		"user_management":         auth.HasRole(user, auth.RoleUserManagement),
		"http_login":              auth.HasRole(user, auth.RoleHTTPLogin),
		"install_updates":         auth.HasRole(user, auth.RoleInstallUpdates),
		"update_settings":         auth.HasRole(user, auth.RoleUpdateSettings),
		"tailscale":               auth.HasRole(user, auth.RoleTailscale),
		"network":                 auth.HasRole(user, auth.RoleNetwork),
		"view_logs":               auth.HasRole(user, auth.RoleViewLogs),
		"password_min_length":     minPasswordLength,
		"csrf_token":              session.CSRFToken,
		"expires_at":              session.ExpiresAt,
	})
}

// entityCommandPendingTimeout is how long a published command waits for a
// live MQTT state confirmation before the registry falls back to "timeout"
// (see registry.Registry.ExpirePendingCommands and P1.3 in the ideenliste).
const entityCommandPendingTimeout = 10 * time.Second

func handleEntityCommand(reg *registry.Registry, publisher CommandPublisher, history *commandHistory, observe func(at time.Time, uniqueID, payload string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/entities/")
		if !strings.HasSuffix(path, "/command") {
			http.NotFound(w, r)
			return
		}
		uniqueID, err := url.PathUnescape(strings.TrimSuffix(path, "/command"))
		if err != nil || uniqueID == "" {
			http.NotFound(w, r)
			return
		}
		if publisher == nil {
			writeError(w, http.StatusServiceUnavailable, "commands_unavailable", "MQTT-Befehle sind nicht verfügbar")
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleOperateDevices, "operate_devices_forbidden", "error.operate_devices_forbidden", "Zum Schalten von Geräten fehlt die Berechtigung.") {
			return
		}
		command, ok := reg.Command(uniqueID)
		if !ok {
			writeError(w, http.StatusNotFound, "command_not_supported", "Entität ist nicht schaltbar")
			return
		}
		var request struct {
			Value   *float64 `json:"value"`
			Payload string   `json:"payload"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&request)
		if decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_command", "Ungültiger Befehlsinhalt")
			return
		}
		if command.Component == "button" {
			// A press carries no state to confirm, so it is published directly
			// and never enters the pending-command flow.
			now := time.Now().UTC()
			pressed := command.PayloadPress
			action := CommandAction{At: now, EntityID: uniqueID, Topic: command.Topic, Payload: pressed, Result: "published"}
			if user, ok := auth.UserFromContext(r.Context()); ok {
				action.User = user.Username
			}
			deviceID := entityDeviceID(reg, uniqueID)
			if err := publisher.Publish(command.Topic, pressed); err != nil {
				action.Result = "error"
				action.Error = err.Error()
				history.add(deviceID, action)
				writeErrorDetail(w, http.StatusBadGateway, "command_publish_failed", err)
				return
			}
			history.add(deviceID, action)
			if observe != nil {
				observe(now, uniqueID, pressed)
			}
			writeJSON(w, map[string]any{
				"entity_id": uniqueID,
				"payload":   pressed,
				"status":    "published",
				"at":        now.Format(time.RFC3339Nano),
			})
			return
		}
		payload := command.PayloadOn
		if command.Component == "number" {
			if request.Value == nil || math.IsNaN(*request.Value) || math.IsInf(*request.Value, 0) {
				writeError(w, http.StatusBadRequest, "invalid_command_value", "Eine gültige Zahl ist erforderlich")
				return
			}
			value := *request.Value
			if command.MinValue != nil && value < *command.MinValue || command.MaxValue != nil && value > *command.MaxValue {
				writeError(w, http.StatusBadRequest, "command_value_out_of_range", "Der Wert liegt außerhalb des erlaubten Bereichs")
				return
			}
			if command.Step != nil && *command.Step > 0 {
				base := 0.0
				if command.MinValue != nil {
					base = *command.MinValue
				}
				steps := (value - base) / *command.Step
				if math.Abs(steps-math.Round(steps)) > 1e-9 {
					writeError(w, http.StatusBadRequest, "invalid_command_step", "Der Wert entspricht nicht der erlaubten Schrittweite")
					return
				}
			}
			payload = strconv.FormatFloat(value, 'f', -1, 64)
		} else if command.Component == "select" {
			if !slices.Contains(command.Options, request.Payload) {
				writeErrorKey(w, http.StatusBadRequest, "invalid_command_option", "error.invalid_command_option", nil, "Diese Option kennt das Gerät nicht")
				return
			}
			payload = request.Payload
		} else if command.Component == "text" {
			if !utf8.ValidString(request.Payload) {
				writeErrorKey(w, http.StatusBadRequest, "invalid_command_payload", "error.command_text_pattern", nil, "Der Text enthält Zeichen, die das Gerät nicht annimmt")
				return
			}
			length := float64(utf8.RuneCountInString(request.Payload))
			minLength, maxLength := 0.0, 255.0
			if command.MinValue != nil {
				minLength = *command.MinValue
			}
			if command.MaxValue != nil {
				maxLength = *command.MaxValue
			}
			if length < minLength || length > maxLength {
				writeErrorKey(w, http.StatusBadRequest, "command_text_length", "error.command_text_length", nil, "Der Text hat nicht die erlaubte Länge")
				return
			}
			// A pattern RE2 cannot compile is not enforced, only the length is.
			if re, err := regexp.Compile(command.Pattern); command.Pattern != "" && err == nil && !re.MatchString(request.Payload) {
				writeErrorKey(w, http.StatusBadRequest, "command_text_pattern", "error.command_text_pattern", nil, "Der Text enthält Zeichen, die das Gerät nicht annimmt")
				return
			}
			payload = request.Payload
		} else if request.Payload != "" {
			if request.Payload != command.PayloadOn && request.Payload != command.PayloadOff {
				writeError(w, http.StatusBadRequest, "invalid_command_payload", "Ungültiger Schaltwert")
				return
			}
			payload = request.Payload
		} else if command.HasValue && command.Value == command.PayloadOn {
			payload = command.PayloadOff
		}
		if command.Component == "number" || command.Component == "select" || command.Component == "text" {
			rendered, ok := registry.RenderCommandPayload(command.CommandTemplate, payload)
			if !ok {
				writeErrorKey(w, http.StatusBadRequest, "command_template_unsupported", "error.command_template_unsupported", nil, "Diese Befehlsvorlage wird nicht unterstützt")
				return
			}
			payload = rendered
		}
		now := time.Now().UTC()
		ok, conflict := reg.BeginPendingCommand(uniqueID, payload, now, entityCommandPendingTimeout)
		if !ok {
			if conflict {
				writeError(w, http.StatusConflict, "command_pending", "Für diese Entität läuft bereits ein Schreibvorgang")
				return
			}
			writeError(w, http.StatusNotFound, "command_not_supported", "Entität ist nicht schaltbar")
			return
		}
		deviceID := entityDeviceID(reg, uniqueID)
		action := CommandAction{At: now, EntityID: uniqueID, Topic: command.Topic, Payload: payload, Result: "published"}
		if user, ok := auth.UserFromContext(r.Context()); ok {
			action.User = user.Username
		}
		if err := publisher.Publish(command.Topic, payload); err != nil {
			reg.CancelPendingCommand(uniqueID)
			action.Result = "error"
			action.Error = err.Error()
			history.add(deviceID, action)
			writeErrorDetail(w, http.StatusBadGateway, "command_publish_failed", err)
			return
		}
		history.add(deviceID, action)
		if observe != nil {
			observe(now, uniqueID, payload)
		}
		writeJSON(w, map[string]any{
			"entity_id":        uniqueID,
			"payload":          payload,
			"status":           "pending",
			"pending_deadline": now.Add(entityCommandPendingTimeout).Format(time.RFC3339Nano),
		})
	}
}

func entityDeviceID(reg *registry.Registry, uniqueID string) string {
	deviceID, _ := reg.DeviceIDForUnique(uniqueID)
	return deviceID
}

func handleEnergy(reg *registry.Registry, resolver *energy.Resolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		snapshot := energy.Aggregate(reg.Snapshot(), resolver, time.Now().UTC())
		writeJSON(w, snapshot.WithInterpretation(resolver.Interpretation()))
	}
}

func handleEnergyRoles(store *settings.Store, resolver *energy.Resolver, manager *auth.Manager, reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeError(w, http.StatusNotImplemented, "energy_roles_unavailable", "Energie-Rollen sind ohne Datenverzeichnis nicht verfügbar")
			return
		}
		switch r.Method {
		case http.MethodGet:
			value, err := store.LoadEnergy()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "energy_roles_invalid", err)
				return
			}
			writeJSON(w, value)
		case http.MethodPut:
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			defer r.Body.Close()
			// Decoding into the stored config (not a zero value) means a body
			// that omits "interpretation" entirely keeps the saved
			// interpretation instead of resetting it - see
			// docs/developing/api.md. Assignments is
			// reset to nil first so the map is fully replaced rather than
			// merged, preserving the pre-existing full-replace semantics for
			// role assignments. Categories and groups are replaced only when
			// the body sends them, so an older client keeps them.
			value, err := store.LoadEnergy()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "energy_roles_invalid", err)
				return
			}
			raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			var keys map[string]json.RawMessage
			if err := json.Unmarshal(raw, &keys); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			previousGroups := mapKeysOf(value.Groups)
			value.Assignments = nil
			if _, ok := keys["groups"]; ok {
				value.Groups = nil
			}
			if _, ok := keys["categories"]; ok {
				value.Categories = nil
			}
			// Hidden is replaced only when the body sends it, so the energy
			// page can save roles without touching the hidden set.
			if _, ok := keys["hidden"]; ok {
				value.Hidden = nil
			}
			// Chains and role_needed are written only by their own endpoints:
			// a chain moves roles with its points, which a plain roles write
			// cannot do. Keep the saved ones.
			// Cleared first: Unmarshal would merge a body's map into the saved one.
			chains, needed := value.Chains, value.RoleNeeded
			value.Chains, value.RoleNeeded = nil, nil
			if err := json.Unmarshal(raw, &value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			value.Chains, value.RoleNeeded = chains, needed
			// A reference point of a chain does not count, so it keeps no
			// role: the empty override stays, the aggregate never sees it.
			for point := range value.Model().ReferencePoints() {
				if assignment, ok := value.Assignments[point]; ok {
					assignment.Role = ""
					value.Assignments[point] = assignment
				}
			}
			if err := checkEnergyModel(reg, value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			if err := store.SaveEnergy(value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			pruneGroupRelations(store, reg, missingFrom(previousGroups, value.Groups))
			applyEnergyConfig(resolver, value)
			writeJSON(w, value)
		case http.MethodPatch:
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			defer r.Body.Close()
			var patch struct {
				Assignments map[string]*energy.Assignment `json:"assignments"`
				Categories  map[string]*energy.Category   `json:"categories"`
				Groups      map[string]*energy.Group      `json:"groups"`
				// true hides an ID, false or null shows it again.
				Hidden map[string]bool `json:"hidden"`
				// false dismisses an entry of role_needed, true is ignored.
				RoleNeeded map[string]bool `json:"role_needed"`
			}
			decoder := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&patch); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			removedGroups := []string{}
			value, err := store.PatchEnergy(func(current *settings.EnergyConfig) error {
				for id, assignment := range patch.Assignments {
					if assignment == nil {
						delete(current.Assignments, id)
						continue
					}
					current.Assignments[id] = *assignment
				}
				if current.Categories == nil {
					current.Categories = map[string]energy.Category{}
				}
				if current.Groups == nil {
					current.Groups = map[string]energy.Group{}
				}
				for id, hidden := range patch.Hidden {
					if hidden {
						current.Hidden = append(current.Hidden, id)
						continue
					}
					current.Hidden = slices.DeleteFunc(current.Hidden, func(other string) bool { return other == id })
				}
				for id, category := range patch.Categories {
					if category != nil {
						current.Categories[id] = *category
						continue
					}
					if users := categoryUsers(*current, id); len(users) > 0 {
						return uierror.New("error.energy_roles_rejected.category_in_use",
							fmt.Sprintf("energy: category %q is still used by %s", id, strings.Join(users, ", ")),
							map[string]any{"category": current.Categories[id].Label, "users": strings.Join(users, ", ")})
					}
					delete(current.Categories, id)
				}
				for id, group := range patch.Groups {
					if group != nil {
						current.Groups[id] = *group
						continue
					}
					delete(current.Groups, id)
					removedGroups = append(removedGroups, id)
					for otherID, other := range current.Groups {
						other.Members.Groups = slices.DeleteFunc(other.Members.Groups, func(child string) bool { return child == id })
						current.Groups[otherID] = other
					}
				}
				for id, needed := range patch.RoleNeeded {
					if !needed {
						current.RoleNeeded = slices.DeleteFunc(current.RoleNeeded, func(other string) bool { return other == id })
					}
				}
				return checkEnergyModel(reg, *current)
			})
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_roles_rejected", err)
				return
			}
			pruneGroupRelations(store, reg, removedGroups)
			applyEnergyConfig(resolver, value)
			writeJSON(w, value)
		default:
			methodNotAllowed(w)
		}
	}
}

func handleEnergyInterpretation(store *settings.Store, resolver *energy.Resolver, manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeError(w, http.StatusNotImplemented, "energy_interpretation_unavailable", "Energie-Interpretation ist ohne Datenverzeichnis nicht verfügbar")
			return
		}
		switch r.Method {
		case http.MethodGet:
			value, err := store.LoadEnergy()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "energy_interpretation_invalid", err)
				return
			}
			writeJSON(w, value.Interpretation)
		case http.MethodPut:
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			current, err := store.LoadEnergy()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "energy_interpretation_invalid", err)
				return
			}
			var interpretation energy.Interpretation
			if err := decodeBody(r, &interpretation); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_interpretation_rejected", err)
				return
			}
			current.Interpretation = interpretation
			if err := store.SaveEnergy(current); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_interpretation_rejected", err)
				return
			}
			resolver.SetInterpretation(current.Interpretation)
			writeJSON(w, current.Interpretation)
		default:
			methodNotAllowed(w)
		}
	}
}

func handleDiagnostics(engine *diagnostics.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, engine.Evaluate(time.Now()))
	}
}

func handleDiagnosticRules(engine *diagnostics.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, engine.RuleIDs())
	}
}

func handleDiagnosticHealth(engine *diagnostics.Engine) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, engine.Health(time.Now().UTC()))
	}
}

func handleStorageHealth(provider storagehealth.Provider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if provider == nil {
			writeError(w, http.StatusServiceUnavailable, "storage_health_unavailable", "Speichermedium-Diagnose ist nicht verfügbar")
			return
		}
		report, err := provider.Check(r.Context())
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "storage_health_failed", err)
			return
		}
		writeJSON(w, report)
	}
}

// handleShellyPresets serves the read-only shelly_presets.json document used
// by the configuration UI's shelly_devices editor. It never writes device
// JSON and never triggers a bridge reload; saving merged devices still goes
// through PUT /api/v1/configurations/shelly_devices.
func handleShellyPresets(store *shellypresets.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if store == nil {
			writeError(w, http.StatusServiceUnavailable, "shelly_presets_unavailable", "Shelly-Presets sind nicht verfügbar")
			return
		}
		presets, err := store.List()
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "shelly_presets_failed", err)
			return
		}
		writeJSON(w, presets)
	}
}

type healthResponse struct {
	Status string `json:"status"`
	// Level ist der schlimmste Befund: "ok", "warn" oder "bad".
	Level string `json:"level"`
	// Issues listet die Befunde, schlimme zuerst. Immer ein Array.
	Issues       []healthIssue       `json:"issues"`
	RuntimeCache runtimecache.Status `json:"runtime_cache"`
	Version      string              `json:"version"`
	// Form nennt die Installationsform: pi, addon oder compose.
	Form          string             `json:"form"`
	UptimeSeconds *int64             `json:"uptime_seconds,omitempty"`
	MQTT          *mqttclient.Status `json:"mqtt,omitempty"`
	Storage       map[string]any     `json:"storage"`
	// Features nennt Faehigkeiten, die ueber den Grundbetrieb hinausgehen,
	// mit ihrer Protokollversion. Der Verlauf-Austausch hat daneben eine
	// eigene, ausfuehrliche Ankuendigung unter /api/v1/history/exchange -
	// diese Zeile macht ihn nur dort sichtbar, wo der Betriebszustand
	// ohnehin abgefragt wird.
	Features map[string]int `json:"features"`

	// Node traegt den Pi-Knoten-Zustand (Systemtelemetrie plus je-Dienst
	// Bridge-Liveness), sofern ein nodeagent verdrahtet ist.
	Node *nodeStatus `json:"node,omitempty"`
}

type nodeStatus struct {
	Telemetry *nodeagent.Telemetry        `json:"telemetry,omitempty"`
	Services  []nodeagent.ServiceLiveness `json:"services"`
}

// nodeAgent is threaded through for Task 6/7 (healthResponse.Node).
func handleHealth(cache runtimecache.StatusProvider, storageProvider storagehealth.Provider, mqttStatus mqttclient.StatusProvider, nodeAgent *nodeagent.Agent, installed func(string) bool, startedAt time.Time, version string, form features.Form, now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		status := runtimecache.Status{}
		if cache != nil {
			status = cache.Status()
		}
		currentTime := now()
		if version == "" {
			version = "dev"
		}
		response := healthResponse{
			RuntimeCache: status,
			Version:      version,
			Form:         string(form),
		}
		issueInput := healthIssueInput{Cache: status, Installed: installed}
		if !startedAt.IsZero() {
			uptime := currentTime.Sub(startedAt)
			if uptime < 0 {
				uptime = 0
			}
			uptimeSeconds := int64(uptime / time.Second)
			response.UptimeSeconds = &uptimeSeconds
			issueInput.Uptime = uptime
		}
		if mqttStatus != nil {
			mqtt := mqttStatus.Status()
			response.MQTT = &mqtt
			issueInput.MQTT = &mqtt
		}
		storage := map[string]any{"available": false, "reason": "Speichermedium-Diagnose ist nicht verfügbar"}
		if storageProvider != nil {
			report, err := storageProvider.Check(r.Context())
			if err != nil {
				storage["reason"] = err.Error()
			} else {
				storage = map[string]any{
					"available":  report.Available,
					"medium":     report.Medium,
					"mode":       report.Mode,
					"confidence": report.Confidence,
					"reason":     report.Reason,
				}
				if report.Estimate != nil {
					storage["remaining_label"] = report.Estimate.RemainingLabel
					storage["remaining_key"] = report.Estimate.RemainingKey
					storage["remaining_params"] = report.Estimate.RemainingParams
				}
				if report.LifeTimeA != nil {
					storage["life_time_key"] = report.LifeTimeA.LabelKey
					storage["life_time_params"] = report.LifeTimeA.LabelParams
				}
				issueInput.Storage = &report
			}
		}
		response.Storage = storage
		response.Features = map[string]int{"history_exchange": exchangeProtocolVersion}
		if nodeAgent != nil {
			ns := &nodeStatus{Services: nodeAgent.ServiceLiveness(currentTime)}
			if tel, ok := nodeAgent.Telemetry(); ok {
				ns.Telemetry = &tel
			}
			response.Node = ns
			issueInput.Telemetry = ns.Telemetry
			issueInput.Services = ns.Services
			issueInput.Window = nodeAgent.ServiceWindow
		}
		response.Issues = collectHealthIssues(issueInput)
		response.Level = healthLevelOf(response.Issues)
		response.Status = "ok"
		if len(response.Issues) > 0 {
			response.Status = "degraded"
		}
		writeJSON(w, response)
	}
}

func handleRuntimeCache(cache runtimecache.StatusProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if cache == nil {
			writeError(w, http.StatusServiceUnavailable, "runtime_cache_unavailable", "Runtime-Cache ist nicht verfügbar")
			return
		}
		writeJSON(w, cache.Status())
	}
}

// handleDevices returns every device the registry currently knows about,
// with all of their entities' live state (source: "live" once Phase 3 adds
// the source field to the response - Phase 1 always serves the in-memory
// registry, so there is no cache/history fallback yet).
func handleDevices(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		// Version vor dem Snapshot lesen: der Inhalt ist dann nie neuer als sein
		// ETag, eine Aenderung dazwischen erzeugt hoechstens einen unnoetigen Abruf.
		version := reg.Version()
		snapshot := reg.Snapshot()
		if canViewDeviceAnalysis(r) {
			writeVersionedJSON(w, r, version, snapshot)
			return
		}
		for i := range snapshot {
			snapshot[i] = stripDeviceAnalysis(snapshot[i])
		}
		// Gefilterte und volle Antwort teilen dieselbe Registry-Version, deshalb
		// braucht die gefilterte Sicht einen eigenen ETag.
		writeVersionedJSONVariant(w, r, version, "no-analysis", snapshot)
	}
}

// liveUpdateInterval reads the SSE polling interval from the (cached, see
// settings.Store.LoadLayout for the same pattern) settings store. Calling
// this from inside the SSE loop keeps a changed setting effective without
// requiring clients to reconnect.
func liveUpdateInterval(store *settings.Store) time.Duration {
	seconds := settings.Default().LiveUpdateIntervalSeconds
	if store != nil {
		if value, err := store.LoadSettings(); err == nil && value.LiveUpdateIntervalSeconds > 0 {
			seconds = value.LiveUpdateIntervalSeconds
		}
	}
	return time.Duration(seconds) * time.Second
}

func handleDiscovery(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, map[string]any{
			"devices":          reg.Snapshot(),
			"discovery_errors": reg.DiscoveryErrors(),
			"duplicate_ids":    reg.DuplicateUniqueIDs(),
		})
	}
}

// handleDiscoverySummary liefert die vier Zahlen, die das Diagnose-Panel aus
// /api/v1/discovery tatsaechlich benutzt: Geraete- und Entitaetenzahl,
// Parserfehler und doppelte unique_ids. Die Vollansicht kostet am Live-System
// 448 KB pro Panel-Oeffnung, von denen alles ausser diesen vier Dingen
// deserialisiert und weggeworfen wird. /api/v1/discovery bleibt daneben
// unveraendert - externe Nutzer und die Discovery-Löschvorschau im Modal brauchen es weiter.
//
// writeVersionedJSON statt writeJSON, damit die ETag-/304-Logik unveraendert
// mitkommt.
func handleDiscoverySummary(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		devices, entities := reg.Counts()
		writeVersionedJSON(w, r, reg.Version(), map[string]any{
			"device_count":     devices,
			"entity_count":     entities,
			"discovery_errors": reg.DiscoveryErrors(),
			"duplicate_ids":    reg.DuplicateUniqueIDs(),
		})
	}
}

func handleTopics(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeJSON(w, reg.Topics())
	}
}

// handleTopicSamples serves the last payload seen per topic. The configuration
// form uses it to suggest JSON keys for foreign topics instead of making the
// user guess them.
func handleTopicSamples(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		if topics := r.URL.Query()["topic"]; len(topics) > 0 {
			writeJSON(w, reg.TopicSamplesFor(topics))
			return
		}
		writeJSON(w, reg.TopicSamples())
	}
}

// handleAutomationNotification serves the last {at, message} document from the
// automation service's last_event topic, already parsed. notifications.js polls
// this instead of the full single-device route: the device route only exposes
// last_message, the slot an availability heartbeat shares with the state
// payload and can overwrite (see registry lastStateMessage vs lastMessage),
// which left the browser JSON.parse failing until the next real event. A 404
// means this instance runs no automation service - notifications.js treats that
// as a permanent, silent state. A 204 means the service is known but has not
// published an event yet.
func handleAutomationNotification(reg *registry.Registry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		device, ok := reg.Get("automation")
		if !ok {
			writeErrorKey(w, http.StatusNotFound, "automation_not_found", "error.automation_not_found.no_service", nil, "Kein Automations-Dienst auf dieser Instanz")
			return
		}
		var stateTopic string
		for _, entity := range device.Entities {
			if entity.ObjectID == "last_event" {
				stateTopic = entity.StateTopic
				break
			}
		}
		if stateTopic == "" {
			writeErrorKey(w, http.StatusNotFound, "automation_not_found", "error.automation_not_found.no_last_event_topic", nil, "Automations-Dienst ohne last_event-Topic")
			return
		}
		samples := reg.TopicSamplesFor([]string{stateTopic})
		if len(samples) == 0 || samples[0].Payload == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var document struct {
			At      json.Number `json:"at"`
			Message string      `json:"message"`
		}
		// A payload that is not the expected {at, message} document - e.g. an
		// availability word that reached this topic - is nothing the client can
		// turn into a toast, so it reads the same as "no event yet".
		if err := json.Unmarshal([]byte(samples[0].Payload), &document); err != nil || document.Message == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeJSON(w, document)
	}
}

// handleAutomationDocument serves one of the automation service's JSON
// documents (state, history) in full. The automations page used to read them
// from the device route's last_message, which is cut at 4096 bytes and shared
// with the availability topic: a few rules exceeded the cap, the browser could
// not parse the truncated document and kept a stale view. The history route
// also covers settings.history_persist=false, unlike
// /api/v1/automations/history/<id>, which reads the persisted file. A 204
// means no usable document yet, so the client keeps whatever it last showed.
// requiredKey names a key whose value must be a JSON object ("rules" for state
// and history); "" accepts any JSON object, as the flat test_result document needs.
func handleAutomationDocument(reg *registry.Registry, objectID, requiredKey, missingTopicKey, missingTopicMessage string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		device, ok := reg.Get("automation")
		if !ok {
			writeErrorKey(w, http.StatusNotFound, "automation_not_found", "error.automation_not_found.no_service", nil, "Kein Automations-Dienst auf dieser Instanz")
			return
		}
		var stateTopic string
		for _, entity := range device.Entities {
			if entity.ObjectID == objectID {
				stateTopic = entity.StateTopic
				break
			}
		}
		if stateTopic == "" {
			writeErrorKey(w, http.StatusNotFound, "automation_not_found", missingTopicKey, nil, missingTopicMessage)
			return
		}
		payload, ok := reg.StatePayload(stateTopic)
		if !ok || payload == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var document map[string]json.RawMessage
		if err := json.Unmarshal([]byte(payload), &document); err != nil || document == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if requiredKey != "" {
			var required map[string]json.RawMessage
			if err := json.Unmarshal(document[requiredKey], &required); err != nil || required == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(payload))
	}
}

// handleDevice returns a single device by ID (device.identifiers[0], or the
// discovery topic's device_id segment as fallback - see
// docs/_internal/mqtt-topics-und-discovery-format.md).
func handleIgnoredDevices(store *devicefilter.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if store == nil {
			writeJSON(w, []devicefilter.Summary{})
			return
		}
		writeJSON(w, store.Summaries())
	}
}

func handleDevice(reg *registry.Registry, engine *diagnostics.Engine, store *settings.Store, reloader DeviceReloader, now func() time.Time, history *commandHistory, configs *config.Manager, authManager *auth.Manager, filter *devicefilter.Store, actions DeviceActioner, featureSet features.Set) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/devices/"), "/")
		id, tail := splitDevicePath(path)
		if id == "" {
			writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.device", nil, "Gerät wurde nicht gefunden")
			return
		}
		parts := append([]string{id}, tail...)
		if len(parts) > 3 {
			writeError(w, http.StatusNotFound, "route_not_found", "Route wurde nicht gefunden")
			return
		}
		if len(parts) == 2 && parts[1] == "diagnostics" {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			if _, ok := reg.Get(id); !ok {
				writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.device", nil, "Gerät wurde nicht gefunden")
				return
			}
			writeJSON(w, engine.Device(id, now()))
			return
		}
		if len(parts) == 2 && parts[1] == "ignore" {
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
				return
			}
			if !requireDeviceMutation(w, r, authManager, true, true) {
				return
			}
			if _, ok := reg.Get(id); !ok {
				writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.device", nil, "Gerät wurde nicht gefunden")
				return
			}
			if actions == nil {
				writeError(w, http.StatusServiceUnavailable, "device_actions_unavailable", "Geräteaktionen sind nicht verfügbar")
				return
			}
			if err := actions.IgnoreDevice(id); err != nil {
				writeErrorDetail(w, http.StatusBadGateway, "device_ignore_failed", err)
				return
			}
			writeJSON(w, map[string]any{"device_id": id, "status": "ignored"})
			return
		}
		if len(parts) == 2 && parts[1] == "unignore" {
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
				return
			}
			if !requireDeviceMutation(w, r, authManager, true, true) {
				return
			}
			if filter == nil || !filter.IsIgnored(id) {
				writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.ignored", nil, "Ignoriertes Gerät wurde nicht gefunden")
				return
			}
			if actions == nil {
				writeError(w, http.StatusServiceUnavailable, "device_actions_unavailable", "Geräteaktionen sind nicht verfügbar")
				return
			}
			if err := actions.UnignoreDevice(id); err != nil {
				writeErrorDetail(w, http.StatusBadGateway, "device_unignore_failed", err)
				return
			}
			writeJSON(w, map[string]any{"device_id": id, "status": "active_reload_requested"})
			return
		}
		if len(parts) == 3 && parts[1] == "discovery-delete" && parts[2] == "preview" {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			if !featureSet.Has(features.DiscoveryDelete) {
				featureMissing(w, r)
				return
			}
			if !requireDeviceMutation(w, r, authManager, true, false) {
				return
			}
			response, err := deviceDiscoveryPreview(reg, configs, filter, id)
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "device_not_found", err)
				return
			}
			writeJSON(w, response)
			return
		}
		if len(parts) == 2 && parts[1] == "discovery-delete" {
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			if !featureSet.Has(features.DiscoveryDelete) {
				featureMissing(w, r)
				return
			}
			if !requireDeviceMutation(w, r, authManager, true, true) {
				return
			}
			var request struct {
				Confirm bool `json:"confirm"`
			}
			if err := decodeBody(r, &request); err != nil || !request.Confirm {
				writeError(w, http.StatusBadRequest, "confirmation_required", "Das ausdrückliche Löschen muss bestätigt werden")
				return
			}
			if _, err := deviceDiscoveryPreview(reg, configs, filter, id); err != nil {
				writeErrorDetail(w, http.StatusNotFound, "device_not_found", err)
				return
			}
			if actions == nil {
				writeError(w, http.StatusServiceUnavailable, "device_actions_unavailable", "Geräteaktionen sind nicht verfügbar")
				return
			}
			if err := actions.DeleteDeviceDiscovery(id); err != nil {
				writeErrorDetail(w, http.StatusBadGateway, "discovery_delete_failed", err)
				return
			}
			writeJSON(w, map[string]any{"device_id": id, "status": "discovery_deleted"})
			return
		}
		if len(parts) == 2 && parts[1] == "activity" {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
				return
			}
			dev, ok := reg.Get(id)
			if !ok {
				writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.device", nil, "Gerät wurde nicht gefunden")
				return
			}
			writeJSON(w, map[string]any{"entries": buildActivity(dev, history.forDevice(id))})
			return
		}
		if len(parts) == 2 && parts[1] == "reload" {
			if r.Method != http.MethodPost {
				methodNotAllowed(w, http.MethodPost)
				return
			}
			if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
				return
			}
			// Reload always resets and rebuilds the entire registry (scope:
			// all_devices), so it must not require the requested device to
			// already be present — that is precisely the state a reload is
			// meant to recover from. Gating on reg.Get(id) here would make
			// the button permanently unable to repair an empty registry.
			if reloader == nil {
				writeError(w, http.StatusServiceUnavailable, "reload_unavailable", "MQTT-Registry-Reload ist nicht verfügbar")
				return
			}
			if err := reloader.Reload(); err != nil {
				writeErrorDetail(w, http.StatusBadGateway, "reload_failed", err)
				return
			}
			writeJSON(w, map[string]any{"device_id": id, "mode": "registry", "scope": "all_devices", "reloaded_at": now()})
			return
		}
		if len(parts) != 1 || r.Method != http.MethodGet {
			if len(parts) == 1 {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			writeError(w, http.StatusNotFound, "route_not_found", "Route wurde nicht gefunden")
			return
		}
		dev, ok := reg.Get(id)
		if !ok {
			writeErrorKey(w, http.StatusNotFound, "device_not_found", "error.device_not_found.device", nil, "Gerät wurde nicht gefunden")
			return
		}
		// Damit das Modal Icon, Favoriten und den Pin-Schalter kennt, ohne
		// eine zweite Anfrage zu stellen. Auch ohne lesbare Praeferenzen
		// laufen: das vorgeschlagene Icon haengt nur am Geraet selbst.
		var prefs map[string]settings.DevicePrefsEntry
		if store != nil {
			if loaded, err := store.DevicePrefsByID(); err == nil {
				prefs = loaded
			}
		}
		stamped := []registry.DeviceView{dev}
		webui.ApplyDevicePrefs(stamped, prefs)
		dev = stamped[0]
		// Vor dem Entfernen der Analyse-Daten berechnet: die Kartenzeilen
		// gehoeren zur Kartenansicht und duerfen nicht vom Analyse-Recht abhaengen.
		cardRefs := webui.CardRefs(dev)
		warnings := engine.Device(id, now())
		commandActions := history.forDevice(id)
		if !canViewDeviceAnalysis(r) {
			dev = stripDeviceAnalysis(dev)
			warnings = operationalWarnings(warnings)
			commandActions = []CommandAction{}
		}
		writeJSON(w, deviceDetailResponse{DeviceView: dev, Warnings: warnings, CommandActions: commandActions, CardRefs: cardRefs})
	}
}

// requireDeviceAppearanceMutation gates writes of device preferences (icon,
// favourites, pin flag). Deliberately stricter than the plain /api/v1/layout
// PUT (which predates the auth manager): an instance running without
// authentication keeps working unchanged, but as soon as there are sessions,
// the caller needs edit_device_appearance plus a valid CSRF token - device
// preferences are visible to everyone who opens this dashboard, not a private
// per-browser setting.
func requireDeviceAppearanceMutation(w http.ResponseWriter, r *http.Request, manager *auth.Manager) bool {
	if manager == nil {
		return true
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if !auth.HasRole(user, auth.RoleEditDeviceAppearance) {
		writeError(w, http.StatusForbidden, "device_prefs_forbidden", "Für das Ändern der Darstellung fehlt die Berechtigung")
		return false
	}
	cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
	if err != nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
		writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
		return false
	}
	return true
}

// requireEnergyMutation gates every write of energy.json (roles,
// interpretation, groups, categories, restore). Same shape as
// requireDeviceAppearanceMutation: without an auth manager everything passes,
// otherwise the caller needs edit_energy plus a valid CSRF token.
func requireEnergyMutation(w http.ResponseWriter, r *http.Request, manager *auth.Manager) bool {
	if manager == nil {
		return true
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if !auth.HasRole(user, auth.RoleEditEnergy) {
		writeError(w, http.StatusForbidden, "energy_forbidden", "Für das Ändern der Energie-Konfiguration fehlt die Berechtigung")
		return false
	}
	cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
	if err != nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
		writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
		return false
	}
	return true
}

// requireDeviceMapMutation splits the device map writes into the map
// structure (positions, relations, switches, devices) and the default view.
// A write that changes the structure needs edit_device_map, one that changes
// the view needs edit_device_map_view. Without an auth manager everything
// passes, otherwise the caller needs a valid CSRF token as well.
func requireDeviceMapMutation(w http.ResponseWriter, r *http.Request, manager *auth.Manager, structure, view bool) bool {
	if manager == nil {
		return true
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if structure && !auth.HasRole(user, auth.RoleEditDeviceMap) {
		writeError(w, http.StatusForbidden, "device_map_forbidden", "Für das Ändern von Positionen und Verbindungen der Device Map fehlt die Berechtigung")
		return false
	}
	if view && !auth.HasRole(user, auth.RoleEditDeviceMapView) {
		writeError(w, http.StatusForbidden, "device_map_view_forbidden", "Für das Speichern der Standardansicht fehlt die Berechtigung")
		return false
	}
	cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
	if err != nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
		writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
		return false
	}
	return true
}

// applyEnergyConfig hands a saved energy.json to the shared resolver. Every
// write path calls it, restore included, so the live snapshot never lags
// behind the file.
func applyEnergyConfig(resolver *energy.Resolver, value settings.EnergyConfig) {
	resolver.SetOverrides(value.Assignments)
	resolver.SetModel(value.Model())
	resolver.SetInterpretation(value.Interpretation)
}

// checkEnergyModel runs the checks that need more than energy.json: member
// roles and switch roles against the registry and category icons against the
// catalogue.
func checkEnergyModel(reg *registry.Registry, value settings.EnergyConfig) error {
	known := map[string]bool{}
	for _, icon := range webui.DeviceIconCatalogue() {
		known[icon.Name] = true
	}
	for _, id := range mapKeysOf(value.Categories) {
		category := value.Categories[id]
		if !known[deviceiconname.Canonical(category.Icon)] {
			return uierror.New("error.energy_roles_rejected.category_icon_unknown",
				fmt.Sprintf("energy: category %q has unknown icon %q", id, category.Icon), map[string]any{"category": category.Label})
		}
	}
	devices := reg.Snapshot()
	if err := energy.ValidateMemberRoles(devices, value.Assignments, value.Model()); err != nil {
		return err
	}
	return energy.ValidateSwitchRoles(devices, value.Assignments)
}

// pruneGroupRelations drops the feed relations of deleted groups from
// device-map.json, so no edge points at a node that no longer exists.
func pruneGroupRelations(store *settings.Store, reg *registry.Registry, removed []string) {
	if len(removed) == 0 {
		return
	}
	deviceMapWriteMu.Lock()
	defer deviceMapWriteMu.Unlock()
	deviceMap, err := store.LoadDeviceMap()
	if err != nil {
		return
	}
	gone := map[string]bool{}
	for _, id := range removed {
		gone["group:"+id] = true
	}
	kept := []settings.RelationOverride{}
	for _, edge := range deviceMap.Edges {
		if !gone[edge.ChildID] && !gone[edge.ParentID] {
			kept = append(kept, edge)
		}
	}
	if len(kept) == len(deviceMap.Edges) {
		return
	}
	deviceMap.Edges = kept
	if err := store.SaveDeviceMap(deviceMap); err == nil {
		applyRelationOverrides(reg, deviceMap)
	}
}

// categoryUsers names what still refers to a category: entity ids with the
// role and labels of groups that use it as their role.
func categoryUsers(value settings.EnergyConfig, id string) []string {
	role := energy.CustomRole(id)
	users := []string{}
	for entityID, assignment := range value.Assignments {
		if assignment.Role == role {
			users = append(users, entityID)
		}
	}
	for _, group := range value.Groups {
		if group.Role == role {
			users = append(users, group.Label)
		}
	}
	sort.Strings(users)
	return users
}

// mapKeysOf returns the keys of m sorted, so error messages stay stable.
func mapKeysOf[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// missingFrom returns the ids of before that are no longer keys of after.
func missingFrom[V any](before []string, after map[string]V) []string {
	removed := []string{}
	for _, id := range before {
		if _, ok := after[id]; !ok {
			removed = append(removed, id)
		}
	}
	return removed
}

func requireDeviceMutation(w http.ResponseWriter, r *http.Request, manager *auth.Manager, roleRequired, csrfRequired bool) bool {
	if manager == nil {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	if roleRequired && !auth.HasRole(user, auth.RoleDeleteDeviceDiscovery) {
		writeError(w, http.StatusForbidden, "device_discovery_forbidden", "Für diese Geräteaktion fehlt die Berechtigung")
		return false
	}
	if csrfRequired {
		cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
		if err != nil || !manager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
			writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
			return false
		}
	}
	return true
}

type discoveryDeletePreview struct {
	DeviceID                string             `json:"device_id"`
	DiscoveryTopics         []string           `json:"discovery_topics"`
	ConfigurationReferences []config.Reference `json:"configuration_references"`
}

func deviceDiscoveryPreview(reg *registry.Registry, configs *config.Manager, filter *devicefilter.Store, deviceID string) (discoveryDeletePreview, error) {
	query := config.ReferenceQuery{DeviceID: deviceID}
	result := discoveryDeletePreview{DeviceID: deviceID, DiscoveryTopics: []string{}, ConfigurationReferences: []config.Reference{}}
	if device, ok := reg.Get(deviceID); ok {
		result.DiscoveryTopics = reg.DiscoveryTopics(deviceID)
		for _, entity := range device.Entities {
			query.UniqueIDs = append(query.UniqueIDs, entity.UniqueID)
			query.ObjectIDs = append(query.ObjectIDs, entity.ObjectID)
			query.DiscoveryTopics = append(query.DiscoveryTopics, entity.DiscoveryTopic)
			query.StateTopics = append(query.StateTopics, entity.StateTopic)
			query.AvailabilityTopics = append(query.AvailabilityTopics, entity.AvailabilityTopic)
			for _, availability := range entity.Availability {
				query.AvailabilityTopics = append(query.AvailabilityTopics, availability.Topic)
			}
		}
	} else if filter != nil {
		record, ok := filter.Get(deviceID)
		if !ok {
			return discoveryDeletePreview{}, errors.New("Gerät wurde nicht gefunden")
		}
		for _, discovery := range record.Discoveries {
			result.DiscoveryTopics = append(result.DiscoveryTopics, discovery.Topic)
			query.DiscoveryTopics = append(query.DiscoveryTopics, discovery.Topic)
			query.UniqueIDs = append(query.UniqueIDs, discovery.UniqueID)
			query.ObjectIDs = append(query.ObjectIDs, discovery.ObjectID)
			query.StateTopics = append(query.StateTopics, discovery.StateTopics...)
		}
	} else {
		return discoveryDeletePreview{}, errors.New("Gerät wurde nicht gefunden")
	}
	if configs != nil {
		references, err := configs.FindReferences(query)
		if err != nil {
			return discoveryDeletePreview{}, err
		}
		result.ConfigurationReferences = references
	}
	sort.Strings(result.DiscoveryTopics)
	return result, nil
}

type deviceDetailResponse struct {
	registry.DeviceView
	Warnings       []diagnostics.Warning `json:"warnings"`
	CommandActions []CommandAction       `json:"command_actions"`
	CardRefs       []string              `json:"card_refs"`
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	if err := enc.Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeVersionedJSON(w http.ResponseWriter, r *http.Request, version uint64, value any) {
	writeVersionedJSONVariant(w, r, version, "", value)
}

// writeVersionedJSONVariant tags the ETag with variant, so that responses
// with different content for the same registry version never share one.
func writeVersionedJSONVariant(w http.ResponseWriter, r *http.Request, version uint64, variant string, value any) {
	etag := fmt.Sprintf("\"registry-%d\"", version)
	if variant != "" {
		etag = fmt.Sprintf("\"registry-%d-%s\"", version, variant)
	}
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeJSON(w, value)
}

func handleConfigurations(manager *config.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		documents, err := manager.Scan()
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "scan_failed", err)
			return
		}
		writeJSON(w, documents)
	}
}

// automationTestTopic ist bewusst eine Konstante und nicht vom Aufrufer
// waehlbar: der Endpunkt ist die dritte, eng umrissene Ausnahme von der
// read-only-Regel (siehe dashboard/AGENTS.md) und darf ausschliesslich den
// Automations-Dienst ansprechen. Jede fachliche Pruefung - Regel existiert,
// Index gueltig, Topic erlaubt - macht der Dienst.
const automationTestTopic = "outstation/automation/test/set"

func handleAutomationTest(publisher CommandPublisher, authManager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		if authManager == nil {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		user, ok := auth.UserFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
			return
		}
		if !auth.HasRole(user, auth.RoleAutomations) {
			writeErrorKey(w, http.StatusForbidden, "automations_forbidden", "error.automations_forbidden.tests", nil, "Für Automations-Tests fehlt die Berechtigung")
			return
		}
		cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
		if err != nil || !authManager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
			writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
			return
		}
		if publisher == nil {
			writeError(w, http.StatusServiceUnavailable, "commands_unavailable", "MQTT-Befehle sind nicht verfügbar")
			return
		}
		var request struct {
			RuleID      string `json:"rule_id"`
			ActionIndex *int   `json:"action_index"`
		}
		if err := decodeBody(r, &request); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
			return
		}
		if request.RuleID == "" || request.ActionIndex == nil || *request.ActionIndex < 0 {
			writeError(w, http.StatusBadRequest, "invalid_test_request", "rule_id und action_index sind erforderlich")
			return
		}
		payload, err := json.Marshal(map[string]any{"rule_id": request.RuleID, "action_index": *request.ActionIndex})
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "encode_failed", err)
			return
		}
		if err := publisher.Publish(automationTestTopic, string(payload)); err != nil {
			writeErrorDetail(w, http.StatusBadGateway, "command_publish_failed", err)
			return
		}
		writeJSON(w, map[string]string{"status": "requested"})
	}
}

// categoryIDPattern matches the ids of custom energy categories, the part
// after "custom:" in a balance field.
var categoryIDPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

type categoryReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type categoryCondition struct {
	Type  string `json:"type"`
	Field string `json:"field"`
}

type categoryAction struct {
	Type          string `json:"type"`
	PayloadSource string `json:"payload_source"`
	Field         string `json:"field"`
}

type categoryRule struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Conditions []categoryCondition `json:"conditions"`
	Actions    []categoryAction    `json:"actions"`
}

type categoryPhase struct {
	Conditions []categoryCondition `json:"conditions"`
	Actions    []categoryAction    `json:"actions"`
}

type categoryScenario struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	When    categoryPhase `json:"when"`
	Until   categoryPhase `json:"until"`
	OnStart categoryPhase `json:"on_start"`
	While   struct {
		Actions   []categoryAction `json:"actions"`
		Regulator *struct {
			Base struct {
				Source string `json:"source"`
				Field  string `json:"field"`
			} `json:"base"`
		} `json:"regulator"`
	} `json:"while"`
	OnEnd categoryPhase `json:"on_end"`
}

// categoryUsed reports whether a balance condition or a balance-sourced publish
// reads the category field.
func categoryUsed(field string, conditions []categoryCondition, actions []categoryAction) bool {
	for _, condition := range conditions {
		if condition.Type == "balance_threshold" && condition.Field == field {
			return true
		}
	}
	for _, action := range actions {
		if action.Type == "publish" && action.PayloadSource == "balance" && action.Field == field {
			return true
		}
	}
	return false
}

// handleCategoryReferences lists the automation rules that read a custom
// energy category, so the dashboard can warn before the category is removed.
func handleCategoryReferences(configs *config.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		id := r.URL.Query().Get("id")
		if !categoryIDPattern.MatchString(id) {
			writeError(w, http.StatusBadRequest, "invalid_category", "Ungültige Kategorie")
			return
		}
		data, err := configs.Read("automation_rules")
		if errors.Is(err, fs.ErrNotExist) {
			writeJSON(w, map[string][]categoryReference{"rules": {}})
			return
		}
		var doc struct {
			Rules     []categoryRule     `json:"rules"`
			Scenarios []categoryScenario `json:"scenarios"`
		}
		if err == nil {
			err = json.Unmarshal(data, &doc)
		}
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "category_references_failed", err)
			return
		}
		field := "custom:" + id
		references := []categoryReference{}
		for _, rule := range doc.Rules {
			if categoryUsed(field, rule.Conditions, rule.Actions) {
				references = append(references, categoryReference{ID: rule.ID, Name: rule.Name})
			}
		}
		for _, scenario := range doc.Scenarios {
			conditions := append(append([]categoryCondition{}, scenario.When.Conditions...), scenario.Until.Conditions...)
			actions := append(append(append([]categoryAction{}, scenario.OnStart.Actions...), scenario.While.Actions...), scenario.OnEnd.Actions...)
			used := categoryUsed(field, conditions, actions)
			if reg := scenario.While.Regulator; reg != nil && reg.Base.Source == "balance" && reg.Base.Field == field {
				used = true
			}
			if used {
				references = append(references, categoryReference{ID: scenario.ID, Name: scenario.Name})
			}
		}
		writeJSON(w, map[string][]categoryReference{"rules": references})
	}
}

// automationHistoryFileName ist bewusst eine Konstante, kein Parameter: der
// Automations-Dienst schreibt exakt diese Datei in dasselbe geteilte
// Verzeichnis, in dem auch automation_rules.json liegt (siehe
// AUTOMATION_HISTORY_FILE in services/automation/automation_mqtt.py). Reines
// Lesen - keine neue Schreib-Ausnahme von der read-only-Regel.
const automationHistoryFileName = "automation_history.json"

func handleAutomationHistory(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		ruleID := strings.TrimPrefix(r.URL.Path, "/api/v1/automations/history/")
		if ruleID == "" || strings.Contains(ruleID, "/") {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(dir, automationHistoryFileName))
		if errors.Is(err, fs.ErrNotExist) {
			writeJSON(w, []json.RawMessage{})
			return
		}
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "history_read_failed", err)
			return
		}
		var byRule map[string]json.RawMessage
		if err := json.Unmarshal(data, &byRule); err != nil {
			writeErrorDetail(w, http.StatusBadGateway, "history_corrupt", err)
			return
		}
		events, ok := byRule[ruleID]
		if !ok {
			writeJSON(w, []json.RawMessage{})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(events)
	}
}

func handleConfiguration(manager *config.Manager, authManager *auth.Manager, nodeAgent *nodeagent.Agent) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/v1/configurations/")
		name = strings.TrimSuffix(name, "/")
		if name == "" {
			http.NotFound(w, r)
			return
		}
		parts := strings.Split(name, "/")
		if isAutomationRulesRecovery(r, parts) {
			if !requireRoleIfUser(w, r, auth.RoleAutomations, "automations_forbidden", "error.automations_forbidden.rules", "Für Automations-Regeln fehlt die Berechtigung") {
				return
			}
		} else if name != "automation_rules" && isConfigurationWrite(r, parts) {
			if !requireRoleIfUser(w, r, auth.RoleEditConfig, "edit_config_forbidden", "error.edit_config_forbidden", "Zum Bearbeiten der Gerätekonfiguration fehlt die Berechtigung.") {
				return
			}
		}
		if len(parts) == 2 && parts[1] == "status" {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			serviceID, ok := config.ServiceIDForConfig(parts[0])
			if !ok || nodeAgent == nil {
				writeError(w, http.StatusNotFound, "status_unavailable", "Für diese Konfiguration gibt es keinen Dienststatus")
				return
			}
			writeJSON(w, nodeAgent.ServiceStatus(serviceID))
			return
		}
		if len(parts) == 2 && parts[1] == "schema" && r.Method == http.MethodGet {
			data, err := manager.ReadSchema(parts[0])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "schema_not_found", err)
				return
			}
			writeLocalizedSchema(w, r, parts[0], data)
			return
		}
		if len(parts) == 3 && parts[1] == "revisions" {
			data, err := manager.ReadRevision(parts[0], parts[2])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "revision_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
			return
		}
		if len(parts) == 2 && parts[1] == "revisions" && r.Method == http.MethodGet {
			revisions, err := manager.Revisions(parts[0])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "configuration_not_found", err)
				return
			}
			writeJSON(w, revisions)
			return
		}
		if len(parts) == 2 && parts[1] == "restore" && r.Method == http.MethodPost {
			var request struct {
				Revision string `json:"revision"`
			}
			if err := decodeBody(r, &request); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			document, err := manager.Restore(parts[0], request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "restore_rejected", err)
				return
			}
			writeJSON(w, document)
			return
		}
		if len(parts) == 2 && parts[1] == "reload" && r.Method == http.MethodPost {
			document, err := manager.Reload(parts[0])
			if err != nil {
				writeJSONStatus(w, http.StatusBadGateway, map[string]any{
					"code":     "reload_failed",
					"message":  err.Error(),
					"document": document,
				})
				return
			}
			writeJSON(w, document)
			return
		}
		if name == "automation_rules" && r.Method == http.MethodPut {
			if authManager == nil {
				writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
				return
			}
			user, ok := auth.UserFromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
				return
			}
			if !auth.HasRole(user, auth.RoleAutomations) {
				if !auth.HasRole(user, auth.RoleOperateAutomations) {
					writeErrorKey(w, http.StatusForbidden, "automations_forbidden", "error.automations_forbidden.rules", nil, "Für Automations-Regeln fehlt die Berechtigung")
					return
				}
				data, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
				if err != nil {
					writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
					return
				}
				stored, err := manager.Read(name)
				if err != nil || !onlyEnabledDiffers(stored, data) {
					writeErrorKey(w, http.StatusForbidden, "automations_forbidden", "error.automations_forbidden.rules", nil, "Für Automations-Regeln fehlt die Berechtigung")
					return
				}
				r.Body = io.NopCloser(bytes.NewReader(data))
			}
			cookie, err := r.Cookie(sessionCookieName(isSecureRequest(r)))
			if err != nil || !authManager.ValidateCSRF(cookie.Value, r.Header.Get("X-CSRF-Token")) {
				writeError(w, http.StatusForbidden, "csrf_failed", "Sicherheitsprüfung fehlgeschlagen")
				return
			}
		}
		switch r.Method {
		case http.MethodGet:
			data, err := manager.Read(name)
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "configuration_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
		case http.MethodPut:
			data, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			document, err := saveConfiguration(manager, name, data)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "configuration_rejected", err)
				return
			}
			writeJSON(w, document)
		default:
			methodNotAllowed(w)
		}
	}
}

// saveConfiguration prüft und schreibt ein Konfigurationsdokument über den
// Manager. Der Aufrufer liest den Body und beantwortet einen Fehler.
func saveConfiguration(configs *config.Manager, name string, data []byte) (config.Document, error) {
	return configs.Save(name, data)
}

func handleLayout(store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			value, err := store.LoadLayout()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "layout_invalid", err)
				return
			}
			// Der Kartentyp-Katalog reist mit dem Layout mit: der Editor
			// laedt diesen Endpunkt ohnehin, ein zweiter Rundlauf waere
			// unnoetig. Reine Ausgabe - PUT nimmt das Feld nicht entgegen,
			// und das Layout-Schema kennt es nicht.
			writeJSON(w, struct {
				settings.Layout
				CardTypes map[string]settings.CardType `json:"card_types"`
			}{Layout: value, CardTypes: settings.CardCatalog()})
		case http.MethodPut:
			var value settings.Layout
			if err := decodeBody(r, &value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "layout_rejected", err)
				return
			}
			if err := store.SaveLayout(value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "layout_rejected", err)
				return
			}
			writeJSON(w, value)
		default:
			methodNotAllowed(w)
		}
	}
}

func handleLayoutRevision(store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/layout/")
		parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
		if len(parts) == 1 && parts[0] == "revisions" && r.Method == http.MethodGet {
			revisions, err := store.LayoutRevisions()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "layout_revisions_failed", err)
				return
			}
			writeJSON(w, revisions)
			return
		}
		if len(parts) == 2 && parts[0] == "revisions" && r.Method == http.MethodGet {
			data, err := store.ReadLayoutRevision(parts[1])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "layout_revision_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
			return
		}
		if len(parts) == 1 && parts[0] == "restore" && r.Method == http.MethodPost {
			var request struct {
				Revision string `json:"revision"`
			}
			if err := decodeBody(r, &request); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			value, err := store.RestoreLayout(request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "layout_restore_rejected", err)
				return
			}
			writeJSON(w, value)
			return
		}
		methodNotAllowed(w)
	}
}

func handleSettingsRevision(store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/settings/")
		parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
		if len(parts) == 1 && parts[0] == "revisions" && r.Method == http.MethodGet {
			revisions, err := store.SettingsRevisions()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_revisions_failed", err)
				return
			}
			writeJSON(w, revisions)
			return
		}
		if len(parts) == 2 && parts[0] == "revisions" && r.Method == http.MethodGet {
			data, err := store.ReadSettingsRevision(parts[1])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "settings_revision_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
			return
		}
		if len(parts) == 1 && parts[0] == "restore" && r.Method == http.MethodPost {
			if !requireSettingsRole(w, r, auth.RoleEditSettings) {
				return
			}
			var request struct {
				Revision string `json:"revision"`
			}
			if err := decodeBody(r, &request); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			target, err := store.SettingsRevisionValue(request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "settings_restore_rejected", err)
				return
			}
			current, err := store.LoadSettings()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_invalid", err)
				return
			}
			roles, err := settingsChangeRoles(current, target)
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_invalid", err)
				return
			}
			for _, role := range roles {
				if !requireSettingsRole(w, r, role) {
					return
				}
			}
			value, err := store.RestoreSettings(request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "settings_restore_rejected", err)
				return
			}
			writeJSON(w, value)
			return
		}
		methodNotAllowed(w)
	}
}

func handleEnergyRevision(store *settings.Store, resolver *energy.Resolver, manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/energy/")
		parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
		if len(parts) == 1 && parts[0] == "revisions" && r.Method == http.MethodGet {
			revisions, err := store.EnergyRevisions()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "energy_revisions_failed", err)
				return
			}
			writeJSON(w, revisions)
			return
		}
		if len(parts) == 2 && parts[0] == "revisions" && r.Method == http.MethodGet {
			data, err := store.ReadEnergyRevision(parts[1])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "energy_revision_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
			return
		}
		if len(parts) == 1 && parts[0] == "restore" && r.Method == http.MethodPost {
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			var request struct {
				Revision string `json:"revision"`
			}
			if err := decodeBody(r, &request); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			value, err := store.RestoreEnergy(request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "energy_restore_rejected", err)
				return
			}
			applyEnergyConfig(resolver, value)
			writeJSON(w, value)
			return
		}
		methodNotAllowed(w)
	}
}

func handleDeviceMap(store *settings.Store, manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			value, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			writeJSON(w, value)
		case http.MethodPut:
			value := settings.NewDeviceMap()
			if err := decodeBody(r, &value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
				return
			}
			deviceMapWriteMu.Lock()
			defer deviceMapWriteMu.Unlock()
			stored, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			// Sub-devices are never part of the request. Keeping them first means
			// DiffDeviceMap does not see orphaned sub-device nodes as a change.
			keepSubDevices(&value, stored)
			structure, view := settings.DiffDeviceMap(stored, value)
			if !requireDeviceMapMutation(w, r, manager, structure || !view, view) {
				return
			}
			if err := store.SaveDeviceMap(value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
				return
			}
			// Answer with the stored map, so dropped sub-devices and nodes do not
			// look saved.
			saved, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			writeJSON(w, saved)
		default:
			methodNotAllowed(w)
		}
	}
}

func handleDeviceMapSub(store *settings.Store, reg *registry.Registry, configs *config.Manager, resolver *energy.Resolver, manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/api/v1/device/map/")
		parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
		if len(parts) == 1 && parts[0] == "revisions" && r.Method == http.MethodGet {
			revisions, err := store.DeviceMapRevisions()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_revisions_failed", err)
				return
			}
			writeJSON(w, revisions)
			return
		}
		if len(parts) == 2 && parts[0] == "revisions" && r.Method == http.MethodGet {
			data, err := store.ReadDeviceMapRevision(parts[1])
			if err != nil {
				writeErrorDetail(w, http.StatusNotFound, "device_map_revision_not_found", err)
				return
			}
			writeJSON(w, json.RawMessage(data))
			return
		}
		if len(parts) == 1 && parts[0] == "restore" && r.Method == http.MethodPost {
			if !requireDeviceMapMutation(w, r, manager, true, false) {
				return
			}
			var request struct {
				Revision string `json:"revision"`
			}
			if err := decodeBody(r, &request); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
				return
			}
			deviceMapWriteMu.Lock()
			defer deviceMapWriteMu.Unlock()
			value, err := store.DeviceMapRevisionValue(request.Revision)
			if err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_restore_rejected", err)
				return
			}
			// The revision brings back its own map, but the sub-devices and the
			// default view are always the current ones, as on a whole-map save.
			stored, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			keepSubDevices(&value, stored)
			value.View = stored.View
			if err := store.SaveDeviceMap(value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_restore_rejected", err)
				return
			}
			saved, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			applyRelationOverrides(reg, saved)
			applySubDeviceLabels(resolver, saved)
			writeJSON(w, saved)
			return
		}
		if len(parts) == 1 && parts[0] == "view" {
			if r.Method != http.MethodPut {
				methodNotAllowed(w, http.MethodPut)
				return
			}
			if !requireDeviceMapMutation(w, r, manager, false, true) {
				return
			}
			view := settings.NewDeviceMap().View
			if err := decodeBody(r, &view); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
				return
			}
			deviceMapWriteMu.Lock()
			defer deviceMapWriteMu.Unlock()
			stored, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			// Only the view changes. Nodes, relations and sub-devices stay as stored.
			stored.View = view
			if err := store.SaveDeviceMap(stored); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
				return
			}
			saved, err := store.LoadDeviceMap()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
				return
			}
			writeJSON(w, saved)
			return
		}
		if len(parts) == 1 && parts[0] == "relations" && r.Method == http.MethodPost {
			if !requireDeviceMapMutation(w, r, manager, true, false) {
				return
			}
			handleCreateDeviceMapRelation(store, reg, w, r)
			return
		}
		if len(parts) == 2 && parts[0] == "relations" && r.Method == http.MethodDelete {
			if !requireDeviceMapMutation(w, r, manager, true, false) {
				return
			}
			handleDeleteDeviceMapRelation(store, reg, w, parts[1])
			return
		}
		if len(parts) == 3 && parts[0] == "relations" && parts[2] == "reverse" && r.Method == http.MethodPost {
			if !requireDeviceMapMutation(w, r, manager, true, false) {
				return
			}
			handleReverseDeviceMapRelation(store, reg, w, parts[1])
			return
		}
		if len(parts) == 1 && parts[0] == "sub-devices" && r.Method == http.MethodPost {
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			handleCreateSubDevice(store, reg, resolver, w, r)
			return
		}
		if len(parts) == 2 && parts[0] == "sub-devices" && (r.Method == http.MethodPut || r.Method == http.MethodDelete) {
			if !requireEnergyMutation(w, r, manager) {
				return
			}
			if r.Method == http.MethodPut {
				handleUpdateSubDevice(store, reg, resolver, w, r, parts[1])
			} else {
				handleDeleteSubDevice(store, resolver, w, parts[1])
			}
			return
		}
		if len(parts) == 1 && parts[0] == "flows" {
			if r.Method != http.MethodGet {
				methodNotAllowed(w, http.MethodGet)
				return
			}
			// A nil *config.Manager inside the interface would not be nil,
			// so the "no configurations" case passes a literal nil.
			var src dataflow.Source
			if configs != nil {
				src = configs
			}
			writeJSON(w, dataflow.Build(src, reg.Snapshot()))
			return
		}
		methodNotAllowed(w)
	}
}

func handleDeviceIcons() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, webui.DeviceIconCatalogue())
	}
}

func handleDevicePrefs(store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		value, err := store.LoadDevicePrefs()
		if err != nil {
			writeErrorDetail(w, http.StatusInternalServerError, "device_prefs_invalid", err)
			return
		}
		writeJSON(w, value)
	}
}

// handleDevicePrefsEntry saves exactly one device's record. One device per
// request, not the whole document: two tabs with two devices open must not
// overwrite each other, and the merge happens under the store's lock.
func handleDevicePrefsEntry(store *settings.Store, manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		deviceID, tail := splitDevicePath(strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/device/prefs/"), "/"))
		if strings.TrimSpace(deviceID) == "" || len(tail) > 0 {
			writeError(w, http.StatusNotFound, "route_not_found", "Route wurde nicht gefunden")
			return
		}
		if r.Method != http.MethodPut {
			methodNotAllowed(w, http.MethodPut)
			return
		}
		if !requireDeviceAppearanceMutation(w, r, manager) {
			return
		}
		var entry settings.DevicePrefsEntry
		if err := decodeBody(r, &entry); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "device_prefs_rejected", err)
			return
		}
		// Die ID kommt aus dem Pfad, nie aus dem Rumpf - sonst koennte ein
		// Aufruf auf /node den Datensatz eines anderen Geraets schreiben.
		entry.DeviceID = deviceID
		value, err := store.SaveDevicePrefsEntry(entry)
		if err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "device_prefs_rejected", err)
			return
		}
		writeJSON(w, value)
	}
}

// handleCreateDeviceMapRelation applies a manually created device relation
// (e.g. "connect as sub-device") on top of the via_device-derived tree.
// It rejects self-references, unknown device IDs and relations that would
// create a cycle before persisting anything.
func handleCreateDeviceMapRelation(store *settings.Store, reg *registry.Registry, w http.ResponseWriter, r *http.Request) {
	deviceMapWriteMu.Lock()
	defer deviceMapWriteMu.Unlock()
	var request struct {
		ChildID  string `json:"child_id"`
		ParentID string `json:"parent_id"`
		Kind     string `json:"kind"`
	}
	if err := decodeBody(r, &request); err != nil {
		writeErrorDetail(w, http.StatusBadRequest, "invalid_body", err)
		return
	}
	if request.Kind == "" {
		request.Kind = "via_device"
	}
	if request.ChildID == "" || request.ParentID == "" {
		writeError(w, http.StatusBadRequest, "invalid_relation", "child_id and parent_id are required")
		return
	}
	if request.ChildID == request.ParentID {
		writeError(w, http.StatusBadRequest, "relation_self_reference", "a device cannot be its own parent")
		return
	}
	if strings.HasPrefix(request.ParentID, "group:") {
		writeError(w, http.StatusBadRequest, "invalid_relation", "a group is joined through its membership, not through a relation")
		return
	}
	energyConfig, err := store.LoadEnergy()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "energy_roles_invalid", err)
		return
	}

	deviceMap, err := store.LoadDeviceMap()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
		return
	}
	parentOf, deviceExists := relationParentMap(reg, energyConfig, deviceMap.Edges, "")
	if !deviceExists[request.ChildID] || !deviceExists[request.ParentID] {
		writeError(w, http.StatusNotFound, "unknown_device", "child_id or parent_id does not refer to a known device")
		return
	}
	if relationCreatesCycle(parentOf, request.ChildID, request.ParentID) {
		writeError(w, http.StatusBadRequest, "relation_cycle", "this relation would create a cycle")
		return
	}

	id, err := newRelationID()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "relation_id_failed", err)
		return
	}
	override := settings.RelationOverride{
		ID:        id,
		ChildID:   request.ChildID,
		ParentID:  request.ParentID,
		Kind:      request.Kind,
		CreatedAt: time.Now().UTC(),
	}
	deviceMap.Edges = append(deviceMap.Edges, override)
	if err := store.SaveDeviceMap(deviceMap); err != nil {
		writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
		return
	}
	applyRelationOverrides(reg, deviceMap)
	writeJSONStatus(w, http.StatusCreated, override)
}

// relationParentMap is the child -> parent view the cycle check walks:
// discovery via_device, group memberships, then the manual relations
// except skipID (the one being changed). It also returns the known device
// and group IDs.
func relationParentMap(reg *registry.Registry, energyConfig settings.EnergyConfig, edges []settings.RelationOverride, skipID string) (map[string]string, map[string]bool) {
	devices := reg.Snapshot()
	deviceExists := make(map[string]bool, len(devices))
	parentOf := make(map[string]string, len(devices))
	for _, device := range devices {
		deviceExists[device.ID] = true
		if device.ViaDevice != "" {
			parentOf[device.ID] = device.ViaDevice
		}
	}
	// Group memberships live in energy.json. Registered here so the cycle
	// check sees a path through a group. parentOf keeps one parent per node:
	// a manual relation entered afterwards wins over a membership, which is
	// enough to catch every cycle a single new relation can close.
	for id, group := range energyConfig.Groups {
		deviceExists["group:"+id] = true
		for _, device := range group.Members.Devices {
			parentOf[device] = "group:" + id
		}
		for _, child := range group.Members.Groups {
			parentOf["group:"+child] = "group:" + id
		}
	}
	for _, edge := range edges {
		if skipID != "" && edge.ID == skipID {
			continue
		}
		parentOf[edge.ChildID] = edge.ParentID
	}
	return parentOf, deviceExists
}

// handleReverseDeviceMapRelation swaps child and parent of a manual relation.
// The cycle check runs on the reversed relation with the original one left
// out, so the stored relation cannot close a loop while it is being turned.
func handleReverseDeviceMapRelation(store *settings.Store, reg *registry.Registry, w http.ResponseWriter, id string) {
	deviceMapWriteMu.Lock()
	defer deviceMapWriteMu.Unlock()
	deviceMap, err := store.LoadDeviceMap()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
		return
	}
	index := -1
	for i, edge := range deviceMap.Edges {
		if edge.ID == id {
			index = i
		}
	}
	if index < 0 {
		writeError(w, http.StatusNotFound, "relation_not_found", "no relation override with this id")
		return
	}
	edge := deviceMap.Edges[index]
	if strings.HasPrefix(edge.ChildID, "group:") || strings.HasPrefix(edge.ParentID, "group:") {
		writeError(w, http.StatusBadRequest, "relation_group_reverse", "a group feed cannot be reversed")
		return
	}
	energyConfig, err := store.LoadEnergy()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "energy_roles_invalid", err)
		return
	}
	parentOf, _ := relationParentMap(reg, energyConfig, deviceMap.Edges, id)
	if relationCreatesCycle(parentOf, edge.ParentID, edge.ChildID) {
		writeError(w, http.StatusBadRequest, "relation_cycle", "this relation would create a cycle")
		return
	}
	edge.ChildID, edge.ParentID = edge.ParentID, edge.ChildID
	deviceMap.Edges[index] = edge
	swap := map[string]string{"fixed_down": "fixed_up", "fixed_up": "fixed_down"}
	for i, prop := range deviceMap.EdgeProps {
		if pairMatches(prop.ParentID, prop.ChildID, edge.ParentID, edge.ChildID) {
			prop.ParentID, prop.ChildID = edge.ParentID, edge.ChildID
			if next, ok := swap[prop.Direction]; ok {
				prop.Direction = next
			}
			deviceMap.EdgeProps[i] = prop
		}
	}
	if err := store.SaveDeviceMap(deviceMap); err != nil {
		writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
		return
	}
	applyRelationOverrides(reg, deviceMap)
	writeJSON(w, map[string]any{"relation": edge, "edge_props": deviceMap.EdgeProps})
}

// pairMatches reports whether the unordered pair (a, b) equals (c, d).
func pairMatches(a, b, c, d string) bool {
	return (a == c && b == d) || (a == d && b == c)
}

func handleDeleteDeviceMapRelation(store *settings.Store, reg *registry.Registry, w http.ResponseWriter, id string) {
	deviceMapWriteMu.Lock()
	defer deviceMapWriteMu.Unlock()
	deviceMap, err := store.LoadDeviceMap()
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "device_map_invalid", err)
		return
	}
	kept := make([]settings.RelationOverride, 0, len(deviceMap.Edges))
	found := false
	for _, edge := range deviceMap.Edges {
		if edge.ID == id {
			found = true
			continue
		}
		kept = append(kept, edge)
	}
	if !found {
		writeError(w, http.StatusNotFound, "relation_not_found", "no relation override with this id")
		return
	}
	deviceMap.Edges = kept
	if err := store.SaveDeviceMap(deviceMap); err != nil {
		writeErrorDetail(w, http.StatusBadRequest, "device_map_rejected", err)
		return
	}
	applyRelationOverrides(reg, deviceMap)
	w.WriteHeader(http.StatusNoContent)
}

// relationCreatesCycle reports whether adding childID -> parentID to parentOf
// (child device ID -> its parent device ID) would create a cycle, i.e.
// whether parentID already descends from childID.
func relationCreatesCycle(parentOf map[string]string, childID, parentID string) bool {
	visited := map[string]bool{}
	for cursor := parentID; cursor != ""; cursor = parentOf[cursor] {
		if cursor == childID {
			return true
		}
		if visited[cursor] {
			return false
		}
		visited[cursor] = true
	}
	return false
}

func applyRelationOverrides(reg *registry.Registry, deviceMap settings.DeviceMap) {
	overrides := make([]registry.RelationOverride, 0, len(deviceMap.Edges))
	for _, edge := range deviceMap.Edges {
		// The registry only knows devices. Group feeds are kept in the
		// device map and never reach the device tree.
		if strings.HasPrefix(edge.ChildID, "group:") || strings.HasPrefix(edge.ParentID, "group:") {
			continue
		}
		overrides = append(overrides, registry.RelationOverride{ID: edge.ID, ChildID: edge.ChildID, ParentID: edge.ParentID, Kind: edge.Kind})
	}
	reg.SetRelationOverrides(overrides)
}

func newRelationID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return "relation-" + hex.EncodeToString(value), nil
}

// handleSettings checks every changed settings field against its role (see
// settingsChangeRoles): edit_settings for the design fields, edit_setup for the
// setup fields such as the live update interval and view_history for the
// history views.
func handleSettings(store *settings.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			value, err := store.LoadSettings()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_invalid", err)
				return
			}
			writeJSON(w, value)
		case http.MethodPut:
			var value settings.Settings
			if err := decodeBody(r, &value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "settings_rejected", err)
				return
			}
			current, err := store.LoadSettings()
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_invalid", err)
				return
			}
			roles, err := settingsChangeRoles(current, value)
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "settings_invalid", err)
				return
			}
			for _, role := range roles {
				if !requireSettingsRole(w, r, role) {
					return
				}
			}
			if err := store.SaveSettings(value); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "settings_rejected", err)
				return
			}
			writeJSON(w, value)
		default:
			methodNotAllowed(w)
		}
	}
}

func handleTinyTuyaDevices(probe tinytuya.Prober, credentialStore *tinytuya.CredentialStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		// Die Geraeteliste nutzt die gespeicherten Cloud-Zugangsdaten und gehoert zur Einrichtung.
		if !requireRoleIfUser(w, r, auth.RoleSetupTinyTuya, "setup_tiny_tuya_forbidden", "error.setup_tiny_tuya_forbidden", "Zum Einrichten von TinyTuya fehlt die Berechtigung.") {
			return
		}
		if probe == nil {
			writeTinyTuyaError(w, http.StatusNotImplemented, "tiny_tuya_unavailable", errors.New("Der TinyTuya-Helper ist nicht konfiguriert"))
			return
		}
		var request tinytuya.CloudRequest
		if err := decodeBody(r, &request); err != nil {
			writeTinyTuyaError(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		request, err := resolveTinyTuyaCloudRequest(credentialStore, request)
		if err != nil {
			writeTinyTuyaError(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		devices, err := probe.Devices(r.Context(), request)
		if err != nil {
			writeTinyTuyaError(w, http.StatusBadGateway, "tiny_tuya_cloud_failed", err)
			return
		}
		writeJSON(w, devices)
	}
}

type tinyTuyaCredentialMetadata struct {
	Configured   bool   `json:"configured"`
	Region       string `json:"region,omitempty"`
	AccessIDHint string `json:"access_id_hint,omitempty"`
}

func handleTinyTuyaCredentials(store *tinytuya.CredentialStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && !requireRoleIfUser(w, r, auth.RoleSetupTinyTuya, "setup_tiny_tuya_forbidden", "error.setup_tiny_tuya_forbidden", "Zum Einrichten von TinyTuya fehlt die Berechtigung.") {
			return
		}
		if store == nil {
			writeJSON(w, tinyTuyaCredentialMetadata{})
			return
		}
		switch r.Method {
		case http.MethodGet:
			credentials, err := store.Load()
			if errors.Is(err, os.ErrNotExist) {
				writeJSON(w, tinyTuyaCredentialMetadata{})
				return
			}
			if err != nil {
				writeErrorDetail(w, http.StatusInternalServerError, "tiny_tuya_credentials_failed", err)
				return
			}
			writeJSON(w, tinyTuyaCredentialMetadata{Configured: true, Region: credentials.Region, AccessIDHint: maskAccessID(credentials.AccessID)})
		case http.MethodPost:
			var credentials tinytuya.CloudRequest
			if err := decodeBody(r, &credentials); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
				return
			}
			if err := store.Save(tinytuya.Credentials{Region: credentials.Region, AccessID: credentials.AccessID, AccessSecret: credentials.AccessSecret}); err != nil {
				writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
				return
			}
			writeJSON(w, tinyTuyaCredentialMetadata{Configured: true, Region: credentials.Region, AccessIDHint: maskAccessID(credentials.AccessID)})
		default:
			methodNotAllowed(w)
		}
	}
}

func resolveTinyTuyaCloudRequest(store *tinytuya.CredentialStore, request tinytuya.CloudRequest) (tinytuya.CloudRequest, error) {
	if request.AccessSecret != "" {
		return request, nil
	}
	newAccessIDError := errors.New("für eine neue Access ID muss auch das Access Secret eingegeben werden")
	if store == nil {
		if request.AccessID != "" {
			return request, newAccessIDError
		}
		return request, errors.New("TinyTuya-Zugangsdaten sind nicht konfiguriert")
	}
	credentials, err := store.Load()
	if errors.Is(err, os.ErrNotExist) {
		if request.AccessID != "" {
			return request, newAccessIDError
		}
		return request, errors.New("TinyTuya-Zugangsdaten sind noch nicht gespeichert")
	}
	if err != nil {
		return request, err
	}
	// A populated Access ID field (browser autofill, or left over from a
	// previous query in the same session) must not block reuse of the saved
	// secret. Only reject it when the user really typed a different ID.
	if request.AccessID != "" && request.AccessID != credentials.AccessID {
		return request, newAccessIDError
	}
	return tinytuya.CloudRequest{Region: credentials.Region, AccessID: credentials.AccessID, AccessSecret: credentials.AccessSecret}, nil
}

func maskAccessID(value string) string {
	if len(value) <= 4 {
		return strings.Repeat("*", len(value))
	}
	return strings.Repeat("*", len(value)-4) + value[len(value)-4:]
}

func handleTinyTuyaStatus(probe tinytuya.Prober) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		if probe == nil {
			writeTinyTuyaError(w, http.StatusNotImplemented, "tiny_tuya_unavailable", errors.New("Der TinyTuya-Helper ist nicht konfiguriert"))
			return
		}
		var request tinytuya.StatusRequest
		if err := decodeBody(r, &request); err != nil {
			writeTinyTuyaError(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		status, err := probe.Status(r.Context(), request)
		if err != nil {
			writeTinyTuyaError(w, http.StatusBadGateway, "tiny_tuya_status_failed", err)
			return
		}
		writeJSON(w, status)
	}
}

type tinyTuyaConfigRequest struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	DeviceID   string            `json:"device_id"`
	LocalKey   string            `json:"local_key"`
	IP         string            `json:"ip"`
	Version    float64           `json:"version"`
	DeviceType string            `json:"device_type"`
	Datapoints map[string]string `json:"datapoints"`
}

func handleTinyTuyaConfigure(manager *config.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleSetupTinyTuya, "setup_tiny_tuya_forbidden", "error.setup_tiny_tuya_forbidden", "Zum Einrichten von TinyTuya fehlt die Berechtigung.") {
			return
		}
		if manager == nil {
			writeError(w, http.StatusNotImplemented, "tiny_tuya_unavailable", "TinyTuya-Konfiguration ist nicht verfügbar")
			return
		}
		var request tinyTuyaConfigRequest
		if err := decodeBody(r, &request); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		if err := validateTinyTuyaConfig(request); err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		data, err := mergeTinyTuyaConfig(manager, request)
		if err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		document, err := manager.Save("tuya_devices", data)
		if err != nil {
			writeErrorDetail(w, http.StatusBadRequest, "tiny_tuya_rejected", err)
			return
		}
		writeJSON(w, map[string]any{
			"document":      document,
			"reload_failed": document.ReloadFailed,
			"reload_error":  document.ReloadError,
		})
	}
}

func validateTinyTuyaConfig(request tinyTuyaConfigRequest) error {
	values := []string{request.ID, request.Name, request.DeviceID, request.LocalKey, request.IP, request.DeviceType}
	for _, value := range values {
		if strings.TrimSpace(value) == "" || strings.IndexFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return errors.New("alle Tuya-Konfigurationsfelder müssen ausgefüllt sein")
		}
	}
	if request.Version < 3 {
		return errors.New("die Protokollversion muss mindestens 3.0 sein")
	}
	if strings.TrimSpace(request.Datapoints["switch"]) == "" {
		return errors.New("datapoints.switch muss ausgefüllt sein")
	}
	return nil
}

func mergeTinyTuyaConfig(manager *config.Manager, request tinyTuyaConfigRequest) ([]byte, error) {
	data, err := manager.Read("tuya_devices")
	if err != nil {
		return nil, err
	}
	var devices []map[string]any
	if err := json.Unmarshal(data, &devices); err != nil {
		return nil, errors.New("tuya_devices.json enthält ungültiges JSON")
	}
	updated := map[string]any{
		"id": request.ID, "name": request.Name, "device_id": request.DeviceID,
		"local_key": request.LocalKey, "ip": request.IP, "version": request.Version,
		"device_type": request.DeviceType, "datapoints": request.Datapoints,
	}
	found := false
	for index, device := range devices {
		if fmt.Sprint(device["id"]) == request.ID || fmt.Sprint(device["device_id"]) == request.DeviceID {
			devices[index] = updated
			found = true
			break
		}
	}
	if !found {
		devices = append(devices, updated)
	}
	return json.MarshalIndent(devices, "", "  ")
}

func decodeBody(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	return nil
}
func methodNotAllowed(w http.ResponseWriter, allowed ...string) {
	if len(allowed) == 0 {
		allowed = []string{http.MethodGet, http.MethodPut}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method is not supported")
}

func writeJSONStatus(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// isConfigurationWrite reports whether a configuration request changes the
// document: a PUT, or a POST to restore or reload it.
func isConfigurationWrite(r *http.Request, parts []string) bool {
	if r.Method == http.MethodPut {
		return true
	}
	return r.Method == http.MethodPost && len(parts) == 2 && (parts[1] == "restore" || parts[1] == "reload")
}
