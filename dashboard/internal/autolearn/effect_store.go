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

// effectListSpan is how long Monitoring lists the effect of an adopted suggestion.
const effectListSpan = 8 * 7 * 24 * time.Hour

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
	// Series holds the nightly season drift in standard deviations, one value
	// per day, the last at SeriesDay. Drift is the season shift finding, nil
	// when the adopted suggestion does not drift.
	Series    []float64 `json:"series,omitempty"`
	SeriesDay string    `json:"series_day,omitempty"`
	Drift     *Finding  `json:"drift,omitempty"`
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
// store, then saves the store. The season drift advances with the current
// candidates. A nil cands leaves the drift of every entry untouched, so a round
// that has no candidates yet does not clear it. An empty, non-nil cands pauses
// the drift: the series stays, but no finding is shown.
func (s *EffectStore) Nightly(now time.Time, days []DayFile, season *SeasonStore, cands []Candidate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	loc := now.Location()
	for id, e := range s.entries {
		at := time.Unix(e.At, 0)
		res := ComputeEffect(at, e.Unit, e.Group, e.Device, e.Before, days, season, loc)
		res.Overridden, res.Fired = OverrideCount(days, id, at)
		e.Result = res
		if cands != nil {
			shiftStep(&e, now, cands)
		}
		s.entries[id] = e
	}
	if err := s.saveLocked(); err != nil {
		s.logf("effect store: save: %v", err)
	}
}

// Findings returns one check finding per entry with a computed effect, and the
// season shift finding of every entry that drifts. Sorted by rule ID, the
// effect finding first.
func (s *EffectStore) Findings(now time.Time) []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Finding{}
	for _, e := range s.sortedLocked() {
		if e.Result.Status != "" {
			out = append(out, effectFinding(e, FindingID("effect", e.Rule), "check", now.Location()))
		}
		if e.Drift != nil {
			out = append(out, *e.Drift)
		}
	}
	return out
}

