package autolearn

import (
	"fmt"
	"strings"
	"testing"
)

func staticDoc(t *testing.T, raw string) Doc {
	t.Helper()
	doc, err := ParseDoc([]byte(raw))
	if err != nil {
		t.Fatalf("ParseDoc: %v", err)
	}
	return doc
}

func staticExists(known ...string) func(string) bool {
	set := map[string]bool{}
	for _, id := range known {
		set[id] = true
	}
	return func(id string) bool { return set[id] }
}

func expectSingleFinding(t *testing.T, findings []Finding) Finding {
	t.Helper()
	if len(findings) != 1 {
		t.Fatalf("got %d findings, want 1: %+v", len(findings), findings)
	}
	if findings[0].Group != "check" {
		t.Errorf("Group = %q, want check", findings[0].Group)
	}
	return findings[0]
}

func TestStaticRegulatorConflict(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "pump", "name": "Pump", "enabled": true,
	    "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	    "actions": [{"type": "publish", "topic": "heater/power/set", "payload_source": "constant", "payload": "50"}]}],
	  "scenarios": [{"id": "heater", "name": "Heater regulator", "enabled": true,
	    "while": {"regulator": {"output": {"topic": "heater/power/set"}}}}]
	}`)
	f := expectSingleFinding(t, StaticFindings(doc, staticExists(), nil))
	if f.ID != "regulator_conflict:pump:heater" || f.Kind != "regulator_conflict" {
		t.Errorf("ID/Kind = %q/%q", f.ID, f.Kind)
	}
	if f.Severity != "bad" {
		t.Errorf("Severity = %q, want bad", f.Severity)
	}
	if len(f.RuleIDs) != 1 || f.RuleIDs[0] != "pump" {
		t.Errorf("RuleIDs = %v, want [pump]", f.RuleIDs)
	}
	if f.Evidence.Shape != "links" || f.Evidence.Target != "heater/power/set" {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if !equalStrings(f.Evidence.IstNames, []string{"Pump", "Heater regulator"}) ||
		!equalStrings(f.Evidence.SollNames, []string{"Heater regulator"}) {
		t.Errorf("names = %v / %v", f.Evidence.IstNames, f.Evidence.SollNames)
	}
	if len(f.Apply) != 1 || f.Apply[0].Code != "open_rule" || f.Apply[0].RuleID != "pump" || len(f.Apply[0].Ops) != 0 {
		t.Errorf("Apply = %+v, want one open_rule on pump", f.Apply)
	}
}

func TestStaticContradiction(t *testing.T) {
	// hold_seconds is not part of the condition identity, so the two rules
	// still have the same conditions.
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500, "hold_seconds": 30}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500, "hold_seconds": 60}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]}
	  ]
	}`)
	f := expectSingleFinding(t, StaticFindings(doc, staticExists(), nil))
	if f.ID != "contradiction:a:b" || f.Kind != "contradiction" {
		t.Errorf("ID/Kind = %q/%q", f.ID, f.Kind)
	}
	if f.Severity != "bad" {
		t.Errorf("Severity = %q, want bad", f.Severity)
	}
	if !equalStrings(f.RuleIDs, []string{"a", "b"}) {
		t.Errorf("RuleIDs = %v, want [a b]", f.RuleIDs)
	}
	if f.Evidence.Shape != "links" || !equalStrings(f.Evidence.IstNames, []string{"Wallbox on", "Wallbox off"}) ||
		len(f.Evidence.SollNames) != 0 {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if len(f.Apply) != 2 || f.Apply[0].Code != "open_rule" || f.Apply[0].RuleID != "a" ||
		f.Apply[1].Code != "open_rule" || f.Apply[1].RuleID != "b" {
		t.Errorf("Apply = %+v, want open_rule on a and b", f.Apply)
	}
}

