package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/haports"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// expertStubs replaces the PC-side seams of the expert-mode builder. The
// builder venv, the builder download and the build itself never run.
type expertStubs struct {
	builds      []string
	venvLayer   string
	python      expert.PythonInfo
	noPython    bool
	components  []expert.Component
	buildReport *expert.Report
}

func stubExpert(t *testing.T) *expertStubs {
	t.Helper()
	st := &expertStubs{
		python:     expert.PythonInfo{Path: "python3", Version: "3.13.1", Minor: 13},
		components: []expert.Component{{Domain: "sample", Curated: false}, {Domain: "nordpool", Curated: true}},
	}
	origPy, origVenv, origFetch, origComp, origBuild := findExpertPython, ensureExpertVenv, fetchExpertBuilder, expertComponents, buildExpert
	t.Cleanup(func() {
		findExpertPython, ensureExpertVenv, fetchExpertBuilder, expertComponents, buildExpert = origPy, origVenv, origFetch, origComp, origBuild
	})
	findExpertPython = func(ctx context.Context, run expert.Runner) (expert.PythonInfo, error) {
		if st.noPython {
			return expert.PythonInfo{}, expert.ErrNoPython
		}
		return st.python, nil
	}
	ensureExpertVenv = func(ctx context.Context, py expert.PythonInfo, cacheDir string, builder, layer expert.LocalFile, run expert.Runner) (string, error) {
		st.venvLayer = layer.SHA256
		return "/venv/bin/python", nil
	}
	fetchExpertBuilder = func(ctx context.Context, client *http.Client, f haports.File, cacheDir string) (string, error) {
		return filepath.Join(cacheDir, f.Name), nil
	}
	expertComponents = func(ctx context.Context, vpy string, run expert.Runner) ([]expert.Component, error) {
		return st.components, nil
	}
	buildExpert = func(ctx context.Context, vpy, domain, arch, cacheDir string, run expert.Runner) (*expert.Report, error) {
		st.builds = append(st.builds, domain+"-"+arch)
		if st.buildReport != nil {
			rep := *st.buildReport
			rep.Domain = domain
			return &rep, nil
		}
		return &expert.Report{Status: "ok", Domain: domain, Pretest: "ok"}, nil
	}
	return st
}

// expertHost is a host with a loaded manifest, a builder in the catalog and
// a layer wheel in the bundle.
func expertHost(t *testing.T, arch string) *Host {
	t.Helper()
	manifest := haTestManifest(arch, true)
	manifest.Files = map[string]string{"wheels/energy_node_common-0.6.1-py3-none-any.whl": strings.Repeat("c", 64)}
	return &Host{
		cfg:       Config{RemoteStateDir: "/s", Resolver: &bundlesource.Resolver{CacheDir: t.TempDir()}},
		manifest:  manifest,
		bundleDir: t.TempDir(),
		haCatalog: &haPortsCatalog{cat: &haports.Catalog{Builder: &haports.File{
			Name: "energy_node_builder-1-py3-none-any.whl", URL: "https://github.com/x/builder.whl", SHA256: strings.Repeat("b", 64),
		}}},
	}
}

func TestSaveSelectionKeepsTheExpertPartWhenNotGiven(t *testing.T) {
	h := &Host{pending: &selection.Selection{HAPortsExpert: []string{"sample"}, ExpertDevices: map[string]json.RawMessage{"sample": json.RawMessage(`[{"a":1}]`)}}}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if len(h.pending.HAPortsExpert) != 1 || h.pending.HAPortsExpert[0] != "sample" || h.pending.ExpertDevices["sample"] == nil {
		t.Errorf("pending = %+v, want the expert part kept", h.pending)
	}
}

func TestSaveSelectionTakesTheNodesExpertPartWithoutPending(t *testing.T) {
	orig := nodeSelection
	t.Cleanup(func() { nodeSelection = orig })
	nodeSelection = func(*Host) *selection.Selection {
		return &selection.Selection{HAPortsExpert: []string{"sample"}}
	}
	h := &Host{}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if len(h.pending.HAPortsExpert) != 1 || h.pending.HAPortsExpert[0] != "sample" {
		t.Errorf("pending expert = %v, want the node's list", h.pending.HAPortsExpert)
	}
}

