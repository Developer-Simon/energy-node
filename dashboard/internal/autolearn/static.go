package autolearn

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var severityRank = map[string]int{"bad": 0, "warn": 1, "info": 2}

// EntityTopics are the state and command topic a registry entity has now.
type EntityTopics struct{ State, Command string }

// StaticFindings checks the rule document without any history: regulator
// conflicts, contradicting and duplicate rules, conditions that can never be
// true, references to unknown entities and Home Assistant entities that were
// renamed. Only enabled rules and scenarios are checked. entityExists and
// entityTopics may be nil, which skips the orphan and the renamed check. The
// findings are sorted by severity, then by ID.
func StaticFindings(doc Doc, entityExists func(entityID string) bool, entityTopics func(uniqueID string) (EntityTopics, bool)) []Finding {
	var findings []Finding
	var enabled []Rule
	for _, rule := range doc.Rules {
		if !rule.Enabled {
			continue
		}
		enabled = append(enabled, rule)
		findings = append(findings, regulatorConflicts(rule, doc.Scenarios)...)
		findings = append(findings, unsatisfiable(rule)...)
		findings = append(findings, orphans(rule, entityExists)...)
		findings = append(findings, renamed(rule, entityTopics)...)
	}
	findings = append(findings, pairFindings(enabled)...)
	sort.SliceStable(findings, func(i, j int) bool {
		ri, rj := severityRank[findings[i].Severity], severityRank[findings[j].Severity]
		if ri != rj {
			return ri < rj
		}
		return findings[i].ID < findings[j].ID
	})
	return findings
}

func regulatorConflicts(rule Rule, scenarios []Scenario) []Finding {
	var out []Finding
	for _, scenario := range scenarios {
		if !scenario.Enabled || scenario.RegulatorTopic == "" {
			continue
		}
		for _, action := range rule.Actions {
			if action.Type != "publish" || action.Topic != scenario.RegulatorTopic {
				continue
			}
			out = append(out, Finding{
				ID:         FindingID("regulator_conflict", rule.ID) + ":" + scenario.ID,
				Kind:       "regulator_conflict",
				Group:      "check",
				RuleIDs:    []string{rule.ID},
				Severity:   "bad",
				Confidence: "high",
				Summary: Text{Code: "check.regulator_conflict", Params: map[string]any{
					"rule": rule.Name, "other": scenario.Name, "topic": action.Topic}},
				Evidence: Evidence{Shape: "links", Target: action.Topic,
					IstNames: []string{rule.Name, scenario.Name}, SollNames: []string{scenario.Name}},
				Apply: []Fix{{Code: "open_rule", RuleID: rule.ID}},
			})
			break
		}
	}
	return out
}

// unsatisfiable reports a rule with "above X" and "below Y" on the same value
// where X >= Y, since no value can satisfy both. It reports the first such pair.
func unsatisfiable(rule Rule) []Finding {
	for _, above := range rule.Conditions {
		if above.Comparison != "above" {
			continue
		}
		key := above.ValueKey()
		x, ok := conditionNumber(above)
		if key == "" || !ok {
			continue
		}
		for _, below := range rule.Conditions {
			if below.Comparison != "below" || below.ValueKey() != key {
				continue
			}
			y, ok := conditionNumber(below)
			if !ok || x < y {
				continue
			}
			ist := x
			return []Finding{{
				ID:         FindingID("unsatisfiable", rule.ID),
				Kind:       "unsatisfiable",
				Group:      "check",
				RuleIDs:    []string{rule.ID},
				Severity:   "bad",
				Confidence: "high",
				Summary: Text{Code: "check.unsatisfiable", Params: map[string]any{
					"rule": rule.Name}},
				Evidence: Evidence{Shape: "scale", IstValue: &ist, Seen: [2]float64{y, x}},
				Apply:    []Fix{{Code: "open_rule", RuleID: rule.ID}},
			}}
		}
	}
	return nil
}

// conditionNumber returns the number a condition compares against. Threshold
// belongs to balance_threshold, Value to topic_value and entity_value. A field
// that holds a learned value has no fixed number, so it reports false.
func conditionNumber(c Condition) (float64, bool) {
	switch c.Type {
	case "balance_threshold":
		if _, learned := c.Learned["threshold"]; learned {
			return 0, false
		}
		return c.Threshold, true
	case "topic_value", "entity_value":
		if _, learned := c.Learned["value"]; learned {
			return 0, false
		}
		if c.Value != nil {
			return *c.Value, true
		}
	}
	return 0, false
}

