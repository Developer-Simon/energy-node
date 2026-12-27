package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/haports"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-installer/internal/steps"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// haTestCatalog has two ports: nordpool runs on Python 3.13, old needs 3.14.
func haTestCatalog() *haports.Catalog {
	wheel := func(name string) haports.File {
		return haports.File{Name: name, URL: "https://github.com/x/" + name, SHA256: strings.Repeat("a", 64)}
	}
	return &haports.Catalog{
		Format: 2,
		Tag:    "v1",
		Ports: []haports.Port{
			{
				Domain:         "nordpool",
				Version:        "2026.12.0",
				RequiresPython: ">=3.13",
				LayerMin:       "0.6.0",
				Title:          map[string]string{"de": "Nord Pool"},
				Description:    map[string]string{"en": "Power prices"},
				Wheel:          wheel("energy_node_ha_nordpool-1-py3-none-any.whl"),
				Arches:         map[string][]haports.File{"arm64": {wheel("aiohttp-3-py3-none-any.whl")}},
			},
			{
				Domain:         "old",
				Version:        "1.0.0",
				RequiresPython: ">=3.14",
				LayerMin:       "0.6.0",
				Wheel:          wheel("energy_node_ha_old-1-py3-none-any.whl"),
				Arches:         map[string][]haports.File{"arm64": {}},
			},
		},
	}
}

func haTestManifest(arch string, withStep87 bool) *bundle.Manifest {
	steps := []bundle.StepEntry{{ID: "10"}}
	if withStep87 {
		steps = append(steps, bundle.StepEntry{ID: "87", Optional: true, Default: true, HAPorts: true})
	}
	return &bundle.Manifest{
		Version:    "v1",
		Arch:       arch,
		PythonABI:  "cp313",
		Components: map[string]string{"energy_node_common": "0.6.1"},
		Steps:      steps,
	}
}

// haStubs replaces the network and SSH seams for one test.
type haStubs struct {
	catalogCalls  int
	downloadCalls []string
	staged        map[string][]string // remote dir -> file names
	runCalls      int
}

func stubHAPorts(t *testing.T) *haStubs {
	t.Helper()
	origFetch, origDownload, origStage := fetchCatalog, downloadPorts, stagePackages
	origRun, origRecord, origRemote := runSteps, recordInstalled, downloadRemote
	t.Cleanup(func() {
		fetchCatalog, downloadPorts, stagePackages = origFetch, origDownload, origStage
		runSteps, recordInstalled, downloadRemote = origRun, origRecord, origRemote
	})
	rec := &haStubs{staged: map[string][]string{}}
	fetchCatalog = func(context.Context, *http.Client, string) (*haports.Catalog, []byte, []byte, error) {
		rec.catalogCalls++
		return haTestCatalog(), []byte("raw"), []byte("sig"), nil
	}
	downloadPorts = func(_ context.Context, _ *http.Client, _ *haports.Catalog, domains []string, _ string, _ string) ([]bundlesource.LocalPackage, error) {
		rec.downloadCalls = append(rec.downloadCalls, domains...)
		return []bundlesource.LocalPackage{{Name: "wheel.whl", File: "wheel.whl"}}, nil
	}
	stagePackages = func(_ context.Context, _ *transport.Client, remoteDir string, pkgs []bundlesource.LocalPackage, _ func(int64, int64)) error {
		names := []string{}
		for _, p := range pkgs {
			names = append(names, p.Name)
		}
		rec.staged[remoteDir] = names
		return nil
	}
	runSteps = func(context.Context, steps.RunOptions) error { rec.runCalls++; return nil }
	recordInstalled = func(context.Context, *transport.Client, string, string) error { return nil }
	downloadRemote = func(*transport.Client, string, string) error { return errors.New("no file") }
	return rec
}

func TestHAPortsArmv6NoFetch(t *testing.T) {
	rec := stubHAPorts(t)
	h := &Host{cfg: Config{RemoteStateDir: "/s"}, manifest: haTestManifest("armv6", true), bundleDir: t.TempDir()}
	view, err := h.HAPorts(context.Background())
	if err != nil {
		t.Fatalf("HAPorts: %v", err)
	}
	if view.Status != "arch_unsupported" || view.Ports == nil || len(view.Ports) != 0 {
		t.Fatalf("view = %+v, want arch_unsupported with an empty list", view)
	}
	if rec.catalogCalls != 0 {
		t.Fatalf("armv6 fetched the catalog %d times, want 0", rec.catalogCalls)
	}
}

