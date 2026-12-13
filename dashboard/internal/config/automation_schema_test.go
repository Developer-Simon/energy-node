package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The automation schema carries scenarios next to rules. These cases pin
// that the shipped rules file still validates, that the spec example of a
// scenario validates, that the scenario limits hold, and that the scenario
// item schemas stay copies of the rule item schemas.
func automationSchema(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "services", "automation", "automation_rules.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// automationDoc wraps a settings object and a scenarios array into a rules
// document with an empty rules list.
func automationDoc(settings, scenarios string) string {
	return `{"version":1,"settings":` + settings + `,"rules":[],"scenarios":` + scenarios + `}`
}

const defaultAutomationSettings = `{"tick_interval_s":10,"settling_seconds":60,"balance_max_age_s":30,"publish_allowed_prefixes":[]}`

// specScenario is the example from spec 1.3 without the null fields.
const specScenario = `{
  "id": "nulleinspeisung",
  "name": "Nulleinspeisung",
  "enabled": true,
  "template": "zero_feed",
  "history_enabled": true,
  "when": { "conditions": [ { "type": "sun_window", "from": "sunrise", "to": "sunset" } ] },
  "on_start": { "actions": [ { "type": "notification", "severity": "info", "title": "Nulleinspeisung", "message": "startet" } ] },
  "while": {
    "mode": "regulate",
    "regulator": {
      "output": { "topic": "werkstatt/bkw/limit/set", "entity_id": "bkw_limit", "min": 50, "max": 800, "step": 10, "decimals": 0 },
      "direction": "producer",
      "target_w": 30,
      "deadband_w": 20,
      "gain": 0.8,
      "base": { "source": "entity", "entity_id": "bkw_power", "topic": "werkstatt/bkw/state", "value_template": "{{ value_json.power }}" },
      "fallback": { "payload": "800" }
    }
  },
  "on_end": { "actions": [ { "type": "publish", "topic": "werkstatt/bkw/limit/set", "payload_source": "constant", "payload": "800" } ] }
}`

func minimalScenario(id string) string {
	return fmt.Sprintf(`{"id":%q,"name":"S","enabled":true,"when":{"conditions":[{"type":"sun_window","from":"sunrise","to":"sunset"}]}}`, id)
}

func TestAutomationSchemaAcceptsTheShippedRules(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "services", "automation", "automation_rules.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateDocument(data, automationSchema(t)); err != nil {
		t.Fatal(err)
	}
}

func TestAutomationSchemaAcceptsTheSpecScenario(t *testing.T) {
	doc := automationDoc(defaultAutomationSettings, "["+specScenario+"]")
	if err := ValidateDocument([]byte(doc), automationSchema(t)); err != nil {
		t.Fatal(err)
	}
}

// withRegulatorField adds one key after the fallback of the regulator in
// specScenario and returns the scenarios array holding it.
func withRegulatorField(field string) string {
	return "[" + strings.Replace(specScenario, `"fallback": { "payload": "800" }`, `"fallback": { "payload": "800" }, `+field, 1) + "]"
}

