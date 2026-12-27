package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

const (
	hacsNewCommit = "1111111111111111111111111111111111111111"
	hacsOldCommit = "2222222222222222222222222222222222222222"
)

// hacsDirectoryJSON is a HACS directory with one integration, nina, whose last
// commit is lastCommit.
func hacsDirectoryJSON(lastCommit string) string {
	return `{"1":{"full_name":"o/nina","domain":"nina","manifest_name":"Nina","description":"Meter readings",` +
		`"stargazers_count":41,"last_version":"v1.2.0","last_commit":"` + lastCommit + `","topics":["energy"]}}`
}

// hacsStubs replaces the directory download and the HACS build. The build
// records its arguments and returns report.
type hacsStubs struct {
	directory []byte
	fetchErr  error
	report    *expert.Report
	calls     []string
}

func stubHACS(t *testing.T, lastCommit string) *hacsStubs {
	t.Helper()
	st := &hacsStubs{directory: []byte(hacsDirectoryJSON(lastCommit))}
	origFetch, origBuild := fetchHACSDirectory, buildHACS
	t.Cleanup(func() { fetchHACSDirectory, buildHACS = origFetch, origBuild })
	fetchHACSDirectory = func(ctx context.Context, url string, maxBytes int64) ([]byte, error) {
		if st.fetchErr != nil {
			return nil, st.fetchErr
		}
		return st.directory, nil
	}
	buildHACS = func(ctx context.Context, vpy, repo, ref, domain, arch, cacheDir string, listed bool, run expert.Runner) (*expert.Report, error) {
		st.calls = append(st.calls, strings.Join([]string{repo, ref, domain, map[bool]string{true: "listed", false: "not-listed"}[listed]}, " "))
		if st.report != nil {
			rep := *st.report
			return &rep, nil
		}
		return &expert.Report{Status: "ok", Domain: "nina", Pretest: "skipped", Source: &expert.ReportSource{
			Kind: "hacs", Repo: repo, Listed: listed, Commit: hacsNewCommit, ArchiveSHA256: strings.Repeat("a", 64),
		}}, nil
	}
	return st
}

func TestSaveSelectionCarriesTheHACSSources(t *testing.T) {
	h := &Host{pending: &selection.Selection{HAPortsExpert: []string{"nina"}}}
	sources := map[string]hostapi.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsNewCommit, ConfirmedCommit: hacsNewCommit}}
	devices := map[string]json.RawMessage{"nina": json.RawMessage(`[{"host":"a"}]`)}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, []string{"nina"}, devices, sources, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	got := h.pending.HAPortsExpertSources["nina"]
	if got.Repo != "o/nina" || got.ConfirmedCommit != hacsNewCommit {
		t.Errorf("pending sources = %+v, want the saved HACS source", h.pending.HAPortsExpertSources)
	}
}

func TestSaveSelectionKeepsTheSourcesWhenNotGiven(t *testing.T) {
	h := &Host{pending: &selection.Selection{
		HAPortsExpert:        []string{"nina"},
		ExpertDevices:        map[string]json.RawMessage{"nina": json.RawMessage(`[{"host":"a"}]`)},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsNewCommit, ConfirmedCommit: hacsNewCommit}},
	}}
	if err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, nil, nil, nil, nil); err != nil {
		t.Fatalf("SaveSelection: %v", err)
	}
	if h.pending.HAPortsExpertSources["nina"].ConfirmedCommit != hacsNewCommit {
		t.Errorf("pending sources = %+v, want the stored ones kept", h.pending.HAPortsExpertSources)
	}
}

func TestSaveSelectionRefusesAnUnconfirmedHACSSource(t *testing.T) {
	h := &Host{}
	sources := map[string]hostapi.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsNewCommit}}
	devices := map[string]json.RawMessage{"nina": json.RawMessage(`[{"host":"a"}]`)}
	err := h.SaveSelection(context.Background(), map[string]bool{"83": true}, nil, []string{"nina"}, devices, sources, nil)
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "HA_HACS_NOT_CONFIRMED" {
		t.Fatalf("err = %v, want HA_HACS_NOT_CONFIRMED", err)
	}
}

func TestSelectionViewCarriesTheHACSSources(t *testing.T) {
	h := &Host{pending: &selection.Selection{
		HAPortsExpert:        []string{"nina"},
		HAPortsExpertSources: map[string]selection.ExpertSource{"nina": {Kind: "hacs", Repo: "o/nina", Commit: hacsNewCommit, ConfirmedCommit: hacsNewCommit}},
	}}
	view, err := h.Selection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.HAPortsExpertSources["nina"].Repo != "o/nina" || view.HAPortsExpertSources["nina"].ConfirmedCommit != hacsNewCommit {
		t.Errorf("view sources = %+v", view.HAPortsExpertSources)
	}
}