func TestHAPortsOffline(t *testing.T) {
	stubHAPorts(t)
	fetchCatalog = func(context.Context, *http.Client, string) (*haports.Catalog, []byte, []byte, error) {
		return nil, nil, nil, &haports.Error{Code: haports.CodeOffline, Detail: "no route"}
	}
	h := &Host{cfg: Config{RemoteStateDir: "/s"}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	view, err := h.HAPorts(context.Background())
	if err != nil {
		t.Fatalf("HAPorts: %v", err)
	}
	if view.Status != "offline" || len(view.Ports) != 0 {
		t.Fatalf("view = %+v, want offline with no ports", view)
	}
}

func TestHAPortsUpdateAvailable(t *testing.T) {
	stubHAPorts(t)
	downloadRemote = func(_ *transport.Client, remote, local string) error {
		if !strings.HasSuffix(remote, "/ha-ports-installed.json") {
			t.Errorf("read %s, want ha-ports-installed.json", remote)
		}
		return os.WriteFile(local, []byte(`{"catalog_tag":"v0","ports":{"nordpool":{"version":"2026.11.0","wheel_sha256":"x"}}}`), 0o644)
	}
	h := &Host{cfg: Config{RemoteStateDir: "/s"}, client: &transport.Client{}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	view, err := h.HAPorts(context.Background())
	if err != nil {
		t.Fatalf("HAPorts: %v", err)
	}
	if view.Status != "ok" || len(view.Ports) != 2 {
		t.Fatalf("view = %+v, want ok with two ports", view)
	}
	nordpool, old := view.Ports[0], view.Ports[1]
	if nordpool.Domain != "nordpool" || !nordpool.Available || nordpool.Installed != "2026.11.0" || !nordpool.UpdateAvailable {
		t.Fatalf("nordpool = %+v, want available, installed 2026.11.0, update available", nordpool)
	}
	if old.Domain != "old" || old.Available || old.Reason != "PYTHON_TOO_OLD" || old.Installed != "" || old.UpdateAvailable {
		t.Fatalf("old = %+v, want PYTHON_TOO_OLD and nothing installed", old)
	}
}

func TestStageHAPortsEmptySelectionClearsDir(t *testing.T) {
	rec := stubHAPorts(t)
	h := &Host{cfg: Config{RemoteStateDir: "/s"}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sink := &recordingSink{}
	if err := h.stageHAPorts(context.Background(), &transport.Client{}, &selection.Selection{Steps: map[string]bool{}}, sink); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	names, ok := rec.staged["/s/ha-ports"]
	if !ok || len(names) != 0 {
		t.Fatalf("staged = %v, want an empty list for /s/ha-ports", rec.staged)
	}
	if rec.catalogCalls != 0 {
		t.Fatalf("an empty selection fetched the catalog %d times, want 0", rec.catalogCalls)
	}
}

func TestStageHAPortsDropsUnavailable(t *testing.T) {
	rec := stubHAPorts(t)
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: t.TempDir()}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sink := &recordingSink{}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPorts: []string{"nordpool", "old"}}
	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, sink); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	if len(rec.downloadCalls) != 1 || rec.downloadCalls[0] != "nordpool" {
		t.Fatalf("downloaded %v, want only nordpool", rec.downloadCalls)
	}
	if len(sink.logs) != 1 || !strings.Contains(sink.logs[0], "old") {
		t.Fatalf("logs = %v, want one line naming old", sink.logs)
	}
	names := rec.staged["/s/ha-ports"]
	if len(names) != 3 || names[0] != "catalog.json" || names[1] != "catalog.json.sig" {
		t.Fatalf("staged = %v, want the catalog files and the wheel", names)
	}
	if _, err := os.Stat(filepath.Join(h.cfg.Resolver.CacheDir, "ha-ports", "catalog", "catalog.json")); err != nil {
		t.Fatalf("catalog.json not written to the cache: %v", err)
	}
}

