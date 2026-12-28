package energy

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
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

// sharedOpts describes the three-device world of the shared point tests: plug
// (ac optional), the battery bat and the inverter inv. An empty value leaves
// the entity out of the registry.
type sharedOpts struct {
	plug, bat, inv, ac, dc string
	batUnit                string
	batOffline             bool
	invOffline             bool
	batOverride            Assignment
	laden, entladen        *Chain
	insight                ChainInsight
}

// sharedWorld builds the devices and resolver of the shared point tests. The
// chains are laden = [plug, bat] and entladen = [bat, inv] unless the options
// replace them. The shared point bat counts in both chains.
func sharedWorld(t *testing.T, opts sharedOpts) ([]registry.DeviceView, *Resolver) {
	t.Helper()
	at := time.Unix(1000, 0).UTC()
	laden := Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "bat"}
	if opts.ac != "" {
		laden.Points = []string{"plug", "ac", "bat"}
	}
	entladen := Chain{Label: "Entladen", Points: []string{"bat", "inv"}, Counting: "bat"}
	if opts.laden != nil {
		laden = *opts.laden
	}
	if opts.entladen != nil {
		entladen = *opts.entladen
	}
	model := Model{Chains: map[string]Chain{"laden": laden, "entladen": entladen}}

	var devices []registry.DeviceView
	if opts.plug != "" {
		devices = append(devices, registry.DeviceView{ID: "device-plug", Entities: []registry.EntityView{liveEntity("plug", opts.plug, at)}})
	}
	if opts.ac != "" {
		devices = append(devices, registry.DeviceView{ID: "device-ac", Entities: []registry.EntityView{liveEntity("ac", opts.ac, at)}})
	}
	if opts.bat != "" {
		bat := liveEntity("bat", opts.bat, at)
		if opts.batUnit != "" {
			bat.UnitOfMeasurement = opts.batUnit
		}
		if opts.batOffline {
			bat.Available, bat.HasAvailability = false, true
		}
		devices = append(devices, registry.DeviceView{ID: "device-bat", Entities: []registry.EntityView{bat}})
	}
	if opts.dc != "" {
		devices = append(devices, registry.DeviceView{ID: "device-dc", Entities: []registry.EntityView{liveEntity("dc", opts.dc, at)}})
	}
	if opts.inv != "" {
		inv := liveEntity("inv", opts.inv, at)
		if opts.invOffline {
			inv.Available, inv.HasAvailability = false, true
		}
		devices = append(devices, registry.DeviceView{ID: "device-inv", Entities: []registry.EntityView{inv}})
	}

	resolver := NewResolver(map[string]Assignment{"bat": opts.batOverride})
	resolver.SetModel(model)
	if opts.insight != nil {
		resolver.SetChainInsight(opts.insight)
	}
	return devices, resolver
}

func sharedChainStates(t *testing.T, opts sharedOpts) map[string]ChainState {
	t.Helper()
	at := time.Unix(1000, 0).UTC()
	devices, resolver := sharedWorld(t, opts)
	out := map[string]ChainState{}
	for _, state := range evaluateChains(devices, resolver, resolver.Model(), at).states {
		out[state.ID] = state
	}
	return out
}

func segmentOf(t *testing.T, state ChainState, from, to string) ChainSegmentState {
	t.Helper()
	for _, seg := range state.Segments {
		if seg.From == from && seg.To == to {
			return seg
		}
	}
	t.Fatalf("chain %s has no segment %s->%s: %+v", state.ID, from, to, state.Segments)
	return ChainSegmentState{}
}

func pointOf(t *testing.T, state ChainState, entityID string) ChainPointState {
	t.Helper()
	for _, point := range state.Points {
		if point.EntityID == entityID {
			return point
		}
	}
	t.Fatalf("chain %s has no point %s", state.ID, entityID)
	return ChainPointState{}
}

