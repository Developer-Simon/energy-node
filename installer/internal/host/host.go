// Package host ist der Installer-Wirt: es bindet die Oberflaeche (Modul webui,
// Schicht 2) an Schicht 1 (SSH, Bundle, Schritte, Diagnose). Es enthaelt
// selbst keine Installationslogik - jede Methode reicht an ein Paket aus
// internal/ weiter und formt dessen Ergebnis in einen Anzeigetyp um.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/credstore"
	"github.com/Developer-Simon/energy-node-installer/internal/diag"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/media"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-installer/internal/steps"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// MinDiskFreeMB ist die Schwelle, unterhalb derer die Vorpruefung warnt.
// Bundle, entpackte Wheels und das Dashboard-Binary zusammen liegen deutlich
// darunter; die Reserve deckt apt-Caches ab.
const MinDiskFreeMB = 500

// Config sind die Pfade, mit denen der Wirt arbeitet.
type Config struct {
	// BundleDir ist das entpackte Bundle auf dem Rechner des Betreibers.
	BundleDir string
	// RemoteBundleDir und RemoteStateDir sind die Pfade auf dem Node.
	RemoteBundleDir string
	RemoteStateDir  string
	// KnownHostsPath ist der TOFU-Speicher.
	KnownHostsPath string
	// IdentityDir ist das Verzeichnis fuer erzeugte Schluesselpaare.
	IdentityDir string
	// Resolver loest die gewaehlte Paketquelle auf. nil heisst: keine
	// Paketauswahl, der Wirt arbeitet nur mit BundleDir (Tests, aeltere
	// Aufrufer).
	Resolver *bundlesource.Resolver
	// RepoPath ist der erkannte Checkout, mit dem das Feld
	// "Aus Repository bauen" vorbelegt wird.
	RepoPath string
	// Credentials ist die Ablage fuer "Zugangsdaten merken". nil schaltet die
	// Funktion ab.
	Credentials credstore.Store
	// MediaDir ist der Cache der Medienvorbereitung (OS-Liste, Images, Auftragsordner).
	// Leer heisst: der Modus "media" wird nicht angeboten.
	MediaDir string
}

// Host erfuellt hostapi.Backend ueber SSH.
type Host struct {
	cfg Config

	mu        sync.Mutex
	manifest  *bundle.Manifest // nil, bis ein Paket geladen ist
	bundleDir string
	cleanup   func()
	choice    bundlesource.Request
	uploaded  string
	resolved  *hostapi.ResolvedInfo

	client  *transport.Client
	pending *selection.Selection
	// expertBuilding ist wahr, solange ein Probebau laeuft. Ein zweiter
	// Bau bekommt BUSY.
	expertBuilding bool
	// expertSession sind die Berichte der Probebaue dieser Sitzung, Schluessel
	// ist Domain-Arch. Sie ueberschreiben die Berichte aus dem Cache.
	expertSession map[string]expert.Report
	// hacsSession sind die HACS-Probebaue dieser Sitzung, Schluessel ist die Domain.
	hacsSession map[string]expert.Report

	creds *savedCredentials

	// sudoPassword gilt fuer die laufende Verbindung und liegt nur im
	// Speicher. Es dient dazu, einmalig passwortloses sudo einzurichten.
	sudoPassword string

	// allowOnlineDeps: der Betreiber hat freigegeben, dass der Node die
	// Python-Abhaengigkeiten aus dem Netz holt, weil seine Python-ABI nicht
	// zu den Wheels des Pakets passt. Gilt fuer die laufende Sitzung.
	allowOnlineDeps bool
	// abiTolerated: bei der letzten Pruefung wich die Python-ABI des Nodes vom
	// Paket ab und wurde mit Freigabe durchgelassen. Schritt 50 laeuft dann
	// im Installer (steps.RunOptions.OnlineDeps).
	abiTolerated bool
	// packageChoices: die Antworten auf PACKAGE_UNAVAILABLE je Paketname
	// ("repo" oder "skip"). Gelten fuer die laufende Sitzung.
	packageChoices map[string]string

	// mediaMu schuetzt mediaW. mediaStart ist der Schreibstart; nil heisst
	// der echte Schreiber, Tests ersetzen ihn.
	mediaMu    sync.Mutex
	mediaW     *media.Writer
	mediaStart func(context.Context, media.WriteRequest) error

	// wifiSeen sammelt die Netze in Reichweite ueber mehrere Abfragen.
	wifiSeen media.WifiMemory

	// mediaCache ersetzt den Zwischenspeicher des Katalogs. nil heisst der echte
	// Zwischenspeicher in MediaDir; Tests setzen ihn auf einen lokalen Stand.
	mediaCache *media.Cache

	// haCatalog is the Home Assistant ports catalog this session has loaded.
	haCatalog *haPortsCatalog
}

// onlineDepsNeeded: die Abhaengigkeiten muessen aus dem Netz kommen, weil die
// Python-ABI abweicht und der Betreiber das freigegeben hat.
func (h *Host) onlineDepsNeeded() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.allowOnlineDeps && h.abiTolerated
}

func (h *Host) onlineDepsAllowed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.allowOnlineDeps
}

