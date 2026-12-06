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
