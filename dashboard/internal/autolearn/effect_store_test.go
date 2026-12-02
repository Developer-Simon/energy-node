package autolearn

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const effSugg = "switch_time:plug.heater:on:0:0700"

// effDoc is a doc with one rule learned from suggestion sugg at the time at.
func effDoc(rule, sugg, kind string, at time.Time) Doc {
	return Doc{Rules: []Rule{{ID: rule, LearnedFrom: &LearnedFrom{Suggestion: sugg, Kind: kind, At: at.Unix()}}}}
}

// effMark is the finding of the suggestion: actions per week on the heater.
func effMark() map[string]Finding {
	return map[string]Finding{effSugg: {ID: effSugg, Group: "habit", Device: effDev,
		Benefit: &Benefit{Unit: effectUnitActions}}}
}

// effHandHeater: ten switches a week in weeks 1 to 4, then two a week.
var effHandHeater = map[int]uint8{1: 10, 2: 10, 3: 10, 4: 10, 5: 0, 6: 2, 7: 2}

func effStoreAt(t *testing.T) *EffectStore {
	t.Helper()
	return LoadEffectStore(filepath.Join(t.TempDir(), "effect.json"), nil)
}

func TestEffectStoreSyncNewMark(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(effHandHeater))
	s := effStoreAt(t)
	doc := effDoc("r1", effSugg, "switch_time", at)
	shown := map[string]Shown{effSugg: {Values: map[string]float64{"n": 3}}}

	if !s.Sync(doc, at, days, shown, effMark()) {
		t.Fatal("Sync added nothing for a new mark")
	}
	e := s.entries["r1"]
	if want := []float64{10, 10, 10, 10}; !reflect.DeepEqual(e.Before, want) {
		t.Errorf("Before = %v, want %v", e.Before, want)
	}
	if e.Values["n"] != 3 {
		t.Errorf("Values = %v, want n=3", e.Values)
	}
	if s.Sync(doc, at, days, shown, effMark()) {
		t.Error("second Sync reported an added entry")
	}
	if s.NeedsDays(doc) {
		t.Error("NeedsDays after a complete Sync")
	}
}

func TestEffectStoreFindingsAndBand(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(effHandHeater))
	s := effStoreAt(t)
	s.Sync(effDoc("r1", effSugg, "switch_time", at), at, days, nil, effMark())
	now := effAt(2026, 7, loc).AddDate(0, 0, 7)
	s.Nightly(now, days, effStore(t), []Candidate{})

	fs := s.Findings(now)
	if len(fs) != 1 {
		t.Fatalf("Findings = %d, want 1", len(fs))
	}
	f := fs[0]
	if f.ID != "effect:r1" || f.Kind != "effect" || f.Group != "check" || f.Severity != "info" {
		t.Errorf("finding = %+v", f)
	}
	if f.Summary.Code != "effect.ok" {
		t.Fatalf("Summary.Code = %q, want effect.ok", f.Summary.Code)
	}
	p := f.Summary.Params
	if p["before"] != 10.0 || p["since"] != 2.0 || p["low"] != -8.0 || p["high"] != -8.0 || p["unit"] != effectUnitActions {
		t.Errorf("Params = %v", p)
	}
	if f.Evidence.IstValue == nil || *f.Evidence.IstValue != 10 || f.Evidence.SollValue == nil || *f.Evidence.SollValue != 2 {
		t.Errorf("Evidence values = %v / %v, want 10 and 2", f.Evidence.IstValue, f.Evidence.SollValue)
	}
	if !reflect.DeepEqual(f.Evidence.Labels, []string{"before", "since"}) || f.Evidence.Shape != "scale" {
		t.Errorf("Evidence = %+v", f.Evidence)
	}

	measured := s.Measured(now)
	if len(measured) != 1 || measured[0].ID != "effect:r1" || measured[0].Group != "check" {
		t.Fatalf("Measured = %+v, want the finding of the rule mark", measured)
	}
	if late := s.Measured(at.Add(8*7*24*time.Hour + time.Hour)); len(late) != 0 {
		t.Errorf("Measured eight weeks later = %d, want 0", len(late))
	}
}