// New liest das Manifest des Bundles und baut den Wirt.
func New(cfg Config) (*Host, error) {
	if cfg.RemoteBundleDir == "" {
		cfg.RemoteBundleDir = "/var/lib/energy-node-installer/bundle"
	}
	if cfg.RemoteStateDir == "" {
		cfg.RemoteStateDir = "/var/lib/energy-node-installer"
	}
	h := &Host{cfg: cfg, bundleDir: cfg.BundleDir}
	h.creds = loadCredentials(cfg.Credentials)
	manifest, err := bundle.LoadManifest(cfg.BundleDir)
	switch {
	case err == nil:
		h.manifest = manifest
	case isManifestMissing(err):
		// Ohne mitgeliefertes Bundle startet der Wirt trotzdem; die
		// Paketauswahl liefert eines, bevor es gebraucht wird.
	default:
		return nil, err
	}
	return h, nil
}

func isManifestMissing(err error) bool {
	var bundleErr *bundle.Error
	return errors.As(err, &bundleErr) && bundleErr.Code == bundle.FaultManifestMissing
}

func (h *Host) Describe() hostapi.Description {
	h.mu.Lock()
	manifest, resolved, creds := h.manifest, h.resolved, h.creds.view()
	h.mu.Unlock()
	entryPoints := []string{"install", "redeploy", "diagnose"}
	if h.cfg.MediaDir != "" {
		entryPoints = append([]string{"media"}, entryPoints...)
	}
	description := hostapi.Description{
		Host:            hostapi.HostInstaller,
		EntryPoints:     entryPoints,
		NeedsConnection: true,
		Credentials:     creds,
	}
	if manifest != nil {
		description.BundleVersion, description.BundleArch = manifest.Version, manifest.Arch
	}
	if h.cfg.Resolver != nil {
		description.Package = h.packageInfo(manifest, resolved)
	}
	return description
}

// loaded gibt das geladene Manifest und Bundle-Verzeichnis zurueck, oder einen
// NO_PACKAGE-Fehler wenn noch nichts geladen wurde.
func (h *Host) loaded() (*bundle.Manifest, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.manifest == nil {
		return nil, "", &hostapi.Error{Code: "NO_PACKAGE", Status: http.StatusConflict}
	}
	return h.manifest, h.bundleDir, nil
}

// manifestOrEmpty gibt das Manifest zurueck, oder nil und keine Fehler wenn
// noch nichts geladen wurde (fuer EvaluatePreflight).
func (h *Host) manifestOrEmpty() *bundle.Manifest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.manifest
}

func (h *Host) Connect(ctx context.Context, req hostapi.ConnectRequest) (hostapi.ConnectResult, error) {
	store := transport.NewHostKeyStore(h.cfg.KnownHostsPath)

	var offered string
	callback, err := store.Callback(func(hostname, fingerprint string) (bool, error) {
		offered = fingerprint
		// Bestaetigt der Betreiber genau diesen Fingerabdruck, wird gepinnt;
		// sonst wird abgelehnt und die Oberflaeche zeigt ihn zur Bestaetigung.
		return req.AcceptFingerprint != "" && req.AcceptFingerprint == fingerprint, nil
	})
	if err != nil {
		return hostapi.ConnectResult{}, &hostapi.Error{Code: "BACKEND_ERROR", Detail: err.Error()}
	}

	secret := req.Secret
	if req.UseSavedSecret && req.Kind != hostapi.AuthKey {
		h.mu.Lock()
		saved, ok := h.creds.secret(req.Host, req.User)
		h.mu.Unlock()
		if !ok {
			return hostapi.ConnectResult{}, &hostapi.Error{Code: CodeCredentialsMissing, Status: http.StatusBadRequest}
		}
		secret = saved
	}

	cfg := transport.Config{Host: req.Host, User: req.User, HostKeyCallback: callback, HostKeyAlgorithms: store.Algorithms(req.Host)}
	switch req.Kind {
	case hostapi.AuthKey:
		key, err := readKeyFile(req.KeyPath)
		if err != nil {
			return hostapi.ConnectResult{}, &hostapi.Error{Code: "KEYFILE_UNREADABLE", Detail: err.Error(), Status: http.StatusBadRequest}
		}
		cfg.PrivateKeyPEM = key
	default:
		cfg.Password = secret
	}

	client, err := transport.Dial(ctx, cfg)
	if err != nil {
		if offered != "" && req.AcceptFingerprint == "" {
			return hostapi.ConnectResult{}, &hostapi.Error{Code: "HOSTKEY_UNKNOWN", Detail: offered, Status: http.StatusConflict}
		}
		if strings.Contains(err.Error(), "key mismatch") || strings.Contains(err.Error(), "knownhosts: key mismatch") {
			return hostapi.ConnectResult{}, &hostapi.Error{Code: "HOSTKEY_CHANGED", Detail: err.Error(), Status: http.StatusConflict}
		}
		return hostapi.ConnectResult{}, &hostapi.Error{Code: "AUTH_FAILED", Detail: err.Error(), Status: http.StatusUnauthorized}
	}

	h.attachClient(client)
	h.mu.Lock()
	h.sudoPassword = sudoPasswordFor(req, secret)
	h.mu.Unlock()

	// Erst nach der gelungenen Anmeldung merken: ein falsches Passwort landet
	// nie im Schluesselbund.
	h.mu.Lock()
	notice := h.creds.remember(req, secret)
	h.mu.Unlock()

	return hostapi.ConnectResult{Connected: true, Host: req.Host, User: req.User, CredentialsError: notice}, nil
}

// attachClient macht client zur aktuellen Verbindung. Eine noch nicht
// gelaufene Auswahl gehoert zum vorigen Geraet und faellt weg, sonst
// zeigte die Vorschau eines anderen Nodes dessen Aenderung an.
func (h *Host) attachClient(client *transport.Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client != nil {
		_ = h.client.Close()
	}
	h.client = client
	h.pending = nil
}

