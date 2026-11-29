package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
)

// monitoringEffectDoc holds r1 and s1 from a learned suggestion and r2 made by hand.
const monitoringEffectDoc = `{"rules":[{"id":"r1","name":"Heizung","enabled":true,"conditions":[],"actions":[],"learned_from":{"suggestion":"switchtime:r1:dev-a","kind":"switch_time","at":1700000000}},{"id":"r2","name":"Licht","enabled":true,"conditions":[],"actions":[]}],"scenarios":[{"id":"s1","name":"Trockner","enabled":true,"learned_from":{"suggestion":"surplus:dryer","kind":"surplus_window","at":1700000000}}]}`

// effectRuleDoc holds r1 from a learned suggestion and r2 made by hand.
const effectRuleDoc = `{"rules":[{"id":"r1","name":"Heizung","enabled":true,"conditions":[],"actions":[],"learned_from":{"suggestion":"switchtime:r1:dev-a","kind":"switch_time","at":1700000000}},{"id":"r2","name":"Licht","enabled":true,"conditions":[],"actions":[]}]}`

func effectFinding(rule string) autolearn.Finding {
	return autolearn.Finding{ID: "effect:" + rule, Kind: "effect", RuleIDs: []string{rule}, Severity: "info"}
}

func TestMonitoringEffectsKeepsAdoptedEntriesAndNamesThem(t *testing.T) {
	doc, err := autolearn.ParseDoc([]byte(monitoringEffectDoc))
	if err != nil {
		t.Fatal(err)
	}
	all := []autolearn.Finding{effectFinding("r1"), effectFinding("r2"), effectFinding("s1"), effectFinding("gone")}
	got, names := monitoringEffects(all, doc, true)
	if len(got) != 2 || got[0].ID != "effect:r1" || got[1].ID != "effect:s1" {
		t.Fatalf("effects = %+v, want r1 and s1", got)
	}
	if names["r1"] != "Heizung" || names["s1"] != "Trockner" {
		t.Errorf("names = %v", names)
	}
}

func TestMonitoringEffectsKeepsAllWhenRulesUnreadable(t *testing.T) {
	got, names := monitoringEffects([]autolearn.Finding{effectFinding("r1")}, autolearn.Doc{}, false)
	if len(got) != 1 || len(names) != 0 {
		t.Fatalf("effects = %+v, names = %v, want the effect without names", got, names)
	}
}
