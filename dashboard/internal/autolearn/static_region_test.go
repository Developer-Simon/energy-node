package autolearn

import (
	"strings"
	"testing"
)

// regionRule parses one enabled rule with the given conditions and a publish of
// "on" to x/set.
func regionRule(t *testing.T, id string, conditions ...string) Rule {
	t.Helper()
	raw := `{"id": "` + id + `", "name": "` + id + `", "enabled": true, "conditions": [` +
		strings.Join(conditions, ",") + `], "actions": [{"type": "publish", "topic": "x/set", "payload_source": "constant", "payload": "on"}]}`
	return staticDoc(t, `{"rules": [`+raw+`]}`).Rules[0]
}

const (
	gridExportAbove500  = `{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 500}`
	gridExportAbove800  = `{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800}`
	gridExportAbove1000 = `{"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 1000}`
	gridExportBelow500  = `{"type": "balance_threshold", "field": "grid_export", "comparison": "below", "threshold": 500}`
	sunWindow           = `{"type": "sun_window", "from": "sunrise", "to": "sunset"}`
)

// mustRegion returns the region of a rule and fails the test when the region
// is empty, so that a missing region cannot pass as meeting everything.
func mustRegion(t *testing.T, r Rule) region {
	t.Helper()
	reg, ok := ruleRegion(r)
	if !ok {
		t.Fatalf("ruleRegion(%s) ok = false, want true", r.ID)
	}
	return reg
}

func TestRegionsMeetOnOverlappingThresholds(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove500)
	b := regionRule(t, "b", gridExportAbove800)
	if !regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = false, want true")
	}
}

func TestRegionsApartOnDisjointThresholds(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove1000)
	b := regionRule(t, "b", gridExportBelow500)
	if regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsMeetAcrossMidnight(t *testing.T) {
	a := regionRule(t, "a", `{"type": "time_window", "start": "22:00", "end": "06:00", "weekdays": []}`)
	b := regionRule(t, "b", `{"type": "time_window", "start": "05:00", "end": "07:00", "weekdays": []}`)
	if !regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = false, want true")
	}
}

func TestRegionsApartAcrossMidnight(t *testing.T) {
	a := regionRule(t, "a", `{"type": "time_window", "start": "22:00", "end": "06:00", "weekdays": []}`)
	b := regionRule(t, "b", `{"type": "time_window", "start": "06:30", "end": "07:00", "weekdays": []}`)
	if regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsApartOnWeekdays(t *testing.T) {
	a := regionRule(t, "a", `{"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [0, 1, 2, 3, 4]}`)
	b := regionRule(t, "b", `{"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [5, 6]}`)
	if regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsIgnoreOtherConditionTypes(t *testing.T) {
	a := regionRule(t, "a", sunWindow, gridExportAbove500)
	b := regionRule(t, "b", gridExportAbove800)
	if !regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = false, want true")
	}
}

func TestRegionEmptyForDisjointTimeWindows(t *testing.T) {
	r := regionRule(t, "a",
		`{"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": []}`,
		`{"type": "time_window", "start": "10:00", "end": "11:00", "weekdays": []}`)
	if _, ok := ruleRegion(r); ok {
		t.Errorf("ruleRegion ok = true, want false for disjoint time windows")
	}
}

// A shared bound is no common situation: above 500 and below 500 never hold together.
func TestRegionsApartOnSharedBound(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove500)
	b := regionRule(t, "b", gridExportBelow500)
	if regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsMeetOnSameLowerBound(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove500)
	b := regionRule(t, "b", gridExportAbove500)
	if !regionsMeet(mustRegion(t, a), mustRegion(t, b)) {
		t.Errorf("regionsMeet = false, want true")
	}
}