func TestHACSSearchesTheDirectoryAndListsTheBuilds(t *testing.T) {
	stubExpert(t)
	stubHACS(t, hacsNewCommit)
	view, err := expertHost(t, "arm64").HACS(context.Background(), "nina")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if view.Status != "ok" || view.FetchedAt == "" || len(view.Results) != 1 || view.Results[0].Repo != "o/nina" {
		t.Errorf("view = %+v, want ok with the nina entry", view)
	}
	if view.Results[0].Topics == nil || view.Builds == nil || view.Updates == nil {
		t.Errorf("topics, builds and updates must not be nil: %+v", view)
	}
}

func TestHACSOfflineWithoutCacheIsOffline(t *testing.T) {
	stubExpert(t)
	st := stubHACS(t, hacsNewCommit)
	st.fetchErr = errors.New("no network")
	view, err := expertHost(t, "arm64").HACS(context.Background(), "")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if view.Status != "offline" || len(view.Results) != 0 || view.Builds == nil {
		t.Errorf("view = %+v, want offline with empty lists", view)
	}
}

func TestHACSNoPythonAndArmv6Statuses(t *testing.T) {
	st := stubExpert(t)
	stubHACS(t, hacsNewCommit)
	st.noPython = true
	view, err := expertHost(t, "arm64").HACS(context.Background(), "")
	if err != nil || view.Status != "no_python" {
		t.Errorf("no python: view = %+v, err = %v", view, err)
	}
	view, err = expertHost(t, "armv6").HACS(context.Background(), "")
	if err != nil || view.Status != "arch_unsupported" {
		t.Errorf("armv6: view = %+v, err = %v", view, err)
	}
}

func TestBuildHACSReturnsTheReportWithItsSource(t *testing.T) {
	stubExpert(t)
	st := stubHACS(t, hacsNewCommit)
	rep, err := expertHost(t, "arm64").BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"})
	if err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	if rep.Status != "ok" || rep.Source == nil || rep.Source.Repo != "o/nina" || rep.Domains == nil {
		t.Errorf("report = %+v", rep)
	}
	if len(st.calls) != 1 || st.calls[0] != "o/nina   listed" {
		t.Errorf("builder calls = %v, want one listed build of o/nina", st.calls)
	}
}

func TestBuildHACSNotListedWhenTheDirectoryDoesNotKnowIt(t *testing.T) {
	stubExpert(t)
	st := stubHACS(t, hacsNewCommit)
	if _, err := expertHost(t, "arm64").BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/other", Ref: "v1", Domain: "other"}); err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	if len(st.calls) != 1 || st.calls[0] != "o/other v1 other not-listed" {
		t.Errorf("builder calls = %v, want a not-listed build", st.calls)
	}
}

func TestBuildHACSRefusesBadRepoDomainAndArch(t *testing.T) {
	stubExpert(t)
	stubHACS(t, hacsNewCommit)
	for _, req := range []hostapi.HACSBuildRequest{{Repo: "../x"}, {Repo: "o"}, {Repo: "o/n", Domain: "Bad-Domain"}} {
		if _, err := expertHost(t, "arm64").BuildHACS(context.Background(), req); err == nil {
			t.Errorf("request %+v: want BAD_REQUEST", req)
		}
	}
	if _, err := expertHost(t, "armv6").BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/n"}); err == nil {
		t.Error("armv6: want ARCH_UNSUPPORTED")
	}
}

func TestBuildHACSWhileAnotherBuildRunsIsBusy(t *testing.T) {
	stubExpert(t)
	stubHACS(t, hacsNewCommit)
	h := expertHost(t, "arm64")
	h.expertBuilding = true
	_, err := h.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"})
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "BUSY" {
		t.Fatalf("err = %v, want BUSY", err)
	}
}

func TestHACSViewShowsTheSessionBuildAndAnUpdateHint(t *testing.T) {
	stubExpert(t)
	h := expertHost(t, "arm64")
	st := stubHACS(t, hacsNewCommit)
	st.report = &expert.Report{Status: "ok", Domain: "nina", Pretest: "skipped", Source: &expert.ReportSource{
		Kind: "hacs", Repo: "o/nina", Listed: true, Commit: hacsOldCommit,
	}}
	if _, err := h.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"}); err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	view, err := h.HACS(context.Background(), "")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if view.Builds["nina"].Source == nil || view.Builds["nina"].Source.Commit != hacsOldCommit {
		t.Errorf("builds = %+v, want the session build of nina", view.Builds)
	}
	if view.Updates["nina"] != "hacs_update_available" {
		t.Errorf("updates = %v, want an update hint for the older build", view.Updates)
	}
}
