package autolearn

import (
	"math"
	"sort"
	"time"
)

// Units of Benefit.Unit that have a measured effect (spec 15.7). The group
// energy selects the grid share of the device energy.
const (
	effectUnitActions = "actions_week"
	effectUnitKWh     = "kwh_week"
	effectGroupEnergy = "energy"
)

// Status values of an EffectResult.
const (
	// EffectStatusOK means the effect is computed from a baseline and at least one full week since.
	EffectStatusOK = "ok"
	// EffectStatusWaiting means no full ISO week lies after the adoption yet.
	EffectStatusWaiting = "waiting"
	// EffectStatusNoBaseline means the baseline is missing, so there is no proof.
	EffectStatusNoBaseline = "no_baseline"
)

const (
	// effectBaseDays is the number of day files a baseline week needs.
	effectBaseDays = 5
	// effectMinBaseline is the number of baseline weeks the comparison needs.
	effectMinBaseline = 2
	// effectBaselineWeeks is the number of full weeks before the adoption.
	effectBaselineWeeks = 4
	// effectSinceWeeks is the largest number of full weeks since the adoption that is shown.
	effectSinceWeeks = 8
)

// EffectResult is the measured effect of an adopted suggestion. Before is the
// median of the baseline weeks. Since and Expected hold per full week since the
// adoption the measure and the expected measure without the change. Low and High
// span the effect Since minus Expected over those weeks. Measurable is set when
// the span does not contain zero. Estimate is set when the expectation is not
// corrected by the prior year. Overridden and Fired are filled by the caller
// with OverrideCount.
type EffectResult struct {
	Unit       string
	Before     float64
	Since      []float64
	Expected   []float64
	Low, High  float64
	Measurable bool
	Estimate   bool
	Overridden int
	Fired      int
	Weeks      int
	Status     string
}

// effectWeek is one full ISO week (seven day files) with its measure. pv is the
// PV of the week in kWh, kept for the season ratio.
type effectWeek struct {
	mon   time.Time
	days  int
	value float64
	pv    float64
}

// EffectMetric returns the measure of the device per ISO week with at least
// effectBaseDays day files, oldest first. A week with fewer than seven day files
// is scaled to a week by the mean per day. The measure follows the unit: actions_week counts the
// hand and external switches, kwh_week the device energy, or in the group
// energy its grid share. ok is false for a unit without a measure.
func EffectMetric(unit, group string, device string, days []DayFile) (perWeek []float64, ok bool) {
	if !effectUnitKnown(unit) {
		return nil, false
	}
	for _, w := range effectWeeks(days, unit, group, device, effectBaseDays) {
		perWeek = append(perWeek, w.value)
	}
	return perWeek, true
}

// ComputeEffect measures the effect of a change made at at. before holds the
// measures of the baseline weeks, the full weeks before at. The expectation of
// each week since at is the baseline times the season ratio r_i (spec 15.7),
// and the effect of the week is its measure minus that expectation.
func ComputeEffect(at time.Time, unit, group, device string, before []float64, days []DayFile, season *SeasonStore, loc *time.Location) EffectResult {
	if loc == nil {
		loc = time.Local
	}
	res := EffectResult{Unit: unit, Status: EffectStatusNoBaseline}
	if !effectUnitKnown(unit) || len(before) < effectMinBaseline {
		return res
	}
	res.Before = Median(before)

	atMon, _ := isoWeekMonday(isoWeekKey(at.In(loc)))
	var since, base []effectWeek
	for _, w := range effectWeeks(days, unit, group, device, effectBaseDays) {
		switch {
		case w.mon.After(atMon) && w.days == 7:
			since = append(since, w)
		case w.mon.Before(atMon):
			base = append(base, w)
		}
	}
	if len(base) > effectBaselineWeeks {
		base = base[len(base)-effectBaselineWeeks:]
	}
	res.Status = EffectStatusWaiting
	if len(since) == 0 {
		return res
	}
	if len(since) > effectSinceWeeks {
		since = since[len(since)-effectSinceWeeks:]
	}

	// The prior-year figure of the baseline weeks is the denominator of every
	// season ratio. Without it, the ratio falls back to this year's PV.
	var baseSeason []float64
	for k := 1; k <= effectBaselineWeeks; k++ {
		if f, ok := effectPriorFigure(season, atMon.AddDate(0, 0, -7*k), unit, group); ok {
			baseSeason = append(baseSeason, f)
		}
	}
	var basePV []float64
	for _, w := range base {
		basePV = append(basePV, w.pv)
	}
	denom := Median(baseSeason)
	ratio := func(w effectWeek) (r float64, exact bool) {
		if len(baseSeason) > 0 {
			if f, ok := effectPriorFigure(season, w.mon, unit, group); ok {
				return f / denom, true
			}
		}
		if unit == effectUnitKWh && group == effectGroupEnergy && w.pv > 0 && len(basePV) > 0 {
			if pv := Median(basePV); pv > 0 {
				return pv / w.pv, false
			}
		}
		return 1, false
	}

	estimate := false
	for i, w := range since {
		r, exact := ratio(w)
		if !exact {
			estimate = true
		}
		exp := res.Before * r
		res.Since = append(res.Since, w.value)
		res.Expected = append(res.Expected, exp)
		eff := w.value - exp
		if i == 0 || eff < res.Low {
			res.Low = eff
		}
		if i == 0 || eff > res.High {
			res.High = eff
		}
	}
	res.Measurable = res.Low > 0 || res.High < 0
	res.Estimate = estimate
	res.Weeks = len(since)
	res.Status = EffectStatusOK
	return res
}