func TestAutomationSchemaCases(t *testing.T) {
	nineScenarios := make([]string, 9)
	for i := range nineScenarios {
		nineScenarios[i] = minimalScenario(fmt.Sprintf("s%d", i))
	}
	cases := []struct {
		name string
		doc  string
		ok   bool
	}{
		{"negative repeat_seconds in while", automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`,
				`"enabled":true,"while":{"mode":"hold","actions":[],"repeat_seconds":-1},`, 1)+`]`), false},
		{"nine scenarios", automationDoc(defaultAutomationSettings, "["+strings.Join(nineScenarios, ",")+"]"), false},
		{"max_duration_s below ten seconds", automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`, `"enabled":true,"max_duration_s":9,`, 1)+`]`), false},
		{"max_duration_s of ten seconds", automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`, `"enabled":true,"max_duration_s":10,`, 1)+`]`), true},
		{"max_duration_s of ten minutes", automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`, `"enabled":true,"max_duration_s":600,`, 1)+`]`), true},
		{"unknown key in scenario", automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`, `"enabled":true,"unknown":1,`, 1)+`]`), false},
		{"publish_min_interval_s below five", automationDoc(
			`{"tick_interval_s":10,"settling_seconds":60,"balance_max_age_s":30,"publish_allowed_prefixes":[],"publish_min_interval_s":4}`,
			`[]`), false},
		{"eight scenarios", automationDoc(defaultAutomationSettings, "["+strings.Join(nineScenarios[:8], ",")+"]"), true},
		{"regulator efficiency with chain_id", automationDoc(defaultAutomationSettings,
			withRegulatorField(`"efficiency": { "chain_id": "balkon" }`)), true},
		{"regulator efficiency with upper-case chain_id", automationDoc(defaultAutomationSettings,
			withRegulatorField(`"efficiency": { "chain_id": "Balkon" }`)), false},
		{"regulator efficiency without chain_id", automationDoc(defaultAutomationSettings,
			withRegulatorField(`"efficiency": {}`)), false},
		{"regulator efficiency with unknown key", automationDoc(defaultAutomationSettings,
			withRegulatorField(`"efficiency": { "chain_id": "balkon", "x": 1 }`)), false},
		{"regulator efficiency as string", automationDoc(defaultAutomationSettings,
			withRegulatorField(`"efficiency": "balkon"`)), false},
	}
	for _, tc := range cases {
		err := ValidateDocument([]byte(tc.doc), automationSchema(t))
		if tc.ok && err != nil {
			t.Errorf("%s: expected acceptance, got %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected rejection", tc.name)
		}
	}
}

// The five scenario item schemas are copies of the rule item schemas. A
// change to one side must land on the other, or the editor and the service
// disagree about what a condition or action may contain.
// The assistant templates build their documents in the browser. Each built
// document in the shared fixture must pass the same schema the service
// enforces, or a template would produce a file the service rejects.
func TestAutomationTemplateFixtureMatchesTheSchema(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", "automation-templates-built.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Documents []json.RawMessage `json:"documents"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Documents) == 0 {
		t.Fatal("fixture has no documents")
	}
	for i, doc := range fixture.Documents {
		if err := ValidateDocument(doc, automationSchema(t)); err != nil {
			t.Errorf("document %d: %v", i, err)
		}
	}
}

func TestScenarioItemSchemasMatchTheRuleItemSchemas(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(automationSchema(t), &schema); err != nil {
		t.Fatal(err)
	}
	props := func(v any, path ...string) map[string]any {
		t.Helper()
		node, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("schema node is %T, want object", v)
		}
		for _, key := range path {
			node, ok = node[key].(map[string]any)
			if !ok {
				t.Fatalf("schema path %v missing at %q", path, key)
			}
		}
		return node
	}
	root := props(schema, "properties")
	rule := props(root, "rules", "items")
	ruleConditions := props(rule, "properties", "conditions", "items")
	ruleActions := props(rule, "properties", "actions", "items")
	scenario := props(root, "scenarios", "items")

	copies := []struct {
		name string
		got  map[string]any
		want map[string]any
	}{
		{"when.conditions", props(scenario, "properties", "when", "properties", "conditions", "items"), ruleConditions},
		{"until.conditions", props(scenario, "properties", "until", "properties", "conditions", "items"), ruleConditions},
		{"on_start.actions", props(scenario, "properties", "on_start", "properties", "actions", "items"), ruleActions},
		{"on_end.actions", props(scenario, "properties", "on_end", "properties", "actions", "items"), ruleActions},
		{"while.actions", props(scenario, "properties", "while", "properties", "actions", "items"), ruleActions},
	}
	for _, c := range copies {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s schema differs from the rule item schema", c.name)
		}
	}
}

