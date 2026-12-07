package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// fakeRunner answers the commands of the expert path without a network or
// a real Python. Every call is recorded as one line.
type fakeRunner struct {
	calls   []string
	pyError bool
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, line)
	switch {
	case len(args) > 0 && args[0] == "-c":
		if f.pyError {
			return nil, errors.New("not found")
		}
		return []byte("3.13.1\n"), nil
	case len(args) >= 3 && args[1] == "venv":
		return nil, os.MkdirAll(args[2], 0o755)
	case len(args) >= 3 && args[1] == "ha_ports_builder" && args[2] == "components":
		return []byte(`[{"domain":"sample_sensor","curated":false},{"domain":"nordpool","curated":true}]`), nil
	case len(args) >= 3 && args[1] == "ha_ports_builder" && args[2] == "hacs":
		// The builder creates the output folder and writes the report, as it does on a real run.
		var out, report string
		for i, a := range args {
			switch a {
			case "--out":
				out = args[i+1]
			case "--report":
				report = args[i+1]
			}
		}
		if out == "" || report == "" {
			return nil, errors.New("no --out or --report")
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return nil, err
		}
		rep := `{"status":"ok","domain":"nina","pretest":"skipped","warnings":["NOT_LISTED"],"missing_names":null,` +
			`"source":{"kind":"hacs","repo":"o/nina","listed":false,"ref":null,"commit":"` + hacsCommit + `",` +
			`"release":false,"archive_sha256":"` + strings.Repeat("a", 64) + `","license":null}}`
		return nil, os.WriteFile(report, []byte(rep), 0o644)
	case len(args) >= 3 && args[1] == "ha_ports_builder" && args[2] == "expert":
		// The report goes to the --report path, as the real builder writes it.
		for i, a := range args {
			if a == "--report" {
				rep := `{"status":"ok","domain":"sample_sensor","pretest":"ok","warnings":null,"missing_names":null}`
				return nil, os.WriteFile(args[i+1], []byte(rep), 0o644)
			}
		}
		return nil, errors.New("no --report")
	}
	return nil, nil
}