func TestStageHAPortsDownloadFailureStopsRun(t *testing.T) {
	rec := stubHAPorts(t)
	downloadPorts = func(context.Context, *http.Client, *haports.Catalog, []string, string, string) ([]bundlesource.LocalPackage, error) {
		return nil, &haports.Error{Code: haports.CodeHashMismatch, Detail: "wheel.whl"}
	}
	h := &Host{
		cfg:      Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: t.TempDir()}},
		client:   &transport.Client{},
		manifest: haTestManifest("arm64", true),
		pending:  &selection.Selection{Steps: map[string]bool{"87": true}, HAPorts: []string{"nordpool"}},
	}
	err := h.Run(context.Background(), hostapi.RunRequest{Mode: hostapi.ModeInstall}, &recordingSink{})
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "HA_PORTS_DOWNLOAD_FAILED" {
		t.Fatalf("err = %#v, want HA_PORTS_DOWNLOAD_FAILED", err)
	}
	if !strings.Contains(apiErr.Detail, "HA_PORTS_HASH_MISMATCH") {
		t.Fatalf("detail = %q, want the original ports error text", apiErr.Detail)
	}
	if rec.runCalls != 0 {
		t.Fatalf("the run started after a failed port download")
	}
}

func TestRunWithoutStep87SkipsStaging(t *testing.T) {
	rec := stubHAPorts(t)
	h := &Host{
		cfg:      Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: t.TempDir()}},
		client:   &transport.Client{},
		manifest: haTestManifest("arm64", false),
		pending:  &selection.Selection{Steps: map[string]bool{}, HAPorts: []string{"nordpool"}},
	}
	if err := h.Run(context.Background(), hostapi.RunRequest{Mode: hostapi.ModeInstall}, &recordingSink{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rec.catalogCalls != 0 || len(rec.staged) != 0 {
		t.Fatalf("staging ran without step 87: catalog calls %d, staged %v", rec.catalogCalls, rec.staged)
	}
	if rec.runCalls != 1 {
		t.Fatalf("runSteps calls = %d, want 1", rec.runCalls)
	}
}

// expertBuildFixture writes a successful builder result for nina on arm64
// under cache, the way expert.Build leaves it.
func expertBuildFixture(t *testing.T, cache, status string) {
	t.Helper()
	outDir, reportPath := expert.BuildPaths(cache, "nina", "arm64")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	port := `{"format": 1, "expert": true, "domain": "nina", "version": "2026.12.0.post0"}`
	if err := os.WriteFile(filepath.Join(outDir, "port.json"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "energy_node_ha_nina.whl"), []byte("wheel"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := `{"status": "` + status + `", "domain": "nina", "reason": null, "detail": "", "warnings": [], "missing_names": [], "pretest": "ok", "issue_url": null, "port_dir": null}`
	if err := os.WriteFile(reportPath, []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
}

// stagedExpert records the files of every expert-mode stage call by remote dir.
func stagedExpert(t *testing.T, stub *haStubs) map[string][]bundlesource.LocalPackage {
	t.Helper()
	got := map[string][]bundlesource.LocalPackage{}
	origStage := stagePackages
	t.Cleanup(func() { stagePackages = origStage })
	stagePackages = func(_ context.Context, _ *transport.Client, remoteDir string, pkgs []bundlesource.LocalPackage, _ func(int64, int64)) error {
		stub.staged[remoteDir] = nil
		for _, p := range pkgs {
			stub.staged[remoteDir] = append(stub.staged[remoteDir], p.Name)
		}
		got[remoteDir] = pkgs
		return nil
	}
	return got
}

func TestStageExpertWritesDevicesSha(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	expertBuildFixture(t, cache, "ok")
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	devices := []byte(`[{"name": "Meter"}]`)
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices: map[string]json.RawMessage{"nina": devices}}

	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{}); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	files, ok := got["/s/ha-ports/expert/nina"]
	if !ok {
		t.Fatalf("no expert stage call, staged dirs: %v", stub.staged)
	}
	names := map[string]string{}
	for _, f := range files {
		names[f.Name] = f.Path
	}
	for _, want := range []string{"port.json", "devices.json", "energy_node_ha_nina.whl"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("staged %v, missing %s", names, want)
		}
	}
	raw, err := os.ReadFile(names["port.json"])
	if err != nil {
		t.Fatal(err)
	}
	var port struct {
		DevicesSHA string `json:"devices_sha256"`
	}
	if err := json.Unmarshal(raw, &port); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(devices)
	if port.DevicesSHA != hex.EncodeToString(sum[:]) {
		t.Fatalf("devices_sha256 = %q, want the sha of devices.json", port.DevicesSHA)
	}
	if _, err := os.Stat(filepath.Join(cache, "ha-expert", "builds", "nina-arm64", "port.json")); err != nil {
		t.Fatalf("build folder lost: %v", err)
	}
}

func TestStageExpertNotBuiltStopsRun(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	expertBuildFixture(t, cache, "failed")
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices: map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)}}

	err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{})
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "HA_EXPERT_NOT_BUILT" {
		t.Fatalf("err = %v, want HA_EXPERT_NOT_BUILT", err)
	}
	if len(got) != 0 || len(stub.staged) != 0 {
		t.Fatalf("a failed build still uploaded: %v", stub.staged)
	}
}