func TestEffectStoreRemovedRuleIsDropped(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(effHandHeater))
	now := effAt(2026, 7, loc).AddDate(0, 0, 7)
	docs := map[string]Doc{
		"rule deleted":       {},
		"learned_from unset": {Rules: []Rule{{ID: "r1"}}},
	}
	for name, doc := range docs {
		s := effStoreAt(t)
		s.Sync(effDoc("r1", effSugg, "switch_time", at), at, days, nil, effMark())
		s.Nightly(now, days, effStore(t), []Candidate{})
		if added := s.Sync(doc, at, days, nil, effMark()); added {
			t.Errorf("%s: Sync reported an added entry", name)
		}
		if s.Len() != 0 || len(s.Findings(now)) != 0 || len(s.Measured(now)) != 0 {
			t.Errorf("%s: entry kept, Len = %d", name, s.Len())
		}
	}
}

func TestEffectStoreChangedAtRestarts(t *testing.T) {
	loc := berlinLoc(t)
	hand := map[int]uint8{1: 10, 2: 10, 3: 10, 4: 10, 5: 4, 6: 4, 7: 4}
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(hand))
	s := effStoreAt(t)
	at := effAt(2026, 5, loc)
	s.Sync(effDoc("r1", effSugg, "switch_time", at), at, days, nil, effMark())

	at2 := effAt(2026, 7, loc)
	doc := effDoc("r1", effSugg, "switch_time", at2)
	if !s.NeedsDays(doc) {
		t.Fatal("NeedsDays false after learned_from.at changed")
	}
	if !s.Sync(doc, at2, days, nil, effMark()) {
		t.Fatal("Sync did not restart the entry")
	}
	if want := []float64{10, 10, 4, 4}; !reflect.DeepEqual(s.entries["r1"].Before, want) {
		t.Errorf("Before = %v, want %v", s.entries["r1"].Before, want)
	}
}

func TestEffectStoreResetWithoutDays(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	now := effAt(2026, 7, loc).AddDate(0, 0, 7)
	s := effStoreAt(t)
	doc := effDoc("r1", effSugg, "switch_time", at)
	s.Sync(doc, at, nil, nil, effMark())
	s.Save()
	if err := s.Reset(); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if s.Len() != 0 {
		t.Fatalf("Len after Reset = %d", s.Len())
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Errorf("file after Reset: %v", err)
	}
	if err := s.Reset(); err != nil {
		t.Errorf("Reset of a missing file: %v", err)
	}

	if !s.Sync(doc, at, nil, nil, effMark()) {
		t.Fatal("Sync after Reset added nothing")
	}
	s.Nightly(now, nil, effStore(t), []Candidate{})
	fs := s.Findings(now)
	if len(fs) != 1 || fs[0].Summary.Code != "effect.no_baseline" {
		t.Fatalf("Findings = %+v, want one effect.no_baseline", fs)
	}
	if len(s.Measured(now)) != 0 {
		t.Error("Measured not empty without a baseline")
	}
}

func TestEffectStoreDerivesFromKind(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	s := effStoreAt(t)
	sugg := "switch_time:plug.heater:on:0:0700"
	s.Sync(effDoc("r1", sugg, "switch_time", at), at, nil, nil, nil)
	e := s.entries["r1"]
	if e.Unit != effectUnitActions || e.Group != "habit" || e.Device != "plug.heater" {
		t.Errorf("derived unit, group, device = %q, %q, %q", e.Unit, e.Group, e.Device)
	}

	s2 := effStoreAt(t)
	sugg2 := "temp_limit:plug.heater:x"
	s2.Sync(effDoc("r2", sugg2, "temp_limit", at), at, nil, nil, nil)
	if e := s2.entries["r2"]; e.Unit != "" || e.Device != "" {
		t.Errorf("temp_limit without device: unit %q, device %q, want empty", e.Unit, e.Device)
	}
}

