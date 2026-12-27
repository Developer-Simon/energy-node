// Package hostapitest liefert ein Backend, das den Vertrag der Schicht 2
// erfuellt, ohne irgendetwas zu tun. Es traegt die Handler-Tests dieses
// Moduls, den Nachweis der Wirt-Neutralitaet (Abnahmekriterium 10) und die
// Browser-Tests aus Plan C-II - und ist zugleich die Vorlage fuer den
// Dashboard-Wirt aus Plan D.
package hostapitest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// FakeStep ist ein Schritt, den ein gespielter Lauf abarbeitet.
type FakeStep struct {
	ID     string
	State  string // "ok", "skip" oder "fail"
	Detail string // Grund bzw. Fehlercode
	Log    []string
}

// FakeNote ist eine übersetzte Nachricht eines Laufs.
type FakeNote struct {
	Key  string
	Args map[string]string
}

// FakeBackend ist ein steuerbares Backend. Jedes Feld darf vor dem Start
// gesetzt werden; die Zeiger-Felder mit Fehlern erzwingen den Fehlerpfad.
type FakeBackend struct {
	mu sync.Mutex

	Description   hostapi.Description
	ConnectResult hostapi.ConnectResult
	ConnectErr    error
	Keypair       hostapi.KeypairResult
	KeypairErr    error
	PrecheckView  *hostapi.Precheck
	PrecheckErr   error
	ManifestView  *hostapi.ManifestView
	ManifestErr   error
	SelectionView *hostapi.SelectionView
	SelectionErr  error
	SaveErr       error
	PlanResult    *hostapi.PlanView
	PlanErr       error
	DiagnoseView  *hostapi.DiagnoseView
	DiagnoseErr   error
	HotspotView   *hostapi.HotspotView
	HotspotErr    error
	HAPortsView   *hostapi.HAPortsView
	HAPortsErr    error
	// ExpertPortsView und ExpertPortsErr steuern GET /api/ha-ports/expert.
	ExpertPortsView *hostapi.ExpertPortsView
	ExpertPortsErr  error
	// BuildReport ist der Bericht von BuildExpertPort (Domain wird die angefragte);
	// BuildErr laesst den Bau scheitern, etwa mit BUSY. LastBuildDomain haelt die Domain des letzten Baus.
	BuildReport     *hostapi.ExpertReport
	BuildErr        error
	LastBuildDomain string
	// ExpertPortsFunc und BuildExpertPortFunc ersetzen die Fixtures oben, wenn
	// gesetzt (nil: Fixture-Verhalten). Ein Wirt mit echtem Bauer haengt hier ein.
	ExpertPortsFunc     func(ctx context.Context) (*hostapi.ExpertPortsView, error)
	BuildExpertPortFunc func(ctx context.Context, domain string) (*hostapi.ExpertReport, error)

	// HACSView und HACSErr steuern GET /api/ha-ports/hacs; LastHACSQuery haelt
	// die Suche des letzten Aufrufs. BuildHACSReport, BuildHACSErr und
	// LastHACSBuild steuern POST /api/ha-ports/hacs/build.
	HACSView      *hostapi.HACSView
	HACSErr       error
	LastHACSQuery string
	HACSFunc      func(ctx context.Context, query string) (*hostapi.HACSView, error)
	// BuildHACSReport ist der Bericht von BuildHACS (Domain wird die angefragte
	// oder die des Repositorys); BuildHACSFunc ersetzt ihn, wenn gesetzt.
	BuildHACSReport *hostapi.ExpertReport
	BuildHACSErr    error
	LastHACSBuild   hostapi.HACSBuildRequest
	BuildHACSFunc   func(ctx context.Context, req hostapi.HACSBuildRequest) (*hostapi.ExpertReport, error)

	// SudoErr laesst EnableSudo scheitern, LastSudoPassword haelt fest, was
	// zuletzt ankam.
	SudoErr          error
	LastSudoPassword string

	// ChangelogView und ChangelogErr steuern GET /api/changelog. Ein nil-View
	// ohne Fehler heisst "dieses Paket hat keinen Changelog".
	ChangelogView *hostapi.ChangelogView
	ChangelogErr  error
	// SystemUpdatesView und SystemUpdatesErr steuern /api/system-updates;
	// SystemUpdatesCalls haelt je Abfrage fest, ob frisch abgerufen wurde.
	SystemUpdatesView  *hostapi.SystemUpdates
	SystemUpdatesErr   error
	SystemUpdatesCalls []bool

	// UnitLogHostname, UnitLogLines und UnitStatuses steuern /api/unit-logs,
	// UnitLogsErr laesst den Strom mit einem Fehler enden. UnitLogsSeen haelt
	// je Verbindung die Anfrage fest.
	UnitLogHostname string
	UnitLogLines    []hostapi.UnitLogLine
	UnitStatuses    []hostapi.UnitStatus
	UnitLogsErr     error
	UnitLogsSeen    []hostapi.UnitLogsRequest
	// UnitLogTick liefert nach dem Vorlauf i = 0, 1, ... je eine weitere Zeile
	// im Abstand UnitLogInterval. ok false beendet die Folge; danach blockiert
	// der Strom bis ctx endet.
	UnitLogTick     func(i int) (hostapi.UnitLogLine, bool)
	UnitLogInterval time.Duration

	// Steps ist das Drehbuch eines Laufs.
	Steps []FakeStep
	// StepDelay laesst einen Lauf langsam genug sein, um ein Abbrechen zu
	// testen. Vorgabe: keine Pause.
	StepDelay time.Duration
	// RunErr wird nach dem Drehbuch zurueckgegeben.
	RunErr error

	// PrepareLog und PrepareErr steuern einen Lauf im Modus prepare.
	PrepareLog   []string
	PrepareNotes []FakeNote
	PrepareErr   error

	// Aufzeichnung fuer Tests.
	LastConnect   hostapi.ConnectRequest
	LastRun       hostapi.RunRequest
	SavedSelected map[string]bool
	// SavedHAPorts is the port list of the last SaveSelection.
	SavedHAPorts []string
	// SavedExpert ist die Expertenliste des letzten SaveSelection, SavedExpertSet
	// sagt, ob der Aufruf sie ueberhaupt setzte (nil heisst: unveraendert lassen).
	SavedExpert        []string
	SavedExpertSet     bool
	SavedExpertDevices map[string]json.RawMessage
	// SavedSources sind die HACS-Quellen des letzten SaveSelection, SavedSourcesSet
	// sagt, ob der Aufruf sie setzte (nil heisst: unveraendert lassen).
	SavedSources    map[string]hostapi.ExpertSource
	SavedSourcesSet bool
	// SavedPolling sind die Abfrage-Bloecke des letzten SaveSelection, SavedPollingSet
	// sagt, ob der Aufruf sie setzte (nil heisst: unveraendert lassen).
	SavedPolling    map[string]json.RawMessage
	SavedPollingSet bool
	Runs            int
	LastPackage     hostapi.PackageSelection
	UploadedName    string
	UploadedBytes   int

	// Medien: die Views liefern die Vorgaben, MediaTaken markiert belegte
	// Rechnernamen, MediaWriteErr laesst den Start scheitern und
	// LastMediaWrite haelt den letzten Auftrag. Den Verlauf des Auftrags
	// steuern die unexportierten Felder (siehe fake_media.go).
	MediaStatusView hostapi.MediaStatus
	// MediaPlatform waehlt die Plattform des Status: "windows" liefert die
	// Links von Windows, "darwin" die von macOS (ohne WLAN-Netze), leer oder
	// "linux" die Vorgabe aus MediaStatusView.
	MediaPlatform    string
	MediaCatalogView hostapi.MediaCatalog
	MediaDriveList   []hostapi.MediaDrive
	MediaTaken       map[string]bool
	MediaWriteErr    error
	LastMediaWrite   hostapi.MediaWriteRequest
	mediaWriting     bool
	mediaCancelled   bool
	mediaPos         int
}

