package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haswitch"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// haSwitchSessionTTL is how long a check keeps its mapping for the preview.
const haSwitchSessionTTL = 15 * time.Minute

// HASwitchDeps are the dependencies of the switch from MQTT to Home Assistant.
// The router registers its routes only when the feature set has features.HASwitch.
type HASwitchDeps struct {
	URL      string
	Token    string
	Registry *registry.Registry
	// Backup liefert das Archiv vor dem Wechsel und das Datenverzeichnis.
	Backup        *BackupDeps
	AppConfigPath string
	FeatureSet    features.Set
	// Now liefert die Uhrzeit, Standard time.Now.
	Now          func() time.Time
	ReadSnapshot func(ctx context.Context, url, token string) (hasource.Snapshot, error)

	sessionMu sync.Mutex
	session   *haSwitchSession
}

// haSwitchSession is the result of the last check: the mapping of the MQTT
// devices and the Home Assistant snapshot it was built from.
type haSwitchSession struct {
	mapping  haswitch.Mapping
	snapshot hasource.Snapshot
	until    time.Time
}

// switchSelection is the user's device choice of the switch. It implements
// hasource.Selection without a stored initialisation: the choice is only
// proposed here and written by the job.
type switchSelection struct {
	decisions map[string]haselect.Decision
}

func (s switchSelection) Initialized() bool { return false }

func (s switchSelection) Decision(key string) (haselect.Decision, bool) {
	d, ok := s.decisions[key]
	return d, ok
}

// Taken follows haselect.Store.Taken: a taken device whose entity is not in Off.
func (s switchSelection) Taken(key, entityRegistryID string) bool {
	d, ok := s.decisions[key]
	if !ok || d.State != haselect.StateTaken {
		return false
	}
	for _, off := range d.Off {
		if off == entityRegistryID {
			return false
		}
	}
	return true
}

func (h *HASwitchDeps) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

// currentSession returns the session if it has not expired.
func (h *HASwitchDeps) currentSession() *haSwitchSession {
	h.sessionMu.Lock()
	defer h.sessionMu.Unlock()
	if h.session == nil || !h.now().Before(h.session.until) {
		h.session = nil
		return nil
	}
	return h.session
}

func (h *HASwitchDeps) setSession(s *haSwitchSession) {
	h.sessionMu.Lock()
	defer h.sessionMu.Unlock()
	h.session = s
}

// oldEntities lists the entities of the MQTT devices in the registry, with
// their command topic.
func (h *HASwitchDeps) oldEntities() []haswitch.OldEntity {
	var out []haswitch.OldEntity
	for _, dev := range h.Registry.Snapshot() {
		if !strings.HasPrefix(dev.ID, mqttclient.SourcePrefix) {
			continue
		}
		for _, e := range dev.Entities {
			o := haswitch.OldEntity{
				DeviceID: dev.ID, DeviceName: dev.Name,
				UniqueID: e.UniqueID, Name: e.Name, Component: e.Component,
				StateTopic: e.StateTopic, AvailabilityTopic: e.AvailabilityTopic,
				PayloadOn: e.PayloadOn, PayloadOff: e.PayloadOff, Options: e.Options,
			}
			if cmd, ok := h.Registry.Command(e.UniqueID); ok {
				o.CommandTopic = cmd.Topic
			}
			out = append(out, o)
		}
	}
	return out
}

// haSwitchCheckAnswer is the answer of POST /api/v1/homeassistant/switch/check.
type haSwitchCheckAnswer struct {
	Check     haswitch.Check               `json:"check"`
	Catalog   hasource.Catalog             `json:"catalog"`
	Selection map[string]haselect.Decision `json:"selection"`
}

// handleCheck answers POST /api/v1/homeassistant/switch/check: it reads the
// Home Assistant devices, maps the MQTT devices onto them and keeps the result
// for 15 minutes.
func (h *HASwitchDeps) handleCheck(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !haSwitchWriteAccess(w, r, manager, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		snap, err := h.ReadSnapshot(r.Context(), h.URL, h.Token)
		if err != nil {
			writeErrorKey(w, http.StatusBadGateway, "ha_switch_unreachable", "error.ha_switch_unreachable", nil, "Home Assistant ist nicht erreichbar")
			return
		}
		mapping, check := haswitch.Build(h.oldEntities(), snap)
		proposed := haswitch.Preselect(hasource.BuildCatalog(snap, switchSelection{}), check.PreviousKeys)
		catalog := hasource.BuildCatalog(snap, switchSelection{decisions: proposed})
		previous := make(map[string]bool, len(check.PreviousKeys))
		for _, key := range check.PreviousKeys {
			previous[key] = true
		}
		for i := range catalog.Devices {
			if previous[catalog.Devices[i].Key] {
				catalog.Devices[i].Previous = true
			}
		}
		h.setSession(&haSwitchSession{mapping: mapping, snapshot: snap, until: h.now().Add(haSwitchSessionTTL)})
		writeJSON(w, haSwitchCheckAnswer{Check: check, Catalog: catalog, Selection: proposed})
	}
}

