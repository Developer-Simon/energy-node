package haswitch

import (
	"math"
	"strconv"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

// ReasonPayload marks a switch value that cannot be translated.
const ReasonPayload = "payload"

// ruleRewrite collects the outcome of one rule or scenario. refs counts the
// MQTT references, reason is the first failing one, changed records a
// replacement.
type ruleRewrite struct {
	m       Mapping
	refs    int
	reason  string
	changed bool
}

// rewriteRules rewrites the automation rules and scenarios of
// devices/automation_rules.json in doc and reports whether doc changed.
func rewriteRules(doc any, m Mapping, r *Report) bool {
	top, ok := doc.(map[string]any)
	if !ok {
		return false
	}
	changed := false
	for _, x := range ruleList(top["rules"]) {
		if item, ok := x.(map[string]any); ok && rewriteRule(item, m, r) {
			changed = true
		}
	}
	for _, x := range ruleList(top["scenarios"]) {
		if item, ok := x.(map[string]any); ok && rewriteScenario(item, m, r) {
			changed = true
		}
	}
	return changed
}

// rewriteRule rewrites the conditions and actions of one rule.
func rewriteRule(item map[string]any, m Mapping, r *Report) bool {
	rr := &ruleRewrite{m: m}
	rr.conditions(item["conditions"])
	rr.actions(item["actions"])
	return rr.finish(item, r)
}

// rewriteScenario rewrites all phases of one scenario in document order.
func rewriteScenario(item map[string]any, m Mapping, r *Report) bool {
	rr := &ruleRewrite{m: m}
	rr.conditions(ruleMap(item, "when")["conditions"])
	rr.conditions(ruleMap(item, "until")["conditions"])
	rr.actions(ruleMap(item, "on_start")["actions"])
	while := ruleMap(item, "while")
	rr.actions(while["actions"])
	if reg := ruleMap(while, "regulator"); len(reg) > 0 {
		rr.regulator(reg)
	}
	rr.actions(ruleMap(item, "on_end")["actions"])
	return rr.finish(item, r)
}

// finish writes the line and the count of one rule or scenario. Without MQTT
// references it writes nothing. An unmappable item is switched off unless it
// was off before.
func (rr *ruleRewrite) finish(item map[string]any, r *Report) bool {
	if rr.refs == 0 {
		return false
	}
	id, _ := item["id"].(string)
	name, _ := item["name"].(string)
	label := name
	if label == "" {
		label = id
	}
	ok := rr.reason == ""
	r.count(areaRules, ok)
	r.Lines = append(r.Lines, Line{Area: areaRules, Old: label, OK: ok, Reason: rr.reason, RuleID: id})
	changed := rr.changed
	if !ok {
		if enabled, _ := item["enabled"].(bool); enabled {
			item["enabled"] = false
			changed = true
			r.DisabledRules = append(r.DisabledRules, RuleRef{ID: id, Name: label})
		}
	}
	return changed
}

func (rr *ruleRewrite) fail(reason string) {
	if rr.reason == "" {
		rr.reason = reason
	}
}

func (rr *ruleRewrite) conditions(v any) {
	for _, x := range ruleList(v) {
		if c, ok := x.(map[string]any); ok {
			rr.condition(c)
		}
	}
}

func (rr *ruleRewrite) actions(v any) {
	for _, x := range ruleList(v) {
		if a, ok := x.(map[string]any); ok {
			rr.action(a)
		}
	}
}

// condition resolves entity_id first, then the topic with that entity as help.
// The state values of switches and lights are translated afterwards.
func (rr *ruleRewrite) condition(c map[string]any) {
	ent := rr.entityField(c)
	uid := ent
	if t := rr.topicField(c, "topic", ent, "json_key"); uid == "" {
		uid = t
	}
	rr.points(c)
	rr.learnedIn(c)
	rr.switchValues(c, uid, "value", "text")
}

// action resolves the target like a condition. Its payload is translated
// for the old entity behind the target.
func (rr *ruleRewrite) action(a map[string]any) {
	ent := rr.entityField(a)
	uid := ent
	if t := rr.topicField(a, "topic", ent, ""); uid == "" {
		uid = t
	}
	rr.topicField(a, "source_topic", ent, "source_json_key")
	if uid == "" {
		return
	}
	old, ok := rr.m.Old(uid)
	if !ok {
		return
	}
	src, _ := a["payload_source"].(string)
	switch src {
	case "", "constant":
		rr.translateKey(a, "payload", old)
	case "toggle":
		rr.translateKey(a, "payload_on", old)
		rr.translateKey(a, "payload_off", old)
	case "balance", "topic":
		if old.Component != "number" {
			rr.fail(ReasonPayload)
		}
	}
}

func (rr *ruleRewrite) regulator(reg map[string]any) {
	out := ruleMap(reg, "output")
	uid := rr.entityField(out)
	if t := rr.topicField(out, "topic", uid, ""); uid == "" {
		uid = t
	}
	// The output must be a number, its fallback payload is a number too.
	if old, ok := rr.m.Old(uid); ok {
		if old.Component != "number" {
			rr.fail(ReasonPayload)
		}
		if fb := ruleMap(reg, "fallback"); len(fb) > 0 {
			rr.translateKey(fb, "payload", old)
		}
	}
	base := ruleMap(reg, "base")
	rr.topicField(base, "topic", rr.entityField(base), "")
}

// entityField rewrites entity_id when it is an old entity and returns its old
// unique ID, "" when the field holds no MQTT reference.
func (rr *ruleRewrite) entityField(obj map[string]any) string {
	s, ok := obj["entity_id"].(string)
	if !ok || !isMQTT(s) {
		return ""
	}
	rr.refs++
	t, reason := rr.m.Entity(s)
	if reason != "" {
		rr.fail(reason)
	} else {
		obj["entity_id"] = hasource.Prefix + t.RegistryID
		rr.changed = true
	}
	return s
}

// topicField rewrites obj[key] when it is an MQTT address, with the old entity
// help as the decider for a shared topic. A rewritten topic drops dropKey, the
// JSON key of a message that no longer applies. It returns the old entity
// behind the address, "" when there is none.
func (rr *ruleRewrite) topicField(obj map[string]any, key, help, dropKey string) string {
	s, ok := obj[key].(string)
	if !ok || !isMQTT(s) {
		return ""
	}
	rr.refs++
	id, reason := rr.m.Address(s, help)
	if reason != "" {
		rr.fail(reason)
	} else {
		obj[key] = id
		if dropKey != "" {
			delete(obj, dropKey)
		}
		rr.changed = true
	}
	return rr.m.oldFor(s, help)
}

// points rewrites the MQTT points of a chain finding like chain points.
func (rr *ruleRewrite) points(obj map[string]any) {
	list := ruleList(obj["points"])
	for i, x := range list {
		s, ok := x.(string)
		if !ok || !isMQTT(s) {
			continue
		}
		rr.refs++
		res := rr.m.lookup(s)
		if res.ok {
			list[i] = res.id
			rr.changed = true
		} else {
			rr.fail(res.reason)
		}
	}
}

// learnedIn rewrites the learned references of a condition, top level and in
// its nested fields such as threshold or start.
func (rr *ruleRewrite) learnedIn(c map[string]any) {
	rr.learned(c)
	for _, v := range c {
		if sub, ok := v.(map[string]any); ok {
			rr.learned(sub)
		}
	}
}

func (rr *ruleRewrite) learned(obj map[string]any) {
	s, ok := obj["learned"].(string)
	if !ok || !strings.HasPrefix(s, learnedPrefix) {
		return
	}
	rr.refs++
	id, ok := rr.m.embedded(s)
	if !ok {
		rr.fail(learnedReason(rr.m, s))
		return
	}
	obj["learned"] = id
	rr.changed = true
}

// switchValues translates the state values of a switch, light or binary
// sensor entity. Other entities keep their values.
func (rr *ruleRewrite) switchValues(obj map[string]any, uid string, keys ...string) {
	if uid == "" {
		return
	}
	old, ok := rr.m.Old(uid)
	if !ok || (old.Component != "switch" && old.Component != "light" && old.Component != "binary_sensor") {
		return
	}
	for _, k := range keys {
		rr.translateKey(obj, k, old)
	}
}

// translateKey translates the string at obj[key] for the old entity. A value
// that cannot be translated switches the rule off.
func (rr *ruleRewrite) translateKey(obj map[string]any, key string, old OldEntity) {
	s, ok := obj[key].(string)
	if !ok {
		return
	}
	v, good := translatePayload(old, s)
	if !good {
		rr.fail(ReasonPayload)
		return
	}
	if v != s {
		obj[key] = v
		rr.changed = true
	}
}

// translatePayload maps a value of an old entity to the value Home Assistant
// expects. The bool is false when the value cannot be translated.
func translatePayload(old OldEntity, v string) (string, bool) {
	switch old.Component {
	case "switch", "light", "binary_sensor":
		on, off := old.PayloadOn, old.PayloadOff
		if on == "" {
			on = "ON"
		}
		if off == "" {
			off = "OFF"
		}
		if v != "" && v == on {
			return "on", true
		}
		if v != "" && v == off {
			return "off", true
		}
		return v, false
	case "number":
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return v, false
		}
		return v, true
	case "select":
		for _, o := range old.Options {
			if o == v {
				return v, true
			}
		}
		return v, false
	case "button":
		return "PRESS", true
	}
	return v, true
}

// oldFor returns the old entity behind addr: help when it uses addr, else the
// only old entity that uses addr. Empty when there is none or it is shared.
func (m Mapping) oldFor(addr, help string) string {
	if e, ok := m.entities[help]; ok && help != "" {
		if _, uses := suffixOf(e.old, addr); uses {
			return help
		}
	}
	if links := m.topics[addr]; len(links) == 1 {
		return links[0].uid
	}
	return ""
}

// learnedReason explains why a learned reference "device/mqtt/<dev>/<name>"
// does not map.
func learnedReason(m Mapping, s string) string {
	rest := strings.TrimPrefix(s, "device/")
	idx := strings.LastIndex(rest, "/")
	if idx <= 0 {
		return ReasonNotInHA
	}
	if _, reason := m.Device(rest[:idx]); reason != "" {
		return reason
	}
	return ReasonNotInHA
}

func ruleList(v any) []any {
	l, _ := v.([]any)
	return l
}

func ruleMap(obj map[string]any, key string) map[string]any {
	m, _ := obj[key].(map[string]any)
	return m
}
