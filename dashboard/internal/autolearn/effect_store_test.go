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
	s.Nightly(now, days, effStore(t), nil)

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

	band := s.BandEntries(now)
	if len(band) != 1 || band[0].ID != "effect:r1" || band[0].Group != "feedback" {
		t.Fatalf("BandEntries = %+v, want one feedback entry", band)
	}
	if late := s.BandEntries(at.Add(8*7*24*time.Hour + time.Hour)); len(late) != 0 {
		t.Errorf("BandEntries eight weeks later = %d, want 0", len(late))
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
		s.Nightly(now, days, effStore(t), nil)
		if added := s.Sync(doc, at, days, nil, effMark()); added {
			t.Errorf("%s: Sync reported an added entry", name)
		}
		if s.Len() != 0 || len(s.Findings(now)) != 0 || len(s.BandEntries(now)) != 0 {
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
	s.Nightly(now, nil, effStore(t), nil)
	fs := s.Findings(now)
	if len(fs) != 1 || fs[0].Summary.Code != "effect.no_baseline" {
		t.Fatalf("Findings = %+v, want one effect.no_baseline", fs)
	}
	if len(s.BandEntries(now)) != 0 {
		t.Error("BandEntries not empty without a baseline")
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