func TestSharedChainsDistribute(t *testing.T) {
	states := sharedChainStates(t, sharedOpts{plug: "500", bat: "150", inv: "300", batOverride: Assignment{Role: RoleBattery}})

	laden := states["laden"]
	if seg := segmentOf(t, laden, "plug", "bat"); math.Abs(seg.LossW-31.25) > 0.01 {
		t.Errorf("laden loss = %v, want 31.25", seg.LossW)
	}
	if laden.Flow != "down" {
		t.Errorf("laden flow = %s, want down", laden.Flow)
	}
	if got := pointOf(t, laden, "bat"); got.Share != ShareDistributed || got.MeasuredW != 150 || math.Abs(got.Value-468.75) > 0.01 {
		t.Errorf("laden bat = %+v, want distributed, measured 150, value 468.75", got)
	}

	entladen := states["entladen"]
	if seg := segmentOf(t, entladen, "bat", "inv"); math.Abs(seg.LossW-18.75) > 0.01 {
		t.Errorf("entladen loss = %v, want 18.75", seg.LossW)
	}
	if entladen.Flow != "down" {
		t.Errorf("entladen flow = %s, want down", entladen.Flow)
	}
	if got := pointOf(t, entladen, "bat"); got.Share != ShareDistributed || got.MeasuredW != 150 || math.Abs(got.Value-318.75) > 0.01 {
		t.Errorf("entladen bat = %+v, want distributed, measured 150, value 318.75", got)
	}
	if seg := segmentOf(t, laden, "plug", "bat"); seg.Normal != nil {
		t.Errorf("laden normal band = %+v, want nil without insight", seg.Normal)
	}
	if seg := segmentOf(t, entladen, "bat", "inv"); seg.Normal != nil {
		t.Errorf("entladen normal band = %+v, want nil without insight", seg.Normal)
	}
}

func TestSharedChainsSameResultForEveryJoin(t *testing.T) {
	joins := map[string]sharedOpts{
		"ende/ende": {
			laden:    &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "bat"},
			entladen: &Chain{Label: "Entladen", Points: []string{"inv", "bat"}, Counting: "bat", Direction: ChainDirectionReversed},
		},
		"anfang/anfang": {
			laden:    &Chain{Label: "Laden", Points: []string{"bat", "plug"}, Counting: "bat", Direction: ChainDirectionReversed},
			entladen: &Chain{Label: "Entladen", Points: []string{"bat", "inv"}, Counting: "bat"},
		},
	}
	for name, opts := range joins {
		t.Run(name, func(t *testing.T) {
			opts.plug, opts.bat, opts.inv = "500", "150", "300"
			opts.batOverride = Assignment{Role: RoleBattery}
			states := sharedChainStates(t, opts)
			if seg := segmentOf(t, states["laden"], "plug", "bat"); math.Abs(seg.LossW-31.25) > 0.01 {
				t.Errorf("laden loss = %v, want 31.25", seg.LossW)
			}
			if seg := segmentOf(t, states["entladen"], "bat", "inv"); math.Abs(seg.LossW-18.75) > 0.01 {
				t.Errorf("entladen loss = %v, want 18.75", seg.LossW)
			}
		})
	}
}

func TestSharedChainRestsWhileOtherRuns(t *testing.T) {
	states := sharedChainStates(t, sharedOpts{plug: "500", bat: "470", inv: "0", batOverride: Assignment{Role: RoleBattery}})

	entladen := states["entladen"]
	if entladen.Flow != "idle" {
		t.Errorf("entladen flow = %s, want idle", entladen.Flow)
	}
	if got := pointOf(t, entladen, "bat"); got.Value != 0 || got.Share != ShareIdle {
		t.Errorf("entladen bat = %+v, want value 0 and share idle", got)
	}
	laden := states["laden"]
	if seg := segmentOf(t, laden, "plug", "bat"); math.Abs(seg.LossW-30) > 0.01 {
		t.Errorf("laden loss = %v, want 30", seg.LossW)
	}
	if got := pointOf(t, laden, "bat"); got.Share != ShareSolo {
		t.Errorf("laden share = %s, want solo", got.Share)
	}
}

func TestSharedChainPausesWithoutNeighbour(t *testing.T) {
	override := Assignment{Role: RoleBattery}
	states := sharedChainStates(t, sharedOpts{plug: "500", bat: "470", inv: "0", invOffline: true, batOverride: override})
	if seg := segmentOf(t, states["laden"], "plug", "bat"); seg.Available {
		t.Errorf("plug/bat available = true, want false while inv is offline")
	}
	if seg := segmentOf(t, states["entladen"], "bat", "inv"); seg.Available {
		t.Errorf("bat/inv available = true, want false while inv is offline")
	}
	if got := pointOf(t, states["laden"], "bat"); got.Share != SharePaused {
		t.Errorf("laden share = %s, want paused", got.Share)
	}

	states = sharedChainStates(t, sharedOpts{plug: "500", ac: "490", bat: "470", inv: "0", invOffline: true,
		batOverride: override, laden: &Chain{Label: "Laden", Points: []string{"plug", "ac", "bat"}, Counting: "bat"}})
	if seg := segmentOf(t, states["laden"], "plug", "ac"); !seg.Available {
		t.Errorf("plug/ac available = false, want true")
	}
	if seg := segmentOf(t, states["laden"], "ac", "bat"); seg.Available {
		t.Errorf("ac/bat available = true, want false while inv is offline")
	}
}