// effectUnitKnown reports whether the unit has a measure.
func effectUnitKnown(unit string) bool {
	return unit == effectUnitActions || unit == effectUnitKWh
}

// effectWeeks sums the ISO weeks of the day files that hold at least minDays
// day files, oldest first. The sums are scaled to seven days by the mean per day,
// so a full week is unchanged. A day counts once even when it appears twice.
func effectWeeks(days []DayFile, unit, group, device string, minDays int) []effectWeek {
	type acc struct {
		mon   time.Time
		days  int
		value float64
		pv    float64
	}
	byKey := map[string]*acc{}
	seen := map[string]bool{}
	for i := range days {
		d := &days[i]
		t, err := time.Parse(dayLayout, d.Day)
		if err != nil || seen[d.Day] {
			continue
		}
		seen[d.Day] = true
		key := isoWeekKey(t)
		a := byKey[key]
		if a == nil {
			a = &acc{mon: t.AddDate(0, 0, -((int(t.Weekday()) + 6) % 7))}
			byKey[key] = a
		}
		a.days++
		a.value += effectDayValue(d, unit, group, device)
		for q := 0; q < dayQuarters; q++ {
			a.pv += float64(d.Site.PV[q]) * baseWattQuarterKWh
		}
	}
	var out []effectWeek
	for _, a := range byKey {
		if a.days < minDays {
			continue
		}
		scale := 7 / float64(a.days)
		out = append(out, effectWeek{mon: a.mon, days: a.days, value: a.value * scale, pv: a.pv * scale})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mon.Before(out[j].mon) })
	return out
}

// effectDayValue is the measure of the device on one day for the unit.
func effectDayValue(d *DayFile, unit, group, device string) float64 {
	dd := d.Devices[device]
	if dd == nil {
		return 0
	}
	var sum float64
	switch {
	case unit == effectUnitActions:
		for q := 0; q < dayQuarters; q++ {
			sum += float64(dd.Hand[q]) + float64(dd.Ext[q])
		}
	case unit == effectUnitKWh && group == effectGroupEnergy:
		// Per quarter hour the grid share is the smaller of the device energy and
		// the grid import of the quarter (W over 0.25 h, in Wh).
		for q := 0; q < dayQuarters; q++ {
			sum += math.Min(float64(dd.Wh[q]), float64(d.Site.GridImport[q])*0.25)
		}
		sum /= 1000
	case unit == effectUnitKWh:
		for q := 0; q < dayQuarters; q++ {
			sum += float64(dd.Wh[q])
		}
		sum /= 1000
	}
	return sum
}

// effectPriorFigure is the median season figure of the weeks of the same
// calendar week in the years before mon. ok is false without such a figure.
func effectPriorFigure(season *SeasonStore, mon time.Time, unit, group string) (float64, bool) {
	if season == nil {
		return 0, false
	}
	_, wk := mon.ISOWeek()
	var vals []float64
	for _, w := range season.Same(mon, wk, seasonYears) {
		if v := effectSeasonFigure(w, unit, group); v > 0 {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return 0, false
	}
	return Median(vals), true
}

// effectSeasonFigure is the season figure of a stored week for the unit: the
// house load for device energy, the inverse PV for the grid share. Actions
// have none, so the figure is zero.
func effectSeasonFigure(w Week, unit, group string) float64 {
	switch {
	case unit == effectUnitActions:
		return 0
	case group == effectGroupEnergy:
		if w.PVKWh > 0 {
			return 1 / w.PVKWh
		}
		return 0
	default:
		return w.LoadKWh
	}
}
