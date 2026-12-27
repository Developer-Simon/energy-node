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

func TestBuildParsesDevicesHint(t *testing.T) {
	var calls [][]string
	rep, err := Build(context.Background(), "/venv/bin/python", "nina", "arm64", t.TempDir(), reportRunner(t, "report-hint.json", nil, &calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	hint := rep.DevicesHint
	if hint == nil || len(hint.Keys) != 2 {
		t.Fatalf("devices_hint = %+v, want two keys", hint)
	}
	host, key := hint.Keys[0], hint.Keys[1]
	if host.Key != "host" || host.Where != "data" || !host.Required || host.Secret {
		t.Errorf("host key = %+v", host)
	}
	if host.Label == nil || *host.Label != "Host" || host.Description == nil {
		t.Errorf("host label/description = %v / %v", host.Label, host.Description)
	}
	if key.Key != "api_key" || !key.Secret || key.Label == nil || key.Description != nil {
		t.Errorf("api_key key = %+v", key)
	}
	if !reflect.DeepEqual(hint.Warnings, []string{"nina: Geraet ohne Standort"}) {
		t.Errorf("warnings = %v", hint.Warnings)
	}
}

func TestBuildAcceptsReportWithoutHint(t *testing.T) {
	var calls [][]string
	rep, err := Build(context.Background(), "/venv/bin/python", "nina", "arm64", t.TempDir(), reportRunner(t, "report-ok.json", nil, &calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.DevicesHint != nil {
		t.Fatalf("devices_hint = %+v, want nil for an old report", rep.DevicesHint)
	}
	if rep.PollingHint != nil {
		t.Fatalf("polling_hint = %+v, want nil for an old report", rep.PollingHint)
	}
}

func TestBuildParsesPollingHint(t *testing.T) {
	var calls [][]string
	rep, err := Build(context.Background(), "/venv/bin/python", "nina", "arm64", t.TempDir(), reportRunner(t, "report-polling.json", nil, &calls))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	hint := rep.PollingHint
	if hint == nil || len(hint.Coordinators) != 2 || len(hint.Keys) != 1 || hint.Suggestion.Interval == nil || hint.Suggestion.Diagnostic == nil {
		t.Fatalf("polling_hint = %+v", hint)
	}
	live, firmware := hint.Coordinators[0], hint.Coordinators[1]
	if live.Name != "LiveCoordinator" || live.IntervalS == nil || *live.IntervalS != 300 {
		t.Errorf("live coordinator = %+v", live)
	}
	if firmware.Name != "FirmwareCoordinator" || firmware.IntervalS != nil {
		t.Errorf("firmware coordinator = %+v, want a null interval", firmware)
	}
	key := hint.Keys[0]
	if key.Key != "scan_interval" || key.Where != "options" || key.Default == nil || *key.Default != 300 {
		t.Errorf("key = %+v", key)
	}
	interval, diagnostic := hint.Suggestion.Interval, hint.Suggestion.Diagnostic
	if interval.Target != "coordinator:LiveCoordinator" || interval.DefaultS == nil || *interval.DefaultS != 300 {
		t.Errorf("interval suggestion = %+v", interval)
	}
	if diagnostic.Target != "coordinator:FirmwareCoordinator" || diagnostic.DefaultMultiplier == nil || *diagnostic.DefaultMultiplier != 12 {
		t.Errorf("diagnostic suggestion = %+v", diagnostic)
	}
}

func TestPollingHintViewListsNeverNil(t *testing.T) {
	if PollingHintView(nil) != nil {
		t.Fatal("a nil hint must stay nil")
	}
	view := PollingHintView(&PollingHint{})
	if view.Coordinators == nil || view.Keys == nil {
		t.Fatalf("lists must not be nil: %+v", view)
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

// writeBuildReport puts the builder report of one build into the cache.
func writeBuildReport(t *testing.T, cache, domain, arch, body string) {
	t.Helper()
	dir := filepath.Join(cache, "ha-expert", "builds")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, domain+"-"+arch+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildBody is the report of a build whose port folder exists. extra adds
// fields and starts with a comma.
func buildBody(t *testing.T, cache, domain, arch, status, extra string) string {
	t.Helper()
	port := filepath.Join(cache, "ha-expert", "builds", domain+"-"+arch)
	if err := os.MkdirAll(port, 0o755); err != nil {
		t.Fatal(err)
	}
	return `{"status":"` + status + `","domain":"` + domain + `","port_dir":"` + filepath.ToSlash(port) + `"` + extra + `}`
}

func TestLoadReportsKeepsOkOnly(t *testing.T) {
	cache := t.TempDir()
	writeBuildReport(t, cache, "nina", "arm64", buildBody(t, cache, "nina", "arm64", "ok", ""))
	writeBuildReport(t, cache, "bad", "arm64", buildBody(t, cache, "bad", "arm64", "failed", ""))
	writeBuildReport(t, cache, "rej", "arm64", buildBody(t, cache, "rej", "arm64", "rejected", ""))
	reports, err := LoadReports(cache, "arm64")
	if err != nil {
		t.Fatalf("LoadReports: %v", err)
	}
	if len(reports) != 1 || reports["nina"].Status != "ok" {
		t.Errorf("reports = %+v, want only the ok build of nina", reports)
	}
}

func TestLoadReportsSkipsMissingPortDir(t *testing.T) {
	cache := t.TempDir()
	writeBuildReport(t, cache, "nulldir", "arm64", `{"status":"ok","domain":"nulldir","port_dir":null}`)
	writeBuildReport(t, cache, "gone", "arm64", `{"status":"ok","domain":"gone","port_dir":"`+filepath.ToSlash(filepath.Join(cache, "gone"))+`"}`)
	plain := filepath.Join(cache, "plain")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuildReport(t, cache, "plain", "arm64", `{"status":"ok","domain":"plain","port_dir":"`+filepath.ToSlash(plain)+`"}`)
	reports, err := LoadReports(cache, "arm64")
	if err != nil {
		t.Fatalf("LoadReports: %v", err)
	}
	if len(reports) != 0 {
		t.Errorf("reports = %+v, want none", reports)
	}
}

func TestLoadReportsSkipsBrokenFile(t *testing.T) {
	cache := t.TempDir()
	writeBuildReport(t, cache, "broken", "arm64", "{not json")
	writeBuildReport(t, cache, "nina", "arm64", buildBody(t, cache, "nina", "arm64", "ok", ""))
	reports, err := LoadReports(cache, "arm64")
	if err != nil {
		t.Fatalf("a broken file must not be an error: %v", err)
	}
	if len(reports) != 1 || reports["nina"].Status != "ok" {
		t.Errorf("reports = %+v, want only nina", reports)
	}
}

func TestLoadReportsOtherArchIgnored(t *testing.T) {
	cache := t.TempDir()
	writeBuildReport(t, cache, "nina", "amd64", buildBody(t, cache, "nina", "amd64", "ok", ""))
	reports, err := LoadReports(cache, "arm64")
	if err != nil {
		t.Fatalf("LoadReports: %v", err)
	}
	if reports == nil || len(reports) != 0 {
		t.Errorf("reports = %+v, want an empty map for arm64", reports)
	}
	reports, err = LoadReports(t.TempDir(), "arm64")
	if err != nil || reports == nil || len(reports) != 0 {
		t.Errorf("missing builds folder: reports = %+v, err = %v, want an empty map", reports, err)
	}
}

func TestReportStaleWhenHashDiffers(t *testing.T) {
	cached := map[string]Report{
		"same":    {Status: "ok", Domain: "same", BuilderSHA: "b1", LayerSHA: "l1"},
		"builder": {Status: "ok", Domain: "builder", BuilderSHA: "b0", LayerSHA: "l1"},
		"layer":   {Status: "ok", Domain: "layer", BuilderSHA: "b1", LayerSHA: "l0"},
	}
	got := ViewBuilds(cached, nil, "b1", "l1")
	if got["same"].Stale {
		t.Errorf("same = %+v, want not stale", got["same"])
	}
	if !got["builder"].Stale || !got["layer"].Stale {
		t.Errorf("builder = %+v, layer = %+v, want stale", got["builder"], got["layer"])
	}
}

func TestReportStaleWhenHashMissing(t *testing.T) {
	cached := map[string]Report{"nohash": {Status: "ok", Domain: "nohash"}}
	if got := ViewBuilds(cached, nil, "b1", "l1"); !got["nohash"].Stale {
		t.Errorf("a build without hashes must be stale: %+v", got["nohash"])
	}
	if got := ViewBuilds(cached, nil, "", ""); got["nohash"].Stale {
		t.Errorf("unknown current hashes must not mark a build stale: %+v", got["nohash"])
	}
	if got := ViewBuilds(cached, nil, "b1", ""); got["nohash"].Stale {
		t.Errorf("unknown layer hash must not mark a build stale: %+v", got["nohash"])
	}
}