func (h *Host) GenerateKeypair(ctx context.Context) (hostapi.KeypairResult, error) {
	client, err := h.connected()
	if err != nil {
		return hostapi.KeypairResult{}, err
	}
	privatePath, publicLine, err := GenerateEd25519(h.cfg.IdentityDir)
	if err != nil {
		return hostapi.KeypairResult{}, &hostapi.Error{Code: "BACKEND_ERROR", Detail: err.Error()}
	}
	// Anhaengen statt ersetzen, und ohne Duplikat: grep -qxF prueft die ganze
	// Zeile. Ein zweiter Lauf legt keine zweite Zeile an.
	command := transport.BuildCommand(nil, fmt.Sprintf(
		"mkdir -p ~/.ssh && chmod 700 ~/.ssh && touch ~/.ssh/authorized_keys && chmod 600 ~/.ssh/authorized_keys && "+
			"grep -qxF %s ~/.ssh/authorized_keys || printf '%%s\\n' %s >> ~/.ssh/authorized_keys",
		transport.ShellQuote(publicLine), transport.ShellQuote(publicLine)))
	var out strings.Builder
	if err := client.Run(ctx, command, &out, &out); err != nil {
		return hostapi.KeypairResult{}, &hostapi.Error{Code: "AUTHORIZED_KEYS_FAILED", Detail: out.String()}
	}
	return hostapi.KeypairResult{PublicKey: publicLine, PrivatePath: privatePath, Installed: true}, nil
}

// PreflightFacts ist die Ausgabe von preflight.sh (Vertrag 4).
type PreflightFacts struct {
	OSID                   string `json:"os_id"`
	OSVersionID            string `json:"os_version_id"`
	Arch                   string `json:"arch"`
	PythonABI              string `json:"python_abi"`
	PythonVersion          string `json:"python_version"`
	DiskFreeMB             int64  `json:"disk_free_mb"`
	SudoNopasswd           bool   `json:"sudo_nopasswd"`
	Internet               bool   `json:"internet"`
	Installed              bool   `json:"installed"`
	InstalledBundleVersion string `json:"installed_bundle_version"`
	OSPrettyName           string `json:"os_pretty_name"`
	DiskTotalMB            int64  `json:"disk_total_mb"`
	Timezone               string `json:"timezone"`
}

// EvaluatePreflight bewertet die Tatsachen des Node gegen das Manifest. Das
// ist die einzige eigene Entscheidung dieses Pakets - und sie ist bewusst eine
// reine Funktion, damit sie ohne SSH pruefbar ist.
func (h *Host) EvaluatePreflight(facts PreflightFacts) *hostapi.Precheck {
	view := &hostapi.Precheck{
		OSID: facts.OSID, OSVersionID: facts.OSVersionID, Arch: facts.Arch,
		PythonABI: facts.PythonABI, PythonVersion: facts.PythonVersion,
		DiskFreeMB: facts.DiskFreeMB, SudoNopasswd: facts.SudoNopasswd,
		Internet: facts.Internet, Installed: facts.Installed,
		InstalledBundleVersion: facts.InstalledBundleVersion,
		OSPrettyName:           facts.OSPrettyName, DiskTotalMB: facts.DiskTotalMB, Timezone: facts.Timezone,
	}
	manifest := h.manifestOrEmpty()
	if manifest != nil {
		for _, machine := range manifest.UnameMachine {
			if machine == facts.Arch {
				view.ArchOK = true
				break
			}
		}
		view.PythonABIOK = manifest.PythonABI == "" || manifest.PythonABI == facts.PythonABI
	}
	view.DiskOK = facts.DiskFreeMB >= MinDiskFreeMB

	if !view.ArchOK {
		view.Blocking = append(view.Blocking, "ARCH_MISMATCH")
	}
	if !view.PythonABIOK {
		// Mit Freigabe des Betreibers holt der Node die Abhaengigkeiten aus
		// dem Netz; das braucht aber einen Internetzugang.
		if h.onlineDepsAllowed() && facts.Internet {
			view.Warnings = append(view.Warnings, "PYTHON_ABI_ONLINE")
		} else {
			view.Blocking = append(view.Blocking, "PYTHON_ABI_MISMATCH")
		}
	}
	if !view.DiskOK {
		view.Warnings = append(view.Warnings, "DISK_LOW")
	}
	if !facts.SudoNopasswd {
		view.Warnings = append(view.Warnings, "SUDO_PASSWORD_REQUIRED")
	}
	if !facts.Internet {
		view.Warnings = append(view.Warnings, "NO_INTERNET")
	}
	if facts.Timezone == "Etc/UTC" || facts.Timezone == "UTC" {
		view.Warnings = append(view.Warnings, "TIMEZONE_UTC")
	}
	return view
}

