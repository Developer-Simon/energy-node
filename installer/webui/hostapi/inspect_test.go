package hostapi_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

func connectFirst(t *testing.T, server *hostapi.Server) {
	t.Helper()
	if rec := do(t, server, http.MethodPost, "/api/connect", `{"host":"h","user":"u","kind":"password","secret":"pw"}`); rec.Code != http.StatusOK {
		t.Fatalf("connect failed: %s", rec.Body.String())
	}
}

func TestPrecheckReturnsTheBackendsReport(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodGet, "/api/precheck", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got hostapi.Precheck
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got.Arch != "armv6l" || !got.ArchOK || got.PythonABI != "cp311" {
		t.Errorf("Precheck = %+v", got)
	}
}

func TestPrecheckIsRefusedWithoutAConnection(t *testing.T) {
	server, _ := newTestServer(t, nil)
	rec := do(t, server, http.MethodGet, "/api/precheck", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 NOT_CONNECTED", rec.Code)
	}
}

func TestManifestCarriesStepsAndComponents(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodGet, "/api/manifest", "")
	var got hostapi.ManifestView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(got.Steps) != 3 || got.Components["dashboard"] == "" {
		t.Fatalf("ManifestView = %+v", got)
	}
	var optional int
	for _, step := range got.Steps {
		if step.Optional {
			optional++
		}
	}
	if optional != 2 {
		t.Errorf("optional steps = %d, want 2 - the configuration screen builds its checkboxes from this", optional)
	}
}

func TestSelectionRoundTrips(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)

	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"40":false,"85":true}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.SavedSelected["40"] || !fake.SavedSelected["85"] {
		t.Errorf("the backend saved %v", fake.SavedSelected)
	}

	rec = do(t, server, http.MethodGet, "/api/selection", "")
	var got hostapi.SelectionView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got.Steps["40"] || !got.Steps["85"] {
		t.Errorf("SelectionView = %+v, want the saved selection", got)
	}
}

func TestSelectionRejectsAMalformedBody(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":"all"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestPlanShowsFromAndToPerComponent(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodGet, "/api/plan", "")
	var got hostapi.PlanView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	delta, ok := got.Components["dashboard"]
	if !ok {
		t.Fatalf("PlanView carries no component delta: %+v", got)
	}
	if delta.From == nil || *delta.From != "v2.0.0" || delta.To != "v2.1.0" {
		t.Errorf("dashboard delta = %+v, want v2.0.0 -> v2.1.0", delta)
	}
}

func TestPlanKeepsAnUnknownFromAsNull(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.PlanResult.Components = map[string]hostapi.ComponentDelta{"dashboard": {From: nil, To: "v2.1.0"}}
	rec := do(t, server, http.MethodGet, "/api/plan", "")
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	components := raw["components"].(map[string]any)
	dashboard := components["dashboard"].(map[string]any)
	if dashboard["from"] != nil {
		t.Errorf(`from = %v, want JSON null - "unknown" is not ""`, dashboard["from"])
	}
}

func TestABackendErrorBecomesBackendError(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.PlanErr = hostapitestErr("plan.sh exited with 2")
	rec := do(t, server, http.MethodGet, "/api/plan", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var payload map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	if payload["error"] != "BACKEND_ERROR" || payload["detail"] == "" {
		t.Errorf("payload = %v, want BACKEND_ERROR with a detail", payload)
	}
}

type plainErr string

func (e plainErr) Error() string { return string(e) }

func hostapitestErr(s string) error { return plainErr(s) }

func TestSelectionPutSavesTheHAPorts(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)

	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"40":true},"ha_ports":["nordpool"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(fake.SavedHAPorts, []string{"nordpool"}) {
		t.Errorf("the backend saved ports %v, want [nordpool]", fake.SavedHAPorts)
	}
}

func TestSelectionPutWithoutHAPortsClearsThem(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)

	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"40":true}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.SavedHAPorts == nil || len(fake.SavedHAPorts) != 0 {
		t.Errorf("the backend saved ports %#v, want an empty list", fake.SavedHAPorts)
	}
	if !strings.Contains(rec.Body.String(), `"ha_ports":[]`) {
		t.Errorf("body %s, want \"ha_ports\":[] and never null", rec.Body.String())
	}
}

func TestHAPortsReturnsTheOfferInSnakeCase(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.HAPortsView = &hostapi.HAPortsView{Status: "ok", Ports: []hostapi.HAPortView{
		{Domain: "nordpool", Version: "2026.12.0.post1", Title: map[string]string{"de": "Nord Pool", "en": "Nord Pool"}, Available: true},
		{Domain: "forecast_solar", Version: "1.0.0", Title: map[string]string{"de": "Forecast.Solar"}, Reason: "PYTHON_TOO_OLD", Installed: "0.9.0", UpdateAvailable: true},
	}}
	rec := do(t, server, http.MethodGet, "/api/ha-ports", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got["status"] != "ok" {
		t.Errorf("status = %v, want ok", got["status"])
	}
	ports, _ := got["ports"].([]any)
	if len(ports) != 2 {
		t.Fatalf("ports = %v, want two entries", got["ports"])
	}
	first, _ := ports[0].(map[string]any)
	if first["domain"] != "nordpool" || first["available"] != true || first["version"] != "2026.12.0.post1" {
		t.Errorf("first port = %v", first)
	}
	second, _ := ports[1].(map[string]any)
	if second["available"] != false || second["reason"] != "PYTHON_TOO_OLD" || second["installed"] != "0.9.0" || second["update_available"] != true {
		t.Errorf("second port = %v", second)
	}
	for _, key := range []string{"domain", "version", "title", "description", "available", "reason", "installed", "update_available"} {
		if _, ok := second[key]; !ok {
			t.Errorf("second port lacks the key %q: %v", key, second)
		}
	}
}

func TestHAPortsWithoutPortsIsAnEmptyListNotNull(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.HAPortsView = &hostapi.HAPortsView{Status: "offline"}
	rec := do(t, server, http.MethodGet, "/api/ha-ports", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"ports":[]`) {
		t.Errorf("body = %s, want ports as an empty list", rec.Body.String())
	}
}

func TestHAPortsBackendErrorBecomesBackendError(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.HAPortsErr = hostapitestErr("catalog fetch failed")
	rec := do(t, server, http.MethodGet, "/api/ha-ports", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var payload map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	if payload["error"] != "BACKEND_ERROR" {
		t.Errorf("payload = %v, want BACKEND_ERROR", payload)
	}
}

func TestHAPortsIsRefusedWithoutAConnection(t *testing.T) {
	server, _ := newTestServer(t, nil)
	rec := do(t, server, http.MethodGet, "/api/ha-ports", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 NOT_CONNECTED", rec.Code)
	}
}

func TestHAPortsRejectsOtherMethods(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPost, "/api/ha-ports", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
