package autolearn

import (
	"math"
	"path/filepath"
	"testing"
	"time"
)

const effDev = "plug.heater"

// effDays builds the day files of the given ISO weeks of year in loc, Monday to
// Sunday. fill sets the values of one day of week w (d is 0 for Monday).
func effDays(t *testing.T, loc *time.Location, year int, weeks []int, fill func(w, d int, dd *DeviceDay, f *DayFile)) []DayFile {
	t.Helper()
	var out []DayFile
	for _, w := range weeks {
		mon := isoWeekMondayOf(year, w)
		for d := 0; d < 7; d++ {
			day := time.Date(mon.Year(), mon.Month(), mon.Day()+d, 0, 0, 0, 0, loc)
			f := relDay(day)
			for q := 0; q < dayQuarters; q++ {
				f.Site.PV[q] = 1000
				f.Site.LoadTotal[q] = 300
			}
			dd := &DeviceDay{}
			f.Devices[effDev] = dd
			if fill != nil {
				fill(w, d, dd, &f)
			}
			out = append(out, f)
		}
	}
	return out
}

// effAt is noon of the Monday of week w of year in loc.
func effAt(year, w int, loc *time.Location) time.Time {
	mon := isoWeekMondayOf(year, w)
	return time.Date(mon.Year(), mon.Month(), mon.Day(), 12, 0, 0, 0, loc)
}

func effClose(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

// effStore is an empty season store in a temporary file.
func effStore(t *testing.T) *SeasonStore {
	t.Helper()
	return LoadSeasonStore(filepath.Join(t.TempDir(), "season.json"), nil)
}

// effHandWeeks gives each week its hand switches on the Monday.
func effHandWeeks(hand map[int]uint8) func(w, d int, dd *DeviceDay, f *DayFile) {
	return func(w, d int, dd *DeviceDay, f *DayFile) {
		if d == 0 {
			dd.Hand[0] = hand[w]
		}
	}
}

func TestEffectHandSwitchesDropBelowBaseline(t *testing.T) {
	loc := berlinLoc(t)
	hand := map[int]uint8{1: 10, 2: 10, 3: 10, 4: 10, 5: 0, 6: 2, 7: 2}
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(hand))

	perWeek, ok := EffectMetric(effectUnitActions, "", effDev, days)
	if !ok {
		t.Fatal("actions_week has no metric")
	}
	want := []float64{10, 10, 10, 10, 0, 2, 2}
	if len(perWeek) != len(want) {
		t.Fatalf("perWeek = %v, want %v", perWeek, want)
	}
	for i := range want {
		if perWeek[i] != want[i] {
			t.Fatalf("perWeek = %v, want %v", perWeek, want)
		}
	}
	if _, ok := EffectMetric("minutes", "", effDev, days); ok {
		t.Error("unknown unit has a metric")
	}

	res := ComputeEffect(effAt(2026, 5, loc), effectUnitActions, "", effDev,
		[]float64{10, 10, 10, 10}, days, effStore(t), loc)
	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if res.Before != 10 || res.Weeks != 2 {
		t.Errorf("Before = %v, Weeks = %d, want 10 and 2", res.Before, res.Weeks)
	}
	if len(res.Since) != 2 || res.Since[0] != 2 || res.Since[1] != 2 {
		t.Errorf("Since = %v, want [2 2]", res.Since)
	}
	if !effClose(res.Low, -8) || !effClose(res.High, -8) {
		t.Errorf("span = [%v, %v], want [-8, -8]", res.Low, res.High)
	}
	if !res.Measurable {
		t.Error("a span below zero is not measurable")
	}
}

func TestEffectNoiseSpanContainsZero(t *testing.T) {
	loc := berlinLoc(t)
	hand := map[int]uint8{1: 5, 2: 5, 3: 5, 4: 5, 5: 0, 6: 3, 7: 7}
	days := effDays(t, loc, 2026, []int{1, 2, 3, 4, 5, 6, 7}, effHandWeeks(hand))

	res := ComputeEffect(effAt(2026, 5, loc), effectUnitActions, "", effDev,
		[]float64{5, 5, 5, 5}, days, effStore(t), loc)
	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if !effClose(res.Low, -2) || !effClose(res.High, 2) {
		t.Errorf("span = [%v, %v], want [-2, 2]", res.Low, res.High)
	}
	if res.Measurable {
		t.Error("a span around zero is measurable")
	}
}

