package haswitch

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
)

// Bereiche der Vorschau. energy.json gehoert zu mehreren Bereichen, die
// Zuordnung je Schluessel steht in RewriteFile und energy.
const (
	areaRoles     = "roles"
	areaMap       = "map_layout"
	areaChains    = "chains"
	areaRules     = "rules"
	areaFavorites = "favorites"
	areaHistory   = "history"
)

// Arten eines Verweises, nach dem Treffer in Mapping.
const (
	kindEntity  = "entity"
	kindDevice  = "device"
	kindAddress = "address"
)

const energyFile = "data/energy.json"

// learnedPrefix starts a learned value reference, "device/<deviceID>/<name>".
const learnedPrefix = "device/" + mqttclient.SourcePrefix

// AreaCount counts the references of one preview area.
type AreaCount struct {
	OK    int `json:"ok"`
	Total int `json:"total"`
}

// Line is one row of the preview. Old and New are display texts.
type Line struct {
	Area   string `json:"area"`
	Old    string `json:"old"`
	New    string `json:"new,omitempty"`
	OK     bool   `json:"ok"`
	Reason string `json:"reason,omitempty"`
	RuleID string `json:"rule_id,omitempty"`
}

// RuleRef names an automation rule or scenario that was switched off.
type RuleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Report summarises what the rewrite of one or more files did.
type Report struct {
	Areas         map[string]*AreaCount `json:"areas"`
	Lines         []Line                `json:"lines"`
	DisabledRules []RuleRef             `json:"disabled_rules"`
}

func newReport() Report {
	return Report{
		Areas:         map[string]*AreaCount{},
		Lines:         []Line{},
		DisabledRules: []RuleRef{},
	}
}

// areaCount returns the counter of an area and creates it when needed.
func (r *Report) areaCount(name string) *AreaCount {
	if r.Areas == nil {
		r.Areas = map[string]*AreaCount{}
	}
	a := r.Areas[name]
	if a == nil {
		a = &AreaCount{}
		r.Areas[name] = a
	}
	return a
}

// Merge adds the counts, lines and disabled rules of o to r.
func (r *Report) Merge(o Report) {
	for name, c := range o.Areas {
		a := r.areaCount(name)
		a.OK += c.OK
		a.Total += c.Total
	}
	r.Lines = append(r.Lines, o.Lines...)
	r.DisabledRules = append(r.DisabledRules, o.DisabledRules...)
}

// areaOf returns the preview area of an archive file. Empty means the file
// is not rewritten.
func areaOf(name string) string {
	switch name {
	case energyFile, "data/layout.json", "data/device-map.json":
		return areaMap
	case "data/device-prefs.json":
		return areaFavorites
	case "devices/automation_rules.json":
		return areaRules
	case "data/settings.json", "data/automation_history.json", "data/learnrec/state.json":
		return areaHistory
	}
	for _, prefix := range []string{"data/energystats/", "data/autolearn/"} {
		if strings.HasPrefix(name, prefix) {
			return areaHistory
		}
	}
	return ""
}

// RewriteFile rewrites the MQTT references of one archive file to the Home
// Assistant references of m. Files that are not listed come back unchanged
// without lines. A file without any replacement returns the input bytes.
func RewriteFile(name string, data []byte, m Mapping) ([]byte, Report, error) {
	if areaOf(name) == "" {
		return data, newReport(), nil
	}
	switch {
	case strings.HasSuffix(name, ".json.gz"):
		return rewriteGzipFile(name, data, m)
	case strings.HasSuffix(name, ".json"):
		return rewriteJSONFile(name, data, m)
	}
	return data, newReport(), nil
}

// rewriteGzipFile rewrites a gzip-compressed JSON file, such as the day
// profiles of autolearn. The input bytes come back when nothing was replaced.
func rewriteGzipFile(name string, data []byte, m Mapping) ([]byte, Report, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return data, newReport(), fmt.Errorf("%s: %w", name, err)
	}
	defer zr.Close()
	plain, err := io.ReadAll(zr)
	if err != nil {
		return data, newReport(), fmt.Errorf("%s: %w", name, err)
	}
	out, rep, err := rewriteJSONFile(name, plain, m)
	if err != nil {
		return data, rep, err
	}
	if bytes.Equal(out, plain) {
		return data, rep, nil
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(out); err != nil {
		return data, rep, fmt.Errorf("%s: %w", name, err)
	}
	if err := zw.Close(); err != nil {
		return data, rep, fmt.Errorf("%s: %w", name, err)
	}
	return buf.Bytes(), rep, nil
}

