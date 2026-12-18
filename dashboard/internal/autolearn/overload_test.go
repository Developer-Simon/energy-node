package autolearn

import (
	"testing"
	"time"
)

func TestRecommendRound(t *testing.T) {
	s := func(n int) time.Duration { return time.Duration(n) * time.Second }
	blockedWith := func(needs ...time.Duration) []Blocked {
		var out []Blocked
		for _, d := range needs {
			out = append(out, Blocked{Detector: "x", Need: d})
		}
		return out
	}
	tests := []struct {
		name   string
		needs  []Blocked
		budget time.Duration
		want   int
	}{
		{"2.5 s needed at 2 s", blockedWith(2500 * time.Millisecond), s(2), 5},
		{"4 s needed at 2 s", blockedWith(s(4)), s(2), 10},
		{"4 s and 12 s needed at 2 s", blockedWith(s(4), s(12)), s(2), 20},
		{"40 s needed at 2 s", blockedWith(s(40)), s(2), 45},
		{"1 s needed at 2 s", blockedWith(s(1)), s(2), 5},
		{"unknown need at 2 s", blockedWith(0), s(2), 0},
		{"4 s and unknown at 2 s", blockedWith(s(4), 0), s(2), 10},
		{"40 s needed at 45 s", blockedWith(s(40)), s(45), 0},
		{"no blocked detector", nil, s(2), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RecommendRound(tt.needs, tt.budget); got != tt.want {
				t.Errorf("RecommendRound(%v, %v) = %d, want %d", tt.needs, tt.budget, got, tt.want)
			}
		})
	}
}