// hasLearned reports whether a condition of the rule reads a learned value.
func hasLearned(rule Rule) bool {
	for _, c := range rule.Conditions {
		if c.Type == "learned_state" || len(c.Learned) > 0 {
			return true
		}
	}
	return false
}

// haEntity returns the entity_id of a Home Assistant state topic ha/<x>, where
// <x> has no further slash.
func haEntity(topic string) (string, bool) {
	rest, ok := strings.CutPrefix(topic, "ha/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

// haCommandEntity returns the entity_id of a Home Assistant command topic
// ha/<x>/set, where <x> has no further slash.
func haCommandEntity(topic string) (string, bool) {
	rest, ok := strings.CutSuffix(topic, "/set")
	if !ok {
		return "", false
	}
	return haEntity(rest)
}

// renamed reports the Home Assistant entities of a rule whose topics in the
// registry differ from the topics the rule uses, which happens when Home
// Assistant renames an entity. It reports one finding per registry ID. Other
// prefixes are never checked, and an entity without a usable state topic is
// skipped.
func renamed(rule Rule, entityTopics func(uniqueID string) (EntityTopics, bool)) []Finding {
	if entityTopics == nil {
		return nil
	}
	var ids []string
	seen := map[string]bool{}
	note := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, c := range rule.Conditions {
		note(c.EntityID)
	}
	for _, a := range rule.Actions {
		note(a.EntityID)
	}
	var out []Finding
	for _, id := range ids {
		topics, ok := entityTopics(id)
		if !ok {
			continue
		}
		newName, ok := haEntity(topics.State)
		if !ok {
			continue
		}
		_, commandable := haCommandEntity(topics.Command)
		var ops []Op
		oldName := ""
		mark := func(old string) {
			if oldName == "" {
				oldName = old
			}
		}
		for i, c := range rule.Conditions {
			if c.EntityID != id {
				continue
			}
			if old, ok := haEntity(c.Topic); ok && c.Topic != topics.State {
				mark(old)
				ops = append(ops, Op{Path: []any{"conditions", i, "topic"}, Value: topics.State})
			}
		}
		for j, a := range rule.Actions {
			if a.EntityID != id {
				continue
			}
			old, isCommand := haCommandEntity(a.Topic)
			if !isCommand {
				continue
			}
			if commandable && a.Topic != topics.Command {
				mark(old)
				ops = append(ops, Op{Path: []any{"actions", j, "topic"}, Value: topics.Command})
			}
			if src, ok := haEntity(a.SourceTopic); ok && a.SourceTopic != topics.State {
				mark(src)
				ops = append(ops, Op{Path: []any{"actions", j, "source_topic"}, Value: topics.State})
			}
		}
		if len(ops) == 0 {
			continue
		}
		out = append(out, Finding{
			ID:         FindingID("renamed", rule.ID) + ":" + id,
			Kind:       "renamed",
			Group:      "check",
			RuleIDs:    []string{rule.ID},
			Severity:   "warn",
			Confidence: "high",
			Summary: Text{Code: "check.renamed", Params: map[string]any{
				"rule": rule.Name, "old": oldName, "new": newName}},
			Evidence: Evidence{Shape: "links", Target: id},
			Apply: []Fix{
				{Code: "rename_entity", RuleID: rule.ID, Ops: ops},
				{Code: "open_rule", RuleID: rule.ID},
			},
		})
	}
	return out
}

func orphans(rule Rule, entityExists func(entityID string) bool) []Finding {
	if entityExists == nil {
		return nil
	}
	var out []Finding
	seen := map[string]bool{}
	check := func(entityID string) {
		if entityID == "" || seen[entityID] || entityExists(entityID) {
			return
		}
		seen[entityID] = true
		out = append(out, Finding{
			ID:         FindingID("orphan", rule.ID) + ":" + entityID,
			Kind:       "orphan",
			Group:      "check",
			RuleIDs:    []string{rule.ID},
			Severity:   "warn",
			Confidence: "high",
			Summary: Text{Code: "check.orphan", Params: map[string]any{
				"rule": rule.Name, "entity": entityID}},
			Evidence: Evidence{Shape: "links", Target: entityID, Missing: true,
				SollNames: []string{rule.Name}},
			Apply: []Fix{{Code: "open_rule", RuleID: rule.ID}},
		})
	}
	for _, c := range rule.Conditions {
		check(c.EntityID)
	}
	for _, a := range rule.Actions {
		check(a.EntityID)
	}
	return out
}

// pairFindings compares every pair of enabled rules in document order. Same
// conditions and same actions is a duplicate, same conditions with a shared
// publish topic and another payload is a contradiction. Different conditions
// with such a publish topic are a warning when their ranges meet, since both
// rules can then fire at the same time. Rules with a learned value are left
// out, since only fixed values are compared.
func pairFindings(rules []Rule) []Finding {
	var out []Finding
	for i := range rules {
		for j := i + 1; j < len(rules); j++ {
			a, b := rules[i], rules[j]
			if hasLearned(a) || hasLearned(b) {
				continue
			}
			if conditionsKey(a) != conditionsKey(b) {
				if topic, ok := conflictingPublishTopic(a, b); ok && rangesMeet(a, b) {
					out = append(out, contradictionFinding(a, b, topic, "warn"))
				}
				continue
			}
			if actionsKey(a) == actionsKey(b) {
				out = append(out, duplicateFinding(a, b))
				continue
			}
			if topic, ok := conflictingPublishTopic(a, b); ok {
				out = append(out, contradictionFinding(a, b, topic, "bad"))
			}
		}
	}
	return out
}

func duplicateFinding(first, second Rule) Finding {
	return Finding{
		ID:         FindingID("duplicate", first.ID, second.ID),
		Kind:       "duplicate",
		Group:      "check",
		RuleIDs:    []string{first.ID, second.ID},
		Severity:   "info",
		Confidence: "high",
		Summary: Text{Code: "check.duplicate", Params: map[string]any{
			"rule": second.Name, "other": first.Name}},
		Evidence: Evidence{Shape: "links", IstNames: []string{second.Name},
			SollNames: []string{first.Name}},
		Apply: []Fix{{Code: "disable_duplicate", RuleID: second.ID,
			Ops: []Op{{Path: []any{"enabled"}, Value: false}}}},
	}
}

// contradictionFinding reports two rules that send different payloads to one
// topic. A "warn" severity is a range overlap, where the conditions differ, and
// uses its own text, since the plain check text speaks of the same conditions.
func contradictionFinding(a, b Rule, topic, severity string) Finding {
	code := "check.contradiction"
	if severity == "warn" {
		code = "check.contradiction_range"
	}
	return Finding{
		ID:         FindingID("contradiction", a.ID, b.ID),
		Kind:       "contradiction",
		Group:      "check",
		RuleIDs:    []string{a.ID, b.ID},
		Severity:   severity,
		Confidence: "high",
		Summary: Text{Code: code, Params: map[string]any{
			"rule": a.Name, "other": b.Name, "topic": topic}},
		Evidence: Evidence{Shape: "links", IstNames: []string{a.Name, b.Name}},
		Apply: []Fix{
			{Code: "open_rule", RuleID: a.ID},
			{Code: "open_rule", RuleID: b.ID},
		},
	}
}

// conditionsKey is the canonical form of the conditions of a rule, without
// hold_seconds, so that the order of the conditions does not matter.
func conditionsKey(rule Rule) string {
	keys := make([]string, 0, len(rule.Conditions))
	for _, c := range rule.Conditions {
		keys = append(keys, canonicalCondition(c.Raw))
	}
	return sortedKey(keys)
}

func canonicalCondition(raw json.RawMessage) string {
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return string(raw)
	}
	delete(fields, "hold_seconds")
	out, err := json.Marshal(fields)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

func actionsKey(rule Rule) string {
	keys := make([]string, 0, len(rule.Actions))
	for _, a := range rule.Actions {
		keys = append(keys, fmt.Sprintf("%q|%q|%q|%q|%q",
			a.Type, a.Topic, a.PayloadSource, a.Payload, a.EntityID))
	}
	return sortedKey(keys)
}

func sortedKey(keys []string) string {
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}

func conflictingPublishTopic(a, b Rule) (string, bool) {
	for _, pa := range a.Actions {
		if pa.Type != "publish" || pa.Topic == "" {
			continue
		}
		for _, pb := range b.Actions {
			if pb.Type == "publish" && pb.Topic == pa.Topic && pb.Payload != pa.Payload {
				return pa.Topic, true
			}
		}
	}
	return "", false
}
