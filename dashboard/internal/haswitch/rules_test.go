package haswitch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

// ruleMapping extends the shared fixture by a number, a button and a select.
func ruleMapping(t *testing.T) Mapping {
	t.Helper()
	snap, old := fixture()
	snap.Entities = append(snap.Entities,
		hasource.Entity{ID: "reg5", EntityID: "number.limit", DeviceID: "dev1", Platform: "mqtt", UniqueID: "wp_limit"},
		hasource.Entity{ID: "reg6", EntityID: "button.press", DeviceID: "dev1", Platform: "mqtt", UniqueID: "wp_btn"},
		hasource.Entity{ID: "reg7", EntityID: "select.mode", DeviceID: "dev1", Platform: "mqtt", UniqueID: "wp_mode"},
		hasource.Entity{ID: "reg8", EntityID: "binary_sensor.door", DeviceID: "dev1", Platform: "mqtt", UniqueID: "wp_door"},
	)
	old = append(old,
		OldEntity{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/wp_limit", Name: "Limit", Component: "number", StateTopic: "mqtt/tele/limit", CommandTopic: "mqtt/cmnd/limit"},
		OldEntity{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/wp_btn", Name: "Taste", Component: "button", CommandTopic: "mqtt/cmnd/btn"},
		OldEntity{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/wp_mode", Name: "Modus", Component: "select", Options: []string{"auto", "off"}, StateTopic: "mqtt/tele/mode", CommandTopic: "mqtt/cmnd/mode"},
		OldEntity{DeviceID: "mqtt/shelly_wp", DeviceName: "Shelly WP", UniqueID: "mqtt/wp_door", Name: "Tuer", Component: "binary_sensor", StateTopic: "mqtt/tele/door"},
	)
	m, _ := Build(old, snap)
	return m
}

// rewriteRulesDoc runs RewriteFile on an automation rules file and decodes the
// result.
func rewriteRulesDoc(t *testing.T, in string) (map[string]any, Report, []byte) {
	t.Helper()
	out, rep, err := RewriteFile("devices/automation_rules.json", []byte(in), ruleMapping(t))
	if err != nil {
		t.Fatalf("RewriteFile: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("result is not JSON: %v\n%s", err, out)
	}
	return doc, rep, out
}

// pick walks a decoded document by object keys (string) and list indexes (int).
func pick(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("no object at %q in %v", k, v)
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok || k >= len(l) {
				t.Fatalf("no index %d in %v", k, v)
			}
			v = l[k]
		}
	}
	return v
}

func ruleLines(rep Report) []Line {
	var out []Line
	for _, l := range rep.Lines {
		if l.Area == "rules" {
			out = append(out, l)
		}
	}
	return out
}

func TestRuleKeepsRunning(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Wallbox", "enabled": true, "keep_me": "x",
  "conditions": [{"type": "topic_value", "topic": "mqtt/tele/wp/power", "entity_id": "mqtt/shelly_wp_power", "comparison": "above", "value": 5}],
  "actions": [{"type": "publish", "topic": "mqtt/cmnd/wp/POWER", "entity_id": "mqtt/shelly_wp_switch", "payload_source": "constant", "payload": "ON"}]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	rule := pick(t, doc, "rules", 0)
	if got := pick(t, rule, "conditions", 0, "entity_id"); got != "ha/reg1" {
		t.Errorf("condition entity_id = %v, want ha/reg1", got)
	}
	if got := pick(t, rule, "conditions", 0, "topic"); got != "ha/sensor.wp_leistung" {
		t.Errorf("condition topic = %v, want ha/sensor.wp_leistung", got)
	}
	if got := pick(t, rule, "actions", 0, "entity_id"); got != "ha/reg2" {
		t.Errorf("action entity_id = %v, want ha/reg2", got)
	}
	if got := pick(t, rule, "actions", 0, "topic"); got != "ha/switch.wp/set" {
		t.Errorf("action topic = %v, want ha/switch.wp/set", got)
	}
	if got := pick(t, rule, "actions", 0, "payload"); got != "on" {
		t.Errorf("action payload = %v, want on", got)
	}
	if pick(t, rule, "enabled") != true || pick(t, rule, "keep_me") != "x" {
		t.Errorf("enabled or unknown field changed: %v", rule)
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || !lines[0].OK || lines[0].RuleID != "r1" || lines[0].Old != "Wallbox" {
		t.Errorf("lines = %+v, want one OK line for r1", lines)
	}
	if c := rep.Areas["rules"]; c == nil || c.OK != 1 || c.Total != 1 {
		t.Errorf("rules count = %+v, want {1 1}", c)
	}
	if len(rep.DisabledRules) != 0 {
		t.Errorf("disabled = %+v, want none", rep.DisabledRules)
	}
}

func TestRuleTranslatesPayloads(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Werte", "enabled": true,
  "conditions": [{"type": "entity_value", "entity_id": "mqtt/shelly_wp_switch", "comparison": "equals", "value": "ON"}],
  "actions": [
    {"type": "publish", "topic": "mqtt/cmnd/wp/POWER", "payload_source": "constant", "payload": "ON"},
    {"type": "publish", "topic": "mqtt/cmnd/wp/POWER", "payload_source": "constant", "payload": "OFF"},
    {"type": "publish", "topic": "mqtt/cmnd/btn", "payload_source": "constant", "payload": "1"},
    {"type": "publish", "topic": "mqtt/cmnd/limit", "payload_source": "constant", "payload": "12.5"}
  ]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	rule := pick(t, doc, "rules", 0)
	if got := pick(t, rule, "conditions", 0, "value"); got != "on" {
		t.Errorf("condition value = %v, want on", got)
	}
	want := []any{"on", "off", "PRESS", "12.5"}
	for i, w := range want {
		if got := pick(t, rule, "actions", i, "payload"); got != w {
			t.Errorf("action %d payload = %v, want %v", i, got, w)
		}
	}
	if pick(t, rule, "enabled") != true {
		t.Errorf("rule must stay enabled")
	}
	if lines := ruleLines(rep); len(lines) != 1 || !lines[0].OK {
		t.Errorf("lines = %+v, want one OK line", lines)
	}
}

func TestRuleDisabledOnUntranslatablePayload(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Umschalten", "enabled": true,
  "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
  "actions": [{"type": "publish", "topic": "mqtt/cmnd/wp/POWER", "payload_source": "constant", "payload": "TOGGLE"}]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	if pick(t, doc, "rules", 0, "enabled") != false {
		t.Errorf("rule must be disabled")
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || lines[0].OK || lines[0].Reason != ReasonPayload {
		t.Errorf("lines = %+v, want one line with reason %s", lines, ReasonPayload)
	}
	if len(rep.DisabledRules) != 1 || rep.DisabledRules[0].ID != "r1" || rep.DisabledRules[0].Name != "Umschalten" {
		t.Errorf("disabled = %+v, want r1", rep.DisabledRules)
	}
}

func TestRuleDisabledOnRawTopic(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Keller", "enabled": true, "keep": 1,
  "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
  "actions": [{"type": "publish", "topic": "mqtt/tasmota/relais_keller/cmnd/POWER", "payload_source": "constant", "payload": "ON"}]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	rule := pick(t, doc, "rules", 0)
	if pick(t, rule, "enabled") != false {
		t.Errorf("rule must be disabled")
	}
	if got := pick(t, rule, "actions", 0, "topic"); got != "mqtt/tasmota/relais_keller/cmnd/POWER" {
		t.Errorf("topic changed to %v", got)
	}
	if pick(t, rule, "actions", 0, "payload") != "ON" || pick(t, rule, "keep") != float64(1) {
		t.Errorf("other fields changed: %v", rule)
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || lines[0].OK || lines[0].Reason != ReasonNoDiscovery {
		t.Errorf("lines = %+v, want reason %s", lines, ReasonNoDiscovery)
	}
	if len(rep.DisabledRules) != 1 {
		t.Errorf("disabled = %+v, want one entry", rep.DisabledRules)
	}
}

func TestRuleSharedTopicUsesEntityID(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [
  {"id": "mit", "name": "Mit", "enabled": true,
   "conditions": [{"type": "topic_value", "topic": "mqtt/tele/zaehler/SENSOR", "entity_id": "mqtt/zaehler_power", "comparison": "above", "value": 5}],
   "actions": []},
  {"id": "ohne", "name": "Ohne", "enabled": true,
   "conditions": [{"type": "topic_value", "topic": "mqtt/tele/zaehler/SENSOR", "comparison": "above", "value": 5}],
   "actions": []}
]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	mit := pick(t, doc, "rules", 0)
	if got := pick(t, mit, "conditions", 0, "topic"); got != "ha/sensor.zaehler_power" {
		t.Errorf("shared topic with entity_id = %v, want ha/sensor.zaehler_power", got)
	}
	if pick(t, mit, "enabled") != true {
		t.Errorf("resolved rule must stay enabled")
	}
	ohne := pick(t, doc, "rules", 1)
	if pick(t, ohne, "enabled") != false {
		t.Errorf("shared topic without entity_id must disable the rule")
	}
	lines := ruleLines(rep)
	if len(lines) != 2 || !lines[0].OK || lines[1].OK || lines[1].Reason != ReasonAmbiguous {
		t.Errorf("lines = %+v, want OK then ambiguous", lines)
	}
}

func TestRuleAlreadyDisabledStaysDisabled(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Aus", "enabled": false,
  "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}],
  "actions": [{"type": "publish", "topic": "mqtt/tasmota/relais_keller/cmnd/POWER", "payload_source": "constant", "payload": "ON"}]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	if pick(t, doc, "rules", 0, "enabled") != false {
		t.Errorf("rule must stay disabled")
	}
	if len(rep.DisabledRules) != 0 {
		t.Errorf("already disabled rule listed: %+v", rep.DisabledRules)
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || lines[0].OK {
		t.Errorf("lines = %+v, want one failing line", lines)
	}
}

func TestScenarioDisabledLikeRule(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [], "scenarios": [{
  "id": "s1", "name": "Szene", "enabled": true,
  "when": {"conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}]},
  "on_start": {"actions": [{"type": "publish", "topic": "mqtt/tasmota/relais_keller/cmnd/POWER", "payload_source": "constant", "payload": "ON"}]},
  "while": {"mode": "regulate", "regulator": {
    "output": {"topic": "mqtt/cmnd/limit", "entity_id": "mqtt/wp_limit", "min": 50, "max": 800},
    "base": {"source": "entity", "entity_id": "mqtt/wp_limit", "topic": "mqtt/tele/limit"}
  }},
  "on_end": {"actions": [{"type": "publish", "topic": "mqtt/cmnd/limit", "payload_source": "constant", "payload": "800"}]}
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	sc := pick(t, doc, "scenarios", 0)
	if pick(t, sc, "enabled") != false {
		t.Errorf("scenario with raw topic in on_start must be disabled")
	}
	if got := pick(t, sc, "while", "regulator", "output", "entity_id"); got != "ha/reg5" {
		t.Errorf("regulator output entity_id = %v, want ha/reg5", got)
	}
	if got := pick(t, sc, "while", "regulator", "output", "topic"); got != "ha/number.limit/set" {
		t.Errorf("regulator output topic = %v, want ha/number.limit/set", got)
	}
	if got := pick(t, sc, "while", "regulator", "base", "topic"); got != "ha/number.limit" {
		t.Errorf("regulator base topic = %v, want ha/number.limit", got)
	}
	if got := pick(t, sc, "on_end", "actions", 0, "topic"); got != "ha/number.limit/set" {
		t.Errorf("on_end topic = %v, want ha/number.limit/set", got)
	}
	if len(rep.DisabledRules) != 1 || rep.DisabledRules[0].ID != "s1" {
		t.Errorf("disabled = %+v, want s1", rep.DisabledRules)
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || lines[0].RuleID != "s1" || lines[0].OK || lines[0].Reason != ReasonNoDiscovery {
		t.Errorf("lines = %+v, want one failing line for s1", lines)
	}
}

func TestRuleLearnedReferences(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Gelernt", "enabled": true,
  "conditions": [{"type": "time_window", "start": {"learned": "device/mqtt/shelly_wp/usual_off", "min": "21:30", "max": "23:30", "fallback": "22:30"}}],
  "actions": [{"type": "publish", "topic": "mqtt/cmnd/wp/POWER", "payload_source": "constant", "payload": "OFF"}]
}, {
  "id": "r2", "name": "Gelernt fremd", "enabled": true,
  "conditions": [{"type": "learned_state", "learned": "device/mqtt/gone/state", "equals": "on", "fallback": "off"}],
  "actions": []
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	if got := pick(t, doc, "rules", 0, "conditions", 0, "start", "learned"); got != "device/ha/dev1/usual_off" {
		t.Errorf("learned = %v, want device/ha/dev1/usual_off", got)
	}
	if pick(t, doc, "rules", 0, "enabled") != true {
		t.Errorf("mapped learned rule must stay enabled")
	}
	if pick(t, doc, "rules", 1, "enabled") != false {
		t.Errorf("unmapped learned rule must be disabled")
	}
	if len(rep.DisabledRules) != 1 || rep.DisabledRules[0].ID != "r2" {
		t.Errorf("disabled = %+v, want r2", rep.DisabledRules)
	}
}

func TestRuleWithoutMQTTUntouched(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Bilanz", "enabled": true, "keep": "x",
  "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500, "hysteresis": 100}],
  "actions": [{"type": "notification", "severity": "info", "title": "Hinweis", "message": "Bilanz"}]
}]}`
	out, rep, err := RewriteFile("devices/automation_rules.json", []byte(in), ruleMapping(t))
	if err != nil {
		t.Fatalf("RewriteFile: %v", err)
	}
	if string(out) != in {
		t.Errorf("file without mqtt references changed:\n%s", out)
	}
	if len(rep.Lines) != 0 || len(rep.DisabledRules) != 0 {
		t.Errorf("report not empty: %+v", rep)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(in), &doc); err != nil {
		t.Fatal(err)
	}
	var r Report = newReport()
	if rewriteRules(doc, ruleMapping(t), &r) {
		t.Errorf("rewriteRules reported a change for a rule without mqtt references")
	}
	if strings.Contains(string(out), "ha/") {
		t.Errorf("unexpected rewrite")
	}
}

func TestRuleDropsJSONKeysOnRewrittenTopics(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Json", "enabled": true,
  "conditions": [{"type": "topic_value", "topic": "mqtt/tele/wp/power", "json_key": "apower", "comparison": "above", "value": 5}],
  "actions": [{"type": "publish", "source_topic": "mqtt/tele/wp/power", "source_json_key": "apower", "topic": "mqtt/cmnd/wp/POWER", "payload_source": "constant", "payload": "ON"}]
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	rule := pick(t, doc, "rules", 0)
	if got := pick(t, rule, "conditions", 0, "topic"); got != "ha/sensor.wp_leistung" {
		t.Fatalf("condition topic = %v, want ha/sensor.wp_leistung", got)
	}
	if _, ok := pick(t, rule, "conditions", 0).(map[string]any)["json_key"]; ok {
		t.Errorf("json_key must be removed when the topic is rewritten")
	}
	if got := pick(t, rule, "actions", 0, "source_topic"); got != "ha/sensor.wp_leistung" {
		t.Fatalf("source_topic = %v, want ha/sensor.wp_leistung", got)
	}
	if _, ok := pick(t, rule, "actions", 0).(map[string]any)["source_json_key"]; ok {
		t.Errorf("source_json_key must be removed when the source_topic is rewritten")
	}
	if pick(t, rule, "enabled") != true {
		t.Errorf("rule must stay enabled")
	}
	if len(rep.DisabledRules) != 0 {
		t.Errorf("disabled = %+v, want none", rep.DisabledRules)
	}
}

func TestRuleBinarySensorValues(t *testing.T) {
	in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Tuer", "enabled": true,
  "conditions": [
    {"type": "entity_value", "entity_id": "mqtt/wp_door", "comparison": "equals", "value": "ON"},
    {"type": "entity_value", "entity_id": "mqtt/wp_door", "comparison": "equals", "value": "OFF"}
  ],
  "actions": []
}]}`
	doc, rep, _ := rewriteRulesDoc(t, in)
	rule := pick(t, doc, "rules", 0)
	if got := pick(t, rule, "conditions", 0, "value"); got != "on" {
		t.Errorf("binary_sensor ON = %v, want on", got)
	}
	if got := pick(t, rule, "conditions", 1, "value"); got != "off" {
		t.Errorf("binary_sensor OFF = %v, want off", got)
	}
	if pick(t, rule, "enabled") != true {
		t.Errorf("rule must stay enabled")
	}
	if lines := ruleLines(rep); len(lines) != 1 || !lines[0].OK {
		t.Errorf("lines = %+v, want one OK line", lines)
	}
}

// regulatorScenario builds a scenario that regulates the number entity
// mqtt/wp_limit with the given output entity and fallback.
func regulatorScenario(outEntity, outTopic, fallback string) string {
	fb := ""
	if fallback != "" {
		fb = `, "fallback": {"payload": "` + fallback + `"}`
	}
	in := `{"version": 1, "settings": {}, "rules": [], "scenarios": [{
  "id": "s1", "name": "Regler", "enabled": true,
  "when": {"conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}]},
  "while": {"mode": "regulate", "regulator": {
    "output": {"topic": "OUTTOPIC", "entity_id": "OUTENT", "min": 50, "max": 800},
    "direction": "consumer",
    "base": {"source": "balance"}FB
  }}
}]}`
	in = strings.Replace(in, "OUTTOPIC", outTopic, 1)
	in = strings.Replace(in, "OUTENT", outEntity, 1)
	return strings.Replace(in, "FB", fb, 1)
}

func TestRegulatorOutputMustBeNumber(t *testing.T) {
	doc, rep, _ := rewriteRulesDoc(t, regulatorScenario("mqtt/shelly_wp_switch", "mqtt/cmnd/wp/POWER", ""))
	if pick(t, doc, "scenarios", 0, "enabled") != false {
		t.Errorf("regulator on a switch must disable the scenario")
	}
	lines := ruleLines(rep)
	if len(lines) != 1 || lines[0].OK || lines[0].Reason != ReasonPayload {
		t.Errorf("lines = %+v, want one line with reason %s", lines, ReasonPayload)
	}

	doc, rep, _ = rewriteRulesDoc(t, regulatorScenario("mqtt/wp_limit", "mqtt/cmnd/limit", ""))
	if pick(t, doc, "scenarios", 0, "enabled") != true {
		t.Errorf("regulator on a number must stay enabled")
	}
	if lines := ruleLines(rep); len(lines) != 1 || !lines[0].OK {
		t.Errorf("lines = %+v, want one OK line", lines)
	}
}

func TestRegulatorFallbackPayloadChecked(t *testing.T) {
	cases := []struct {
		payload string
		ok      bool
	}{
		{"12.5", true},
		{"abc", false},
		{"NaN", false},
		{"Inf", false},
	}
	for _, c := range cases {
		doc, _, _ := rewriteRulesDoc(t, regulatorScenario("mqtt/wp_limit", "mqtt/cmnd/limit", c.payload))
		got := pick(t, doc, "scenarios", 0, "enabled") == true
		if got != c.ok {
			t.Errorf("fallback %q: enabled = %v, want %v", c.payload, got, c.ok)
		}
	}
}

func TestNumberPayloadRejectsNonFinite(t *testing.T) {
	for _, p := range []string{"NaN", "nan", "Inf", "-Inf", "+Inf", "infinity"} {
		in := `{"version": 1, "settings": {}, "rules": [{
  "id": "r1", "name": "Grenze", "enabled": true,
  "conditions": [],
  "actions": [{"type": "publish", "topic": "mqtt/cmnd/limit", "payload_source": "constant", "payload": "` + p + `"}]
}]}`
		doc, _, _ := rewriteRulesDoc(t, in)
		if pick(t, doc, "rules", 0, "enabled") != false {
			t.Errorf("payload %q must disable the rule", p)
		}
	}
}