func TestEffectStoreSaveLoadAndDamaged(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(effHandHeater))
	path := filepath.Join(t.TempDir(), "effect.json")
	s := LoadEffectStore(path, nil)
	shown := map[string]Shown{effSugg: {Values: map[string]float64{"n": 3}}}
	s.Sync(effDoc("r1", effSugg, "switch_time", at), at, days, shown, effMark())

	back := LoadEffectStore(path, nil)
	if back.Len() != 1 {
		t.Fatalf("reloaded Len = %d, want 1", back.Len())
	}
	e := back.entries["r1"]
	if !reflect.DeepEqual(e.Before, []float64{10, 10, 10, 10}) || e.Values["n"] != 3 || e.Device != effDev {
		t.Errorf("reloaded entry = %+v", e)
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	logged := 0
	damaged := LoadEffectStore(path, func(string, ...any) { logged++ })
	if damaged.Len() != 0 || logged == 0 {
		t.Errorf("damaged file: Len = %d, logged = %d, want empty and logged", damaged.Len(), logged)
	}
}

const driftSugg = "switch_time:plug.heater:on:0:2230"

// driftCand is a candidate of the switch time suggestion at minute tm with two
// fixes, the learned one listed first.
func driftCand(id string, tm float64) Candidate {
	return Candidate{
		Finding: Finding{ID: id, Kind: "switch_time", Apply: []Fix{
			{Code: "time_point_learned", Ops: []Op{}},
			{Code: "time_point", Ops: []Op{}},
		}},
		Values: map[string]float64{"time": tm, "hit_rate": 0.9},
		Spread: map[string]float64{"time": 10},
	}
}

// driftStore adopts driftSugg at week 5 with the time 1350 and returns the store and the adoption.
func driftStore(t *testing.T) (*EffectStore, Doc, time.Time) {
	t.Helper()
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	s := effStoreAt(t)
	doc := effDoc("r1", driftSugg, "switch_time", at)
	shown := map[string]Shown{driftSugg: {Values: map[string]float64{"time": 1350, "hit_rate": 0.9}}}
	s.Sync(doc, at, nil, shown, nil)
	return s, doc, at
}

// driftNight runs one nightly pass n days after the adoption with the candidates cands.
func driftNight(t *testing.T, s *EffectStore, at time.Time, n int, cands []Candidate) {
	t.Helper()
	s.Nightly(at.AddDate(0, 0, n), nil, effStore(t), cands)
}

func seasonFindings(fs []Finding) []Finding {
	var out []Finding
	for _, f := range fs {
		if f.Kind == "season_shift" {
			out = append(out, f)
		}
	}
	return out
}

func TestSeasonDriftReported(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 20; n++ {
		switch {
		case n <= 8:
			driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, 1350)})
		default:
			driftNight(t, s, at, n, []Candidate{driftCand("switch_time:plug.heater:on:0:2200", 1305)})
		}
	}
	now := at.AddDate(0, 0, 20)
	fs := seasonFindings(s.Findings(now))
	if len(fs) != 1 {
		t.Fatalf("season findings = %d, want 1", len(fs))
	}
	f := fs[0]
	if f.ID != "season_shift:r1" || f.Group != "check" || f.Severity != "warn" || f.Confidence != "estimate" {
		t.Errorf("finding = %+v", f)
	}
	if f.Summary.Code != "season_shift.switch_time" {
		t.Fatalf("Summary.Code = %q", f.Summary.Code)
	}
	if f.Summary.Params["old"] != "22:30" || f.Summary.Params["new"] != "21:45" || f.Summary.Params["key"] != "time" {
		t.Errorf("Params = %v", f.Summary.Params)
	}
	if f.Summary.Params["suggestion"] != "switch_time:plug.heater:on:0:2200" {
		t.Errorf("suggestion param = %v, want the matching candidate ID", f.Summary.Params["suggestion"])
	}
	if len(f.Apply) != 2 {
		t.Fatalf("Apply = %d fixes, want 2", len(f.Apply))
	}
	if f.Apply[0].Code != "time_point" || f.Apply[1].Code != "time_point_learned" {
		t.Errorf("Apply order = %q, %q", f.Apply[0].Code, f.Apply[1].Code)
	}
	for _, fx := range f.Apply {
		if fx.RuleID != "r1" || !fx.Replace {
			t.Errorf("fix %+v, want RuleID r1 and Replace", fx)
		}
	}
	if f.Evidence.Shape != "scale" || len(f.Evidence.Scales) != 1 || f.Evidence.Scales[0].Unit != "clock" {
		t.Errorf("Evidence = %+v", f.Evidence)
	}
	if !reflect.DeepEqual(f.RuleIDs, []string{"r1"}) {
		t.Errorf("RuleIDs = %v", f.RuleIDs)
	}
}