func (h *Host) Precheck(ctx context.Context) (*hostapi.Precheck, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	// /var/lib is root-owned 0755, so on a node that has never had this
	// installer run before, plain SFTP's mkdir of RemoteStateDir (for
	// preflight.sh below, and later for the selection and secrets steps
	// upload) fails with EACCES. Grant the connecting user ownership first,
	// exactly like the developer CLI does before its own first upload
	// (internal/devcli.defaultProvisionRemoteStateDir) - passwordless sudo is
	// already a hard precondition of this whole installer.
	if err := h.provision(ctx, client); err != nil {
		return nil, err
	}
	// loaded() gibt manifest und bundleDir, oder einen Fehler wenn noch nicht
	// geladen. Die Reihenfolge (connected, provision, dann loaded) ist bewusst,
	// damit precheck_provision_test.go den Fehler der Bereitstellung vor
	// "kein Bundle" sieht.
	_, bundleDir, err := h.loaded()
	if err != nil {
		return nil, err
	}
	// preflight.sh liegt im Bundle unter bootstrap/ - make_bundle.sh kopiert
	// scripts/bootstrap/ vollstaendig dorthin, eine Aenderung an Komponente B
	// braucht es dafuer nicht.
	local := path.Join(bundleDir, "bootstrap", "preflight.sh")
	remote := path.Join(h.cfg.RemoteStateDir, "preflight.sh")
	if err := client.UploadFile(local, remote, 0o755); err != nil {
		return nil, &hostapi.Error{Code: "PREFLIGHT_UPLOAD_FAILED", Detail: err.Error()}
	}
	var stdout, stderr strings.Builder
	command := transport.BuildCommand(map[string]string{"EN_STATE_DIR": h.cfg.RemoteStateDir}, "bash "+remote)
	if err := client.Run(ctx, command, &stdout, &stderr); err != nil {
		return nil, &hostapi.Error{Code: "PREFLIGHT_FAILED", Detail: stderr.String()}
	}
	var facts PreflightFacts
	if err := json.Unmarshal([]byte(strings.TrimSpace(stdout.String())), &facts); err != nil {
		return nil, &hostapi.Error{Code: "PREFLIGHT_UNREADABLE", Detail: err.Error()}
	}
	return h.EvaluatePreflight(facts), nil
}

func (h *Host) Manifest(ctx context.Context) (*hostapi.ManifestView, error) {
	manifest, bundleDir, err := h.loaded()
	if err != nil {
		return nil, err
	}
	view := &hostapi.ManifestView{
		BundleVersion: manifest.Version,
		PythonABI:     manifest.PythonABI,
		TargetUser:    manifest.TargetUser,
		TargetBase:    manifest.TargetBase,
		Components:    manifest.Components,
		HasCaddy:      manifest.Caddy != nil,
	}
	if len(manifest.UnameMachine) > 0 {
		view.Arch = manifest.UnameMachine[0]
	}
	for _, step := range manifest.Steps {
		view.Steps = append(view.Steps, hostapi.StepView{
			ID: step.ID, ServiceID: step.ServiceID, Dir: step.Dir, Unit: step.Unit,
			Optional: step.Optional, Default: step.Default, Kind: step.Kind,
			Requires: step.Requires, FirstInstallOnly: step.FirstInstallOnly, HAPorts: step.HAPorts,
		})
	}
	view.BundleBytes, view.WheelCount, view.UnitCount, view.TemplateCount = bundleStats(bundleDir, manifest.Files)
	return view, nil
}

func (h *Host) Selection(ctx context.Context) (*hostapi.SelectionView, error) {
	// Eine per PUT gespeicherte Auswahl gilt bis zum naechsten Lauf, der sie
	// erst auf das Geraet schreibt. Ohne diesen Zweig zeigte die Vorschau
	// nach "Auswahl uebernehmen" wieder den alten Stand vom Node.
	if pending := h.pendingSelection(); pending != nil {
		return selectionView(pending, "pending"), nil
	}
	if current := h.currentSelection(); current != nil {
		return current, nil
	}
	manifest, _, err := h.loaded()
	if err != nil {
		return nil, err
	}
	defaults := selection.DefaultFor(manifest)
	return selectionView(defaults, "manifest-default"), nil
}

// selectionView turns a selection into the view of the web UI. The lists
// are never nil.
func selectionView(sel *selection.Selection, source string) *hostapi.SelectionView {
	view := &hostapi.SelectionView{
		Steps:                sel.Steps,
		HAPorts:              sel.HAPorts,
		Source:               source,
		HAPortsExpert:        selection.NormalizeHAPorts(sel.HAPortsExpert),
		ExpertDevices:        sel.ExpertDevices,
		HAPortsExpertPolling: sel.HAPortsExpertPolling,
	}
	if len(sel.HAPortsExpertSources) > 0 {
		view.HAPortsExpertSources = make(map[string]hostapi.ExpertSource, len(sel.HAPortsExpertSources))
		for domain, src := range sel.HAPortsExpertSources {
			view.HAPortsExpertSources[domain] = hostapi.ExpertSource{
				Kind: src.Kind, Repo: src.Repo, Commit: src.Commit, ConfirmedCommit: src.ConfirmedCommit,
			}
		}
	}
	return view
}

// pendingSelection liefert die gespeicherte, noch nicht gelaufene Auswahl
// oder nil.
func (h *Host) pendingSelection() *selection.Selection {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pending
}