// Chain conditions are valid in rules, in scenario when and in scenario until.
// An unknown key in chain_value is refused by its strict branch.
func TestAutomationSchemaCoversChainConditions(t *testing.T) {
	chainFinding := `{"type":"chain_finding","chain_id":"balkon","kind":"frozen","points":["sensor.dc"],"min_age_s":900,"once":true}`
	chainValue := `{"type":"chain_value","chain_id":"balkon","field":"standby_w","comparison":"above","value":10,"hold_seconds":7200}`
	ruleDoc := `{"version":1,"settings":` + defaultAutomationSettings + `,"rules":[{"id":"r1","name":"R","enabled":true,"conditions":[` +
		chainFinding + `,` + chainValue + `],"actions":[{"type":"notification","severity":"info","title":"t","message":"m"}]}],"scenarios":[]}`
	scenarioDoc := automationDoc(defaultAutomationSettings,
		`[{"id":"s1","name":"S","enabled":true,"when":{"conditions":[`+chainFinding+`]},"until":{"conditions":[`+chainValue+`]}}]`)
	unknownKey := `{"type":"chain_value","chain_id":"balkon","field":"standby_w","comparison":"above","value":10,"threshold":1}`
	unknownKeyDoc := automationDoc(defaultAutomationSettings,
		`[{"id":"s1","name":"S","enabled":true,"when":{"conditions":[`+unknownKey+`]}}]`)

	if err := ValidateDocument([]byte(ruleDoc), automationSchema(t)); err != nil {
		t.Errorf("chain conditions in rules: %v", err)
	}
	if err := ValidateDocument([]byte(scenarioDoc), automationSchema(t)); err != nil {
		t.Errorf("chain conditions in when and until: %v", err)
	}
	if err := ValidateDocument([]byte(unknownKeyDoc), automationSchema(t)); err == nil {
		t.Error("unknown field in chain_value: expected rejection")
	}
}

// Learned values are references, not numbers. A reference is accepted only
// where the service resolves it, and a plain number still is.
const (
	refNumber = `{"learned":"device/wallbox_1/usual_runtime_s","min":60,"max":14400,"fallback":3600}`
	refClock  = `{"learned":"site/day_start","min":"23:00","max":"01:00","fallback":"00:00"}`
	refHold   = `{"learned":"device/wallbox_1/usual_runtime_s","min":0,"max":86400,"fallback":0}`
	stateCond = `{"type":"learned_state","learned":"site/house_state","equals":"quiet","fallback":"active","max_age_s":7200,"hold_seconds":0}`
)

// conditionRuleDoc puts one condition into a rule of an otherwise empty document.
func conditionRuleDoc(cond string) string {
	return `{"version":1,"settings":` + defaultAutomationSettings + `,"rules":[{"id":"r1","name":"R","enabled":true,"conditions":[` +
		cond + `],"actions":[{"type":"notification","severity":"info","title":"t","message":"m"}]}],"scenarios":[]}`
}

// conditionScenarioDoc puts one condition into the when of a scenario.
func conditionScenarioDoc(cond string) string {
	return automationDoc(defaultAutomationSettings,
		`[{"id":"s1","name":"S","enabled":true,"when":{"conditions":[`+cond+`]}}]`)
}

// conditionUntilDoc puts one condition into the until of a scenario.
func conditionUntilDoc(cond string) string {
	return automationDoc(defaultAutomationSettings,
		`[{"id":"s1","name":"S","enabled":true,"when":{"conditions":[{"type":"sun_window","from":"sunrise","to":"sunset"}]},"until":{"conditions":[`+cond+`]}}]`)
}