func TestSeasonDriftOneOutlierNoDrift(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 20; n++ {
		tm := 1350.0
		if n == 10 {
			tm = 1250
		}
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, tm)})
	}
	if fs := seasonFindings(s.Findings(at.AddDate(0, 0, 20))); len(fs) != 0 {
		t.Errorf("season findings = %d after one outlier, want 0", len(fs))
	}
}

func TestSeasonDriftPausesWithoutCandidate(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 12; n++ {
		tm := 1350.0
		if n > 8 {
			tm = 1305
		}
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, tm)})
	}
	before := len(s.entries["r1"].Series)
	driftNight(t, s, at, 13, []Candidate{})
	if got := len(s.entries["r1"].Series); got != before {
		t.Errorf("series length = %d after a night without candidate, want %d", got, before)
	}
	if s.entries["r1"].Drift != nil {
		t.Error("Drift kept without candidate")
	}
	if fs := seasonFindings(s.Findings(at.AddDate(0, 0, 13))); len(fs) != 0 {
		t.Errorf("season findings = %d without candidate, want 0", len(fs))
	}
}

func TestSeasonDriftGoneWhenBackAtAdoption(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 17; n++ {
		tm := 1350.0
		if n >= 9 && n <= 12 {
			tm = 1305
		}
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, tm)})
	}
	if s.entries["r1"].Drift != nil {
		t.Error("Drift still set after several nights back at the adopted time")
	}
	if fs := seasonFindings(s.Findings(at.AddDate(0, 0, 17))); len(fs) != 0 {
		t.Errorf("season findings = %d, want 0", len(fs))
	}
}

func TestSeasonDriftResetsOnNewAt(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 12; n++ {
		tm := 1350.0
		if n > 8 {
			tm = 1305
		}
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, tm)})
	}
	if len(s.entries["r1"].Series) == 0 {
		t.Fatal("series empty before the restart")
	}
	loc := berlinLoc(t)
	at2 := effAt(2026, 7, loc)
	s.Sync(effDoc("r1", driftSugg, "switch_time", at2), at2, nil, nil, nil)
	if n := len(s.entries["r1"].Series); n != 0 {
		t.Errorf("series length after a new At = %d, want 0", n)
	}
}

func TestSeasonDriftOneValuePerDay(t *testing.T) {
	s, _, at := driftStore(t)
	now := at.AddDate(0, 0, 1)
	s.Nightly(now, nil, effStore(t), []Candidate{driftCand(driftSugg, 1305)})
	s.Nightly(now.Add(2*time.Hour), nil, effStore(t), []Candidate{driftCand(driftSugg, 1300)})
	if n := len(s.entries["r1"].Series); n != 1 {
		t.Errorf("series length after two nights of one day = %d, want 1", n)
	}
}

func TestSeasonDriftNotMeasured(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 12; n++ {
		tm := 1350.0
		if n > 8 {
			tm = 1305
		}
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, tm)})
	}
	if len(seasonFindings(s.Findings(at.AddDate(0, 0, 12)))) != 1 {
		t.Fatal("no season finding to test the measured list against")
	}
	for _, f := range s.Measured(at.AddDate(0, 0, 12)) {
		if f.Kind == "season_shift" {
			t.Errorf("Measured contains %q", f.ID)
		}
	}
}

// kindDriftNights adopts sugg of kind with the values adopted and runs ten
// nights where the candidate has the values now, both with spread 2.
func kindDriftNights(t *testing.T, sugg, kind string, adopted, now map[string]float64) *EffectStore {
	t.Helper()
	at := effAt(2026, 5, berlinLoc(t))
	s := effStoreAt(t)
	s.Sync(effDoc("r1", sugg, kind, at), at, nil, map[string]Shown{sugg: {Values: adopted}}, nil)
	spread := map[string]float64{}
	for k := range now {
		spread[k] = 2
	}
	c := Candidate{Finding: Finding{ID: sugg, Kind: kind}, Values: now, Spread: spread}
	for n := 1; n <= 10; n++ {
		driftNight(t, s, at, n, []Candidate{c})
	}
	return s
}