// NewFake liefert eine Attrappe mit brauchbaren Vorgaben: ein Installer-Wirt
// mit drei Einstiegspunkten, zwei Schritten im Drehbuch.
func NewFake() *FakeBackend {
	version := "v1.4.2"
	return &FakeBackend{
		Description: hostapi.Description{
			Host:            hostapi.HostInstaller,
			EntryPoints:     []string{"install", "redeploy", "diagnose"},
			NeedsConnection: true,
			BundleVersion:   version,
			BundleArch:      "armv6",
			Package: &hostapi.PackageInfo{
				Bundled: &hostapi.BundledInfo{Version: version, Arch: "armv6"},
				Repo:    hostapi.RepoInfo{Available: true, Path: "/home/dev/energy-node"},
			},
		},
		ConnectResult: hostapi.ConnectResult{Connected: true, Host: "node.local", User: "orgelbau"},
		Keypair:       hostapi.KeypairResult{PublicKey: "ssh-ed25519 AAAA… installer", PrivatePath: "/home/dev/.energy-node/id_ed25519", Installed: true},
		PrecheckView: &hostapi.Precheck{
			OSID: "debian", OSVersionID: "12", Arch: "armv6l", PythonABI: "cp311",
			PythonVersion: "3.11.2", DiskFreeMB: 4096, SudoNopasswd: true, Internet: true,
			OSPrettyName: "Debian GNU/Linux 12 (bookworm)", DiskTotalMB: 29700, Timezone: "Europe/Berlin",
			ArchOK: true, PythonABIOK: true, DiskOK: true,
		},
		ManifestView: &hostapi.ManifestView{
			BundleVersion: version, Arch: "armv6", PythonABI: "cp311",
			TargetUser: "orgelbau", TargetBase: "/opt/energy-node",
			Components: map[string]string{"dashboard": "v2.1.0", "services": "v1.9.0"},
			Steps: []hostapi.StepView{
				{ID: "10"},
				{ID: "40", Optional: true, Default: true},
				{ID: "85", ServiceID: "tuya", Dir: "tuya_bridge", Unit: "energy-node-tuya.service", Optional: true, Default: true, Kind: "device"},
			},
			HasCaddy:    true,
			BundleBytes: 43_000_000, WheelCount: 12, UnitCount: 8, TemplateCount: 7,
		},
		SelectionView: &hostapi.SelectionView{Steps: map[string]bool{"40": true, "85": true}, HAPorts: []string{}, Source: "manifest-default"},
		PlanResult: &hostapi.PlanView{
			BundleVersion: version,
			Steps:         []hostapi.PlanStep{{ID: "10", State: "done"}, {ID: "40", State: "pending", Optional: true, Selected: true}},
			Components:    map[string]hostapi.ComponentDelta{"dashboard": {From: strptr("v2.0.0"), To: "v2.1.0"}},
		},
		DiagnoseView: &hostapi.DiagnoseView{
			BundleVersion: version,
			Units:         map[string]string{"energy-node-dashboard.service": "active"},
			Ports:         map[string]bool{"1883": true, "8080": true},
			Checks:        []hostapi.Check{{Name: "unit energy-node-dashboard.service", OK: true, Detail: "active", Group: "system", Subject: "energy-node-dashboard.service"}},
		},
		Steps: []FakeStep{
			{ID: "10", State: "ok", Log: []string{"apt: nothing to do"}},
			{ID: "40", State: "skip", Detail: "nicht ausgewaehlt"},
		},
		MediaStatusView:  mediaStatusFixture(),
		MediaCatalogView: mediaCatalogFixture(),
		MediaDriveList:   mediaDriveFixture(),
		MediaTaken:       map[string]bool{},
	}
}