func TestStaticDuplicate(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "first", "name": "Pump first", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "pump/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "second", "name": "Pump second", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "pump/set", "payload_source": "constant", "payload": "on"}]}
	  ]
	}`)
	f := expectSingleFinding(t, StaticFindings(doc, staticExists(), nil))
	if f.ID != "duplicate:first:second" || f.Kind != "duplicate" {
		t.Errorf("ID/Kind = %q/%q", f.ID, f.Kind)
	}
	if f.Severity != "info" {
		t.Errorf("Severity = %q, want info", f.Severity)
	}
	if f.Evidence.Shape != "links" || !equalStrings(f.Evidence.SollNames, []string{"Pump first"}) {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if len(f.Apply) != 1 || f.Apply[0].Code != "disable_duplicate" || f.Apply[0].RuleID != "second" {
		t.Fatalf("Apply = %+v, want disable_duplicate on second", f.Apply)
	}
	ops := f.Apply[0].Ops
	if len(ops) != 1 || len(ops[0].Path) != 1 || ops[0].Path[0] != "enabled" || ops[0].Value != false {
		t.Errorf("Ops = %+v, want [{[enabled] false}]", ops)
	}
}

func TestStaticUnsatisfiable(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "impossible", "name": "Impossible", "enabled": true,
	    "conditions": [
	      {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 80},
	      {"type": "balance_threshold", "field": "grid_export", "comparison": "below", "threshold": 50}],
	    "actions": [{"type": "publish", "topic": "x/set", "payload_source": "constant", "payload": "on"}]}]
	}`)
	f := expectSingleFinding(t, StaticFindings(doc, staticExists(), nil))
	if f.ID != "unsatisfiable:impossible" || f.Kind != "unsatisfiable" {
		t.Errorf("ID/Kind = %q/%q", f.ID, f.Kind)
	}
	if f.Severity != "bad" {
		t.Errorf("Severity = %q, want bad", f.Severity)
	}
	if f.Evidence.Shape != "scale" || f.Evidence.IstValue == nil || *f.Evidence.IstValue != 80 ||
		f.Evidence.SollValue != nil || f.Evidence.Seen != [2]float64{50, 80} {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if len(f.Apply) != 1 || f.Apply[0].Code != "open_rule" || f.Apply[0].RuleID != "impossible" {
		t.Errorf("Apply = %+v, want open_rule", f.Apply)
	}
}

func TestStaticOrphan(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "warm", "name": "Warm", "enabled": true,
	    "conditions": [{"type": "entity_value", "entity_id": "sensor.gone", "comparison": "above", "value": 18.5}],
	    "actions": [{"type": "publish", "topic": "x/set", "payload_source": "constant", "payload": "on"}]}]
	}`)
	f := expectSingleFinding(t, StaticFindings(doc, staticExists("sensor.known"), nil))
	if f.ID != "orphan:warm:sensor.gone" || f.Kind != "orphan" {
		t.Errorf("ID/Kind = %q/%q", f.ID, f.Kind)
	}
	if f.Severity != "warn" {
		t.Errorf("Severity = %q, want warn", f.Severity)
	}
	if f.Evidence.Shape != "links" || f.Evidence.Target != "sensor.gone" || !f.Evidence.Missing ||
		!equalStrings(f.Evidence.SollNames, []string{"Warm"}) {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if len(f.Apply) != 1 || f.Apply[0].Code != "open_rule" || f.Apply[0].RuleID != "warm" {
		t.Errorf("Apply = %+v, want open_rule", f.Apply)
	}
}

func TestStaticSkipsDisabledAndOnOff(t *testing.T) {
	// Disabled rules and scenarios produce nothing, and an on/off pair on the
	// same topic with different conditions is the normal case.
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "on", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "off", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "below", "threshold": 300}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]},
	    {"id": "ghost", "name": "Ghost", "enabled": false,
	     "conditions": [{"type": "entity_value", "entity_id": "sensor.gone", "comparison": "above", "value": 1}],
	     "actions": [{"type": "publish", "topic": "heater/power/set", "payload_source": "constant", "payload": "50"}]},
	    {"id": "ghost_twin", "name": "Ghost twin", "enabled": false,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "pump", "name": "Pump", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "old/out", "payload_source": "constant", "payload": "on"}]}
	  ],
	  "scenarios": [
	    {"id": "heater", "name": "Heater regulator", "enabled": false,
	     "while": {"regulator": {"output": {"topic": "heater/power/set"}}}},
	    {"id": "old", "name": "Old regulator", "enabled": false,
	     "while": {"regulator": {"output": {"topic": "old/out"}}}}
	  ]
	}`)
	if findings := StaticFindings(doc, staticExists(), nil); len(findings) != 0 {
		t.Fatalf("got %d findings, want none: %+v", len(findings), findings)
	}
}