// effGridFill gives the device 20 Wh per quarter and the grid import per week,
// so the grid share is 10 Wh per quarter in weeks before 9 and 11 Wh after.
func effGridFill(grid map[int]float32) func(w, d int, dd *DeviceDay, f *DayFile) {
	return func(w, d int, dd *DeviceDay, f *DayFile) {
		for q := 0; q < dayQuarters; q++ {
			dd.Wh[q] = 20
			f.Site.GridImport[q] = grid[w]
		}
	}
}

// effGridDays are weeks 5 to 11 of 2026: four baseline weeks, the adoption
// week 9 and the weeks 10 and 11 since.
func effGridDays(t *testing.T, loc *time.Location) []DayFile {
	grid := map[int]float32{5: 40, 6: 40, 7: 40, 8: 40, 9: 40, 10: 44, 11: 44}
	return effDays(t, loc, 2026, []int{5, 6, 7, 8, 9, 10, 11}, effGridFill(grid))
}

// effPriorPV puts the prior-year PV of the weeks 4 to 12 of 2025 in the store:
// 100 kWh up to week 8, 70 kWh from week 9 on.
func effPriorPV(t *testing.T) *SeasonStore {
	t.Helper()
	s := effStore(t)
	for w := 4; w <= 12; w++ {
		pv := 100.0
		if w >= 9 {
			pv = 70
		}
		s.Put(Week{Key: isoWeekKey(isoWeekMondayOf(2025, w)), PVKWh: pv})
	}
	return s
}

func TestEffectGridShareWithPriorYearIsSeasonAdjusted(t *testing.T) {
	loc := berlinLoc(t)
	days := effGridDays(t, loc)
	before := []float64{6.72, 6.72, 6.72, 6.72}

	res := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		before, days, effPriorPV(t), loc)
	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if res.Estimate {
		t.Error("Estimate set although the prior year is there")
	}
	if len(res.Since) != 2 || len(res.Expected) != 2 {
		t.Fatalf("Since = %v, Expected = %v, want two weeks", res.Since, res.Expected)
	}
	for i := range res.Since {
		if !(res.Expected[i] > res.Since[i]) {
			t.Errorf("week %d: Expected %v not above Since %v", i, res.Expected[i], res.Since[i])
		}
	}
	if !(res.High < 0) {
		t.Errorf("effect span [%v, %v], want below zero (good)", res.Low, res.High)
	}
	if !res.Measurable {
		t.Error("the grid share effect is not measurable")
	}
}

func TestEffectWithoutPriorYearIsEstimate(t *testing.T) {
	loc := berlinLoc(t)
	days := effGridDays(t, loc)
	before := []float64{6.72, 6.72, 6.72, 6.72}

	res := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		before, days, effStore(t), loc)
	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if !res.Estimate {
		t.Error("Estimate not set without a prior year")
	}
}

func TestEffectAdoptionFiveDaysAgoIsWaiting(t *testing.T) {
	loc := berlinLoc(t)
	grid := map[int]float32{5: 40, 6: 40, 7: 40, 8: 40, 9: 40}
	days := effDays(t, loc, 2026, []int{5, 6, 7, 8, 9}, effGridFill(grid))
	at := effAt(2026, 9, loc).AddDate(0, 0, 5)

	res := ComputeEffect(at, effectUnitKWh, "energy", effDev,
		[]float64{6.72, 6.72, 6.72, 6.72}, days, effStore(t), loc)
	if res.Status != EffectStatusWaiting {
		t.Errorf("Status = %q, want waiting", res.Status)
	}
}

func TestEffectOneBaselineWeekIsNoBaseline(t *testing.T) {
	loc := berlinLoc(t)
	days := effGridDays(t, loc)

	res := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		[]float64{6.72}, days, effStore(t), loc)
	if res.Status != EffectStatusNoBaseline {
		t.Errorf("Status = %q, want no_baseline", res.Status)
	}
}

func TestEffectWithoutUnitHasNoBaseline(t *testing.T) {
	loc := berlinLoc(t)
	days := effGridDays(t, loc)

	res := ComputeEffect(effAt(2026, 9, loc), "", "", effDev,
		[]float64{6.72, 6.72}, days, effStore(t), loc)
	if res.Status != EffectStatusNoBaseline || len(res.Since) != 0 {
		t.Errorf("Status = %q, Since = %v, want no_baseline without weeks", res.Status, res.Since)
	}
}