// SaveSelection keeps the selection for the next run. A nil expert list keeps
// the expert-mode part of the current selection, the pending one or the
// node's. Otherwise expert and devices replace it. A nil polling map keeps the
// stored polling blocks, an empty one deletes them.
func (h *Host) SaveSelection(ctx context.Context, stepsMap map[string]bool, haPorts, expert []string, devices map[string]json.RawMessage, sources map[string]hostapi.ExpertSource, polling map[string]json.RawMessage) error {
	next := &selection.Selection{Steps: stepsMap, HAPorts: haPorts}
	var current *selection.Selection
	if expert == nil || sources == nil || polling == nil {
		current = h.effectiveSelection()
	}
	if expert == nil {
		if current != nil {
			next.HAPortsExpert = current.HAPortsExpert
			next.ExpertDevices = current.ExpertDevices
		}
	} else {
		next.HAPortsExpert = expert
		next.ExpertDevices = devices
	}
	if sources == nil {
		if current != nil {
			next.HAPortsExpertSources = current.HAPortsExpertSources
		}
	} else {
		next.HAPortsExpertSources = make(map[string]selection.ExpertSource, len(sources))
		for domain, src := range sources {
			next.HAPortsExpertSources[domain] = selection.ExpertSource{
				Kind: src.Kind, Repo: src.Repo, Commit: src.Commit, ConfirmedCommit: src.ConfirmedCommit,
			}
		}
	}
	if polling == nil {
		if current != nil {
			next.HAPortsExpertPolling = current.HAPortsExpertPolling
		}
	} else {
		next.HAPortsExpertPolling = polling
	}
	valid, err := selection.Validate(next)
	if err != nil {
		return selectionFailure(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pending = valid
	return nil
}

// effectiveSelection is the pending selection, or else the node's, or nil.
func (h *Host) effectiveSelection() *selection.Selection {
	if pending := h.pendingSelection(); pending != nil {
		return pending
	}
	return nodeSelection(h)
}

// selectionFailure maps a refused selection to a 400 with its code.
func selectionFailure(err error) error {
	var selErr *selection.Error
	if errors.As(err, &selErr) {
		return &hostapi.Error{Code: selErr.Code, Detail: selErr.Detail, Status: http.StatusBadRequest}
	}
	return err
}

func (h *Host) Plan(ctx context.Context) (*hostapi.PlanView, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	manifest, _, err := h.loaded()
	if err != nil {
		return nil, err
	}
	preview, err := previewPlan(ctx, client, h.cfg.RemoteBundleDir, h.cfg.RemoteStateDir, manifest.Version, h.pendingSelection())
	if err != nil {
		return nil, &hostapi.Error{Code: "PLAN_FAILED", Detail: err.Error()}
	}
	view := &hostapi.PlanView{BundleVersion: preview.BundleVersion, Components: map[string]hostapi.ComponentDelta{}}
	for _, step := range preview.Steps {
		ps := hostapi.PlanStep{
			ID: step.ID, State: step.State, Optional: step.Optional,
			Selected: step.Selected, Unit: step.Unit,
			To: step.To, Restart: step.Restart,
		}
		if step.From != nil {
			ps.From = *step.From
		}
		view.Steps = append(view.Steps, ps)
	}
	for name, versions := range preview.Components {
		view.Components[name] = hostapi.ComponentDelta{From: versions.From, To: versions.To}
	}
	view.ApplySteps = h.applyList(manifest)
	return view, nil
}

// previewPlan is a seam for tests; production always runs steps.Preview.
var previewPlan = steps.Preview

// applyList returns the steps an apply-selection run executes, or nil when
// there is none to run. It needs the installed node package, a pending
// selection and a selection read from the node. The steps are the ones whose
// effective state differs between the node and the pending selection.
func (h *Host) applyList(manifest *bundle.Manifest) []string {
	h.mu.Lock()
	resolved := h.resolved
	h.mu.Unlock()
	if resolved == nil || resolved.Kind != string(bundlesource.KindNode) || !resolved.Installed {
		return nil
	}
	pending := h.pendingSelection()
	if pending == nil {
		return nil
	}
	current := nodeSelection(h)
	if current == nil {
		return nil
	}
	return ApplySteps(manifest, current, pending)
}

// nodeSelection is a seam for tests; production always runs
// (*Host).readNodeSelection, which reads the selection from the node.
var nodeSelection = (*Host).readNodeSelection

// applyEntries returns the manifest entries for ids, in the order of ids.
func applyEntries(manifest *bundle.Manifest, ids []string) []bundle.StepEntry {
	var list []bundle.StepEntry
	for _, id := range ids {
		if entry, ok := manifest.StepByID(id); ok {
			list = append(list, entry)
		}
	}
	return list
}

// readInstalledManifest is a seam for tests; production always runs
// steps.ReadInstalledManifest.
var readInstalledManifest = steps.ReadInstalledManifest

// Changelog implements hostapi.ChangelogProvider: what the loaded package
// changes (its changelog.json, read from the local copy of the bundle) next to
// what the node has installed (the installed-manifest.json on the node). The
// second half needs the connection; the preview screen that asks is only
// reachable after connecting.
func (h *Host) Changelog(ctx context.Context) (*hostapi.ChangelogView, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	manifest, bundleDir, err := h.loaded()
	if err != nil {
		return nil, err
	}
	document, err := hostapi.ReadChangelogDocument(bundleDir)
	if err != nil {
		return nil, err
	}
	raw, err := readInstalledManifest(ctx, client, h.cfg.RemoteStateDir)
	if err != nil {
		return nil, &hostapi.Error{Code: "CHANGELOG_FAILED", Detail: err.Error()}
	}
	view := &hostapi.ChangelogView{BundleVersion: manifest.Version, Installed: map[string]string{}, Document: document}
	if raw != nil {
		if installed, err := hostapi.InstalledVersions(raw); err == nil {
			view.Installed = installed
		}
	}
	return view, nil
}

func (h *Host) Run(ctx context.Context, req hostapi.RunRequest, sink hostapi.Sink) error {
	if req.Mode == hostapi.ModePrepare {
		if req.AllowOnlineDeps {
			h.mu.Lock()
			h.allowOnlineDeps = true
			h.mu.Unlock()
		}
		if err := h.rememberPackageChoices(req.PackageChoices); err != nil {
			return err
		}
		return h.prepare(ctx, sink, req.ForceFullTransfer)
	}
	client, err := h.connected()
	if err != nil {
		return err
	}
	manifest, _, err := h.loaded()
	if err != nil {
		return err
	}
	list := manifest.Steps
	if req.Mode == hostapi.ModeApplySelection {
		list = applyEntries(manifest, h.applyList(manifest))
		if len(list) == 0 {
			return &hostapi.Error{Code: "APPLY_NOT_AVAILABLE", Status: http.StatusConflict}
		}
	} else if req.Only != "" {
		entry, ok := manifest.StepByID(req.Only)
		if !ok {
			return &hostapi.Error{Code: "UNKNOWN_STEP", Detail: req.Only, Status: http.StatusBadRequest}
		}
		list = []bundle.StepEntry{entry}
	}
	if repairsPair(req) {
		// A new broker password is written by step 20 and read by step 60,
		// so both run as a pair, and both need the user the node names.
		if req.MQTTUser == "" {
			user, err := steps.NodeMQTTUser(ctx, steps.RunOptions{Client: client})
			if err != nil {
				return err
			}
			req.MQTTUser = user
		}
		list = repairList(*manifest, req)
	}

	opts := steps.RunOptions{
		Client:          client,
		RemoteBundleDir: h.cfg.RemoteBundleDir,
		RemoteStateDir:  h.cfg.RemoteStateDir,
		BundleVersion:   manifest.Version,
		TargetUser:      firstNonEmpty(req.TargetUser, manifest.TargetUser),
		TargetBase:      firstNonEmpty(req.TargetBase, manifest.TargetBase),
		MQTTUser:        req.MQTTUser,
		RestartAll:      req.RestartAll,
		Force:           forceStamps(req),
		OnlineDeps:      h.onlineDepsNeeded(),
		Steps:           list,
		Selection:       h.selectionForRun(),
		Secrets: &steps.Secrets{
			MQTTPassword:    req.MQTTPassword,
			AdminPassword:   req.AdminPassword,
			AdminUser:       req.AdminUser(),
			DashboardSeed:   req.DashboardSeed(),
			HotspotPassword: hotspotPasswordFor(req),
		},
		OnMarker: func(marker steps.Marker) {
			sink.Marker(marker.StepID, markerState(marker.Kind), marker.Detail)
		},
		OnLog: func(stepID, line string) { sink.Log(stepID, line) },
	}
	if listHasStep(list, haPortsStep) {
		if err := h.stageHAPorts(ctx, client, opts.Selection, sink); err != nil {
			return err
		}
	}
	if err := runSteps(ctx, opts); err != nil {
		var failure *steps.StepFailure
		if errors.As(err, &failure) {
			return &hostapi.Error{Code: failure.Code, Detail: "Schritt " + failure.StepID}
		}
		return err
	}
	h.recordAfterFullRun(ctx, client, req.Only, sink)
	return nil
}

// repairList is the step list for a repair. A repair of step 20 or 60 that
// carries a new MQTT password runs the pair 20 and 60 in that order, because
// the broker and the dashboard must agree on the password. Any other repair
// runs only the step it names.
func repairList(manifest bundle.Manifest, req hostapi.RunRequest) []bundle.StepEntry {
	if repairsPair(req) {
		var pair []bundle.StepEntry
		for _, id := range []string{"20", "60"} {
			if entry, ok := manifest.StepByID(id); ok {
				pair = append(pair, entry)
			}
		}
		return pair
	}
	entry, ok := manifest.StepByID(req.Only)
	if !ok {
		return nil
	}
	return []bundle.StepEntry{entry}
}

// hotspotPasswordFor is the hotspot password step 67 may take. Only a first
// install carries it; redeploy, repair and prepare never pass it on.
func hotspotPasswordFor(req hostapi.RunRequest) string {
	if req.Mode != hostapi.ModeInstall {
		return ""
	}
	return req.HotspotPassword
}

// repairsPair reports whether a repair of step 20 or 60 carries a new MQTT
// password, which makes it a repair of the broker and dashboard pair.
func repairsPair(req hostapi.RunRequest) bool {
	return req.Mode == hostapi.ModeRepair && req.MQTTPassword != "" && (req.Only == "20" || req.Only == "60")
}

// forceStamps reports whether the steps ignore their stamps and run anyway.
// A first setup runs every step, and so does a repair: the operator asked for
// the step to be fixed, so an existing stamp must not skip it. An update
// (install with Only set, redeploy) keeps the stamps and skips what is done.
func forceStamps(req hostapi.RunRequest) bool {
	switch req.Mode {
	case hostapi.ModeRepair:
		return true
	case hostapi.ModeInstall:
		return req.Only == ""
	}
	return false
}

// runSteps is a seam for tests; production always runs steps.Run.
var runSteps = steps.Run

// recordInstalled is a seam for tests; production always runs
// steps.RecordInstalled.
var recordInstalled = steps.RecordInstalled

// recordAfterFullRun stores the applied manifest on the node once a full run
// finished. A single-step run (only != "") never records: the other steps
// were not touched, so the node is not at this bundle version yet. A failure
// here is only a warning -- every step succeeded and re-running is idempotent
// -- but the operator should see that the next preview will show no "von".
func (h *Host) recordAfterFullRun(ctx context.Context, client *transport.Client, only string, sink hostapi.Sink) {
	if only != "" {
		return
	}
	if err := recordInstalled(ctx, client, h.cfg.RemoteBundleDir, h.cfg.RemoteStateDir); err != nil {
		sink.Log("", "Warning: could not record installed-manifest.json: "+err.Error())
	}
}

func (h *Host) Diagnose(ctx context.Context) (*hostapi.DiagnoseView, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	manifest, _, err := h.loaded()
	if err != nil {
		return nil, err
	}
	report, err := diag.Run(ctx, client, h.cfg.RemoteBundleDir, h.cfg.RemoteStateDir, manifest.Version)
	if err != nil {
		return nil, &hostapi.Error{Code: "DIAGNOSE_FAILED", Detail: err.Error()}
	}
	return diagnoseView(report, manifest.Steps), nil
}

// DiagnoseStream startet diagnose.sh --stream und meldet nach jedem fertigen
// Abschnitt den Stand mit den noch offenen Abschnitten.
func (h *Host) DiagnoseStream(ctx context.Context, emit func(hostapi.DiagnoseProgress)) error {
	client, err := h.connected()
	if err != nil {
		return err
	}
	manifest, _, err := h.loaded()
	if err != nil {
		return err
	}
	err = diag.RunStream(ctx, client, h.cfg.RemoteBundleDir, h.cfg.RemoteStateDir, manifest.Version, func(report *diag.Report, pending []string) {
		emit(hostapi.DiagnoseProgress{View: hostapi.PartialView(diagnoseView(report, manifest.Steps), pending), Pending: pending})
	})
	if err != nil {
		return &hostapi.Error{Code: "DIAGNOSE_FAILED", Detail: err.Error()}
	}
	return nil
}

// diagnoseView baut die Ansicht aus einem Bericht. Diagnose und der Strom
// nutzen dieselbe Abbildung, damit beide dieselben Felder setzen.
func diagnoseView(report *diag.Report, steps []bundle.StepEntry) *hostapi.DiagnoseView {
	view := &hostapi.DiagnoseView{
		BundleVersion:  report.BundleVersion,
		Units:          report.Units,
		Ports:          report.Ports,
		RebootRequired: report.RebootRequired,
		SystemUpdates:  systemUpdatesView(report.SystemUpdates),
	}
	view.Versions, view.Devices = installedInfo(report)
	for _, check := range report.Checklist(steps) {
		view.Checks = append(view.Checks, hostapi.Check{
			Name: check.Name, OK: check.OK, Detail: check.Detail, RetryStepID: check.RetryStepID,
			Group: check.Group, Subject: check.Subject, Severity: check.Severity, Needs: check.Needs,
		})
	}
	return view
}

// Hotspot reads the emergency hotspot's credentials from the node. A missing
// hotspot.json gives nil and no error; a broken one is HOTSPOT_UNREADABLE.
func (h *Host) Hotspot(ctx context.Context) (*hostapi.HotspotView, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	hotspot, err := steps.ReadHotspot(ctx, steps.RunOptions{Client: client})
	if err != nil {
		return nil, &hostapi.Error{Code: "HOTSPOT_UNREADABLE", Status: http.StatusInternalServerError}
	}
	if hotspot == nil {
		return nil, nil
	}
	return &hostapi.HotspotView{SSID: hotspot.SSID, Password: hotspot.Password}, nil
}

// installedInfo carries diagnose.sh's information parts into the view:
// Versions stays nil without an installed manifest, and a device list stays
// nil (JSON null) when its device file was unreadable, so the UI can tell
// that apart from a service without devices.
func installedInfo(report *diag.Report) (*hostapi.DiagnoseVersions, map[string][]hostapi.DeviceEntry) {
	var versions *hostapi.DiagnoseVersions
	if len(report.Versions.Components) > 0 || len(report.Versions.Services) > 0 {
		versions = &hostapi.DiagnoseVersions{Components: report.Versions.Components, Services: report.Versions.Services}
	}
	if len(report.Devices) == 0 {
		return versions, nil
	}
	devices := map[string][]hostapi.DeviceEntry{}
	for unit, list := range report.Devices {
		var entries []hostapi.DeviceEntry
		if list != nil {
			entries = []hostapi.DeviceEntry{}
			for _, device := range list {
				entries = append(entries, hostapi.DeviceEntry{ID: device.ID, Name: device.Name})
			}
		}
		devices[unit] = entries
	}
	return versions, devices
}

// SystemUpdates implements hostapi.SystemUpdatesProvider: the bundle's
// apt_pending.py on the node, asked only when the operator wants it (the
// preview does not wait for it). refresh runs apt-get update through sudo
// first.
func (h *Host) SystemUpdates(ctx context.Context, refresh bool) (*hostapi.SystemUpdates, error) {
	client, err := h.connected()
	if err != nil {
		return nil, err
	}
	return systemUpdatesResult(steps.QuerySystemUpdates(ctx, client, h.cfg.RemoteBundleDir, refresh))
}

// systemUpdatesResult maps the helper's answer: a failed apt-get update
// becomes APT_UPDATE_FAILED with apt's message (the same fault text step 15
// uses), any other failure SYSTEM_UPDATES_FAILED.
func systemUpdatesResult(updates *steps.SystemUpdates, err error) (*hostapi.SystemUpdates, error) {
	var refreshFailed *steps.RefreshFailedError
	if errors.As(err, &refreshFailed) {
		return nil, &hostapi.Error{Code: "APT_UPDATE_FAILED", Detail: refreshFailed.Detail, Status: http.StatusBadGateway}
	}
	if err != nil {
		return nil, &hostapi.Error{Code: "SYSTEM_UPDATES_FAILED", Detail: err.Error(), Status: http.StatusBadGateway}
	}
	return systemUpdatesView(updates), nil
}

// systemUpdatesView carries apt_pending.py's report into the views. nil
// (apt-get missing or failed) stays nil, so the UI shows no count instead of
// a wrong "up to date".
func systemUpdatesView(updates *steps.SystemUpdates) *hostapi.SystemUpdates {
	if updates == nil {
		return nil
	}
	view := &hostapi.SystemUpdates{Count: updates.Count, CheckedAt: updates.CheckedAt}
	for _, p := range updates.Packages {
		view.Packages = append(view.Packages, hostapi.SystemPackage{Name: p.Name, From: p.From, To: p.To})
	}
	return view
}

func (h *Host) connected() (*transport.Client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.client == nil {
		return nil, &hostapi.Error{Code: "NOT_CONNECTED", Status: http.StatusConflict}
	}
	return h.client, nil
}

// currentSelection liest selection.json vom Node, wenn eine Verbindung
// besteht. Fehlt die Datei auf dem Node oder besteht keine Verbindung, ist
// das kein Fehler - eine frische Installation hat noch keine eigene Auswahl.
func (h *Host) currentSelection() *hostapi.SelectionView {
	sel := h.readNodeSelection()
	if sel == nil {
		return nil
	}
	return selectionView(sel, "node")
}

// readNodeSelection returns the whole selection.json of the node, expert-mode
// entries included, or nil when it cannot be read.
func (h *Host) readNodeSelection() *selection.Selection {
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return nil
	}
	tmp, err := os.CreateTemp("", "energy-node-selection-*.json")
	if err != nil {
		return nil
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	remote := path.Join(h.cfg.RemoteStateDir, "selection.json")
	if err := client.DownloadFile(remote, tmp.Name()); err != nil {
		return nil
	}
	sel, err := selection.Load(tmp.Name())
	if err != nil {
		return nil
	}
	return sel
}

// selectionForRun liefert die Auswahl, mit der der naechste Lauf startet:
// die in dieser Sitzung gemerkte (PUT /api/selection), sonst die vom Node,
// sonst die Vorgaben des Manifests.
func (h *Host) selectionForRun() *selection.Selection {
	if pending := h.pendingSelection(); pending != nil {
		return pending
	}
	if current := nodeSelection(h); current != nil {
		return current
	}
	manifest, _, _ := h.loaded()
	if manifest == nil {
		// Sollte nicht vorkommen, da wir hier nur von Run() kommen,
		// das loaded() vorher prueft.
		return &selection.Selection{}
	}
	return selection.DefaultFor(manifest)
}

// readKeyFile liest eine private Schluesseldatei vom Rechner des
// Betreibers (Kind == AuthKey).
func readKeyFile(keyPath string) ([]byte, error) {
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, fmt.Errorf("host: Schluesseldatei %s: %w", keyPath, err)
	}
	return data, nil
}

func markerState(kind steps.Kind) string {
	switch kind {
	case steps.Begin:
		return "begin"
	case steps.OK:
		return "ok"
	case steps.Skip:
		return "skip"
	default:
		return "fail"
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// sudoPasswordFor waehlt das Passwort, mit dem sudo auf dem Node einmalig
// eingerichtet wird: das SSH-Passwort. Bei Schluesseldatei gibt es keins; die
// Oberflaeche fragt dann bei SUDO_REQUIRED nach (EnableSudo).
func sudoPasswordFor(req hostapi.ConnectRequest, secret string) string {
	if req.Kind == hostapi.AuthKey {
		return ""
	}
	return secret
}

// provision richtet passwortloses sudo ein, falls es fehlt, und gibt dem
// Benutzer danach das Statusverzeichnis. Die Reihenfolge ist zwingend: das
// Verzeichnis anzulegen braucht sudo.
func (h *Host) provision(ctx context.Context, client *transport.Client) error {
	if err := ensureSudoNopasswd(ctx, client, h.currentSudoPassword()); err != nil {
		return err
	}
	if err := provisionRemoteStateDir(ctx, client, h.cfg.RemoteStateDir); err != nil {
		return &hostapi.Error{Code: "PREFLIGHT_UPLOAD_FAILED", Detail: err.Error()}
	}
	return nil
}

// provisionRemoteStateDir is a seam for tests; production always runs
// defaultProvisionRemoteStateDir.
var provisionRemoteStateDir = defaultProvisionRemoteStateDir

// defaultProvisionRemoteStateDir grants the connecting user ownership of dir
// before anything is written under it. install -d is idempotent, so calling
// this on every Precheck is safe even once the directory exists and is
// already owned correctly.
func defaultProvisionRemoteStateDir(ctx context.Context, client *transport.Client, dir string) error {
	cmd := fmt.Sprintf(`sudo install -d -o "$(id -un)" -g "$(id -un)" -m 0755 %s`, transport.ShellQuote(dir))
	var discard, stderr strings.Builder
	if err := client.Run(ctx, cmd, &discard, &stderr); err != nil {
		return fmt.Errorf("%w (stderr: %s)", err, stderr.String())
	}
	return nil
}

// bundleStats zaehlt, was die Karte "Was uebertragen wird" zeigt. Eine
// fehlende Datei zaehlt mit, traegt aber keine Bytes bei - die Pruefsummen
// verifiziert ohnehin bundle.Verify, nicht diese Anzeige.
func bundleStats(dir string, files map[string]string) (total int64, wheels, units, templates int) {
	for rel := range files {
		switch {
		case strings.HasPrefix(rel, "wheels/"):
			wheels++
		case strings.HasPrefix(rel, "config/"):
			templates++
		}
		if strings.HasSuffix(rel, ".service") {
			units++
		}
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err == nil {
			total += info.Size()
		}
	}
	return total, wheels, units, templates
}