func TestSaveSelectionSetsTheExpertPartSorted(t *testing.T) {
	h := &Host{}
	devices := map[string]json.RawMessage{"b": json.RawMessage(`[{"id":1}]`), "a": json.RawMessage(`[{"id":2}]`)}
	if err := h.SaveSelection(context.Background(), map[string]bool{}, nil, []string{"b", "a", "a"}, devices, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if got := h.pending.HAPortsExpert; len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("HAPortsExpert = %v, want [a b]", got)
	}
	if string(h.pending.ExpertDevices["a"]) != `[{"id":2}]` {
		t.Errorf("ExpertDevices = %v", h.pending.ExpertDevices)
	}
}

func TestSaveSelectionEmptyExpertListClearsIt(t *testing.T) {
	h := &Host{pending: &selection.Selection{HAPortsExpert: []string{"sample"}}}
	if err := h.SaveSelection(context.Background(), map[string]bool{}, nil, []string{}, nil, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if len(h.pending.HAPortsExpert) != 0 {
		t.Errorf("HAPortsExpert = %v, want none", h.pending.HAPortsExpert)
	}
}

func TestSaveSelectionRefusesAPortInBothLists(t *testing.T) {
	h := &Host{}
	err := h.SaveSelection(context.Background(), map[string]bool{}, []string{"sample"}, []string{"sample"}, nil, nil, nil)
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "HA_PORT_CONFLICT" {
		t.Fatalf("err = %v, want HA_PORT_CONFLICT", err)
	}
	if h.pending != nil {
		t.Errorf("pending = %+v, want nothing saved", h.pending)
	}
}

func TestSaveSelectionRefusesEmptyDevices(t *testing.T) {
	h := &Host{}
	err := h.SaveSelection(context.Background(), map[string]bool{}, nil, []string{"sample"}, map[string]json.RawMessage{"sample": json.RawMessage(`[]`)}, nil, nil)
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "HA_EXPERT_DEVICES_INVALID" {
		t.Fatalf("err = %v, want HA_EXPERT_DEVICES_INVALID", err)
	}
}

func TestSelectionViewCarriesTheExpertPart(t *testing.T) {
	h := &Host{pending: &selection.Selection{Steps: map[string]bool{"83": true}, HAPortsExpert: []string{"sample"}}}
	view, err := h.Selection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.HAPortsExpert) != 1 || view.HAPortsExpert[0] != "sample" {
		t.Errorf("HAPortsExpert = %v, want [sample]", view.HAPortsExpert)
	}
}

func TestExpertPortsWithoutPythonIsNoPython(t *testing.T) {
	st := stubExpert(t)
	st.noPython = true
	h := expertHost(t, "arm64")
	view, err := h.ExpertPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "no_python" || view.Python != "" || view.Pretest {
		t.Errorf("view = %+v, want no_python", view)
	}
	if view.Components == nil || view.Builds == nil {
		t.Errorf("lists must not be nil: %+v", view)
	}
}

func TestExpertPortsArmv6IsArchUnsupported(t *testing.T) {
	stubExpert(t)
	view, err := expertHost(t, "armv6").ExpertPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "arch_unsupported" {
		t.Errorf("status = %q, want arch_unsupported", view.Status)
	}
}

