package monitoring

import (
	"reflect"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

func TestCollectEnergyNotices(t *testing.T) {
	in := Input{
		Snapshot: energy.Snapshot{
			UnassignedCount: 6,
			Unassigned: []energy.UnassignedEntity{
				{EntityID: "a", Name: "Limit", Value: 800.4, Unit: "W"},
				{EntityID: "b", Name: "Total", Value: 878, Unit: "W"},
			},
			BatterySoCWithoutCapacity: 1,
		},
		Config: settings.EnergyConfig{
			Interpretation: energy.Interpretation{LoadMode: energy.LoadModeMeasured},
			RoleNeeded:     []string{"z", "x"},
		},
	}
	got := Collect(in)
	ids := []string{}
	for _, n := range got {
		ids = append(ids, n.ID)
	}
	want := []string{"energy:measured_no_meter", "energy:soc_capacity", "energy:unassigned", "energy:role_needed"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	u := got[2]
	if u.Params["count"] != 6 || u.Params["more"] != 4 {
		t.Errorf("unassigned params = %v", u.Params)
	}
	if names := u.Params["names"].([]string); names[0] != "Limit: 800 W" {
		t.Errorf("names = %v", names)
	}
	if u.Steps[0].Target != "energy.focus" || !reflect.DeepEqual(u.Steps[0].IDs, []string{"a", "b"}) {
		t.Errorf("assign step = %+v", u.Steps[0])
	}
	if rn := got[3]; !reflect.DeepEqual(rn.Params["ids"], []string{"x", "z"}) || rn.Steps[1].Target != "action.role_keep" {
		t.Errorf("role_needed = %+v", rn)
	}
}

func TestRoleNeededLabels(t *testing.T) {
	in := Input{
		Snapshot: energy.Snapshot{
			Entities:   []energy.ResolvedEntity{{EntityID: "x", Label: "Speicher Leistung"}},
			Unassigned: []energy.UnassignedEntity{{EntityID: "y", Name: "Zähler"}},
		},
		Config: settings.EnergyConfig{RoleNeeded: []string{"z", "y", "x"}},
	}
	var rn *Notice
	got := Collect(in)
	for i := range got {
		if got[i].ID == "energy:role_needed" {
			rn = &got[i]
		}
	}
	if rn == nil {
		t.Fatal("no role_needed notice")
	}
	want := []string{"Speicher Leistung", "Zähler", "z"}
	if !reflect.DeepEqual(rn.Params["labels"], want) {
		t.Errorf("labels = %v, want %v", rn.Params["labels"], want)
	}
}

func TestCollectMeasuredWithLoadRoleIsQuiet(t *testing.T) {
	in := Input{Config: settings.EnergyConfig{
		Interpretation: energy.Interpretation{LoadMode: energy.LoadModeMeasured},
		Assignments:    map[string]energy.Assignment{"haus": {Role: energy.RoleLoad}},
	}}
	if got := Collect(in); len(got) != 0 {
		t.Fatalf("got %v, want no notice", got)
	}
}

func TestCollectChainFindings(t *testing.T) {
	since := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	in := Input{Snapshot: energy.Snapshot{Chains: []energy.ChainState{{
		ID: "balkon", Label: "Balkon",
		Findings: []energy.ChainFinding{{Kind: "drift", ChainID: "balkon", ChainLabel: "Balkon", Since: since, From: "Plug", To: "Umrichter"}},
	}}}}
	got := Collect(in)
	if len(got) != 1 || got[0].ID != "chain:balkon:drift" || !got[0].Since.Equal(since) {
		t.Fatalf("got %+v", got)
	}
	if got[0].Steps[0].Target != "energy.chain" || got[0].Steps[0].Chain != "balkon" {
		t.Errorf("first step = %+v", got[0].Steps[0])
	}
}

func TestCollectLearnOnlyRulelessWithoutApply(t *testing.T) {
	in := Input{Findings: []autolearn.Finding{
		{ID: "shade:225:15", Kind: "shade", Group: "check", Severity: "info",
			Summary:  autolearn.Text{Code: "check.shade", Params: map[string]any{"from": "14:35"}},
			Evidence: autolearn.Evidence{Shape: "curve"}},
		{ID: "duplicate:a:b", Kind: "duplicate", RuleIDs: []string{"a", "b"}},
		{ID: "baseload:2026-11-01", Kind: "baseload", Apply: []autolearn.Fix{{}}},
	}}
	got := Collect(in)
	if len(got) != 1 || got[0].ID != "learn:shade:225:15" || got[0].Code != "check.shade" || got[0].Evidence == nil {
		t.Fatalf("got %+v", got)
	}
	codes := []string{}
	for _, s := range got[0].Steps {
		codes = append(codes, s.Code)
	}
	if !reflect.DeepEqual(codes, []string{"shade_look", "shade_accept", "learned_open"}) {
		t.Errorf("steps = %v", codes)
	}
}

func TestSuggestionsBecomeNoticesThatOpenTheSuggestion(t *testing.T) {
	in := Input{Suggestions: []autolearn.Finding{{
		ID: "runtime:plug", Kind: "runtime", Severity: "info",
		Summary:  autolearn.Text{Code: "runtime.long", Params: map[string]any{"device": "Plug"}},
		Evidence: autolearn.Evidence{Shape: "scale"},
	}}}
	var got *Notice
	for _, n := range Collect(in) {
		if n.ID == "suggest:runtime:plug" {
			n := n
			got = &n
		}
	}
	if got == nil {
		t.Fatal("no notice for the suggestion")
	}
	if got.Source != "suggest" || got.Code != "runtime.long" || got.Params["device"] != "Plug" || got.Params["kind"] != "runtime" {
		t.Errorf("notice = %+v", got)
	}
	if len(got.Steps) != 1 || got.Steps[0].Code != "suggestion_open" || got.Steps[0].Target != "suggestion" ||
		len(got.Steps[0].IDs) != 1 || got.Steps[0].IDs[0] != "runtime:plug" {
		t.Errorf("steps = %+v, want one suggestion_open step with the suggestion id", got.Steps)
	}
	if got.Evidence == nil || got.Evidence.Shape != "scale" {
		t.Errorf("evidence = %+v, want the suggestion evidence", got.Evidence)
	}
}

// A regulator finding is bound to its scenario by ID and carries a fix, so the
// rule-bound skip would hide it everywhere. It is listed with its facts.
func TestCollectOpensScenarioRegulatorFinding(t *testing.T) {
	in := Input{Findings: []autolearn.Finding{{
		ID: "regulator:nulleinspeisung_last", Kind: "regulator", Group: "check", Severity: "info",
		RuleIDs:  []string{"nulleinspeisung_last"},
		Summary:  autolearn.Text{Code: "regulator.quality", Params: map[string]any{"scenario": "Nulleinspeisung", "gain": 0.8}},
		Evidence: autolearn.Evidence{Shape: "scale"},
		Facts:    []autolearn.Fact{{Code: "k", Value: 1.0}, {Code: "settle_s", Value: 240}},
		Apply:    []autolearn.Fix{{Code: "set_regulator", RuleID: "nulleinspeisung_last"}},
	}}}
	got := Collect(in)
	if len(got) != 1 || got[0].ID != "learn:regulator:nulleinspeisung_last" || got[0].Code != "regulator.quality" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Evidence == nil || got[0].Evidence.Shape != "scale" {
		t.Errorf("evidence = %+v", got[0].Evidence)
	}
	if len(got[0].Facts) != 2 || got[0].Facts[1].Code != "settle_s" {
		t.Errorf("facts = %+v", got[0].Facts)
	}
}

// A measured effect becomes a notice of its own source that names the rule and opens it.
func TestMeasuredEffectsBecomeNoticesThatOpenTheRule(t *testing.T) {
	in := Input{
		Effects: []autolearn.Finding{{
			ID: "effect:r1", Kind: "effect", Severity: "info", Confidence: "estimate", RuleIDs: []string{"r1"},
			Summary:  autolearn.Text{Code: "effect.ok", Params: map[string]any{"before": 20.0, "since": 2.0}},
			Evidence: autolearn.Evidence{Shape: "scale", Labels: []string{"before", "since"}},
		}, {
			ID: "effect:gone", Kind: "effect", Severity: "info", Confidence: "high", RuleIDs: []string{"gone"},
			Summary: autolearn.Text{Code: "effect.not_measurable"},
		}},
		RuleNames: map[string]string{"r1": "Entfeuchter aus"},
	}
	got := Collect(in)
	if len(got) != 2 {
		t.Fatalf("notices = %+v, want two", got)
	}
	n := got[0]
	if n.ID != "effect:r1" || n.Source != "effect" || n.Severity != "info" || n.Code != "effect.ok" {
		t.Errorf("notice = %+v", n)
	}
	if n.Params["rule"] != "Entfeuchter aus" || n.Params["kind"] != "effect" || n.Params["confidence"] != "estimate" || n.Params["before"] != 20.0 {
		t.Errorf("params = %+v", n.Params)
	}
	if len(n.Steps) != 1 || n.Steps[0].Code != "rule_open" || n.Steps[0].Target != "rule" ||
		len(n.Steps[0].IDs) != 1 || n.Steps[0].IDs[0] != "r1" {
		t.Errorf("steps = %+v, want one rule_open step with the rule id", n.Steps)
	}
	if n.Evidence == nil || n.Evidence.Shape != "scale" {
		t.Errorf("evidence = %+v", n.Evidence)
	}
	if got[1].Params["rule"] != "gone" || got[1].Evidence != nil {
		t.Errorf("without a name the ID stands, without a shape no evidence: %+v", got[1])
	}
	if in.Effects[0].Summary.Params["rule"] != nil {
		t.Error("Collect changed the params of the finding")
	}
}

func TestCollectAddsLocationNotice(t *testing.T) {
	got := Collect(Input{LocationMissing: true})
	var n *Notice
	for i := range got {
		if got[i].ID == "learn:no_location" {
			n = &got[i]
		}
	}
	if n == nil {
		t.Fatalf("got %v, want a learn:no_location notice", got)
	}
	if len(n.Steps) != 1 || n.Steps[0].Code != "set_location" || n.Steps[0].Target != "location" {
		t.Errorf("steps = %+v, want set_location with target location", n.Steps)
	}
}

func TestCollectWithoutLocationFlagHasNoLocationNotice(t *testing.T) {
	for _, n := range Collect(Input{}) {
		if n.ID == "learn:no_location" {
			t.Fatalf("got notice %v without LocationMissing", n)
		}
	}
}

func findNotice(t *testing.T, got []Notice, id string) Notice {
	t.Helper()
	for _, n := range got {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no notice %q in %v", id, got)
	return Notice{}
}

func TestCollectAddsOverloadNotice(t *testing.T) {
	blocked := []autolearn.Blocked{
		{Detector: "pv_model", Device: "hp", DeviceName: "Wärmepumpe", Need: 4100 * time.Millisecond},
		{Detector: "temperature", Device: "outdoor", Need: 0},
	}
	got := Collect(Input{Overload: &Overload{Blocked: blocked, RoundS: 2, Suggest: 6}})
	n := findNotice(t, got, "learn:overload")
	if n.Source != "learn" || n.Severity != "warn" || n.Code != "overload" {
		t.Fatalf("notice = %+v, want learn/warn/overload", n)
	}
	if n.Params["count"] != 2 || n.Params["round_s"] != 2.0 || n.Params["suggest"] != 6 {
		t.Errorf("params = %v", n.Params)
	}
	items, ok := n.Params["items"].([]map[string]any)
	if !ok || len(items) != 2 {
		t.Fatalf("items = %#v", n.Params["items"])
	}
	if items[0]["detector"] != "pv_model" || items[0]["device"] != "Wärmepumpe" || items[0]["need_s"] != 4.1 {
		t.Errorf("item 0 = %v", items[0])
	}
	if items[1]["device"] != "outdoor" || items[1]["need_s"] != 0.0 {
		t.Errorf("item 1 = %v", items[1])
	}
	if want := []Step{{Code: "raise_round", Target: "performance"}}; !reflect.DeepEqual(n.Steps, want) {
		t.Errorf("steps = %+v, want %+v", n.Steps, want)
	}
}

func TestCollectOverloadWithoutSuggestionIsMax(t *testing.T) {
	blocked := []autolearn.Blocked{{Detector: "pv_model", Device: "hp", DeviceName: "Wärmepumpe", Need: 0}}
	got := Collect(Input{Overload: &Overload{Blocked: blocked, RoundS: 60, Suggest: 0}})
	n := findNotice(t, got, "learn:overload")
	if n.Code != "overload_max" {
		t.Fatalf("code = %q, want overload_max", n.Code)
	}
	if want := []Step{{Code: "round_max"}}; !reflect.DeepEqual(n.Steps, want) {
		t.Errorf("steps = %+v, want %+v", n.Steps, want)
	}
}

func TestCollectOverloadNilOrEmptyHasNoNotice(t *testing.T) {
	for _, in := range []Input{{}, {Overload: &Overload{}}, {Overload: &Overload{Blocked: []autolearn.Blocked{}, RoundS: 2}}} {
		for _, n := range Collect(in) {
			if n.ID == "learn:overload" || n.ID == "learn:overload_max" {
				t.Errorf("unexpected overload notice %+v", n)
			}
		}
	}
}