func strptr(s string) *string { return &s }

// Script ersetzt das Drehbuch eines Laufs.
func (f *FakeBackend) Script(steps ...FakeStep) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Steps = steps
}

func (f *FakeBackend) Describe() hostapi.Description { return f.Description }

func (f *FakeBackend) Connect(ctx context.Context, req hostapi.ConnectRequest) (hostapi.ConnectResult, error) {
	f.mu.Lock()
	f.LastConnect = req
	f.mu.Unlock()
	if f.ConnectErr != nil {
		return hostapi.ConnectResult{}, f.ConnectErr
	}
	return f.ConnectResult, nil
}

func (f *FakeBackend) GenerateKeypair(ctx context.Context) (hostapi.KeypairResult, error) {
	if f.KeypairErr != nil {
		return hostapi.KeypairResult{}, f.KeypairErr
	}
	return f.Keypair, nil
}

func (f *FakeBackend) EnableSudo(ctx context.Context, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastSudoPassword = password
	return f.SudoErr
}

func (f *FakeBackend) Precheck(ctx context.Context) (*hostapi.Precheck, error) {
	return f.PrecheckView, f.PrecheckErr
}

func (f *FakeBackend) Manifest(ctx context.Context) (*hostapi.ManifestView, error) {
	return f.ManifestView, f.ManifestErr
}

