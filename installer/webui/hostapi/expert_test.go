package hostapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

func TestExpertPortsReturnsTheViewInSnakeCase(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	reason := "MISSING_NAMES"
	fake.ExpertPortsView = &hostapi.ExpertPortsView{
		Status: "ok", Python: "3.13.1", Pretest: true,
		Components: []hostapi.ExpertComponent{{Domain: "sample", Curated: false}},
		Builds: map[string]hostapi.ExpertReport{"sample": {
			Status: "rejected", Domain: "sample", Reason: &reason, Warnings: []string{}, MissingNames: []string{"x"}, Pretest: "skipped",
		}},
	}
	rec := do(t, server, http.MethodGet, "/api/ha-ports/expert", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got["status"] != "ok" || got["python"] != "3.13.1" || got["pretest"] != true {
		t.Errorf("view = %v", got)
	}
	comps, _ := got["components"].([]any)
	if len(comps) != 1 {
		t.Fatalf("components = %v, want one entry", got["components"])
	}
	builds, _ := got["builds"].(map[string]any)
	report, _ := builds["sample"].(map[string]any)
	if report["status"] != "rejected" || report["reason"] != "MISSING_NAMES" || report["pretest"] != "skipped" {
		t.Errorf("report = %v", report)
	}
	for _, key := range []string{"status", "domain", "reason", "detail", "warnings", "missing_names", "pretest", "issue_url", "port_dir"} {
		if _, ok := report[key]; !ok {
			t.Errorf("report lacks the key %q: %v", key, report)
		}
	}
}

func TestExpertPortsScenarioStatusesPassThrough(t *testing.T) {
	for _, status := range []string{"no_python", "arch_unsupported", "offline"} {
		server, fake := newTestServer(t, nil)
		connectFirst(t, server)
		fake.ExpertPortsView = &hostapi.ExpertPortsView{Status: status}
		rec := do(t, server, http.MethodGet, "/api/ha-ports/expert", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200", status, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"status":"`+status+`"`) {
			t.Errorf("%s: body = %s", status, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"components":[]`) || !strings.Contains(rec.Body.String(), `"builds":{}`) {
			t.Errorf("%s: body = %s, want components and builds as empty lists, never null", status, rec.Body.String())
		}
	}
}

func TestExpertPortsIsRefusedWithoutAConnection(t *testing.T) {
	server, _ := newTestServer(t, nil)
	rec := do(t, server, http.MethodGet, "/api/ha-ports/expert", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
}

func TestExpertPortsRejectsOtherMethods(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestExpertBuildReturnsTheReportForTheDomain(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.BuildReport = &hostapi.ExpertReport{Status: "ok", Pretest: "ok", Warnings: []string{}, MissingNames: []string{}}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", `{"domain":"sample"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got hostapi.ExpertReport
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if got.Status != "ok" || got.Domain != "sample" {
		t.Errorf("report = %+v, want status ok for sample", got)
	}
	if fake.LastBuildDomain != "sample" {
		t.Errorf("LastBuildDomain = %q, want sample", fake.LastBuildDomain)
	}
}

func TestExpertBuildSecondRunAnswersBusy(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.BuildErr = &hostapi.Error{Code: "BUSY", Status: http.StatusConflict}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", `{"domain":"sample"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"BUSY"`) {
		t.Errorf("body = %s, want BUSY", rec.Body.String())
	}
}

func TestExpertBuildNeedsADomain(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	for _, body := range []string{`{}`, `{"domain":""}`, `not json`} {
		rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestExpertBuildRejectsOtherMethods(t *testing.T) {
	server, _ := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodGet, "/api/ha-ports/expert/build", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestSelectionPutCarriesTheExpertPorts(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	body := `{"steps":{"83":true},"ha_ports":[],"ha_ports_expert":["sample"],"ha_ports_expert_devices":{"sample":[{"id":"a"}]}}`
	rec := do(t, server, http.MethodPut, "/api/selection", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !fake.SavedExpertSet || len(fake.SavedExpert) != 1 || fake.SavedExpert[0] != "sample" {
		t.Errorf("SavedExpert = %v (set %v), want [sample]", fake.SavedExpert, fake.SavedExpertSet)
	}
	if string(fake.SavedExpertDevices["sample"]) != `[{"id":"a"}]` {
		t.Errorf("SavedExpertDevices = %v", fake.SavedExpertDevices)
	}
}

func TestSelectionPutWithoutExpertFieldsKeepsTheExpertPart(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"83":true},"ha_ports":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if fake.SavedExpertSet {
		t.Errorf("expert part was set although the body has no ha_ports_expert")
	}
}

func TestExpertReportJSONKeepsHint(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	label := "Host"
	fake.BuildReport = &hostapi.ExpertReport{
		Status: "ok", Pretest: "ok", Warnings: []string{}, MissingNames: []string{},
		DevicesHint: &hostapi.DevicesHint{
			Keys:     []hostapi.HintKey{{Key: "host", Where: "data", Required: true, Default: json.RawMessage(`"10.0.0.1"`), Label: &label}},
			Warnings: []string{},
		},
	}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", `{"domain":"sample"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	hint, _ := got["devices_hint"].(map[string]any)
	keys, _ := hint["keys"].([]any)
	if len(keys) != 1 {
		t.Fatalf("devices_hint = %v, want one key", got["devices_hint"])
	}
	first, _ := keys[0].(map[string]any)
	if first["key"] != "host" || first["where"] != "data" || first["required"] != true || first["default"] != "10.0.0.1" || first["label"] != "Host" || first["description"] != nil || first["secret"] != false {
		t.Errorf("key = %v", first)
	}
	if warnings, ok := hint["warnings"].([]any); !ok || warnings == nil {
		t.Errorf("warnings = %v, want an empty list", hint["warnings"])
	}
}

func TestExpertReportJSONKeepsPollingHint(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	live, firmware := 300.0, 3600.0
	fake.BuildReport = &hostapi.ExpertReport{
		Status: "ok", Pretest: "ok", Warnings: []string{}, MissingNames: []string{},
		PollingHint: &hostapi.PollingHint{
			Coordinators: []hostapi.PollingCoordinator{{Name: "LiveCoordinator", IntervalS: &live}, {Name: "FirmwareCoordinator", IntervalS: nil}},
			Keys:         []hostapi.PollingKey{{Key: "scan_interval", Where: "options", Default: &firmware}},
			Suggestion: hostapi.PollingSuggestion{
				Interval:   &hostapi.PollingSuggested{Target: "coordinator:LiveCoordinator", DefaultS: &live},
				Diagnostic: &hostapi.PollingSuggested{Target: "coordinator:FirmwareCoordinator", DefaultMultiplier: &firmware},
			},
		},
	}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", `{"domain":"sample"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	hint, _ := got["polling_hint"].(map[string]any)
	coordinators, _ := hint["coordinators"].([]any)
	if len(coordinators) != 2 {
		t.Fatalf("polling_hint = %v, want two coordinators", got["polling_hint"])
	}
	if second, _ := coordinators[1].(map[string]any); second["interval_s"] != nil {
		t.Errorf("firmware interval_s = %v, want null", second["interval_s"])
	}
	suggestion, _ := hint["suggestion"].(map[string]any)
	interval, _ := suggestion["interval"].(map[string]any)
	diagnostic, _ := suggestion["diagnostic"].(map[string]any)
	if interval["target"] != "coordinator:LiveCoordinator" || interval["default_s"] != float64(300) {
		t.Errorf("interval suggestion = %v", interval)
	}
	if diagnostic["target"] != "coordinator:FirmwareCoordinator" || diagnostic["default_multiplier"] != float64(3600) {
		t.Errorf("diagnostic suggestion = %v", diagnostic)
	}
}

func TestExpertReportWithoutPollingHintIsNull(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	fake.BuildReport = &hostapi.ExpertReport{Status: "ok", Pretest: "ok", Warnings: []string{}, MissingNames: []string{}}
	rec := do(t, server, http.MethodPost, "/api/ha-ports/expert/build", `{"domain":"sample"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if v, present := got["polling_hint"]; !present || v != nil {
		t.Errorf("polling_hint = %v (present %v), want null", v, present)
	}
}

func TestSelectionPutCarriesThePollingBlock(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	body := `{"steps":{"83":true},"ha_ports":[],"ha_ports_expert":["sample"],"ha_ports_expert_polling":{"sample":{"interval":{"default_s":300,"targets":["coordinator:Live"]}}}}`
	rec := do(t, server, http.MethodPut, "/api/selection", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !fake.SavedPollingSet || string(fake.SavedPolling["sample"]) == "" {
		t.Fatalf("SavedPolling = %v (set %v), want the sample block", fake.SavedPolling, fake.SavedPollingSet)
	}
}

func TestSelectionPutWithoutPollingKeepsItUnmentioned(t *testing.T) {
	server, fake := newTestServer(t, nil)
	connectFirst(t, server)
	rec := do(t, server, http.MethodPut, "/api/selection", `{"steps":{"83":true},"ha_ports":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if fake.SavedPollingSet {
		t.Errorf("polling was set although the body has no ha_ports_expert_polling")
	}
}