func TestStageHAPortsRejectsConflict(t *testing.T) {
	stub := stubHAPorts(t)
	h := &Host{cfg: Config{RemoteStateDir: "/s"}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{}, HAPorts: []string{"nina"}, HAPortsExpert: []string{"nina"}}

	err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{})
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "HA_PORT_CONFLICT" {
		t.Fatalf("err = %v, want HA_PORT_CONFLICT", err)
	}
	if len(stub.staged) != 0 || stub.catalogCalls != 0 {
		t.Fatalf("a conflict still touched the node or the catalog: staged=%v catalog=%d", stub.staged, stub.catalogCalls)
	}
}

const hacsTestCommit = "0123456789abcdef0123456789abcdef01234567"

// hacsBuildFixture writes an ok HACS build of nina for arm64 whose port.json
// names portCommit as its source commit.
func hacsBuildFixture(t *testing.T, cache, portCommit string) {
	t.Helper()
	outDir, reportPath := expert.HACSBuildPaths(cache, "nina", "arm64")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	port := `{"format": 1, "expert": true, "domain": "nina", "source": {"kind": "hacs", "repo": "o/nina", "commit": "` + portCommit + `"}}`
	if err := os.WriteFile(filepath.Join(outDir, "port.json"), []byte(port), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "energy_node_ha_nina.whl"), []byte("wheel"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A Windows path needs escaping inside JSON, so marshal it.
	portDir, err := json.Marshal(outDir)
	if err != nil {
		t.Fatal(err)
	}
	report := `{"status": "ok", "domain": "nina", "reason": null, "detail": "", "warnings": [], "missing_names": [], "pretest": "skipped", "issue_url": null, "port_dir": ` + string(portDir) + `}`
	if err := os.WriteFile(reportPath, []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStageHACSCommitMismatch(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	hacsBuildFixture(t, cache, strings.Repeat("e", 40))
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsTestCommit, ConfirmedCommit: hacsTestCommit}}}

	err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{})
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "HA_EXPERT_NOT_BUILT" {
		t.Fatalf("err = %v, want HA_EXPERT_NOT_BUILT", err)
	}
	if len(got) != 0 || len(stub.staged) != 0 {
		t.Fatalf("a build of another commit was staged: %v", stub.staged)
	}
}

func TestStageHACSMatchingCommitStages(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	hacsBuildFixture(t, cache, hacsTestCommit)
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsTestCommit, ConfirmedCommit: hacsTestCommit}}}

	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{}); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	if _, ok := got["/s/ha-ports/expert/nina"]; !ok {
		t.Fatalf("nothing staged for nina: %v", got)
	}
}

// pollingBlockForStage is a valid polling mapping of nina for the staging tests.
const pollingBlockForStage = `{"interval": {"default_s": 300, "targets": ["coordinator:Live"]}}`