// handlePreview answers POST /api/v1/homeassistant/switch/preview with the
// report for the chosen devices. It needs a session from the check.
func (h *HASwitchDeps) handlePreview(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !haSwitchWriteAccess(w, r, manager, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		var body struct {
			Devices map[string]haselect.Decision `json:"devices"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeErrorKey(w, http.StatusBadRequest, "invalid_json", "error.invalid_json", nil, "Anfrage ist kein gültiges JSON")
			return
		}
		session := h.currentSession()
		if session == nil {
			writeErrorKey(w, http.StatusConflict, "ha_switch_no_session", "error.ha_switch_no_session", nil, "Bitte zuerst erneut prüfen")
			return
		}
		sel := switchSelection{decisions: body.Devices}
		report, err := haswitch.Preview(h.Backup.Sources, session.mapping.Restrict(sel.Taken))
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "backup_failed", "error.backup_failed", nil, "Das Backup konnte nicht verarbeitet werden")
			return
		}
		writeJSON(w, report)
	}
}

// haSwitchStatus is the answer of GET /api/v1/homeassistant/switch.
type haSwitchStatus struct {
	Source         string             `json:"source"`
	Offered        bool               `json:"offered"`
	Dismissed      bool               `json:"dismissed"`
	SwitchedAt     *time.Time         `json:"switched_at"`
	Archive        string             `json:"archive"`
	ArchivePresent bool               `json:"archive_present"`
	Devices        int                `json:"devices"`
	DisabledRules  []haswitch.RuleRef `json:"disabled_rules"`
	Failed         string             `json:"failed"`
	BrokerMissing  bool               `json:"broker_missing"`
	MaySwitch      bool               `json:"may_switch"`
	MayStay        bool               `json:"may_stay"`
}

// handleStatus answers GET /api/v1/homeassistant/switch. It needs view_devices,
// checked here as for the device selection.
func (h *HASwitchDeps) handleStatus() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			methodNotAllowed(w, http.MethodGet)
			return
		}
		if !requireRoleIfUser(w, r, auth.RoleViewDevices, "view_forbidden", "error.view_forbidden", "Für diese Seite fehlt die Berechtigung zum Ansehen.") {
			return
		}
		cfg, err := appconfig.Load(h.AppConfigPath)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		state, err := haswitch.LoadState(h.Backup.DataDir)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		source := cfg.Source()
		out := haSwitchStatus{
			Source:         source,
			Offered:        source == "mqtt",
			Dismissed:      state.Dismissed,
			Archive:        state.Archive,
			ArchivePresent: h.archivePresent(state.Archive),
			Devices:        state.Devices,
			DisabledRules:  state.DisabledRules,
			Failed:         state.Failed,
			BrokerMissing:  h.brokerMissing(cfg),
			MaySwitch:      haSwitchMayRun(r, auth.RoleBackupImport) && haSwitchMayRun(r, auth.RoleDeleteDeviceDiscovery),
			MayStay:        haSwitchMayRun(r, auth.RoleDeleteDeviceDiscovery),
		}
		if !state.SwitchedAt.IsZero() {
			switched := state.SwitchedAt
			out.SwitchedAt = &switched
		}
		if out.DisabledRules == nil {
			out.DisabledRules = []haswitch.RuleRef{}
		}
		writeJSON(w, out)
	}
}

// brokerMissing says that the add-on has no broker for the exchange: the
// device source is mqtt and mqtt and exchange point at the same host and port.
func (h *HASwitchDeps) brokerMissing(cfg appconfig.Config) bool {
	if h.FeatureSet.Form() != features.FormAddon || cfg.Source() != "mqtt" || cfg.Exchange == nil {
		return false
	}
	return cfg.MQTT.Host == cfg.Exchange.Host && cfg.MQTT.Port == cfg.Exchange.Port
}

// archivePresent says whether the archive of the switch is still in the store.
func (h *HASwitchDeps) archivePresent(id string) bool {
	if id == "" {
		return false
	}
	store, err := h.switchStore()
	if err != nil {
		return false
	}
	infos, err := store.List()
	if err != nil {
		return false
	}
	for _, info := range infos {
		if info.ID == id {
			return true
		}
	}
	return false
}

// handleStay answers POST /api/v1/homeassistant/switch/stay: the user keeps
// the devices on MQTT and the offer is dismissed.
func (h *HASwitchDeps) handleStay(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !haSwitchWriteAccess(w, r, manager, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		state, err := haswitch.LoadState(h.Backup.DataDir)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		state.Dismissed = true
		if err := haswitch.SaveState(h.Backup.DataDir, state); err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_not_writable", "error.config_not_writable", nil, "Konfiguration konnte nicht geschrieben werden")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// haSwitchMayRun says whether the request's user has the role. Without a user
// no gate applies, as elsewhere.
func haSwitchMayRun(r *http.Request, role string) bool {
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		return true
	}
	return auth.HasRole(user, role)
}

// haSwitchWriteAccess checks a write of the switch: a signed-in user with every
// given role, over HTTPS, with a valid CSRF token.
func haSwitchWriteAccess(w http.ResponseWriter, r *http.Request, manager *auth.Manager, roles ...string) bool {
	if manager == nil {
		writeError(w, http.StatusNotImplemented, "authentication_unavailable", "Anmeldung ist nicht konfiguriert")
		return false
	}
	user, ok := auth.UserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication_required", "Anmeldung erforderlich")
		return false
	}
	for _, role := range roles {
		if auth.HasRole(user, role) {
			continue
		}
		if role == auth.RoleBackupImport {
			writeErrorKey(w, http.StatusForbidden, "backup_forbidden", "error.backup_forbidden", nil, "Für das Backup fehlt die Berechtigung")
		} else {
			writeErrorKey(w, http.StatusForbidden, "device_discovery_forbidden", "error.device_discovery_forbidden", nil, "Für diese Geräteaktion fehlt die Berechtigung")
		}
		return false
	}
	if !requireHTTPS(w, r) {
		return false
	}
	return requireCSRF(w, r, manager)
}

const (
	// haSwitchTrigger kennzeichnet das Archiv vor dem Wechsel.
	haSwitchTrigger = "ha_switch"
	// haSwitchKeep hält nur das jüngste Archiv des Wechsels.
	haSwitchKeep = 1
	// haSwitchStagingDir ist das Staging des Wechsels im Datenverzeichnis, getrennt vom Import.
	haSwitchStagingDir = "ha-switch-staging"
)

// haSwitchPhases sind die Schritte des Wechsels im Auftrag. Der Auftrag setzt Schritt 2 und 3
// über applyStaged, das Vorbereiten meldet Schritt 0 und 1.
var haSwitchPhases = []string{"backup", "rewrite", "source", "restart"}

// haSwitchPendingAreas sind die Bereiche, die ein Wechsel ersetzt. Zugangsdaten und Konten bleiben.
var haSwitchPendingAreas = map[backup.Area]bool{
	backup.AreaSettings: true,
	backup.AreaDevices:  true,
	backup.AreaStats:    true,
	backup.AreaHistory:  true,
}

// haSwitchAreas sind alle Bereiche des Archivs vor dem Wechsel, ohne Zugangsdaten.
func haSwitchAreas() []backup.Area {
	var out []backup.Area
	for _, a := range backupAreaOrder {
		if a != backup.AreaSecrets {
			out = append(out, a)
		}
	}
	return out
}

// switchStore is the store of the archives of the switch, independent of the backup location.
func (h *HASwitchDeps) switchStore() (*backup.Store, error) {
	return backup.NewStore(filepath.Join(h.Backup.DataDir, "backups"))
}

// switchStagingPath is the staging folder of the switch in the data directory.
func (h *HASwitchDeps) switchStagingPath() string {
	return filepath.Join(h.Backup.DataDir, haSwitchStagingDir)
}

// setDeviceSource returns the configuration with device_source set to source,
// or without the key when source is empty. Every other member is kept.
func setDeviceSource(raw []byte, source string) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("Konfiguration ist kein gültiges JSON: %w", err)
	}
	if source == "" {
		delete(doc, "device_source")
	} else {
		doc["device_source"] = source
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// createSwitchArchive writes the archive before the switch and returns its id.
func (h *HASwitchDeps) createSwitchArchive(ctx context.Context) (string, error) {
	store, err := h.switchStore()
	if err != nil {
		return "", err
	}
	areas := make(map[backup.Area]bool)
	for _, a := range haSwitchAreas() {
		areas[a] = true
	}
	opts := backup.CreateOptions{Areas: areas, Trigger: haSwitchTrigger, NodeVersion: h.Backup.Version}
	info, err := store.Add(backup.Info{
		Trigger: haSwitchTrigger,
		Place:   "system",
		Version: h.Backup.Version,
		Areas:   haSwitchAreas(),
	}, haSwitchKeep, func(w io.Writer) error {
		_, err := backup.Create(ctx, h.Backup.Sources, opts, w)
		return err
	})
	if err != nil {
		return "", err
	}
	return info.ID, nil
}

// extractSwitchArchive unpacks the archive id into a fresh switch staging folder. On error it
// still returns the folder, so the caller can remove what was unpacked.
func (h *HASwitchDeps) extractSwitchArchive(ctx context.Context, id string) (string, error) {
	store, err := h.switchStore()
	if err != nil {
		return "", err
	}
	src, _, err := store.Open(id)
	if err != nil {
		return "", err
	}
	defer src.Close()
	staging := h.switchStagingPath()
	if err := os.RemoveAll(staging); err != nil {
		return staging, err
	}
	if _, err := backup.ExtractToStaging(ctx, src, "", staging); err != nil {
		return staging, err
	}
	return staging, nil
}

// failBeforeSwitchRestart removes the marker and the staging after an error before the restart.
func (h *HASwitchDeps) failBeforeSwitchRestart(staging string, cause error) error {
	_ = haswitch.RemoveMarker(h.Backup.DataDir)
	if staging != "" {
		_ = os.RemoveAll(staging)
	}
	return cause
}

// readAppConfig reads the configuration file the switch rewrites.
func (h *HASwitchDeps) readAppConfig() ([]byte, error) {
	return os.ReadFile(h.AppConfigPath)
}

// runSwitch is the job of POST /api/v1/homeassistant/switch. It holds importMu for its whole run.
func (h *HASwitchDeps) runSwitch(ctx context.Context, phase func(int), mapping haswitch.Mapping, decisions map[string]haselect.Decision, devices int) (string, error) {
	d := h.Backup
	d.importMu.Lock()
	defer d.importMu.Unlock()

	phase(0)
	archiveID, err := h.createSwitchArchive(ctx)
	if err != nil {
		return "", h.failBeforeSwitchRestart("", err)
	}
	staging, err := h.extractSwitchArchive(ctx, archiveID)
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}

	phase(1)
	rep, err := haswitch.Transform(staging, mapping, haselect.File{Devices: decisions})
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	old, err := h.readAppConfig()
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	config, err := setDeviceSource(old, "ha")
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	marker := haswitch.Marker{
		At:            h.now(),
		Target:        "ha",
		Archive:       archiveID,
		Devices:       devices,
		DisabledRules: rep.DisabledRules,
	}
	if err := haswitch.WriteMarker(d.DataDir, marker, old); err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}

	pending := backup.Pending{Areas: haSwitchPendingAreas, PreArchive: archiveID}
	if err := d.applyStaged(ctx, phase, 1, staging, pending, config); err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	return archiveID, nil
}

// runSwitchBack is the job of POST /api/v1/homeassistant/switch/back. It restores the archive
// of the switch and keeps the configuration without device_source. It holds importMu.
func (h *HASwitchDeps) runSwitchBack(ctx context.Context, phase func(int), archiveID string) (string, error) {
	d := h.Backup
	d.importMu.Lock()
	defer d.importMu.Unlock()

	phase(0)
	staging, err := h.extractSwitchArchive(ctx, archiveID)
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	safetyID, err := d.preImportArchive(ctx, false)
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}

	phase(1)
	old, err := h.readAppConfig()
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	config, err := setDeviceSource(old, "")
	if err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	marker := haswitch.Marker{At: h.now(), Target: "mqtt"}
	if err := haswitch.WriteMarker(d.DataDir, marker, old); err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}

	pending := backup.Pending{Areas: haSwitchPendingAreas, PreArchive: safetyID}
	if err := d.applyStaged(ctx, phase, 1, staging, pending, config); err != nil {
		return "", h.failBeforeSwitchRestart(staging, err)
	}
	return safetyID, nil
}

// startSwitchJob starts a job and answers 202, 409 when another job runs, or 500.
func (h *HASwitchDeps) startSwitchJob(w http.ResponseWriter, run func(ctx context.Context, phase func(int)) (string, error)) {
	d := h.Backup
	if !d.importMu.TryLock() {
		writeErrorKey(w, http.StatusConflict, "backup_busy", "error.backup_busy", nil, "Ein Backup läuft bereits")
		return
	}
	jobID, err := d.Jobs.Start("ha_switch", haSwitchPhases, run)
	d.importMu.Unlock()
	if errors.Is(err, backup.ErrBusy) {
		writeErrorKey(w, http.StatusConflict, "backup_busy", "error.backup_busy", nil, "Ein Backup läuft bereits")
		return
	}
	if err != nil {
		writeErrorDetail(w, http.StatusInternalServerError, "backup_failed", err)
		return
	}
	writeJSONStatus(w, http.StatusAccepted, map[string]string{"job": jobID})
}

// handleRoot answers /api/v1/homeassistant/switch: GET the status, POST starts the switch.
func (h *HASwitchDeps) handleRoot(manager *auth.Manager) http.HandlerFunc {
	status := h.handleStatus()
	start := h.handleSwitch(manager)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			start(w, r)
			return
		}
		status(w, r)
	}
}

// handleSwitch answers POST /api/v1/homeassistant/switch: it starts the switch from the
// session of the last check. The job runs in the background.
func (h *HASwitchDeps) handleSwitch(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !haSwitchWriteAccess(w, r, manager, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		var body struct {
			Devices map[string]haselect.Decision `json:"devices"`
		}
		if err := decodeBody(r, &body); err != nil {
			writeErrorKey(w, http.StatusBadRequest, "invalid_json", "error.invalid_json", nil, "Anfrage ist kein gültiges JSON")
			return
		}
		session := h.currentSession()
		if session == nil {
			writeErrorKey(w, http.StatusConflict, "ha_switch_no_session", "error.ha_switch_no_session", nil, "Bitte zuerst erneut prüfen")
			return
		}
		devices := 0
		for _, d := range body.Devices {
			if d.State == haselect.StateTaken {
				devices++
			}
		}
		if devices == 0 {
			writeErrorKey(w, http.StatusBadRequest, "ha_switch_no_devices", "error.ha_switch_no_devices", nil, "Es ist kein Gerät angehakt")
			return
		}
		if h.Backup.Exec == nil {
			writeErrorDetail(w, http.StatusInternalServerError, "backup_failed", errors.New("Systemaktionen sind nicht eingerichtet"))
			return
		}
		sel := switchSelection{decisions: body.Devices}
		mapping := session.mapping.Restrict(sel.Taken)
		h.startSwitchJob(w, func(ctx context.Context, phase func(int)) (string, error) {
			return h.runSwitch(ctx, phase, mapping, body.Devices, devices)
		})
	}
}

// handleBack answers POST /api/v1/homeassistant/switch/back. It needs the source ha and
// the archive of the switch in the store.
func (h *HASwitchDeps) handleBack(manager *auth.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			methodNotAllowed(w, http.MethodPost)
			return
		}
		if !haSwitchWriteAccess(w, r, manager, auth.RoleBackupImport, auth.RoleDeleteDeviceDiscovery) {
			return
		}
		cfg, err := appconfig.Load(h.AppConfigPath)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		state, err := haswitch.LoadState(h.Backup.DataDir)
		if err != nil {
			writeErrorKey(w, http.StatusInternalServerError, "config_unreadable", "error.config_unreadable", nil, "Konfiguration konnte nicht gelesen werden")
			return
		}
		if cfg.Source() != "ha" || !h.archivePresent(state.Archive) {
			writeErrorKey(w, http.StatusConflict, "ha_switch_no_archive", "error.ha_switch_no_archive", nil, "Es liegt kein Archiv vom Wechsel zu Home Assistant vor")
			return
		}
		if h.Backup.Exec == nil {
			writeErrorDetail(w, http.StatusInternalServerError, "backup_failed", errors.New("Systemaktionen sind nicht eingerichtet"))
			return
		}
		archiveID := state.Archive
		h.startSwitchJob(w, func(ctx context.Context, phase func(int)) (string, error) {
			return h.runSwitchBack(ctx, phase, archiveID)
		})
	}
}
