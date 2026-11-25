package autolearn

import (
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
)

// effectBandSpan is how long the effect of an adopted suggestion stays on the band.
const effectBandSpan = 8 * 7 * 24 * time.Hour

// effectEntry is the measured effect of one rule or scenario that came from a
// learned suggestion. Before holds the baseline measures, Values the numbers
// shown with the suggestion, Result the last computed effect.
type effectEntry struct {
	Rule       string             `json:"rule"`
	Suggestion string             `json:"suggestion"`
	Kind       string             `json:"kind"`
	At         int64              `json:"at"`
	Unit       string             `json:"unit,omitempty"`
	Group      string             `json:"group,omitempty"`
	Device     string             `json:"device,omitempty"`
	Before     []float64          `json:"before,omitempty"`
	Values     map[string]float64 `json:"values,omitempty"`
	Result     EffectResult       `json:"result"`
}

// effectFile is the content of the effect store file.
type effectFile struct {
	Entries []effectEntry `json:"entries"`
}

// EffectStore keeps one entry per rule or scenario with LearnedFrom, keyed by
// its ID. It is safe for concurrent use.
type EffectStore struct {
	mu      sync.Mutex
	path    string
	logf    func(string, ...any)
	entries map[string]effectEntry
}

// LoadEffectStore reads the store from path. A missing file means an empty
// store. A damaged file is logged and starts empty.
func LoadEffectStore(path string, logf func(string, ...any)) *EffectStore {
	if logf == nil {
		logf = log.Printf
	}
	s := &EffectStore{path: path, logf: logf, entries: map[string]effectEntry{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			logf("effect store: read %s: %v", path, err)
		}
		return s
	}
	var f effectFile
	if err := json.Unmarshal(data, &f); err != nil {
		logf("effect store: %s is damaged, starting empty: %v", path, err)
		return s
	}
	for _, e := range f.Entries {
		s.entries[e.Rule] = e
	}
	return s
}

// Save writes the store atomically. Without a path nothing is written.
func (s *EffectStore) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// saveLocked writes the store. The caller holds s.mu.
func (s *EffectStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.Marshal(effectFile{Entries: s.sortedLocked()})
	if err != nil {
		return err
	}
	return energystats.WriteFileAtomic(filepath.Dir(s.path), s.path, data)
}

// Reset drops all entries and removes the file. A missing file is no error.
func (s *EffectStore) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = map[string]effectEntry{}
	if s.path == "" {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Len is the number of entries.
func (s *EffectStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

// NeedsDays tells whether Sync would take a new entry for the doc, so the day
// files of the baseline are needed.
func (s *EffectStore) NeedsDays(doc Doc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, lf := range learnedMarks(doc) {
		e, ok := s.entries[id]
		if !ok || e.At != lf.At || e.Suggestion != lf.Suggestion {
			return true
		}
	}
	return false
}

// Sync brings the entries in line with the doc. Entries of rules or scenarios
// without LearnedFrom are removed. A new entry takes its baseline from the day
// files before the adoption week. An unchanged entry is kept as it was first
// seen. The store is saved when the set changed. added tells whether an entry
// was taken.
func (s *EffectStore) Sync(doc Doc, now time.Time, days []DayFile, shown map[string]Shown, findingsByID map[string]Finding) (added bool) {
	marks := learnedMarks(doc)
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id := range s.entries {
		if _, ok := marks[id]; !ok {
			delete(s.entries, id)
			changed = true
		}
	}
	for id, lf := range marks {
		e, ok := s.entries[id]
		if ok && e.At == lf.At && e.Suggestion == lf.Suggestion {
			continue
		}
		s.entries[id] = newEffectEntry(id, lf, now, days, shown, findingsByID)
		added = true
		changed = true
	}
	if changed {
		if err := s.saveLocked(); err != nil {
			s.logf("effect store: save: %v", err)
		}
	}
	return added
}

// Nightly computes the effect of every entry from the day files and the season
// store, then saves the store. cands is unused for now. The season drift reads it.
func (s *EffectStore) Nightly(now time.Time, days []DayFile, season *SeasonStore, cands []Candidate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	loc := now.Location()
	for id, e := range s.entries {
		at := time.Unix(e.At, 0)
		res := ComputeEffect(at, e.Unit, e.Group, e.Device, e.Before, days, season, loc)
		res.Overridden, res.Fired = OverrideCount(days, id, at)
		e.Result = res
		s.entries[id] = e
	}
	if err := s.saveLocked(); err != nil {
		s.logf("effect store: save: %v", err)
	}
}

// Findings returns one check finding per entry with a computed effect, sorted
// by rule ID.
func (s *EffectStore) Findings(now time.Time) []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Finding{}
	for _, e := range s.sortedLocked() {
		if e.Result.Status == "" {
			continue
		}
		out = append(out, effectFinding(e, FindingID("effect", e.Rule), "check", now.Location()))
	}
	return out
}

// BandEntries returns the feedback findings of the entries with a measured
// effect that is still shown on the band, sorted by rule ID.
func (s *EffectStore) BandEntries(now time.Time) []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Finding{}
	for _, e := range s.sortedLocked() {
		if e.Result.Status != EffectStatusOK {
			continue
		}
		if !now.Before(time.Unix(e.At, 0).Add(effectBandSpan)) {
			continue
		}
		out = append(out, effectFinding(e, "effect:"+e.Rule, "feedback", now.Location()))
	}
	return out
}