// rewriteJSONFile rewrites a plain JSON file of a listed area.
func rewriteJSONFile(name string, data []byte, m Mapping) ([]byte, Report, error) {
	rep := newReport()
	area := areaOf(name)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return data, rep, fmt.Errorf("%s: %w", name, err)
	}

	rw := &rewriter{m: m, rep: &rep}
	var changed bool
	switch {
	case area == areaRules:
		changed = rewriteRules(doc, m, &rep)
	case name == energyFile:
		doc = rw.energy(doc)
		changed = rw.changed
	default:
		rw.area, rw.lines = area, area != areaHistory
		doc = rw.walk(doc)
		changed = rw.changed
	}
	if !changed {
		return data, rep, nil
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return data, rep, fmt.Errorf("%s: %w", name, err)
	}
	out := buf.Bytes()
	if !bytes.HasSuffix(data, []byte("\n")) {
		out = bytes.TrimSuffix(out, []byte("\n"))
	}
	return out, rep, nil
}

// rewriter carries the state of one file. area and lines are set before each
// walk, changed records whether something was replaced.
type rewriter struct {
	m       Mapping
	rep     *Report
	area    string
	lines   bool
	changed bool
}

// energy rewrites energy.json. Assignments and chains have their own rules,
// the rest (groups, hidden, ...) counts as map layout.
func (rw *rewriter) energy(doc any) any {
	top, ok := doc.(map[string]any)
	if !ok {
		return doc
	}
	out := make(map[string]any, len(top))
	for _, k := range sortedKeys(top) {
		v := top[k]
		switch k {
		case "assignments":
			v = rw.assignments(v)
		case "chains":
			v = rw.chains(v)
		default:
			rw.area, rw.lines = areaMap, true
			v = rw.walk(v)
		}
		out[k] = v
	}
	return out
}

// assignments frees the roles of entities that do not map. A key that maps
// is renamed, one that does not is removed.
func (rw *rewriter) assignments(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := make(map[string]any, len(m))
	for _, k := range sortedKeys(m) {
		if !isMQTT(k) {
			out[k] = m[k]
			continue
		}
		rw.changed = true
		t, reason := rw.m.Entity(k)
		rw.rep.count(areaRoles, reason == "")
		line := Line{Area: areaRoles, Old: rw.m.oldText(k, kindEntity), OK: reason == "", Reason: reason}
		if reason == "" {
			out[hasource.Prefix+t.RegistryID] = m[k]
			line.New = rw.m.newText(k, kindEntity)
		}
		rw.rep.Lines = append(rw.rep.Lines, line)
	}
	return out
}

// chains rewrites the points of every chain with an MQTT point. A chain is OK
// when all its points map.
func (rw *rewriter) chains(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for _, id := range sortedKeys(m) {
		chain, ok := m[id].(map[string]any)
		if !ok {
			continue
		}
		points, _ := chain["points"].([]any)
		hasMQTT, allOK := false, true
		reason := ""
		newPoints := make([]any, len(points))
		for i, p := range points {
			s, isStr := p.(string)
			if !isStr || !isMQTT(s) {
				newPoints[i] = p
				continue
			}
			hasMQTT = true
			res := rw.m.lookup(s)
			if res.ok {
				newPoints[i] = res.id
				rw.changed = true
				continue
			}
			newPoints[i] = p
			allOK = false
			if reason == "" {
				reason = res.reason
			}
		}
		rw.tolerances(chain)
		if !hasMQTT {
			continue
		}
		chain["points"] = newPoints
		rw.changed = true
		label, _ := chain["label"].(string)
		if label == "" {
			label = id
		}
		rw.rep.count(areaChains, allOK)
		rw.rep.Lines = append(rw.rep.Lines, Line{Area: areaChains, Old: label, OK: allOK, Reason: reason})
	}
	return m
}

// tolerances maps the entities a and b of a chain's tolerances like the
// points. Neither lines nor counts are written for them.
func (rw *rewriter) tolerances(chain map[string]any) {
	list, _ := chain["tolerances"].([]any)
	for _, t := range list {
		tol, ok := t.(map[string]any)
		if !ok {
			continue
		}
		for _, field := range []string{"a", "b"} {
			s, isStr := tol[field].(string)
			if !isStr || !isMQTT(s) {
				continue
			}
			if res := rw.m.lookup(s); res.ok {
				tol[field] = res.id
				rw.changed = true
			}
		}
	}
}

// walk replaces every MQTT string and key below v.
func (rw *rewriter) walk(v any) any {
	switch t := v.(type) {
	case string:
		if isMQTT(t) {
			return rw.ref(t)
		}
		if strings.HasPrefix(t, learnedPrefix) {
			return rw.learned(t)
		}
		return t
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = rw.walk(x)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for _, k := range sortedKeys(t) {
			nk := k
			if isMQTT(k) {
				nk = rw.ref(k)
			} else if strings.HasPrefix(k, learnedPrefix) {
				nk = rw.learned(k)
			}
			out[nk] = rw.walk(t[k])
		}
		return out
	}
	return v
}

