package expert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// reportRunner answers a builder call by writing the fixture to the path
// after --report, as the real builder does, and returns runErr.
func reportRunner(t *testing.T, fixture string, runErr error, calls *[][]string) Runner {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, append([]string{name}, args...))
		for i, a := range args {
			if a == "--report" && i+1 < len(args) {
				if err := os.WriteFile(args[i+1], data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		return nil, runErr
	}
}

func TestBuildParsesReport(t *testing.T) {
	var calls [][]string
	cache := t.TempDir()
	rep, err := Build(context.Background(), "/venv/bin/python", "nina", "arm64", cache, reportRunner(t, "report-ok.json", nil, &calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Status != "ok" || rep.Domain != "nina" || rep.Pretest != "ok" {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Reason != nil || rep.IssueURL != nil {
		t.Fatalf("null fields not nil: reason=%v issue=%v", rep.Reason, rep.IssueURL)
	}
	if rep.PortDir == nil || *rep.PortDir != "/cache/ha-expert/builds/nina-arm64" {
		t.Fatalf("port_dir = %v", rep.PortDir)
	}
	if !reflect.DeepEqual(rep.Warnings, []string{"push: iot_class is cloud_push"}) {
		t.Fatalf("warnings = %v", rep.Warnings)
	}

	out := filepath.Join(cache, "ha-expert", "builds", "nina-arm64")
	want := []string{"/venv/bin/python", "-m", "ha_ports_builder", "expert", "nina",
		"--arch", "arm64", "--out", out, "--report", out + ".json",
		"--cache", filepath.Join(cache, "ha-expert", "cache")}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("calls = %v, want one call %v", calls, want)
	}
}

func TestBuildRejectedExitCode2(t *testing.T) {
	var calls [][]string
	// Exit code 2 reaches the runner as an error, but the report is the result.
	rep, err := Build(context.Background(), "/venv/bin/python", "hue", "amd64", t.TempDir(),
		reportRunner(t, "report-rejected.json", errors.New("exit status 2"), &calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Status != "rejected" || rep.Reason == nil || *rep.Reason != "CURATED" {
		t.Fatalf("report = %+v", rep)
	}
}

func TestBuildWithoutReportIsError(t *testing.T) {
	run := func(context.Context, string, ...string) ([]byte, error) {
		return []byte("no module named ha_ports_builder"), errors.New("exit status 1")
	}
	if _, err := Build(context.Background(), "/venv/bin/python", "nina", "arm64", t.TempDir(), run); err == nil {
		t.Fatal("Build without a report returned no error")
	}
}

func TestComponentsParsesList(t *testing.T) {
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		want := []string{"-m", "ha_ports_builder", "components", "--json"}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args = %v, want %v", args, want)
		}
		return []byte(`[{"domain":"hue","curated":true},{"domain":"nina","curated":false}]`), nil
	}
	comps, err := Components(context.Background(), "/venv/bin/python", run)
	if err != nil {
		t.Fatalf("Components: %v", err)
	}
	want := []Component{{Domain: "hue", Curated: true}, {Domain: "nina", Curated: false}}
	if !reflect.DeepEqual(comps, want) {
		t.Fatalf("comps = %+v", comps)
	}
}