// sortedLocked returns the entries sorted by rule ID. The caller holds s.mu.
func (s *EffectStore) sortedLocked() []effectEntry {
	ids := make([]string, 0, len(s.entries))
	for id := range s.entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]effectEntry, 0, len(ids))
	for _, id := range ids {
		out = append(out, s.entries[id])
	}
	return out
}

// learnedMarks lists the rules and scenarios of the doc that came from a
// learned suggestion, by ID.
func learnedMarks(doc Doc) map[string]*LearnedFrom {
	out := map[string]*LearnedFrom{}
	for _, r := range doc.Rules {
		if r.LearnedFrom != nil {
			out[r.ID] = r.LearnedFrom
		}
	}
	for _, sc := range doc.Scenarios {
		if sc.LearnedFrom != nil {
			out[sc.ID] = sc.LearnedFrom
		}
	}
	return out
}

// newEffectEntry takes the measure, the numbers and the baseline of a new entry.
func newEffectEntry(id string, lf *LearnedFrom, now time.Time, days []DayFile, shown map[string]Shown, findingsByID map[string]Finding) effectEntry {
	e := effectEntry{Rule: id, Suggestion: lf.Suggestion, Kind: lf.Kind, At: lf.At}
	if f, ok := findingsByID[lf.Suggestion]; ok {
		if f.Benefit != nil {
			e.Unit = f.Benefit.Unit
		}
		e.Group = f.Group
		e.Device = f.Device
	} else {
		e.Unit, e.Group, e.Device = effectSpecFromKind(lf.Kind, lf.Suggestion)
	}
	if e.Device == "" {
		e.Unit = ""
	}
	if sh, ok := shown[lf.Suggestion]; ok {
		e.Values = copyValues(sh.Values)
	}
	e.Before = effectBefore(e.Unit, e.Group, e.Device, lf.At, now, days)
	return e
}

// effectSpecFromKind gives the unit, group and device of a suggestion without
// its finding, from its kind and its ID parts split at ":".
func effectSpecFromKind(kind, sugg string) (unit, group, device string) {
	parts := strings.Split(sugg, ":")
	part := func(i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	switch kind {
	case "switch_time":
		return effectUnitActions, "habit", part(1)
	case "coupling":
		return effectUnitActions, "habit", part(3)
	case "away_standby", "runtime":
		return effectUnitKWh, "habit", part(1)
	case "surplus_window", "load_shift":
		return effectUnitKWh, effectGroupEnergy, part(1)
	case "temp_limit", "threshold", "battery":
		return effectUnitKWh, effectGroupEnergy, ""
	}
	return "", "", ""
}

// effectBefore is the measure of the four full weeks before the adoption week
// at, oldest first. Only the day files of those weeks count.
func effectBefore(unit, group, device string, at int64, now time.Time, days []DayFile) []float64 {
	mon, ok := isoWeekMonday(isoWeekKey(time.Unix(at, 0).In(now.Location())))
	if !ok {
		return nil
	}
	from := mon.AddDate(0, 0, -28).Format(dayLayout)
	to := mon.Format(dayLayout)
	var sel []DayFile
	for i := range days {
		if days[i].Day >= from && days[i].Day < to {
			sel = append(sel, days[i])
		}
	}
	perWeek, _ := EffectMetric(unit, group, device, sel)
	return perWeek
}

// effectFinding builds the finding of an entry with the given ID and group.
func effectFinding(e effectEntry, id, group string, loc *time.Location) Finding {
	r := e.Result
	f := Finding{
		ID:         id,
		Kind:       "effect",
		Group:      group,
		RuleIDs:    []string{e.Rule},
		Severity:   "info",
		Confidence: "high",
		Device:     e.Device,
		Facts:      []Fact{},
		Apply:      []Fix{},
	}
	if r.Estimate {
		f.Confidence = "estimate"
	}
	params := map[string]any{"overridden": r.Overridden, "fired": r.Fired}
	switch r.Status {
	case EffectStatusOK:
		if !r.Measurable {
			f.Summary = Text{Code: "effect.not_measurable", Params: params}
			break
		}
		var mean float64
		for _, v := range r.Since {
			mean += v
		}
		if len(r.Since) > 0 {
			mean /= float64(len(r.Since))
		}
		before, since := effectRound(r.Before), effectRound(mean)
		params["before"] = before
		params["since"] = since
		params["low"] = effectRound(r.Low)
		params["high"] = effectRound(r.High)
		params["unit"] = r.Unit
		f.Summary = Text{Code: "effect.ok", Params: params}
		f.Evidence = Evidence{Shape: "scale", Unit: r.Unit, IstValue: &before, SollValue: &since,
			Labels: []string{"before", "since"}}
	case EffectStatusWaiting:
		mon, _ := isoWeekMonday(isoWeekKey(time.Unix(e.At, 0).In(loc)))
		params["date"] = mon.AddDate(0, 0, 14).Format(dayLayout)
		f.Summary = Text{Code: "effect.waiting", Params: params}
	default:
		f.Summary = Text{Code: "effect.no_baseline", Params: params}
	}
	return f
}

// effectRound rounds to one decimal.
func effectRound(x float64) float64 {
	return math.Round(x*10) / 10
}