func TestStaticSortsBySeverity(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "dup_a", "name": "Dup A", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "d/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "dup_b", "name": "Dup B", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "d/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "impossible", "name": "Impossible", "enabled": true,
	     "conditions": [
	      {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 80},
	      {"type": "balance_threshold", "field": "grid_export", "comparison": "below", "threshold": 50}],
	     "actions": [{"type": "publish", "topic": "x/set", "payload_source": "constant", "payload": "on"}]}
	  ]
	}`)
	findings := StaticFindings(doc, staticExists(), nil)
	if len(findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(findings), findings)
	}
	if findings[0].Severity != "bad" || findings[1].Severity != "info" {
		t.Errorf("severities = %q, %q, want bad then info", findings[0].Severity, findings[1].Severity)
	}
	for _, f := range findings {
		if f.Group != "check" {
			t.Errorf("finding %s: Group = %q, want check", f.ID, f.Group)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A rule with a learned value has no fixed number, so it is not compared with
// other rules. Two rules on the same learned threshold with opposite actions
// are no contradiction, identical ones no duplicate, and a learned above with
// a fixed below on the same value is no unsatisfiable rule.
func TestStaticSkipsRulesWithLearnedValues(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "On", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": {"learned": "device/wallbox_1/usual_runtime_s", "min": 60, "max": 14400, "fallback": 3600}}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": {"learned": "device/wallbox_1/usual_runtime_s", "min": 60, "max": 14400, "fallback": 3600}}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]},
	    {"id": "c", "name": "Copy one", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": {"learned": "device/heater_1/usual_on", "min": "06:00", "max": "09:00", "fallback": "07:00"}}],
	     "actions": [{"type": "publish", "topic": "heater/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "d", "name": "Copy two", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": {"learned": "device/heater_1/usual_on", "min": "06:00", "max": "09:00", "fallback": "07:00"}}],
	     "actions": [{"type": "publish", "topic": "heater/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "e", "name": "Impossible", "enabled": true,
	     "conditions": [
	       {"type": "balance_threshold", "field": "grid_import", "comparison": "above", "threshold": {"learned": "device/wallbox_1/usual_runtime_s", "min": 60, "max": 14400, "fallback": 3600}},
	       {"type": "balance_threshold", "field": "grid_import", "comparison": "below", "threshold": 50}],
	     "actions": [{"type": "publish", "topic": "x/set", "payload_source": "constant", "payload": "on"}]}
	  ]
	}`)
	if findings := StaticFindings(doc, staticExists(), nil); len(findings) != 0 {
		t.Errorf("findings = %+v, want none", findings)
	}
}

func TestPairFindingsRangeContradictionIsWarn(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]}
	  ]
	}`)
	f := expectSingleFinding(t, pairFindings(doc.Rules))
	if f.Kind != "contradiction" || f.ID != "contradiction:a:b" {
		t.Errorf("Kind/ID = %q/%q", f.Kind, f.ID)
	}
	if f.Severity != "warn" {
		t.Errorf("Severity = %q, want warn", f.Severity)
	}
	if f.Summary.Code != "check.contradiction_range" {
		t.Errorf("Summary.Code = %q, want check.contradiction_range", f.Summary.Code)
	}
}

func TestPairFindingsSameConditionsStayBad(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]}
	  ]
	}`)
	f := expectSingleFinding(t, pairFindings(doc.Rules))
	if f.Kind != "contradiction" || f.Severity != "bad" {
		t.Errorf("Kind/Severity = %q/%q, want contradiction/bad", f.Kind, f.Severity)
	}
	if f.Summary.Code != "check.contradiction" {
		t.Errorf("Summary.Code = %q, want check.contradiction", f.Summary.Code)
	}
}

func TestPairFindingsLearnedRulesSkipped(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": {"learned": "device/wallbox_1/usual_runtime_s", "min": 60, "max": 14400, "fallback": 3600}}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]}
	  ]
	}`)
	if findings := pairFindings(doc.Rules); len(findings) != 0 {
		t.Errorf("findings = %+v, want none", findings)
	}
}

// The windows 22:00 to 06:00 and 05:00 to 07:00 share 05:00 to 06:00, so the
// two rules can fire together, and the pair is a warning contradiction.
func TestPairFindingsMidnightWindows(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [
	    {"id": "a", "name": "Wallbox on", "enabled": true,
	     "conditions": [{"type": "time_window", "start": "22:00", "end": "06:00", "weekdays": []}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "on"}]},
	    {"id": "b", "name": "Wallbox off", "enabled": true,
	     "conditions": [{"type": "time_window", "start": "05:00", "end": "07:00", "weekdays": []}],
	     "actions": [{"type": "publish", "topic": "wallbox/set", "payload_source": "constant", "payload": "off"}]}
	  ]
	}`)
	f := expectSingleFinding(t, pairFindings(doc.Rules))
	if f.Kind != "contradiction" {
		t.Errorf("Kind = %q, want contradiction", f.Kind)
	}
	if f.Severity != "warn" {
		t.Errorf("Severity = %q, want warn", f.Severity)
	}
}