// ref resolves one MQTT reference, counts it and writes a line when the
// current area lists lines. It returns the value to write.
func (rw *rewriter) ref(s string) string {
	res := rw.m.lookup(s)
	rw.rep.count(rw.area, res.ok)
	if rw.lines {
		line := Line{Area: rw.area, Old: rw.m.oldText(s, res.kind), OK: res.ok, Reason: res.reason}
		if res.ok {
			line.New = rw.m.newText(s, res.kind)
		}
		rw.rep.Lines = append(rw.rep.Lines, line)
	}
	if res.ok {
		rw.changed = true
		return res.id
	}
	return s
}

// learned rewrites a learned value reference "device/mqtt/<dev>/<name>" to
// "device/ha/<id>/<name>". It is counted in the current area and has no line.
func (rw *rewriter) learned(s string) string {
	id, ok := rw.m.embedded(s)
	rw.rep.count(rw.area, ok)
	if ok {
		rw.changed = true
		return id
	}
	return s
}

// embedded maps a learned value reference "device/mqtt/<dev>/<name>" to
// "device/ha/<id>/<name>". The device ID is everything between "device/" and
// the last "/". Anything else, or an unmapped device, returns false.
func (m Mapping) embedded(s string) (string, bool) {
	rest, ok := strings.CutPrefix(s, "device/")
	if !ok || !isMQTT(rest) {
		return s, false
	}
	idx := strings.LastIndex(rest, "/")
	if idx <= 0 {
		return s, false
	}
	id, reason := m.Device(rest[:idx])
	if reason != "" {
		return s, false
	}
	return "device/" + id + rest[idx:], true
}

func (r *Report) count(area string, ok bool) {
	a := r.areaCount(area)
	a.Total++
	if ok {
		a.OK++
	}
}

// resolved is the outcome of looking one MQTT string up.
type resolved struct {
	id, reason, kind string
	ok               bool
}

// resolve looks s up as entity, then as device, then as address. The first
// lookup that knows s decides. An unknown string counts as not_in_ha.
func (m Mapping) lookup(s string) resolved {
	if _, ok := m.entities[s]; ok {
		t, reason := m.Entity(s)
		if reason != "" {
			return resolved{reason: reason, kind: kindEntity}
		}
		return resolved{id: hasource.Prefix + t.RegistryID, kind: kindEntity, ok: true}
	}
	if _, ok := m.devices[s]; ok {
		id, reason := m.Device(s)
		return resolved{id: id, reason: reason, kind: kindDevice, ok: reason == ""}
	}
	if len(m.topics[s]) > 0 {
		id, reason := m.Address(s, "")
		return resolved{id: id, reason: reason, kind: kindAddress, ok: reason == ""}
	}
	return resolved{reason: ReasonNotInHA}
}

// oldText is the display of an old reference: "Gerät · Name" for entities,
// the device name for devices, the address without mqtt/ otherwise.
func (m Mapping) oldText(s, kind string) string {
	switch kind {
	case kindEntity:
		if old, ok := m.Old(s); ok {
			name := old.Name
			if name == "" {
				name = strip(s)
			}
			return label(old.DeviceName, name)
		}
	case kindDevice:
		if name := m.deviceLabel(s, false); name != "" {
			return name
		}
	}
	return strip(s)
}

// newText is the display of a mapped reference: "Gerät · Name (entity_id)".
func (m Mapping) newText(s, kind string) string {
	switch kind {
	case kindEntity:
		t, _ := m.Entity(s)
		name := t.Name
		if t.EntityID != "" {
			name += " (" + t.EntityID + ")"
		}
		return label(t.DeviceName, name)
	case kindDevice:
		if name := m.deviceLabel(s, true); name != "" {
			return name
		}
	}
	id, _ := m.Address(s, "")
	return strings.TrimPrefix(id, hasource.Prefix)
}

// deviceLabel returns the name of an old device, or of its Home Assistant
// device when newSide is set. The entity with the smallest unique ID decides.
func (m Mapping) deviceLabel(s string, newSide bool) string {
	best, name := "", ""
	for uid, e := range m.entities {
		if e.old.DeviceID != s {
			continue
		}
		candidate := e.old.DeviceName
		if newSide {
			if e.reason != "" {
				continue
			}
			candidate = e.target.DeviceName
		}
		if candidate == "" {
			continue
		}
		if best == "" || uid < best {
			best, name = uid, candidate
		}
	}
	return name
}

func label(device, name string) string {
	if device == "" {
		return name
	}
	return device + " · " + name
}

func strip(s string) string {
	return strings.TrimPrefix(s, mqttclient.SourcePrefix)
}

func isMQTT(s string) bool {
	return strings.HasPrefix(s, mqttclient.SourcePrefix)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