func (f *fakeRunner) has(substr string) bool {
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

func writeWheels(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	builder := filepath.Join(dir, "ha_ports_builder-1.0-py3-none-any.whl")
	layer := filepath.Join(dir, "energy_node_common-1.0-py3-none-any.whl")
	if err := os.WriteFile(builder, []byte("builder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layer, []byte("layer"), 0o644); err != nil {
		t.Fatal(err)
	}
	return builder, layer, filepath.Join(dir, "cache")
}

func TestExpertHooksRunThroughTheRunner(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	run := &fakeRunner{}
	w, err := newWiring(builder, layer, cache, run.run)
	if err != nil {
		t.Fatal(err)
	}

	view, err := w.ExpertPorts(context.Background())
	if err != nil {
		t.Fatalf("ExpertPorts: %v", err)
	}
	if view.Status != "ok" || view.Python != "3.13.1" || !view.Pretest {
		t.Fatalf("view = %+v, want status ok, python 3.13.1, pretest", view)
	}
	if len(view.Components) != 2 || !view.Components[1].Curated {
		t.Fatalf("components = %+v", view.Components)
	}
	if !run.has("ha_ports_builder components --json") {
		t.Errorf("components not run through the runner: %v", run.calls)
	}
	if !run.has("install --no-index --no-deps " + builder + " " + layer) {
		t.Errorf("the two local wheels not installed: %v", run.calls)
	}

	rep, err := w.BuildExpertPort(context.Background(), "sample_sensor")
	if err != nil {
		t.Fatalf("BuildExpertPort: %v", err)
	}
	if rep.Status != "ok" || rep.Domain != "sample_sensor" || rep.Warnings == nil {
		t.Fatalf("report = %+v", rep)
	}
	if !run.has("ha_ports_builder expert sample_sensor --arch arm64") {
		t.Errorf("build not run through the runner with arch arm64: %v", run.calls)
	}
	if _, err := os.Stat(filepath.Join(cache, "ha-expert", "builds", "sample_sensor-arm64.json")); err != nil {
		t.Errorf("build report not written to the cache: %v", err)
	}
}

func TestExpertHooksNoPython(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	run := &fakeRunner{pyError: true}
	w, err := newWiring(builder, layer, cache, run.run)
	if err != nil {
		t.Fatal(err)
	}
	view, err := w.ExpertPorts(context.Background())
	if err != nil {
		t.Fatalf("ExpertPorts: %v", err)
	}
	if view.Status != "no_python" {
		t.Fatalf("status = %q, want no_python", view.Status)
	}
}

func TestExpertBuildRejectsBadDomain(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	w, err := newWiring(builder, layer, cache, (&fakeRunner{}).run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.BuildExpertPort(context.Background(), "Bad-Domain"); err == nil {
		t.Fatal("want BAD_REQUEST for a domain with dashes")
	}
}

func TestNewWiringMissingWheel(t *testing.T) {
	_, layer, cache := writeWheels(t)
	if _, err := newWiring(filepath.Join(t.TempDir(), "missing.whl"), layer, cache, expert.ExecRunner); err == nil {
		t.Fatal("want an error for a missing builder wheel")
	}
}

func TestReportViewListsNeverNil(t *testing.T) {
	raw, _ := json.Marshal(expert.Report{Status: "failed"})
	path := filepath.Join(t.TempDir(), "r.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := expert.LoadReport(path)
	if err != nil {
		t.Fatal(err)
	}
	view := reportView(rep)
	if view.Warnings == nil || view.MissingNames == nil {
		t.Fatalf("lists must not be nil: %+v", view)
	}
}

const hacsCommit = "1111111111111111111111111111111111111111"

// hacsDirectory is a HACS directory with one integration, nina.
const hacsDirectory = `{"1":{"full_name":"o/nina","domain":"nina","manifest_name":"Nina","description":"Meter readings",` +
	`"stargazers_count":41,"last_version":"v1.2.0","last_commit":"` + hacsCommit + `","topics":["energy"]}}`

func TestHACSHooksSearchTheDirectoryAndBuild(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	run := &fakeRunner{}
	w, err := newWiring(builder, layer, cache, run.run)
	if err != nil {
		t.Fatal(err)
	}
	w.getter = func(context.Context, string, int64) ([]byte, error) { return []byte(hacsDirectory), nil }

	view, err := w.HACS(context.Background(), "nina")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if view.Status != "ok" || view.FetchedAt == "" || len(view.Results) != 1 || view.Results[0].Repo != "o/nina" {
		t.Fatalf("view = %+v, want ok with the nina entry", view)
	}

	rep, err := w.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"})
	if err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	if rep.Status != "ok" || rep.Source == nil || rep.Source.Repo != "o/nina" || rep.Domains == nil {
		t.Fatalf("report = %+v", rep)
	}
	if !run.has("ha_ports_builder hacs o/nina --arch arm64") || !run.has("--listed") {
		t.Errorf("build not run through the runner as a listed HACS build: %v", run.calls)
	}

	view, err = w.HACS(context.Background(), "")
	if err != nil {
		t.Fatalf("HACS after the build: %v", err)
	}
	if view.Builds["nina"].Source == nil {
		t.Errorf("builds = %+v, want the session build of nina", view.Builds)
	}
}

func TestHACSHooksOfflineWithoutCache(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	w, err := newWiring(builder, layer, cache, (&fakeRunner{}).run)
	if err != nil {
		t.Fatal(err)
	}
	w.getter = func(context.Context, string, int64) ([]byte, error) { return nil, errors.New("no network") }
	view, err := w.HACS(context.Background(), "")
	if err != nil {
		t.Fatalf("HACS: %v", err)
	}
	if view.Status != "offline" || view.Results == nil || view.Builds == nil {
		t.Errorf("view = %+v, want offline with empty lists", view)
	}
}

func TestHACSBuildRejectsBadRepoAndSharesTheBuildSlot(t *testing.T) {
	builder, layer, cache := writeWheels(t)
	w, err := newWiring(builder, layer, cache, (&fakeRunner{}).run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "../x"}); err == nil {
		t.Error("want BAD_REQUEST for a repository outside owner/name")
	}
	w.building.Lock()
	_, err = w.BuildHACS(context.Background(), hostapi.HACSBuildRequest{Repo: "o/nina"})
	w.building.Unlock()
	var hErr *hostapi.Error
	if !errors.As(err, &hErr) || hErr.Code != "BUSY" {
		t.Errorf("err = %v, want BUSY while an expert build runs", err)
	}
}