// staticTopics returns an entityTopics lookup that knows one registry entity.
func staticTopics(id string, topics EntityTopics) func(string) (EntityTopics, bool) {
	return func(uniqueID string) (EntityTopics, bool) {
		if uniqueID != id {
			return EntityTopics{}, false
		}
		return topics, true
	}
}

func TestStaticRenamed(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "r", "name": "Umbau", "enabled": true,
	    "conditions": [{"type": "entity_value", "entity_id": "ha/1", "topic": "ha/sensor.alt", "comparison": "above", "value": 18.5}],
	    "actions": [{"type": "publish", "entity_id": "ha/1", "topic": "ha/switch.alt/set", "source_topic": "ha/switch.alt", "payload_source": "constant", "payload": "on"}]}]
	}`)
	topics := EntityTopics{State: "ha/sensor.neu", Command: "ha/switch.neu/set"}
	f := expectSingleFinding(t, StaticFindings(doc, staticExists("ha/1"), staticTopics("ha/1", topics)))
	if f.Kind != "renamed" || f.Severity != "warn" || f.Confidence != "high" {
		t.Errorf("Kind/Severity/Confidence = %q/%q/%q", f.Kind, f.Severity, f.Confidence)
	}
	if f.Summary.Code != "check.renamed" || f.Summary.Params["old"] != "sensor.alt" || f.Summary.Params["new"] != "sensor.neu" {
		t.Errorf("Summary = %+v", f.Summary)
	}
	if f.Evidence.Shape != "links" || f.Evidence.Target != "ha/1" {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if len(f.Apply) != 2 || f.Apply[0].Code != "rename_entity" || f.Apply[0].RuleID != "r" ||
		f.Apply[1].Code != "open_rule" || f.Apply[1].RuleID != "r" {
		t.Fatalf("Apply = %+v, want rename_entity then open_rule", f.Apply)
	}
	want := []struct {
		path  string
		value string
	}{
		{"[conditions 0 topic]", "ha/sensor.neu"},
		{"[actions 0 topic]", "ha/switch.neu/set"},
		{"[actions 0 source_topic]", "ha/sensor.neu"},
	}
	ops := f.Apply[0].Ops
	if len(ops) != len(want) {
		t.Fatalf("got %d ops, want %d: %+v", len(ops), len(want), ops)
	}
	for i, w := range want {
		if fmt.Sprint(ops[i].Path) != w.path || ops[i].Value != w.value {
			t.Errorf("op %d = %v -> %v, want %s -> %s", i, ops[i].Path, ops[i].Value, w.path, w.value)
		}
	}
}

func TestStaticRenamedIgnoresOtherPrefixes(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "pi", "name": "Pi", "enabled": true,
	    "conditions": [{"type": "entity_value", "entity_id": "ha/1", "topic": "shelly/x", "comparison": "above", "value": 1}],
	    "actions": [{"type": "publish", "entity_id": "ha/1", "topic": "shelly/x/set", "payload_source": "constant", "payload": "on"}]}]
	}`)
	topics := EntityTopics{State: "ha/sensor.neu", Command: "ha/switch.neu/set"}
	if findings := StaticFindings(doc, staticExists("ha/1"), staticTopics("ha/1", topics)); len(findings) != 0 {
		t.Fatalf("got %d findings, want none: %+v", len(findings), findings)
	}
}

func TestStaticRenamedSkipsDisabled(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "r", "name": "Aus", "enabled": false,
	    "conditions": [{"type": "entity_value", "entity_id": "ha/1", "topic": "ha/sensor.alt", "comparison": "above", "value": 18.5}],
	    "actions": []}]
	}`)
	topics := EntityTopics{State: "ha/sensor.neu"}
	if findings := StaticFindings(doc, staticExists("ha/1"), staticTopics("ha/1", topics)); len(findings) != 0 {
		t.Fatalf("got %d findings, want none: %+v", len(findings), findings)
	}
}

func TestStaticRenamedNotOrphan(t *testing.T) {
	doc := staticDoc(t, `{
	  "rules": [{"id": "r", "name": "Umbau", "enabled": true,
	    "conditions": [{"type": "entity_value", "entity_id": "ha/1", "topic": "ha/sensor.alt", "comparison": "above", "value": 18.5}],
	    "actions": []}]
	}`)
	topics := EntityTopics{State: "ha/sensor.neu"}
	findings := StaticFindings(doc, staticExists("ha/1"), staticTopics("ha/1", topics))
	f := expectSingleFinding(t, findings)
	if f.Kind != "renamed" || strings.Contains(f.ID, "orphan") {
		t.Errorf("finding = %q (%s), want a renamed finding and no orphan", f.ID, f.Kind)
	}
}