func TestOverrideCountReversedWithinLimit(t *testing.T) {
	loc := berlinLoc(t)
	start := isoWeekMondayOf(2026, 1)
	var days []DayFile
	for i := 0; i < 3; i++ {
		day := time.Date(start.Year(), start.Month(), start.Day()+i, 0, 0, 0, 0, loc)
		f := relDay(day)
		at := relAt(day, 18, 0, 0)
		f.Events = append(f.Events, EventRec{At: at, Device: effDev, Entity: "switch." + effDev,
			On: true, Origin: string(OriginRule), Rule: "heat"})
		if i == 0 {
			f.Events = append(f.Events, EventRec{At: at + 120, Device: effDev, Entity: "switch." + effDev,
				On: false, Origin: string(OriginHand)})
		}
		days = append(days, f)
	}

	if ov, fired := OverrideCount(days, "heat", time.Time{}); ov != 1 || fired != 3 {
		t.Errorf("OverrideCount = (%d, %d), want (1, 3)", ov, fired)
	}
	since := time.Date(start.Year(), start.Month(), start.Day()+2, 0, 0, 0, 0, loc)
	if ov, fired := OverrideCount(days, "heat", since); ov != 0 || fired != 1 {
		t.Errorf("OverrideCount since day 3 = (%d, %d), want (0, 1)", ov, fired)
	}
	if ov, fired := OverrideCount(days, "", time.Time{}); ov != 0 || fired != 0 {
		t.Errorf("OverrideCount without rule = (%d, %d), want (0, 0)", ov, fired)
	}
}

// TestEffectBaselineWeeksWithFiveDaysAreOK: the baseline weeks 5 to 8 hold only
// their Monday to Friday, which is enough for a baseline week. The prior-year
// ratio then applies, so the result is exact and not an estimate.
func TestEffectBaselineWeeksWithFiveDaysAreOK(t *testing.T) {
	loc := berlinLoc(t)
	var days []DayFile
	for _, f := range effGridDays(t, loc) {
		d, err := time.Parse(dayLayout, f.Day)
		if err != nil {
			t.Fatal(err)
		}
		if _, wk := d.ISOWeek(); wk < 9 && (d.Weekday() == time.Saturday || d.Weekday() == time.Sunday) {
			continue
		}
		days = append(days, f)
	}
	before := []float64{6.72, 6.72, 6.72, 6.72}

	res := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		before, days, effPriorPV(t), loc)
	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if res.Estimate {
		t.Error("Estimate set although the baseline weeks have five days and the prior year is there")
	}
}

// TestEffectSeasonDenominatorWithoutBaselineDays: the prior-year denominator
// comes from the adoption date, so it holds once the baseline day files are
// pruned. The expectation equals the one with the baseline day files.
func TestEffectSeasonDenominatorWithoutBaselineDays(t *testing.T) {
	loc := berlinLoc(t)
	before := []float64{6.72, 6.72, 6.72, 6.72}
	full := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		before, effGridDays(t, loc), effPriorPV(t), loc)

	grid := map[int]float32{9: 40, 10: 44, 11: 44}
	pruned := effDays(t, loc, 2026, []int{9, 10, 11}, effGridFill(grid))
	res := ComputeEffect(effAt(2026, 9, loc), effectUnitKWh, "energy", effDev,
		before, pruned, effPriorPV(t), loc)

	if res.Status != EffectStatusOK {
		t.Fatalf("Status = %q, want ok", res.Status)
	}
	if res.Estimate {
		t.Error("Estimate set although the prior year is there")
	}
	if len(res.Expected) != len(full.Expected) || len(res.Since) != len(full.Since) {
		t.Fatalf("Expected = %v, want %v", res.Expected, full.Expected)
	}
	for i := range full.Expected {
		if !effClose(res.Expected[i], full.Expected[i]) || !effClose(res.Since[i], full.Since[i]) {
			t.Errorf("week %d: Expected %v, Since %v, want %v and %v",
				i, res.Expected[i], res.Since[i], full.Expected[i], full.Since[i])
		}
	}
}