func TestSharedPointAppliesUnitAndInvert(t *testing.T) {
	kw := sharedChainStates(t, sharedOpts{plug: "500", bat: "-0.15", batUnit: "kW", inv: "300",
		batOverride: Assignment{Role: RoleBattery, Invert: true}})
	w := sharedChainStates(t, sharedOpts{plug: "500", bat: "150", inv: "300", batOverride: Assignment{Role: RoleBattery}})
	for _, id := range []string{"laden", "entladen"} {
		got, want := pointOf(t, kw[id], "bat"), pointOf(t, w[id], "bat")
		if math.Abs(got.Value-want.Value) > 0.01 || got.MeasuredW != want.MeasuredW || got.Share != want.Share {
			t.Errorf("%s bat with kW and invert = %+v, want same as 150 W %+v", id, got, want)
		}
	}
}

func TestSharedPointMissingFromRegistry(t *testing.T) {
	states := sharedChainStates(t, sharedOpts{plug: "500", inv: "300", batOverride: Assignment{Role: RoleBattery}})
	if seg := segmentOf(t, states["laden"], "plug", "bat"); seg.Available {
		t.Errorf("plug/bat available = true, want false without bat")
	}
	if seg := segmentOf(t, states["entladen"], "bat", "inv"); seg.Available {
		t.Errorf("bat/inv available = true, want false without bat")
	}
	if got := pointOf(t, states["laden"], "bat"); got.Freshness != "missing" {
		t.Errorf("bat freshness = %s, want missing", got.Freshness)
	}
}

// sharedLosses is the learned model of the shared test world: 31 W between plug
// and bat, 19 W between bat and inv.
func sharedLosses() ChainInsight {
	return &pairChainInsight{losses: map[string]float64{"plug->bat": 31, "bat->inv": 19}}
}

func TestSharedSubstituteForBattery(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	cases := []struct {
		name    string
		insight ChainInsight
		want    float64
	}{
		{"gelernte Verluste", sharedLosses(), 150},
		{"ohne gelernte Werte", &pairChainInsight{}, 200},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := sharedOpts{plug: "500", bat: "0", inv: "300", batOffline: true,
				batOverride: Assignment{Role: RoleBattery}, insight: tc.insight}
			devices, resolver := sharedWorld(t, opts)
			eval := evaluateChains(devices, resolver, resolver.Model(), at)
			sub, ok := eval.substitutes["bat"]
			if !ok {
				t.Fatalf("no substitute for bat")
			}
			if math.Abs(sub.value-tc.want) > 0.01 {
				t.Errorf("substitute = %.3f, want %.3f", sub.value, tc.want)
			}
			if !strings.Contains(sub.label, "plug") || !strings.Contains(sub.label, "inv") {
				t.Errorf("label = %q, want plug and inv", sub.label)
			}
			snapshot := Aggregate(devices, resolver, at)
			if got := snapshot.Values[RoleBattery]; math.Abs(got-tc.want) > 0.01 {
				t.Errorf("battery = %.3f, want %.3f", got, tc.want)
			}
			var quality string
			for _, state := range snapshot.Roles {
				if state.Role == RoleBattery {
					quality = state.Quality
				}
			}
			if quality != QualitySubstitute {
				t.Errorf("battery quality = %q, want %q", quality, QualitySubstitute)
			}
		})
	}
}

// A charging side whose learned loss exceeds its power keeps its direction: it
// contributes 0, not a negative value. The discharging side keeps its sign.
func TestSharedSubstituteKeepsSideDirection(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	opts := sharedOpts{plug: "20", bat: "0", inv: "300", batOffline: true,
		batOverride: Assignment{Role: RoleBattery}, insight: sharedLosses()}
	devices, resolver := sharedWorld(t, opts)
	eval := evaluateChains(devices, resolver, resolver.Model(), at)
	sub, ok := eval.substitutes["bat"]
	if !ok {
		t.Fatalf("no substitute for bat")
	}
	if math.Abs(sub.value+319) > 0.01 {
		t.Errorf("substitute = %.3f, want -319", sub.value)
	}
}