// addManifestToBuild gives the port.json of a build fixture a manifest object,
// the way the builder writes it.
func addManifestToBuild(t *testing.T, outDir string) {
	t.Helper()
	path := filepath.Join(outDir, "port.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	fields["manifest"] = json.RawMessage(`{"name": "nina", "arch": "arm64"}`)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
}

// checkStagedPolling checks the staged port.json of a build: its manifest holds
// want as polling (want "" means no polling field), the SHA256 in the file list
// matches its content, and the port.json in buildDir is unchanged from before.
func checkStagedPolling(t *testing.T, files []bundlesource.LocalPackage, buildDir string, before []byte, want string) {
	t.Helper()
	var staged *bundlesource.LocalPackage
	for i := range files {
		if files[i].Name == "port.json" {
			staged = &files[i]
		}
	}
	if staged == nil {
		t.Fatalf("no port.json in the staged files")
	}
	content, err := os.ReadFile(staged.Path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	if staged.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("listed SHA256 %s does not match the staged content", staged.SHA256)
	}
	var port struct {
		Manifest map[string]json.RawMessage `json:"manifest"`
	}
	if err := json.Unmarshal(content, &port); err != nil {
		t.Fatal(err)
	}
	if port.Manifest["name"] == nil {
		t.Fatalf("manifest lost its name: %s", content)
	}
	polling, has := port.Manifest["polling"]
	if want == "" {
		if has {
			t.Fatalf("manifest.polling = %s, want no field", polling)
		}
	} else {
		if !has {
			t.Fatalf("manifest has no polling: %s", content)
		}
		if got, wantCanon := canonicalJSON(t, polling), canonicalJSON(t, json.RawMessage(want)); got != wantCanon {
			t.Fatalf("manifest.polling = %s, want %s", got, wantCanon)
		}
	}
	after, err := os.ReadFile(filepath.Join(buildDir, "port.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("the build folder port.json changed:\n%s", after)
	}
}

// canonicalJSON returns raw with sorted keys and no whitespace.
func canonicalJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestStageExpertWritesPolling(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	expertBuildFixture(t, cache, "ok")
	outDir, _ := expert.BuildPaths(cache, "nina", "arm64")
	addManifestToBuild(t, outDir)
	before, err := os.ReadFile(filepath.Join(outDir, "port.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertPolling: map[string]json.RawMessage{"nina": json.RawMessage(pollingBlockForStage)}}

	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{}); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	checkStagedPolling(t, got["/s/ha-ports/expert/nina"], outDir, before, pollingBlockForStage)
}

func TestStageHACSWritesPolling(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	hacsBuildFixture(t, cache, hacsTestCommit)
	outDir, _ := expert.HACSBuildPaths(cache, "nina", "arm64")
	addManifestToBuild(t, outDir)
	before, err := os.ReadFile(filepath.Join(outDir, "port.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsTestCommit, ConfirmedCommit: hacsTestCommit}},
		HAPortsExpertPolling: map[string]json.RawMessage{"nina": json.RawMessage(pollingBlockForStage)}}

	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{}); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	checkStagedPolling(t, got["/s/ha-ports/expert/nina"], outDir, before, pollingBlockForStage)
}

func TestStageExpertWithoutPollingHasNoField(t *testing.T) {
	stub := stubHAPorts(t)
	got := stagedExpert(t, stub)
	cache := t.TempDir()
	expertBuildFixture(t, cache, "ok")
	outDir, _ := expert.BuildPaths(cache, "nina", "arm64")
	addManifestToBuild(t, outDir)
	before, err := os.ReadFile(filepath.Join(outDir, "port.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &Host{cfg: Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: cache}}, manifest: haTestManifest("arm64", true), bundleDir: t.TempDir()}
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices: map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)}}

	if err := h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{}); err != nil {
		t.Fatalf("stageHAPorts: %v", err)
	}
	checkStagedPolling(t, got["/s/ha-ports/expert/nina"], outDir, before, "")
}

func TestWritePortJSONPollingNeedsManifest(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.json")
	if err := os.WriteFile(src, []byte(`{"format": 1, "domain": "nina"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := writePortJSON(src, filepath.Join(dir, "dst.json"), "abc", json.RawMessage(pollingBlockForStage))
	if err == nil {
		t.Fatalf("writePortJSON without a manifest object: no error")
	}
}
