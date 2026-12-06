package haports

import "testing"

func TestIconPathRe(t *testing.T) {
	good := []string{"M13 2L5 14h6l-1 8l8-12h-6z", "M3 8h10a3 3 0 1 0-3-3"}
	bad := []string{"", "<svg/>", "M0 0 L1 1 url(x)", "M0 0\"onload=\"x"}
	for _, g := range good {
		if !iconPathRe.MatchString(g) {
			t.Errorf("%q should be accepted", g)
		}
	}
	for _, b := range bad {
		if iconPathRe.MatchString(b) {
			t.Errorf("%q should be rejected", b)
		}
	}
}
