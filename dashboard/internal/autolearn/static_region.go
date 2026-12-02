package autolearn

import (
	"encoding/json"
	"math"
)

// Festlegung: a week is compared in quarter hours, the grid the rules run on.
// A quarter counts when a window touches it.
const (
	minutesPerHour    = 60
	minutesPerQuarter = 15
	quartersPerDay    = 24 * minutesPerHour / minutesPerQuarter
	weekdaysPerWeek   = 7
	weekQuarters      = weekdaysPerWeek * quartersPerDay
)

// region is the set of situations in which a rule can fire. iv holds the
// interval per signal (balance field, topic or entity), open bounds are
// infinities. week holds the quarter hours of the week, nil means every time.
type region struct {
	iv   map[string][2]float64
	week *[weekQuarters]bool
}

// ruleRegion returns the region of a rule. Only numeric comparisons and
// time windows are read, other condition types and learned values are left
// out. Conditions on the same signal intersect, and so do time windows. An
// interval whose lower bound is not below its upper bound is empty, so above
// 500 with below 500 is empty. It reports false when the region is empty,
// which unsatisfiable already reports.
func ruleRegion(r Rule) (region, bool) {
	out := region{iv: map[string][2]float64{}}
	for _, c := range r.Conditions {
		switch c.Type {
		case "balance_threshold", "topic_value", "entity_value":
			number, ok := conditionNumber(c)
			if !ok {
				continue
			}
			key := signalKey(c)
			bounds, seen := out.iv[key]
			if !seen {
				bounds = [2]float64{math.Inf(-1), math.Inf(1)}
			}
			switch c.Comparison {
			case "above":
				bounds[0] = math.Max(bounds[0], number)
			case "below":
				bounds[1] = math.Min(bounds[1], number)
			default:
				continue
			}
			out.iv[key] = bounds
		case "time_window":
			mask, ok := windowMask(c)
			if !ok {
				continue
			}
			if out.week == nil {
				out.week = &mask
				continue
			}
			for i := range out.week {
				out.week[i] = out.week[i] && mask[i]
			}
		}
	}
	for _, bounds := range out.iv {
		if bounds[0] >= bounds[1] {
			return region{}, false
		}
	}
	if out.week != nil && !anyTrue(out.week) {
		return region{}, false
	}
	return out, true
}

// signalKey names the signal a numeric condition compares, so that only
// conditions on the same signal are intersected.
func signalKey(c Condition) string {
	switch c.Type {
	case "balance_threshold":
		return "b:" + c.Field
	case "topic_value":
		return "t:" + c.Topic
	default:
		return "e:" + c.EntityID
	}
}

// windowMask marks the quarter hours of the week that a time_window covers.
// A window whose end is not after its start runs into the next day, and that
// part belongs to the day the window starts on. An empty weekday list means
// every day.
func windowMask(c Condition) ([weekQuarters]bool, bool) {
	var mask [weekQuarters]bool
	var fields struct {
		Start    string `json:"start"`
		End      string `json:"end"`
		Weekdays []int  `json:"weekdays"`
	}
	if err := json.Unmarshal(c.Raw, &fields); err != nil {
		return mask, false
	}
	startH, startM, err := parseClock(fields.Start)
	if err != nil {
		return mask, false
	}
	endH, endM, err := parseClock(fields.End)
	if err != nil {
		return mask, false
	}
	start := startH*minutesPerHour + startM
	end := endH*minutesPerHour + endM
	days := fields.Weekdays
	if len(days) == 0 {
		for day := 0; day < weekdaysPerWeek; day++ {
			days = append(days, day)
		}
	}
	for _, day := range days {
		if day < 0 || day >= weekdaysPerWeek {
			continue
		}
		if end > start {
			markSpan(&mask, day, start, end)
			continue
		}
		markSpan(&mask, day, start, minutesPerDay)
		markSpan(&mask, (day+1)%weekdaysPerWeek, 0, end)
	}
	return mask, true
}

// markSpan marks the quarters of one day that the minutes from to to touch.
func markSpan(mask *[weekQuarters]bool, day, from, to int) {
	for q := 0; q < quartersPerDay; q++ {
		qFrom := q * minutesPerQuarter
		if qFrom+minutesPerQuarter > from && qFrom < to {
			mask[day*quartersPerDay+q] = true
		}
	}
}

func anyTrue(mask *[weekQuarters]bool) bool {
	for _, v := range mask {
		if v {
			return true
		}
	}
	return false
}

// rangesMeet reports whether two rules can fire at the same time. Regions
// that are empty never meet.
func rangesMeet(a, b Rule) bool {
	ra, okA := ruleRegion(a)
	rb, okB := ruleRegion(b)
	return okA && okB && regionsMeet(ra, rb)
}

// regionsMeet reports whether two regions share a situation. Intervals of the
// same signal overlap only when the larger lower bound lies below the smaller
// upper bound, so above 500 and below 500 are apart. When both have a week,
// they share a quarter hour.
func regionsMeet(a, b region) bool {
	for key, ai := range a.iv {
		bi, ok := b.iv[key]
		if !ok {
			continue
		}
		if math.Max(ai[0], bi[0]) >= math.Min(ai[1], bi[1]) {
			return false
		}
	}
	if a.week == nil || b.week == nil {
		return true
	}
	for i := range a.week {
		if a.week[i] && b.week[i] {
			return true
		}
	}
	return false
}
