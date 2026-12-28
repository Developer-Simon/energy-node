package energy

import (
	"math"
	"testing"
)

func TestSplitShared(t *testing.T) {
	cases := []struct {
		name      string
		measuredW float64
		in        [2]sharedBranch
		wantW     [2]float64
		wantShare [2]string
	}{
		{
			name:      "nach Leistung",
			measuredW: 150,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true},
				{PowerW: -300, Known: true, Discharges: true},
			},
			wantW:     [2]float64{468.75, -318.75},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "nach gelerntem Verlust",
			measuredW: 150,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true, LearnedLossW: 40, Learned: true},
				{PowerW: -300, Known: true, LearnedLossW: 10, Learned: true, Discharges: true},
			},
			wantW:     [2]float64{460, -310},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "nur einer gelernt",
			measuredW: 150,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true, LearnedLossW: 40, Learned: true},
				{PowerW: -300, Known: true, Discharges: true},
			},
			wantW:     [2]float64{468.75, -318.75},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "gelernte Summe <= 0",
			measuredW: 150,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true, LearnedLossW: -5, Learned: true},
				{PowerW: -300, Known: true, LearnedLossW: 5, Learned: true, Discharges: true},
			},
			wantW:     [2]float64{468.75, -318.75},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "negativer Verlust",
			measuredW: 220,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true},
				{PowerW: -300, Known: true, Discharges: true},
			},
			wantW:     [2]float64{512.5, -292.5},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "Batterie bei 0",
			measuredW: 0,
			in: [2]sharedBranch{
				{PowerW: 300, Known: true},
				{PowerW: -280, Known: true, Discharges: true},
			},
			wantW:     [2]float64{289.66, -289.66},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "Batterie entlädt",
			measuredW: -230,
			in: [2]sharedBranch{
				{PowerW: 200, Known: true},
				{PowerW: -400, Known: true, Discharges: true},
			},
			wantW:     [2]float64{190, -420},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "zwei Ladegeräte",
			measuredW: 380,
			in: [2]sharedBranch{
				{PowerW: 300, Known: true},
				{PowerW: 100, Known: true},
			},
			wantW:     [2]float64{285, 95},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "Begrenzung auf 0",
			measuredW: -320,
			in: [2]sharedBranch{
				{PowerW: 20, Known: true, LearnedLossW: 60, Learned: true},
				{PowerW: -300, Known: true, LearnedLossW: 0, Learned: true, Discharges: true},
			},
			wantW:     [2]float64{0, -300},
			wantShare: [2]string{ShareDistributed, ShareDistributed},
		},
		{
			name:      "nur Laden",
			measuredW: 470,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true},
				{PowerW: -4, Known: true, Discharges: true},
			},
			wantW:     [2]float64{470, 0},
			wantShare: [2]string{ShareSolo, ShareIdle},
		},
		{
			name:      "nur Entladen",
			measuredW: -320,
			in: [2]sharedBranch{
				{PowerW: 2, Known: true},
				{PowerW: -300, Known: true, Discharges: true},
			},
			wantW:     [2]float64{0, -320},
			wantShare: [2]string{ShareIdle, ShareSolo},
		},
		{
			name:      "allein, falsches Vorzeichen",
			measuredW: -470,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true},
				{PowerW: 0, Known: true, Discharges: true},
			},
			wantW:     [2]float64{-470, 0},
			wantShare: [2]string{ShareSolo, ShareIdle},
		},
		{
			name:      "Standby, nur Kette 2 entlädt",
			measuredW: -8,
			in: [2]sharedBranch{
				{PowerW: 0, Known: true},
				{PowerW: 0, Known: true, Discharges: true},
			},
			wantW:     [2]float64{0, -8},
			wantShare: [2]string{ShareIdle, ShareIdle},
		},
		{
			name:      "Standby, beide entladen",
			measuredW: -8,
			in: [2]sharedBranch{
				{PowerW: 0, Known: true, Discharges: true},
				{PowerW: 0, Known: true, Discharges: true},
			},
			wantW:     [2]float64{0, 0},
			wantShare: [2]string{ShareIdle, ShareIdle},
		},
		{
			name:      "keines läuft, B positiv",
			measuredW: 8,
			in: [2]sharedBranch{
				{PowerW: 0, Known: true},
				{PowerW: 0, Known: true, Discharges: true},
			},
			wantW:     [2]float64{0, 0},
			wantShare: [2]string{ShareIdle, ShareIdle},
		},
		{
			name:      "ein Nachbar unbekannt",
			measuredW: 150,
			in: [2]sharedBranch{
				{PowerW: 500, Known: true},
				{PowerW: -300, Known: false, Discharges: true},
			},
			wantW:     [2]float64{0, 0},
			wantShare: [2]string{SharePaused, SharePaused},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitShared(tc.measuredW, tc.in)
			for i := range 2 {
				if math.Abs(got.W[i]-tc.wantW[i]) > 0.01 {
					t.Errorf("W[%d] = %.3f, want %.3f", i, got.W[i], tc.wantW[i])
				}
				if got.Share[i] != tc.wantShare[i] {
					t.Errorf("Share[%d] = %q, want %q", i, got.Share[i], tc.wantShare[i])
				}
			}
		})
	}
}

func TestTowardSign(t *testing.T) {
	cases := []struct {
		name   string
		chain  Chain
		shared string
		want   float64
	}{
		{"auto plug-bat, bat", Chain{Points: []string{"plug", "bat"}}, "bat", +1},
		{"auto bat-inv, bat", Chain{Points: []string{"bat", "inv"}}, "bat", -1},
		{"reversed inv-bat, bat", Chain{Points: []string{"inv", "bat"}, Direction: ChainDirectionReversed}, "bat", -1},
		{"reversed bat-plug, bat", Chain{Points: []string{"bat", "plug"}, Direction: ChainDirectionReversed}, "bat", +1},
		{"fixed_down plug-bat, bat", Chain{Points: []string{"plug", "bat"}, Direction: ChainDirectionFixedDown}, "bat", +1},
		{"fixed_down bat-inv, bat", Chain{Points: []string{"bat", "inv"}, Direction: ChainDirectionFixedDown}, "bat", -1},
		{"fixed_up inv-bat, bat", Chain{Points: []string{"inv", "bat"}, Direction: ChainDirectionFixedUp}, "bat", -1},
		{"fixed_up bat-plug, bat", Chain{Points: []string{"bat", "plug"}, Direction: ChainDirectionFixedUp}, "bat", +1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := towardSign(tc.chain, tc.shared); got != tc.want {
				t.Errorf("towardSign = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSharedPoints(t *testing.T) {
	chains := map[string]Chain{
		"b":    {Points: []string{"bat", "inv"}},
		"a":    {Points: []string{"plug", "bat"}},
		"lone": {Points: []string{"x", "y"}},
	}
	got := SharedPoints(chains)
	if len(got) != 1 {
		t.Fatalf("SharedPoints has %d entries, want 1: %v", len(got), got)
	}
	pair, ok := got["bat"]
	if !ok {
		t.Fatalf("bat missing from %v", got)
	}
	if pair != [2]string{"a", "b"} {
		t.Errorf("bat = %v, want [a b]", pair)
	}
}