func TestSharedSubstituteNeedsBothChains(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	opts := sharedOpts{plug: "500", bat: "0", inv: "300", batOffline: true, invOffline: true,
		batOverride: Assignment{Role: RoleBattery}, insight: sharedLosses()}
	devices, resolver := sharedWorld(t, opts)
	eval := evaluateChains(devices, resolver, resolver.Model(), at)
	if sub, ok := eval.substitutes["bat"]; ok {
		t.Errorf("substitute for bat = %+v, want none while inv is offline", sub)
	}
	for _, state := range eval.states {
		if state.SubstituteFrom != "" {
			t.Errorf("chain %s substitute from %s, want none", state.ID, state.SubstituteFrom)
		}
	}
}

func TestSharedSubstituteForNeighbour(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	opts := sharedOpts{plug: "500", bat: "150", inv: "300", invOffline: true,
		batOverride: Assignment{Role: RoleBattery}, insight: sharedLosses(),
		laden:    &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"},
		entladen: &Chain{Label: "Entladen", Points: []string{"bat", "inv"}, Counting: "inv"}}
	devices, resolver := sharedWorld(t, opts)
	eval := evaluateChains(devices, resolver, resolver.Model(), at)
	sub, ok := eval.substitutes["inv"]
	if !ok {
		t.Fatalf("no substitute for inv")
	}
	if math.Abs(sub.value-300) > 0.01 {
		t.Errorf("substitute for inv = %.3f, want 300", sub.value)
	}
	for _, state := range eval.states {
		if state.ID == "entladen" && state.SubstituteFrom != "bat" {
			t.Errorf("entladen substitute from %q, want bat", state.SubstituteFrom)
		}
	}
}

func TestSharedSubstituteForNeighbourFallsBack(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	opts := sharedOpts{bat: "150", inv: "0", invOffline: true, dc: "300", insight: sharedLosses(),
		batOverride: Assignment{Role: RoleBattery},
		laden:       &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"},
		entladen:    &Chain{Label: "Entladen", Points: []string{"bat", "dc", "inv"}, Counting: "inv"}}
	devices, resolver := sharedWorld(t, opts)
	eval := evaluateChains(devices, resolver, resolver.Model(), at)
	sub, ok := eval.substitutes["inv"]
	if !ok {
		t.Fatalf("no substitute for inv")
	}
	if math.Abs(sub.value-300) > 0.01 {
		t.Errorf("substitute for inv = %.3f, want 300 from dc", sub.value)
	}
	for _, state := range eval.states {
		if state.ID == "entladen" && state.SubstituteFrom != "dc" {
			t.Errorf("entladen substitute from %q, want dc", state.SubstituteFrom)
		}
	}
}

func TestSharedPointCountsOnce(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	devices, resolver := sharedWorld(t, sharedOpts{plug: "500", bat: "150", inv: "300", batOverride: Assignment{Role: RoleBattery}})
	snapshot := Aggregate(devices, resolver, at)
	if got := snapshot.Values[RoleBattery]; got != 150 {
		t.Fatalf("battery = %v, want 150 counted once", got)
	}
	if n := len(snapshot.Sources[RoleBattery]); n != 1 {
		t.Fatalf("battery sources = %v, want one", snapshot.Sources[RoleBattery])
	}
}

