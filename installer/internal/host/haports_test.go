package host

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/haports"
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