func TestExpertPortsListsComponentsAndTheBuildsOfTheNodeArch(t *testing.T) {
	stubExpert(t)
	h := expertHost(t, "arm64")
	buildsDir := filepath.Join(h.expertCacheDir(), "ha-expert", "builds")
	if err := os.MkdirAll(buildsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	port := filepath.Join(buildsDir, "sample-arm64")
	if err := os.MkdirAll(port, 0o755); err != nil {
		t.Fatal(err)
	}
	report := `{"status":"ok","domain":"sample","reason":null,"detail":"","warnings":[],"missing_names":[],"pretest":"ok","issue_url":null,"port_dir":"` + filepath.ToSlash(port) + `"}`
	if err := os.WriteFile(filepath.Join(buildsDir, "sample-arm64.json"), []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(buildsDir, "other-amd64.json"), []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := h.ExpertPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "ok" || view.Python != "3.13.1" || !view.Pretest {
		t.Errorf("view = %+v", view)
	}
	if len(view.Components) != 2 || view.Components[0].Domain != "sample" || view.Components[1].Curated != true {
		t.Errorf("components = %+v", view.Components)
	}
	if _, ok := view.Builds["sample"]; !ok || len(view.Builds) != 1 {
		t.Errorf("builds = %+v, want only the arm64 build of sample", view.Builds)
	}
}

func TestBuildExpertReturnsTheReportWithNonNilLists(t *testing.T) {
	st := stubExpert(t)
	h := expertHost(t, "arm64")
	rep, err := h.BuildExpertPort(context.Background(), "sample")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "ok" || rep.Domain != "sample" || rep.Pretest != "ok" {
		t.Errorf("report = %+v", rep)
	}
	if rep.Warnings == nil || rep.MissingNames == nil {
		t.Errorf("warnings and missing_names must not be nil: %+v", rep)
	}
	if len(st.builds) != 1 || st.builds[0] != "sample-arm64" {
		t.Errorf("builds = %v, want one build of sample-arm64", st.builds)
	}
	if st.venvLayer != strings.Repeat("c", 64) {
		t.Errorf("venv layer hash = %q, want the bundle's energy_node_common wheel", st.venvLayer)
	}
}

func TestBuildExpertRefusesBadDomainsAndOtherArches(t *testing.T) {
	stubExpert(t)
	if _, err := expertHost(t, "arm64").BuildExpertPort(context.Background(), "../x"); err == nil {
		t.Error("a domain with a path part was accepted")
	}
	if _, err := expertHost(t, "armv6").BuildExpertPort(context.Background(), "sample"); err == nil {
		t.Error("armv6 was accepted")
	}
}

func TestBuildExpertWhileAnotherRunsIsBusy(t *testing.T) {
	stubExpert(t)
	h := expertHost(t, "arm64")
	h.expertBuilding = true
	_, err := h.BuildExpertPort(context.Background(), "sample")
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "BUSY" || apiErr.Status != http.StatusConflict {
		t.Fatalf("err = %v, want BUSY with 409", err)
	}
}

func TestBuildExpertReleasesTheBuildSlot(t *testing.T) {
	stubExpert(t)
	h := expertHost(t, "arm64")
	if _, err := h.BuildExpertPort(context.Background(), "sample"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.BuildExpertPort(context.Background(), "sample"); err != nil {
		t.Fatalf("second build after the first one ended: %v", err)
	}
}

// cachedBuildReport puts an ok build of arm64 with an existing port folder
// into the cache. extra adds fields and starts with a comma.
func cachedBuildReport(t *testing.T, cache, domain, extra string) {
	t.Helper()
	builds := filepath.Join(cache, "ha-expert", "builds")
	port := filepath.Join(builds, domain+"-arm64")
	if err := os.MkdirAll(port, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"status":"ok","domain":"` + domain + `","port_dir":"` + filepath.ToSlash(port) + `"` + extra + `}`
	if err := os.WriteFile(filepath.Join(builds, domain+"-arm64.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExpertPortsViewIncludesCachedBuilds(t *testing.T) {
	stubExpert(t)
	h := expertHost(t, "arm64")
	cache := h.expertCacheDir()
	builder := strings.Repeat("b", 64)
	layer := strings.Repeat("c", 64)
	cachedBuildReport(t, cache, "current", `,"builder_sha":"`+builder+`","layer_sha":"`+layer+`"`)
	cachedBuildReport(t, cache, "old", `,"builder_sha":"`+strings.Repeat("a", 64)+`","layer_sha":"`+layer+`"`)
	cachedBuildReport(t, cache, "unstamped", "")

	view, err := h.ExpertPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Builds) != 3 {
		t.Fatalf("builds = %+v, want the three cached builds", view.Builds)
	}
	if view.Builds["current"].Stale || view.Builds["current"].Status != "ok" {
		t.Errorf("current = %+v, want ok and not stale", view.Builds["current"])
	}
	if !view.Builds["old"].Stale || !view.Builds["unstamped"].Stale {
		t.Errorf("old = %+v, unstamped = %+v, want both stale", view.Builds["old"], view.Builds["unstamped"])
	}
}

func TestSessionBuildWinsOverCache(t *testing.T) {
	st := stubExpert(t)
	h := expertHost(t, "arm64")
	cachedBuildReport(t, h.expertCacheDir(), "sample", "")
	st.buildReport = &expert.Report{Status: "failed", Detail: "build broke"}
	if _, err := h.BuildExpertPort(context.Background(), "sample"); err != nil {
		t.Fatal(err)
	}

	view, err := h.ExpertPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := view.Builds["sample"]
	if got.Status != "failed" || got.Detail != "build broke" || got.Stale {
		t.Errorf("sample = %+v, want the failed build of this session, not stale", got)
	}
}

// pollingBlockForSave is a valid polling block for the sample expert port.
var pollingBlockForSave = json.RawMessage(`{"interval":{"default_s":300,"targets":["coordinator:Live"]}}`)

func TestSaveSelectionStoresThePollingBlock(t *testing.T) {
	h := &Host{}
	polling := map[string]json.RawMessage{"sample": pollingBlockForSave, "orphan": pollingBlockForSave}
	if err := h.SaveSelection(context.Background(), map[string]bool{}, nil, []string{"sample"}, map[string]json.RawMessage{"sample": json.RawMessage(`[{"id":1}]`)}, nil, polling); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if got := h.pending.HAPortsExpertPolling["sample"]; string(got) != string(pollingBlockForSave) {
		t.Errorf("polling of sample = %s, want the block", got)
	}
	if _, ok := h.pending.HAPortsExpertPolling["orphan"]; ok {
		t.Errorf("polling of a domain outside the expert list was kept")
	}
}

func TestSaveSelectionNilPollingKeepsTheStoredBlock(t *testing.T) {
	h := &Host{pending: &selection.Selection{HAPortsExpert: []string{"sample"}, HAPortsExpertPolling: map[string]json.RawMessage{"sample": pollingBlockForSave}}}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if h.pending.HAPortsExpertPolling["sample"] == nil {
		t.Errorf("polling = %v, want the stored block kept", h.pending.HAPortsExpertPolling)
	}
}

func TestSaveSelectionEmptyPollingClearsIt(t *testing.T) {
	h := &Host{pending: &selection.Selection{HAPortsExpert: []string{"sample"}, HAPortsExpertPolling: map[string]json.RawMessage{"sample": pollingBlockForSave}}}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, nil, nil, nil, map[string]json.RawMessage{}); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if len(h.pending.HAPortsExpertPolling) != 0 {
		t.Errorf("polling = %v, want none", h.pending.HAPortsExpertPolling)
	}
}

func TestSaveSelectionRefusesAnInvalidPollingBlock(t *testing.T) {
	h := &Host{}
	bad := map[string]json.RawMessage{"sample": json.RawMessage(`{"interval":{"default_s":30,"targets":["coordinator:Live"]}}`)}
	err := h.SaveSelection(context.Background(), map[string]bool{}, nil, []string{"sample"}, nil, nil, bad)
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "HA_EXPERT_POLLING_INVALID" || apiErr.Status != http.StatusBadRequest {
		t.Fatalf("err = %v, want HA_EXPERT_POLLING_INVALID with 400", err)
	}
	if h.pending != nil {
		t.Errorf("pending = %+v, want nothing saved", h.pending)
	}
}

func TestSelectionViewCarriesThePollingBlock(t *testing.T) {
	h := &Host{pending: &selection.Selection{Steps: map[string]bool{"83": true}, HAPortsExpert: []string{"sample"}, HAPortsExpertPolling: map[string]json.RawMessage{"sample": pollingBlockForSave}}}
	view, err := h.Selection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(view.HAPortsExpertPolling["sample"]) != string(pollingBlockForSave) {
		t.Errorf("view polling = %v, want the block", view.HAPortsExpertPolling)
	}
}