func TestSeasonDriftThresholdIgnoresAdoptionValue(t *testing.T) {
	s := kindDriftNights(t, "threshold:plug.x:1", "threshold",
		map[string]float64{"today": 20, "soll": 30},
		map[string]float64{"today": 40, "soll": 30})
	if s.entries["r1"].Drift != nil {
		t.Errorf("threshold drifted on today, Drift = %+v, series = %v", s.entries["r1"].Drift, s.entries["r1"].Series)
	}
}

func TestSeasonDriftThresholdSollDrifts(t *testing.T) {
	s := kindDriftNights(t, "threshold:plug.x:1", "threshold",
		map[string]float64{"today": 20, "soll": 30},
		map[string]float64{"today": 20, "soll": 40})
	if s.entries["r1"].Drift == nil {
		t.Fatal("no drift although soll moved by five spreads")
	}
	if got := s.entries["r1"].Drift.Summary.Params["key"]; got != "soll" {
		t.Errorf("drift key = %v, want soll", got)
	}
}

func TestSeasonDriftNeverForOtherKinds(t *testing.T) {
	s := kindDriftNights(t, "overridden:plug.x:1", "overridden",
		map[string]float64{"share": 0.5},
		map[string]float64{"share": 0.1})
	if s.entries["r1"].Drift != nil || len(s.entries["r1"].Series) != 0 {
		t.Errorf("kind overridden drifted, Drift = %+v, series = %v", s.entries["r1"].Drift, s.entries["r1"].Series)
	}
}

func TestEffectStoreCountOnlyWithoutUnit(t *testing.T) {
	loc := berlinLoc(t)
	at := effAt(2026, 5, loc)
	now := effAt(2026, 7, loc).AddDate(0, 0, 7)
	s := effStoreAt(t)
	// No device, so the suggestion has no measure and no unit.
	doc := effDoc("r2", "temp_limit:plug.heater:x", "temp_limit", at)
	s.Sync(doc, at, nil, nil, nil)
	s.Nightly(now, nil, effStore(t), []Candidate{})

	fs := s.Findings(now)
	if len(fs) != 1 {
		t.Fatalf("Findings = %d, want 1 count only finding", len(fs))
	}
	f := fs[0]
	if f.Summary.Code != "effect.count_only" {
		t.Fatalf("Summary.Code = %q, want effect.count_only", f.Summary.Code)
	}
	if len(f.Summary.Params) != 2 || f.Summary.Params["overridden"] == nil || f.Summary.Params["fired"] == nil {
		t.Errorf("Params = %v, want only overridden and fired", f.Summary.Params)
	}
	if f.Evidence.Shape != "" || len(f.Evidence.Scales) != 0 || f.Evidence.IstValue != nil || f.Evidence.SollValue != nil {
		t.Errorf("Evidence = %+v, want none", f.Evidence)
	}
	if band := s.Measured(now); len(band) != 0 {
		t.Errorf("Measured = %d, want none without a unit", len(band))
	}
}

// TestSeasonDriftSurvivesNightWithoutCandidates checks that a night without a
// candidate list leaves a stored drift, its series and its day as they are.
func TestSeasonDriftSurvivesNightWithoutCandidates(t *testing.T) {
	s, _, at := driftStore(t)
	for n := 1; n <= 12; n++ {
		driftNight(t, s, at, n, []Candidate{driftCand(driftSugg, 1305)})
	}
	before := s.entries["r1"]
	if before.Drift == nil {
		t.Fatal("no drift to keep")
	}
	s.Nightly(at.AddDate(0, 0, 13), nil, effStore(t), nil)
	after := s.entries["r1"]
	if !reflect.DeepEqual(before.Series, after.Series) || before.SeriesDay != after.SeriesDay {
		t.Errorf("series changed by a night without candidates: %v %q, was %v %q", after.Series, after.SeriesDay, before.Series, before.SeriesDay)
	}
	if !reflect.DeepEqual(before.Drift, after.Drift) {
		t.Errorf("drift changed by a night without candidates: %+v, was %+v", after.Drift, before.Drift)
	}
}