func (f *FakeBackend) Selection(ctx context.Context) (*hostapi.SelectionView, error) {
	return f.SelectionView, f.SelectionErr
}

func (f *FakeBackend) SaveSelection(ctx context.Context, steps map[string]bool, haPorts, expert []string, devices map[string]json.RawMessage, sources map[string]hostapi.ExpertSource, polling map[string]json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.SaveErr != nil {
		return f.SaveErr
	}
	f.SavedSelected = steps
	f.SavedHAPorts = haPorts
	f.SavedExpertSet = expert != nil
	f.SavedExpert = expert
	f.SavedExpertDevices = devices
	f.SavedSourcesSet = sources != nil
	f.SavedSources = sources
	f.SavedPollingSet = polling != nil
	f.SavedPolling = polling
	if f.SelectionView != nil {
		f.SelectionView.Steps = steps
		f.SelectionView.HAPorts = haPorts
		if expert != nil {
			f.SelectionView.HAPortsExpert = expert
			f.SelectionView.ExpertDevices = devices
		}
		if sources != nil {
			f.SelectionView.HAPortsExpertSources = sources
		}
		if polling != nil {
			f.SelectionView.HAPortsExpertPolling = polling
		}
	}
	return nil
}

func (f *FakeBackend) Changelog(ctx context.Context) (*hostapi.ChangelogView, error) {
	return f.ChangelogView, f.ChangelogErr
}

func (f *FakeBackend) SystemUpdates(ctx context.Context, refresh bool) (*hostapi.SystemUpdates, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.SystemUpdatesCalls = append(f.SystemUpdatesCalls, refresh)
	return f.SystemUpdatesView, f.SystemUpdatesErr
}

