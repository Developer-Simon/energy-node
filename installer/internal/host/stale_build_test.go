package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// Builder and layer hashes of expertHost.
var (
	currentBuilderSHA = strings.Repeat("b", 64)
	currentLayerSHA   = strings.Repeat("c", 64)
	oldSHA            = strings.Repeat("a", 64)
)

func stageNina(t *testing.T, h *Host, sources map[string]selection.ExpertSource) error {
	t.Helper()
	sel := &selection.Selection{Steps: map[string]bool{"87": true}, HAPortsExpert: []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"name": "Meter"}]`)},
		HAPortsExpertSources: sources}
	return h.stageHAPorts(context.Background(), &transport.Client{}, sel, &recordingSink{})
}

func TestStageRefusesAnOutdatedBuild(t *testing.T) {
	hacs := map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsTestCommit, ConfirmedCommit: hacsTestCommit}}
	for name, c := range map[string]struct {
		builder, layer string
		sources        map[string]selection.ExpertSource
		stale          bool
	}{
		"core unstamped":   {stale: true},
		"core old layer":   {builder: currentBuilderSHA, layer: oldSHA, stale: true},
		"core old builder": {builder: oldSHA, layer: currentLayerSHA, stale: true},
		"core current":     {builder: currentBuilderSHA, layer: currentLayerSHA},
		"hacs unstamped":   {sources: hacs, stale: true},
		"hacs old layer":   {builder: currentBuilderSHA, layer: oldSHA, sources: hacs, stale: true},
		"hacs current":     {builder: currentBuilderSHA, layer: currentLayerSHA, sources: hacs},
	} {
		t.Run(name, func(t *testing.T) {
			stub := stubHAPorts(t)
			h := expertHost(t, "arm64")
			cache := h.expertCacheDir()
			stamp := expert.StampReport
			if c.sources != nil {
				hacsBuildFixture(t, cache, hacsTestCommit)
				stamp = expert.StampHACSReport
			} else {
				expertBuildFixture(t, cache, "ok")
			}
			if c.layer != "" {
				if err := stamp(cache, "nina", "arm64", c.builder, c.layer); err != nil {
					t.Fatal(err)
				}
			}

			err := stageNina(t, h, c.sources)
			if !c.stale {
				if err != nil {
					t.Fatalf("stageHAPorts: %v", err)
				}
				return
			}
			var hErr *hostapi.Error
			if !errors.As(err, &hErr) || hErr.Code != "HA_EXPERT_BUILD_STALE" || hErr.Detail != "nina arm64" {
				t.Fatalf("err = %v, want HA_EXPERT_BUILD_STALE for nina arm64", err)
			}
			if len(stub.staged) != 0 {
				t.Fatalf("an outdated build still uploaded: %v", stub.staged)
			}
		})
	}
}

func TestBuildHACSStampsTheBuild(t *testing.T) {
	stubExpert(t)
	stubHACS(t, hacsNewCommit)
	h := expertHost(t, "arm64")
	// The builder leaves the report without hashes.
	inner := buildHACS
	buildHACS = func(ctx context.Context, vpy, repo, ref, domain, arch, cacheDir string, listed bool, run expert.Runner) (*expert.Report, error) {
		hacsBuildFixture(t, cacheDir, hacsNewCommit)
		return inner(ctx, vpy, repo, ref, domain, arch, cacheDir, listed, run)
	}
	if _, err := h.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"}); err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	_, reportPath := expert.HACSBuildPaths(h.expertCacheDir(), "nina", "arm64")
	rep, err := expert.LoadReport(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	if rep.BuilderSHA != currentBuilderSHA || rep.LayerSHA != currentLayerSHA {
		t.Errorf("stamp = %q %q, want the current builder and layer", rep.BuilderSHA, rep.LayerSHA)
	}
}

func TestHACSViewMarksAnOutdatedCachedBuild(t *testing.T) {
	stubExpert(t)
	stubHACS(t, hacsNewCommit)
	h := expertHost(t, "arm64")
	hacsBuildFixture(t, h.expertCacheDir(), hacsNewCommit)
	if _, err := os.Stat(h.expertCacheDir()); err != nil {
		t.Fatal(err)
	}
	view, err := h.HACS(context.Background(), "")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if !view.Builds["nina"].Stale {
		t.Errorf("nina = %+v, want the unstamped cached build marked stale", view.Builds["nina"])
	}
}