// Measured returns the effect findings of the entries with a measured effect
// that Monitoring still lists, sorted by rule ID. They are the findings of the
// rule marks.
func (s *EffectStore) Measured(now time.Time) []Finding {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Finding{}
	for _, e := range s.sortedLocked() {
		if e.Result.Status != EffectStatusOK || e.Unit == "" {
			continue
		}
		if !now.Before(time.Unix(e.At, 0).Add(effectListSpan)) {
			continue
		}
		out = append(out, effectFinding(e, FindingID("effect", e.Rule), "check", now.Location()))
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
	if r.Unit == "" {
		// A suggestion without a measure has nothing to compare, only the overrides count.
		f.Summary = Text{Code: "effect.count_only", Params: params}
		return f
	}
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

// shiftSeriesMax is the number of nightly drift values kept per entry.
const shiftSeriesMax = 28

// shiftKey is one key of an adopted suggestion that the candidate still has:
// its value at adoption, now and the drift d in spreads.
type shiftKey struct {
	name string
	at   float64
	now  float64
	d    float64
}

// shiftClockKey tells whether a key is a time of day.
func shiftClockKey(k string) bool {
	return k == "time" || k == "latest" || k == "start"
}

// shiftStep appends the drift of the night now to the series of e and sets
// e.Drift. With no matching candidate or no comparable key the series pauses.
func shiftStep(e *effectEntry, now time.Time, cands []Candidate) {
	c := shiftMatch(*e, cands)
	if c == nil {
		e.Drift = nil
		return
	}
	keys := shiftKeys(*e, c)
	if len(keys) == 0 {
		e.Drift = nil
		return
	}
	best := keys[0]
	for _, k := range keys[1:] {
		if math.Abs(k.d) > math.Abs(best.d) {
			best = k
		}
	}
	today := now.Format(dayLayout)
	if e.SeriesDay == today && len(e.Series) > 0 {
		e.Series[len(e.Series)-1] = best.d
	} else {
		e.Series = append(e.Series, best.d)
		e.SeriesDay = today
	}
	if n := len(e.Series); n > shiftSeriesMax {
		e.Series = append([]float64(nil), e.Series[n-shiftSeriesMax:]...)
	}
	e.Drift = shiftFinding(*e, c, keys, best)
}

// shiftMatch finds the candidate of the entry's suggestion. A switch time
// that moved within 180 minutes keeps its suggestion ID up to the last ":", so
// the candidate with that prefix and the closest time is taken instead.
func shiftMatch(e effectEntry, cands []Candidate) *Candidate {
	for i := range cands {
		if cands[i].Finding.ID == e.Suggestion {
			return &cands[i]
		}
	}
	if e.Kind != "switch_time" {
		return nil
	}
	t0, ok := e.Values["time"]
	cut := strings.LastIndex(e.Suggestion, ":")
	if !ok || cut < 0 {
		return nil
	}
	prefix := e.Suggestion[:cut+1]
	var best *Candidate
	bestD := 180.0
	for i := range cands {
		id := cands[i].Finding.ID
		j := strings.LastIndex(id, ":")
		if j < 0 || id[:j+1] != prefix {
			continue
		}
		tv, ok := cands[i].Values["time"]
		if !ok {
			continue
		}
		if d := math.Abs(circDelta(tv, t0)); d <= bestD {
			best, bestD = &cands[i], d
		}
	}
	return best
}

// shiftDriftKeys are the values of a suggestion that drift with the season, by
// kind. The other values move because of the adoption itself, so they never drift.
var shiftDriftKeys = map[string][]string{
	"switch_time":    {"time"},
	"surplus_window": {"start", "window_quarters", "on_w"},
	"away_standby":   {"kwh_day"},
	"threshold":      {"soll"},
}

// shiftKeys lists the drifting keys of the kind of the entry that are present
// in the entry and in the candidate with a positive spread, sorted by name.
func shiftKeys(e effectEntry, c *Candidate) []shiftKey {
	var out []shiftKey
	for _, k := range shiftDriftKeys[e.Kind] {
		at, inEntry := e.Values[k]
		now, ok := c.Values[k]
		if !inEntry || !ok || !(c.Spread[k] > 0) {
			continue
		}
		diff := now - at
		if shiftClockKey(k) {
			diff = circDelta(now, at)
		}
		out = append(out, shiftKey{name: k, at: at, now: now, d: diff / c.Spread[k]})
	}
	return out
}

// shiftValue formats a key value for the text: HH:MM for times, else one decimal.
func shiftValue(key string, v float64) any {
	if shiftClockKey(key) {
		return switchTimeClock(wrapMinutes(v))
	}
	return effectRound(v)
}

// shiftFinding is the season shift finding of e when the series has drifted
// beyond the slack in the direction of its latest value, nil otherwise.
func shiftFinding(e effectEntry, c *Candidate, keys []shiftKey, best shiftKey) *Finding {
	_, up, ok := CUSUM(e.Series, 0, 1)
	if !ok {
		return nil
	}
	last := e.Series[len(e.Series)-1]
	if (up && last <= cusumK) || (!up && last >= -cusumK) {
		return nil
	}
	bars := make([]ScaleBar, 0, len(keys))
	for _, k := range keys {
		bar := ScaleBar{Name: k.name, Ist: k.at, Soll: k.now}
		if shiftClockKey(k.name) {
			bar.Unit = "clock"
		}
		bars = append(bars, bar)
	}
	fixes := make([]Fix, 0, len(c.Finding.Apply))
	var learned []Fix
	for _, fx := range c.Finding.Apply {
		fx.RuleID = e.Rule
		fx.Replace = true
		if strings.Contains(fx.Code, "learned") {
			learned = append(learned, fx)
			continue
		}
		fixes = append(fixes, fx)
	}
	fixes = append(fixes, learned...)
	params := map[string]any{
		"key":        best.name,
		"old":        shiftValue(best.name, best.at),
		"new":        shiftValue(best.name, best.now),
		"device":     e.Device,
		"suggestion": c.Finding.ID,
	}
	return &Finding{
		ID:         FindingID("season_shift", e.Rule),
		Kind:       "season_shift",
		Group:      "check",
		RuleIDs:    []string{e.Rule},
		Severity:   "warn",
		Confidence: "estimate",
		Device:     e.Device,
		Summary:    Text{Code: "season_shift." + e.Kind, Params: params},
		Evidence:   Evidence{Shape: "scale", Scales: bars},
		Facts:      []Fact{},
		Apply:      fixes,
	}
}