// UnitLogs meldet Hello, alle Status und die Zeilen nach AfterCursor, bei
// Backlog den Rest bis zur Grenze. Ohne Fehler blockiert es bis ctx endet.
func (f *FakeBackend) UnitLogs(ctx context.Context, req hostapi.UnitLogsRequest, sink hostapi.UnitLogSink) error {
	f.mu.Lock()
	f.UnitLogsSeen = append(f.UnitLogsSeen, req)
	hostname := f.UnitLogHostname
	lines := append([]hostapi.UnitLogLine(nil), f.UnitLogLines...)
	statuses := append([]hostapi.UnitStatus(nil), f.UnitStatuses...)
	err := f.UnitLogsErr
	tick := f.UnitLogTick
	interval := f.UnitLogInterval
	f.mu.Unlock()

	sink.Hello(hostname)
	for _, status := range statuses {
		sink.Status(status)
	}
	start := 0
	switch {
	case req.AfterCursor != "":
		for i, line := range lines {
			if line.Cursor == req.AfterCursor {
				start = i + 1
				break
			}
		}
	case req.Backlog > 0 && len(lines) > req.Backlog:
		start = len(lines) - req.Backlog
	}
	for _, line := range lines[start:] {
		sink.Line(line)
	}
	if err != nil {
		return err
	}
	if tick != nil {
		for i := 0; ; i++ {
			if err := pause(ctx, interval); err != nil {
				return err
			}
			line, ok := tick(i)
			if !ok {
				break
			}
			sink.Line(line)
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

// pause wartet d oder bis ctx endet. Ein Intervall von 0 kehrt sofort zurueck.
func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (f *FakeBackend) Plan(ctx context.Context) (*hostapi.PlanView, error) {
	return f.PlanResult, f.PlanErr
}

// Run spielt das Drehbuch ab und meldet jeden Schritt ueber sink. Ein
// abgebrochener Kontext beendet den Lauf mit context.Canceled - genau wie ein
// echter Wirt, dessen SSH-Sitzung abgebrochen wird.
func (f *FakeBackend) Run(ctx context.Context, req hostapi.RunRequest, sink hostapi.Sink) error {
	f.mu.Lock()
	f.LastRun = req
	f.Runs++
	steps := append([]FakeStep(nil), f.Steps...)
	delay := f.StepDelay
	runErr := f.RunErr
	prepareLog := append([]string(nil), f.PrepareLog...)
	prepareErr := f.PrepareErr
	f.mu.Unlock()

	if req.Mode == hostapi.ModePrepare {
		sink.Marker("package", "begin", "")
		for _, line := range prepareLog {
			sink.Log("package", line)
		}
		prepareNotes := append([]FakeNote(nil), f.PrepareNotes...)
		for _, note := range prepareNotes {
			sink.Message("package", note.Key, note.Args)
		}
		if prepareErr != nil {
			sink.Marker("package", "fail", "PACKAGE_FAILED")
			return prepareErr
		}
		sink.Marker("package", "ok", "")
		return nil
	}

	for _, step := range steps {
		if err := sleepCtx(ctx, delay); err != nil {
			return err
		}
		sink.Marker(step.ID, "begin", "")
		for _, line := range step.Log {
			sink.Log(step.ID, line)
		}
		state := step.State
		if state == "" {
			state = "ok"
		}
		sink.Marker(step.ID, state, step.Detail)
		if state == "fail" {
			return &hostapi.Error{Code: step.Detail, Detail: "step " + step.ID + " failed"}
		}
	}
	return runErr
}

func (f *FakeBackend) Diagnose(ctx context.Context) (*hostapi.DiagnoseView, error) {
	return f.DiagnoseView, f.DiagnoseErr
}

func (f *FakeBackend) Hotspot(ctx context.Context) (*hostapi.HotspotView, error) {
	return f.HotspotView, f.HotspotErr
}

// HAPorts gibt HAPortsView zurueck; ohne View ein leeres Angebot mit Status "ok".
func (f *FakeBackend) HAPorts(ctx context.Context) (*hostapi.HAPortsView, error) {
	if f.HAPortsErr != nil {
		return nil, f.HAPortsErr
	}
	if f.HAPortsView == nil {
		return &hostapi.HAPortsView{Status: "ok", Ports: []hostapi.HAPortView{}}, nil
	}
	return f.HAPortsView, nil
}

// ExpertPorts gibt ExpertPortsView zurueck; ohne View ein leeres Angebot mit Status "ok".
func (f *FakeBackend) ExpertPorts(ctx context.Context) (*hostapi.ExpertPortsView, error) {
	if f.ExpertPortsFunc != nil {
		return f.ExpertPortsFunc(ctx)
	}
	if f.ExpertPortsErr != nil {
		return nil, f.ExpertPortsErr
	}
	if f.ExpertPortsView == nil {
		return &hostapi.ExpertPortsView{Status: "ok", Components: []hostapi.ExpertComponent{}, Builds: map[string]hostapi.ExpertReport{}}, nil
	}
	return f.ExpertPortsView, nil
}

// BuildExpertPort gibt BuildReport zurueck, mit der angefragten Domain.
func (f *FakeBackend) BuildExpertPort(ctx context.Context, domain string) (*hostapi.ExpertReport, error) {
	if f.BuildExpertPortFunc != nil {
		f.mu.Lock()
		f.LastBuildDomain = domain
		f.mu.Unlock()
		return f.BuildExpertPortFunc(ctx, domain)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastBuildDomain = domain
	if f.BuildErr != nil {
		return nil, f.BuildErr
	}
	if f.BuildReport == nil {
		return &hostapi.ExpertReport{Status: "ok", Domain: domain, Pretest: "ok", Warnings: []string{}, MissingNames: []string{}}, nil
	}
	report := *f.BuildReport
	report.Domain = domain
	return &report, nil
}

func (f *FakeBackend) SelectPackage(ctx context.Context, sel hostapi.PackageSelection) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.LastPackage = sel
	return nil
}

func (f *FakeBackend) UploadPackage(ctx context.Context, name string, r io.Reader) error {
	n, err := io.Copy(io.Discard, r)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.UploadedName = name
	f.UploadedBytes = int(n)
	f.LastPackage = hostapi.PackageSelection{Kind: "file"}
	return err
}

// GetUploadedName returns the name of the last uploaded package file,
// thread-safe.
func (f *FakeBackend) GetUploadedName() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.UploadedName
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ErrNotConnected ist der Fehler, den ein Wirt liefert, wenn eine Verbindung
// fehlt. Tests setzen ihn in ConnectErr oder PrecheckErr.
var ErrNotConnected = errors.New("not connected")

// HACS gibt HACSView zurueck; ohne View ein leeres Angebot mit Status "ok".
func (f *FakeBackend) HACS(ctx context.Context, query string) (*hostapi.HACSView, error) {
	f.mu.Lock()
	f.LastHACSQuery = query
	f.mu.Unlock()
	if f.HACSFunc != nil {
		return f.HACSFunc(ctx, query)
	}
	if f.HACSErr != nil {
		return nil, f.HACSErr
	}
	if f.HACSView == nil {
		return &hostapi.HACSView{Status: "ok", Results: []hostapi.HACSEntry{}, Builds: map[string]hostapi.ExpertReport{}, Updates: map[string]string{}}, nil
	}
	return f.HACSView, nil
}

// BuildHACS gibt BuildHACSReport zurueck. Ohne Bericht ein ok-Bau der Domain
// (angefragt oder aus dem Repository-Namen).
func (f *FakeBackend) BuildHACS(ctx context.Context, req hostapi.HACSBuildRequest) (*hostapi.ExpertReport, error) {
	f.mu.Lock()
	f.LastHACSBuild = req
	f.mu.Unlock()
	if f.BuildHACSFunc != nil {
		return f.BuildHACSFunc(ctx, req)
	}
	if f.BuildHACSErr != nil {
		return nil, f.BuildHACSErr
	}
	if f.BuildHACSReport == nil {
		domain := req.Domain
		if domain == "" {
			domain = req.Repo[strings.Index(req.Repo, "/")+1:]
		}
		return &hostapi.ExpertReport{Status: "ok", Domain: domain, Pretest: "skipped", Warnings: []string{}, MissingNames: []string{}, Domains: []string{}}, nil
	}
	report := *f.BuildHACSReport
	if req.Domain != "" {
		report.Domain = req.Domain
	}
	return &report, nil
}
