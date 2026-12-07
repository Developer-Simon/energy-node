package expert

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/hacs"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
)

// hacsRunner answers a HACS builder call like the real builder: it writes a
// port folder to --out and the report to --report, with port_dir set to --out.
func hacsRunner(t *testing.T, fixture string, runErr error, calls *[][]string) Runner {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		*calls = append(*calls, append([]string{name}, args...))
		var out, report string
		for i, a := range args {
			if i+1 >= len(args) {
				break
			}
			switch a {
			case "--out":
				out = args[i+1]
			case "--report":
				report = args[i+1]
			}
		}
		if out != "" {
			if err := os.MkdirAll(out, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(out, "port.json"), []byte(`{"format": 1}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if report != "" {
			body := strings.ReplaceAll(string(data), `"OUT"`, `"`+out+`"`)
			if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return nil, runErr
	}
}

func TestBuildHACSPassesTokenFromEnv(t *testing.T) {
	const token = "tok-secret-123"
	t.Setenv("GITHUB_TOKEN", token)

	var calls [][]string
	if _, err := BuildHACS(context.Background(), "/venv/bin/python", "owner/name", "v1.2.0", "", "arm64", t.TempDir(), true, hacsRunner(t, "report-hacs-ok.json", nil, &calls)); err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	for _, arg := range calls[0] {
		if strings.Contains(arg, token) {
			t.Fatalf("token passed as argument: %v", calls[0])
		}
	}

	// The builder gets the environment of the installer through ExecRunner.
	out, err := ExecRunner(context.Background(), "sh", "-c", `printf %s "$GITHUB_TOKEN"`)
	if err != nil {
		t.Skipf("sh not available: %v", err)
	}
	if string(out) != token {
		t.Fatalf("ExecRunner dropped GITHUB_TOKEN, got %q", out)
	}
}

func TestBuildHACSParsesSource(t *testing.T) {
	var calls [][]string
	cache := t.TempDir()
	rep, err := BuildHACS(context.Background(), "/venv/bin/python", "owner/name", "", "", "arm64", cache, true, hacsRunner(t, "report-hacs-ok.json", nil, &calls))
	if err != nil {
		t.Fatalf("BuildHACS: %v", err)
	}
	if rep.Source == nil || rep.Source.Repo != "owner/name" || rep.Source.Kind != "hacs" || !rep.Source.Listed {
		t.Fatalf("source = %+v", rep.Source)
	}
	if rep.Source.Ref != nil || rep.Source.License != nil || rep.Source.Release {
		t.Fatalf("null or false fields wrong: %+v", rep.Source)
	}
	if rep.Source.Commit != "0123456789abcdef0123456789abcdef01234567" || rep.Source.ArchiveSHA256 == "" {
		t.Fatalf("commit or archive hash missing: %+v", rep.Source)
	}
	if rep.Domain != "nina" {
		t.Fatalf("domain = %q", rep.Domain)
	}

	// The ok build moves to its final folder, the report points there.
	final, finalReport := HACSBuildPaths(cache, "nina", "arm64")
	if rep.PortDir == nil || *rep.PortDir != final {
		t.Fatalf("port_dir = %v, want %s", rep.PortDir, final)
	}
	if _, err := os.Stat(filepath.Join(final, "port.json")); err != nil {
		t.Fatalf("port folder not moved: %v", err)
	}
	reread, err := LoadReport(finalReport)
	if err != nil || reread.PortDir == nil || *reread.PortDir != final {
		t.Fatalf("report not rewritten: %v %+v", err, reread)
	}

	tmpOut := calls[0][indexOf(calls[0], "--out")+1]
	want := []string{"/venv/bin/python", "-m", "ha_ports_builder", "hacs", "owner/name",
		"--arch", "arm64", "--out", tmpOut, "--report", tmpOut + ".json",
		"--cache", filepath.Join(cache, "ha-expert", "cache"), "--listed"}
	if !reflect.DeepEqual(calls[0], want) {
		t.Fatalf("calls = %v, want %v", calls[0], want)
	}
	if _, err := os.Stat(tmpOut); !os.IsNotExist(err) {
		t.Fatalf("temporary folder left behind: %v", err)
	}
}

func TestBuildHACSFailedBuildKeepsOlderOkBuild(t *testing.T) {
	cache := t.TempDir()
	var calls [][]string
	if _, err := BuildHACS(context.Background(), "/venv/bin/python", "owner/name", "", "", "arm64", cache, true, hacsRunner(t, "report-hacs-ok.json", nil, &calls)); err != nil {
		t.Fatal(err)
	}
	final, _ := HACSBuildPaths(cache, "nina", "arm64")
	if _, err := os.Stat(filepath.Join(final, "port.json")); err != nil {
		t.Fatal(err)
	}
	// A rejected run for the same domain must not touch the ok build.
	if _, err := BuildHACS(context.Background(), "/venv/bin/python", "owner/name", "", "", "arm64", cache, false, hacsRunner(t, "report-rejected.json", nil, &calls)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(final, "port.json")); err != nil {
		t.Fatalf("older ok build replaced by a rejected run: %v", err)
	}
}

func TestLoadReportsSkipsHACSBuilds(t *testing.T) {
	cache := t.TempDir()
	var calls [][]string
	if _, err := BuildHACS(context.Background(), "/venv/bin/python", "owner/name", "", "", "arm64", cache, true, hacsRunner(t, "report-hacs-ok.json", nil, &calls)); err != nil {
		t.Fatal(err)
	}
	cached, err := LoadReports(cache, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 0 {
		t.Fatalf("expert listing picked up HACS builds: %v", cached)
	}
	hacsBuilds, err := LoadHACSReports(cache, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := hacsBuilds["nina"]; !ok || len(hacsBuilds) != 1 {
		t.Fatalf("LoadHACSReports = %v, want nina", hacsBuilds)
	}
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func TestUpdateHintRelease(t *testing.T) {
	rel := &Report{Source: &ReportSource{Kind: "hacs", Release: true, Ref: strPtr("v1.2.0")}}
	src := selection.ExpertSource{Kind: "hacs", Commit: "aaa"}
	if got := UpdateHint(hacs.Entry{LastVersion: "v1.3.0"}, src, rel); got != "hacs_update_available" {
		t.Fatalf("newer release hint = %q", got)
	}
	if got := UpdateHint(hacs.Entry{LastVersion: "v1.2.0"}, src, rel); got != "" {
		t.Fatalf("same release hint = %q, want empty", got)
	}
	if got := UpdateHint(hacs.Entry{LastVersion: "v1.10.0"}, src, rel); got != "hacs_update_available" {
		t.Fatalf("v1.10.0 after v1.2.0 hint = %q, want update", got)
	}
}

func TestUpdateHintCommit(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	dev := &Report{Source: &ReportSource{Kind: "hacs", Release: false}}
	src := selection.ExpertSource{Kind: "hacs", Commit: commit}
	if got := UpdateHint(hacs.Entry{LastCommit: "ffffffff"}, src, dev); got != "hacs_update_available" {
		t.Fatalf("other commit hint = %q", got)
	}
	if got := UpdateHint(hacs.Entry{LastCommit: "0123456"}, src, dev); got != "" {
		t.Fatalf("same commit hint = %q, want empty", got)
	}
}

func strPtr(s string) *string { return &s }