func TestAutomationSchemaAcceptsLearnedValues(t *testing.T) {
	threshold := `{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":` + refNumber + `}`
	cases := []struct {
		name string
		doc  string
		ok   bool
	}{
		{"learned threshold on balance_threshold", conditionRuleDoc(threshold), true},
		{"number threshold still accepted", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":5}`), true},
		{"learned threshold without fallback", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":{"learned":"device/wallbox_1/usual_runtime_s","min":60,"max":14400}}`), false},
		{"learned threshold with unknown key", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":{"learned":"device/wallbox_1/usual_runtime_s","min":60,"max":14400,"fallback":3600,"x":1}}`), false},
		{"learned threshold with a string bound", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":{"learned":"device/wallbox_1/usual_runtime_s","min":"60","max":14400,"fallback":3600}}`), false},
		{"learned key in upper case", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":{"learned":"Device/Wallbox","min":60,"max":14400,"fallback":3600}}`), false},
		{"learned threshold on topic_value", conditionRuleDoc(`{"type":"topic_value","topic":"werkstatt/bkw/state","json_key":"power","comparison":"above","threshold":` + refNumber + `}`), false},
		{"learned value on topic_value above", conditionRuleDoc(`{"type":"topic_value","topic":"werkstatt/bkw/state","json_key":"power","comparison":"above","value":` + refNumber + `}`), true},
		{"learned value on entity_value below", conditionRuleDoc(`{"type":"entity_value","topic":"werkstatt/bkw/state","entity_id":"bkw_power","comparison":"below","value":` + refNumber + `}`), true},
		{"learned value with comparison equals", conditionRuleDoc(`{"type":"topic_value","topic":"werkstatt/bkw/state","json_key":"power","comparison":"equals","value":` + refNumber + `}`), false},
		{"learned value on balance_threshold", conditionRuleDoc(`{"type":"balance_threshold","field":"grid_import","comparison":"above","threshold":5,"value":` + refNumber + `}`), false},
		{"learned start and end on time_window", conditionRuleDoc(`{"type":"time_window","start":` + refClock + `,"end":` + refClock + `}`), true},
		{"learned clock with a bad time", conditionRuleDoc(`{"type":"time_window","start":{"learned":"site/day_start","min":"7:00","max":"01:00","fallback":"00:00"},"end":"08:00"}`), false},
		{"learned clock with an offset in minutes", conditionRuleDoc(`{"type":"time_window","start":{"learned":"site/day_start","min":"23:00","max":"01:00","fallback":"00:00","offset":30},"end":"08:00"}`), true},
		{"learned clock with an offset beyond 720 minutes", conditionRuleDoc(`{"type":"time_window","start":{"learned":"site/day_start","min":"23:00","max":"01:00","fallback":"00:00","offset":1000},"end":"08:00"}`), false},
		{"learned start on sun_window", conditionRuleDoc(`{"type":"sun_window","from":"sunrise","to":"sunset","start":` + refClock + `}`), false},
		{"learned hold on time_window", conditionRuleDoc(`{"type":"time_window","start":"07:00","end":"08:00","hold_seconds":` + refHold + `}`), true},
		{"learned hold on sun_window", conditionRuleDoc(`{"type":"sun_window","from":"sunrise","to":"sunset","hold_seconds":` + refHold + `}`), true},
		{"learned hold on chain_value", conditionRuleDoc(`{"type":"chain_value","chain_id":"balkon","field":"standby_w","comparison":"above","value":10,"hold_seconds":` + refHold + `}`), false},
		{"learned hold on chain_finding", conditionRuleDoc(`{"type":"chain_finding","chain_id":"balkon","kind":"frozen","hold_seconds":` + refHold + `}`), false},
		{"learned value on chain_value", conditionRuleDoc(`{"type":"chain_value","chain_id":"balkon","field":"standby_w","comparison":"above","value":` + refNumber + `}`), false},
		{"learned_state", conditionRuleDoc(stateCond), true},
		{"learned_state with a learned hold", conditionRuleDoc(`{"type":"learned_state","learned":"site/house_state","equals":"quiet","fallback":"active","hold_seconds":` + refHold + `}`), true},
		{"learned_state without equals", conditionRuleDoc(`{"type":"learned_state","learned":"site/house_state","fallback":"active"}`), false},
		{"learned_state with empty fallback", conditionRuleDoc(`{"type":"learned_state","learned":"site/house_state","equals":"quiet","fallback":""}`), false},
		{"learned_state with upper case key", conditionRuleDoc(`{"type":"learned_state","learned":"site/House","equals":"quiet","fallback":"active"}`), false},
		{"learned_state with zero max_age_s", conditionRuleDoc(`{"type":"learned_state","learned":"site/house_state","equals":"quiet","fallback":"active","max_age_s":0}`), false},
		{"learned_state with a threshold", conditionRuleDoc(`{"type":"learned_state","learned":"site/house_state","equals":"quiet","fallback":"active","threshold":5}`), false},
		{"learned threshold in scenario when", conditionScenarioDoc(threshold), true},
		{"learned_state in scenario when", conditionScenarioDoc(stateCond), true},
		{"learned start in scenario until", conditionUntilDoc(`{"type":"time_window","start":` + refClock + `,"end":"08:00"}`), true},
	}
	for _, tc := range cases {
		err := ValidateDocument([]byte(tc.doc), automationSchema(t))
		if tc.ok && err != nil {
			t.Errorf("%s: expected acceptance, got %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected rejection", tc.name)
		}
	}
}

// learned_from marks a rule or a scenario that came from a learned suggestion.
// All three keys are required and no other key is allowed.
func TestAutomationSchemaCasesLearnedFrom(t *testing.T) {
	ruleWith := func(learned string) string {
		return `{"version":1,"settings":` + defaultAutomationSettings + `,"rules":[{"id":"r1","name":"R","enabled":true,` +
			`"conditions":[{"type":"balance_threshold","field":"grid_export","comparison":"above","threshold":800,"hysteresis":0,"hold_seconds":0}],` +
			`"actions":[{"type":"notification","severity":"info","title":"t","message":"m"}],` +
			`"learned_from":` + learned + `}],"scenarios":[]}`
	}
	scenarioWith := func(learned string) string {
		return automationDoc(defaultAutomationSettings,
			`[`+strings.Replace(minimalScenario("x"), `"enabled":true,`, `"enabled":true,"learned_from":`+learned+`,`, 1)+`]`)
	}
	valid := `{"suggestion":"Pumpe bei Export","kind":"threshold_low","at":1700000000}`
	cases := []struct {
		name string
		doc  string
		ok   bool
	}{
		{"rule with learned_from", ruleWith(valid), true},
		{"scenario with learned_from", scenarioWith(valid), true},
		{"rule without at", ruleWith(`{"suggestion":"x","kind":"threshold"}`), false},
		{"scenario without at", scenarioWith(`{"suggestion":"x","kind":"threshold"}`), false},
		{"negative at", ruleWith(`{"suggestion":"x","kind":"threshold","at":-1}`), false},
		{"empty suggestion", ruleWith(`{"suggestion":"","kind":"threshold","at":0}`), false},
		{"suggestion over 200 characters", ruleWith(`{"suggestion":"` + strings.Repeat("a", 201) + `","kind":"threshold","at":0}`), false},
		{"kind with upper case", ruleWith(`{"suggestion":"x","kind":"Threshold","at":0}`), false},
		{"unknown key in learned_from", ruleWith(`{"suggestion":"x","kind":"threshold","at":0,"extra":1}`), false},
	}
	for _, tc := range cases {
		err := ValidateDocument([]byte(tc.doc), automationSchema(t))
		if tc.ok && err != nil {
			t.Errorf("%s: expected acceptance, got %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: expected rejection", tc.name)
		}
	}
}

// The Home Assistant forwarding fields are optional settings and per action
// flags. The minimum severity is one of info, warning or critical.
func TestAutomationSchemaAcceptsHAForwardFields(t *testing.T) {
	settings := `{"tick_interval_s":10,"settling_seconds":60,"balance_max_age_s":30,"publish_allowed_prefixes":[],"ha_forward_enabled":true,"ha_forward_min_severity":"critical"}`
	valid := `{"version":1,"settings":` + settings + `,"rules":[{"id":"r1","name":"R","enabled":true,"conditions":[{"type":"balance_threshold","field":"grid_export","comparison":"above","threshold":800,"hysteresis":100,"hold_seconds":300}],"actions":[{"type":"notification","severity":"info","title":"t","message":"m","forward_ha":false}]}],"scenarios":[]}`
	if err := ValidateDocument([]byte(valid), automationSchema(t)); err != nil {
		t.Errorf("ha forward fields: expected acceptance, got %v", err)
	}
	loud := strings.Replace(valid, `"ha_forward_min_severity":"critical"`, `"ha_forward_min_severity":"loud"`, 1)
	if err := ValidateDocument([]byte(loud), automationSchema(t)); err == nil {
		t.Error("ha_forward_min_severity loud: expected rejection")
	}
}
