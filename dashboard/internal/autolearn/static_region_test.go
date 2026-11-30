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

func TestRegionsMeetOnOverlappingThresholds(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove500)
	b := regionRule(t, "b", gridExportAbove800)
	ra, okA := ruleRegion(a)
	rb, okB := ruleRegion(b)
	if !okA || !okB {
		t.Fatalf("ruleRegion ok = %v/%v, want true/true", okA, okB)
	}
	if !regionsMeet(ra, rb) {
		t.Errorf("regionsMeet = false, want true")
	}
}

func TestRegionsApartOnDisjointThresholds(t *testing.T) {
	a := regionRule(t, "a", gridExportAbove1000)
	b := regionRule(t, "b", gridExportBelow500)
	ra, _ := ruleRegion(a)
	rb, _ := ruleRegion(b)
	if regionsMeet(ra, rb) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsMeetAcrossMidnight(t *testing.T) {
	a := regionRule(t, "a", `{"type": "time_window", "start": "22:00", "end": "06:00", "weekdays": []}`)
	b := regionRule(t, "b", `{"type": "time_window", "start": "05:00", "end": "07:00", "weekdays": []}`)
	ra, _ := ruleRegion(a)
	rb, _ := ruleRegion(b)
	if !regionsMeet(ra, rb) {
		t.Errorf("regionsMeet = false, want true")
	}
}

func TestRegionsApartOnWeekdays(t *testing.T) {
	a := regionRule(t, "a", `{"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [0, 1, 2, 3, 4]}`)
	b := regionRule(t, "b", `{"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [5, 6]}`)
	ra, _ := ruleRegion(a)
	rb, _ := ruleRegion(b)
	if regionsMeet(ra, rb) {
		t.Errorf("regionsMeet = true, want false")
	}
}

func TestRegionsIgnoreOtherConditionTypes(t *testing.T) {
	a := regionRule(t, "a", sunWindow, gridExportAbove500)
	b := regionRule(t, "b", gridExportAbove800)
	ra, _ := ruleRegion(a)
	rb, _ := ruleRegion(b)
	if !regionsMeet(ra, rb) {
		t.Errorf("regionsMeet = false, want true")
	}
}
