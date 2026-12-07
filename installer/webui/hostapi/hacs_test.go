package hostapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

func TestHACSReturnsTheViewInSnakeCase(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	ref := "v1.2.0"
	license := "MIT"
	fake.HACSView = &hostapi.HACSView{
		Status: "ok", Stale: true, FetchedAt: "2026-12-07T10:00:00Z",
		Results: []hostapi.HACSEntry{{Repo: "o/nina", Domain: "nina", Name: "Nina", Stars: 12, LastVersion: "v1.2.0", LastCommit: "abc123", Topics: []string{"energy"}}},
		Builds: map[string]hostapi.ExpertReport{"nina": {
			Status: "ok", Domain: "nina", Pretest: "skipped",
			Source: &hostapi.ExpertReportSource{Kind: "hacs", Repo: "o/nina", Listed: true, Ref: &ref, Commit: "abc123", Release: true, ArchiveSHA256: "ff", License: &license},
		}},
		Updates: map[string]string{"nina": "hacs_update_available"},
	}
	rec := do(t, server, http.MethodGet, "/api/ha-ports/hacs?q=nina", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.LastHACSQuery != "nina" {
		t.Errorf("LastHACSQuery = %q, want nina", fake.LastHACSQuery)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	for _, key := range []string{"status", "stale", "fetched_at", "results", "builds", "updates"} {
		if _, ok := got[key]; !ok {
			t.Errorf("view lacks the key %q: %s", key, rec.Body.String())
		}
	}
	if got["status"] != "ok" || got["stale"] != true || got["fetched_at"] != "2026-12-07T10:00:00Z" {
		t.Errorf("view = %v", got)
	}
	results, _ := got["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results = %v, want one entry", got["results"])
	}
	entry, _ := results[0].(map[string]any)
	if entry["repo"] != "o/nina" || entry["domain"] != "nina" || entry["last_version"] != "v1.2.0" {
		t.Errorf("entry = %v", entry)
	}
	builds, _ := got["builds"].(map[string]any)
	report, _ := builds["nina"].(map[string]any)
	source, _ := report["source"].(map[string]any)
	if source["repo"] != "o/nina" || source["release"] != true || source["ref"] != "v1.2.0" || source["archive_sha256"] != "ff" {
		t.Errorf("report source = %v", source)
	}
	if _, ok := report["domains"]; !ok {
		t.Errorf("report lacks the key domains: %v", report)
	}
	updates, _ := got["updates"].(map[string]any)
	if updates["nina"] != "hacs_update_available" {
		t.Errorf("updates = %v", updates)
	}
}

func TestHACSScenarioStatusesPassThrough(t *testing.T) {
	for _, status := range []string{"offline", "no_python", "arch_unsupported"} {
		server, fake := newTestServer(t, nil)
		connectFirst(t, server)
		fake.HACSView = &hostapi.HACSView{Status: status}
		rec := do(t, server, http.MethodGet, "/api/ha-ports/hacs", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", status, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"status":"`+status+`"`) {
			t.Errorf("%s: body = %s", status, rec.Body.String())
		}
		for _, empty := range []string{`"results":[]`, `"builds":{}`, `"updates":{}`} {
			if !strings.Contains(rec.Body.String(), empty) {
				t.Errorf("%s: body = %s, want %s, never null", status, rec.Body.String(), empty)
			}
		}
	}
}

func TestHACSIsRefusedWithoutAConnection(t *testing.T) {
	server, _ := newTestServer(t, nil)
	rec := do(t, server, http.MethodGet, "/api/ha-ports/hacs", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestHACSRejectsOtherMethods(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestHACSBuildReturnsTheReportAndTheRequest(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.BuildHACSReport = &hostapi.ExpertReport{Status: "ok", Pretest: "skipped", Warnings: []string{"NO_RELEASE"}, MissingNames: []string{}}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", `{"repo":"o/nina","ref":null,"domain":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got hostapi.ExpertReport
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got.Status != "ok" || len(got.Warnings) != 1 || got.Warnings[0] != "NO_RELEASE" {
		t.Errorf("report = %+v", got)
	}
	if fake.LastHACSBuild.Repo != "o/nina" || fake.LastHACSBuild.Ref != "" || fake.LastHACSBuild.Domain != "" {
		t.Errorf("LastHACSBuild = %+v, want repo o/nina without ref or domain", fake.LastHACSBuild)
	}
}

func TestHACSBuildPassesRefAndDomain(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", `{"repo":"o/nina","ref":"v1.2.0","domain":"nina"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.LastHACSBuild.Ref != "v1.2.0" || fake.LastHACSBuild.Domain != "nina" {
		t.Errorf("LastHACSBuild = %+v", fake.LastHACSBuild)
	}
}

func TestHACSBuildAcceptsTheGitHubURL(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", `{"repo":"https://github.com/o/nina/"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.LastHACSBuild.Repo != "o/nina" {
		t.Errorf("LastHACSBuild.Repo = %q, want o/nina", fake.LastHACSBuild.Repo)
	}
}

func TestHACSBuildNeedsAValidRepo(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	for _, body := range []string{`{}`, `{"repo":""}`, `{"repo":"../x"}`, `{"repo":"o"}`, `{"repo":"https://example.com/o/n"}`, `not json`} {
		rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestHACSBuildSecondRunAnswersBusy(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.BuildHACSErr = &hostapi.Error{Code: "BUSY", Status: http.StatusConflict}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", `{"repo":"o/nina"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"BUSY"`) {
		t.Errorf("body = %s, want BUSY", rec.Body.String())
	}
}

func TestHACSBuildRefusedWithoutAConnectionAndOtherMethods(t *testing.T) {
	server, _ := newTestServer(t, nil)
	if rec := do(t, server, http.MethodPost, "/api/ha-ports/hacs/build", `{"repo":"o/nina"}`); rec.Code != http.StatusConflict {
		t.Errorf("without connection: status = %d, want 409", rec.Code)
	}
	connectFirst(t, server)
	if rec := do(t, server, http.MethodGet, "/api/ha-ports/hacs/build", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: status = %d, want 405", rec.Code)
	}
}

func TestSelectionPutCarriesTheExpertSources(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	body := `{"steps":{"83":true},"ha_ports":[],"ha_ports_expert":["nina"],` +
		`"ha_ports_expert_devices":{"nina":[{"host":"a"}]},` +
		`"ha_ports_expert_sources":{"nina":{"kind":"hacs","repo":"o/nina","commit":"abc","confirmed_commit":"abc"}}}`
	rec := do(t, server, http.MethodPut, "/api/selection", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !fake.SavedSourcesSet || fake.SavedSources["nina"].ConfirmedCommit != "abc" || fake.SavedSources["nina"].Repo != "o/nina" {
		t.Errorf("SavedSources = %+v (set %v)", fake.SavedSources, fake.SavedSourcesSet)
	}
}

func TestSelectionPutWithoutSourcesKeepsThemUnmentioned(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"83":true},"ha_ports":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.SavedSourcesSet {
		t.Errorf("SavedSourcesSet = true, want false when the request does not mention sources")
	}
}

func TestSelectionPutUnconfirmedSourceReachesTheUI(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.SaveErr = &hostapi.Error{Code: "HA_HACS_NOT_CONFIRMED", Detail: "nina", Status: http.StatusBadRequest}
	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"83":true},"ha_ports":[],"ha_ports_expert":["nina"],"ha_ports_expert_devices":{"nina":[{"host":"a"}]},"ha_ports_expert_sources":{"nina":{"kind":"hacs","repo":"o/nina","commit":"abc","confirmed_commit":""}}}`)
	if !strings.Contains(rec.Body.String(), `"HA_HACS_NOT_CONFIRMED"`) {
		t.Errorf("status = %d, body = %s, want HA_HACS_NOT_CONFIRMED", rec.Code, rec.Body.String())
	}
}