func TestChangeChains(t *testing.T) {
	charger := Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "bat"}
	inverter := Chain{Label: "Wechselrichter", Points: []string{"bat", "inv"}, Counting: "bat"}
	cases := []struct {
		name        string
		chains      map[string]Chain
		assignments map[string]Assignment
		effective   map[string]Assignment
		id          string
		next        *Chain
		counting    map[string]string
		roles       map[string]Role
		needed      string
	}{
		{
			name:        "new chain on a counting battery keeps battery and drops the requested counting",
			chains:      map[string]Chain{"charger": charger},
			assignments: map[string]Assignment{"bat": {Role: RoleBattery}},
			effective:   map[string]Assignment{"bat": {Role: RoleBattery}, "inv": {Role: RoleLoad}},
			id:          "inverter",
			next:        &Chain{Label: "Wechselrichter", Points: []string{"bat", "inv"}, Counting: "inv"},
			counting:    map[string]string{"charger": "bat", "inverter": "bat"},
			roles:       map[string]Role{"bat": RoleBattery, "inv": "", "plug": ""},
		},
		{
			name:        "new chain on a battery that does not count keeps the discharge role of its counting point",
			chains:      map[string]Chain{"charger": {Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"}},
			assignments: map[string]Assignment{"plug": {Role: RoleBatteryCharge}},
			effective:   map[string]Assignment{"plug": {Role: RoleBatteryCharge}, "inv": {Role: RoleBatteryDischarge}},
			id:          "inverter",
			next:        &Chain{Label: "Wechselrichter", Points: []string{"bat", "inv"}, Counting: "inv"},
			counting:    map[string]string{"charger": "plug", "inverter": "inv"},
			roles:       map[string]Role{"plug": RoleBatteryCharge, "inv": RoleBatteryDischarge, "bat": ""},
		},
		{
			name:        "switching the counting away from the battery splits it by direction",
			chains:      map[string]Chain{"charger": charger, "inverter": inverter},
			assignments: map[string]Assignment{"bat": {Role: RoleBattery}},
			effective:   map[string]Assignment{"bat": {Role: RoleBattery}},
			id:          "charger",
			next:        &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"},
			counting:    map[string]string{"charger": "plug", "inverter": "inv"},
			roles:       map[string]Role{"plug": RoleBatteryCharge, "inv": RoleBatteryDischarge, "bat": ""},
		},
		{
			name:   "switching back to the battery gives battery",
			chains: map[string]Chain{"charger": {Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"}, "inverter": {Label: "Wechselrichter", Points: []string{"bat", "inv"}, Counting: "inv"}},
			assignments: map[string]Assignment{
				"plug": {Role: RoleBatteryCharge},
				"inv":  {Role: RoleBatteryDischarge},
			},
			effective: map[string]Assignment{"plug": {Role: RoleBatteryCharge}, "inv": {Role: RoleBatteryDischarge}},
			id:        "charger",
			next:      &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "bat"},
			counting:  map[string]string{"charger": "bat", "inverter": "bat"},
			roles:     map[string]Role{"bat": RoleBattery, "plug": "", "inv": ""},
		},
		{
			name:        "grid at the shared point leaves both counting points without role",
			chains:      map[string]Chain{"charger": charger, "inverter": inverter},
			assignments: map[string]Assignment{"bat": {Role: RoleGrid}},
			effective:   map[string]Assignment{"bat": {Role: RoleGrid}},
			id:          "charger",
			next:        &Chain{Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"},
			counting:    map[string]string{"charger": "plug", "inverter": "inv"},
			roles:       map[string]Role{"bat": "", "plug": "", "inv": ""},
			needed:      "plug,inv",
		},
		{
			name:        "removing the shared point keeps its role and does not list it",
			chains:      map[string]Chain{"charger": {Label: "Laden", Points: []string{"plug", "mid", "bat"}, Counting: "bat"}, "inverter": inverter},
			assignments: map[string]Assignment{"bat": {Role: RoleBattery}},
			effective:   map[string]Assignment{"bat": {Role: RoleBattery}},
			id:          "charger",
			next:        &Chain{Label: "Laden", Points: []string{"plug", "mid"}, Counting: "plug"},
			counting:    map[string]string{"charger": "plug", "inverter": "bat"},
			roles:       map[string]Role{"bat": RoleBattery, "plug": ""},
		},
		{
			name:        "following the partner to its other end without role lists that point",
			chains:      map[string]Chain{"charger": {Label: "Laden", Points: []string{"plug", "bat"}, Counting: "plug"}},
			assignments: map[string]Assignment{"plug": {Role: RoleBatteryCharge}},
			effective:   map[string]Assignment{"plug": {Role: RoleBatteryCharge}},
			id:          "inverter",
			next:        &Chain{Label: "Wechselrichter", Points: []string{"bat", "inv"}, Counting: "bat"},
			counting:    map[string]string{"charger": "plug", "inverter": "inv"},
			roles:       map[string]Role{"plug": RoleBatteryCharge, "inv": "", "bat": ""},
			needed:      "inv",
		},
		{
			name:        "deleting a chain keeps the shared point's role and lists its own point",
			chains:      map[string]Chain{"charger": charger, "inverter": inverter},
			assignments: map[string]Assignment{"bat": {Role: RoleBattery}},
			effective:   map[string]Assignment{"bat": {Role: RoleBattery}},
			id:          "inverter",
			counting:    map[string]string{"charger": "bat"},
			roles:       map[string]Role{"bat": RoleBattery, "inv": ""},
			needed:      "inv",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			chains, assignments, needed := ChangeChains(c.chains, c.assignments, c.effective, c.id, c.next)
			for id, want := range c.counting {
				if got := chains[id].Counting; got != want {
					t.Errorf("counting of %s = %q, want %q", id, got, want)
				}
			}
			for point, want := range c.roles {
				if got := assignments[point].Role; got != want {
					t.Errorf("role of %s = %q, want %q", point, got, want)
				}
			}
			if got := strings.Join(needed, ","); got != c.needed {
				t.Errorf("role needed = %q, want %q", got, c.needed)
			}
		})
	}
}
