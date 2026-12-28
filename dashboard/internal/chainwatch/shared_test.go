package chainwatch

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
)

// sharedPoint is a fresh point shared with the chain partner. shareW is the
// share of this chain, measuredW the reading of the point itself.
func sharedPoint(id string, shareW, measuredW float64, share, partner string) energy.ChainPointState {
	p := testPoint(id, shareW)
	p.SharedWith = partner
	p.Share = share
	p.MeasuredW = measuredW
	return p
}

// withID returns cs under the chain ID id.
func withID(id string, cs energy.ChainState) energy.ChainState {
	cs.ID = id
	return cs
}

// signOf returns the sign counters of source-target.
func signOf(tb *Table, source, target string) (agree, opposite int) {
	entry := tb.pairs[energystats.ChainPair{Source: source, Target: target}]
	if entry == nil {
		return 0, 0
	}
	return entry.Agree, entry.Opposite
}

func TestSharedDistributedTeachesNothing(t *testing.T) {
	for _, share := range []string{energy.ShareDistributed, energy.SharePaused} {
		t.Run(share, func(t *testing.T) {
			r := newRig()
			r.feed(t0, 0, 5*time.Minute, buildChain("down", "a", testPoint("a", 300), sharedPoint("s", 150, 300, share, "c2")))
			if n := totalN(r.tb, "a", "s"); n != 0 {
				t.Fatalf("N = %d, want 0", n)
			}
			if agree, opposite := signOf(r.tb, "a", "s"); agree+opposite != 0 {
				t.Fatalf("sign counters = %d, %d, want 0", agree, opposite)
			}
		})
	}

	t.Run(energy.ShareSolo, func(t *testing.T) {
		r := newRig()
		r.feed(t0, 0, 5*time.Minute, buildChain("down", "a", testPoint("a", 300), sharedPoint("s", 300, 300, energy.ShareSolo, "c2")))
		if n := totalN(r.tb, "a", "s"); n == 0 {
			t.Fatal("N = 0 for a solo shared segment, want learning")
		}
		if agree, opposite := signOf(r.tb, "a", "s"); agree+opposite == 0 {
			t.Fatal("sign counters stay 0 for a solo shared segment")
		}
	})
}

func TestSharedDistributedRaisesNoFinding(t *testing.T) {
	// The share 0.3 W reads as zero, next to 300 W, a unit ratio of 1000, and
	// the loss of 299.7 W lies outside the band. Every detector would fire.
	build := func(share string) energy.ChainState {
		cs := buildChain("down", "a", testPoint("a", 300), sharedPoint("s", 0.3, 300, share, "c2"))
		cs.Segments[0].Normal = narrowBand
		return cs
	}

	solo := newRig()
	solo.feed(t0, 0, 40*time.Minute, build(energy.ShareSolo))
	if len(solo.m.Findings(testChainID)) == 0 {
		t.Fatal("solo shared segment raises no finding, the case does not test anything")
	}

	for _, share := range []string{energy.ShareDistributed, energy.SharePaused} {
		r := newRig()
		r.feed(t0, 0, 40*time.Minute, build(share))
		if got := r.m.Findings(testChainID); len(got) != 0 {
			t.Fatalf("%s: Findings = %v, want none", share, got)
		}
	}
}

func TestSharedFrozenUsesMeasuredValue(t *testing.T) {
	t.Run("measured value still, share moves", func(t *testing.T) {
		r := newRig()
		for off := time.Duration(0); off <= 20*time.Minute; off += sampleEvery {
			i := int(off / sampleEvery)
			a, share := 80.0, 40.0
			if i%2 == 1 {
				a, share = 160, 60
			}
			r.observe(t0.Add(off), buildChain("down", "a", testPoint("a", a), sharedPoint("s", share, 200, energy.ShareDistributed, "c2")))
		}
		got := frozenFindings(r)
		if len(got) != 1 || got[0].From != "s" {
			t.Fatalf("frozen = %v, want one on s", got)
		}
	})

	t.Run("share still, measured value moves", func(t *testing.T) {
		r := newRig()
		for off := time.Duration(0); off <= 20*time.Minute; off += sampleEvery {
			i := int(off / sampleEvery)
			a, measured := 80.0, 200.0
			if i%2 == 1 {
				a, measured = 160, 180
			}
			r.observe(t0.Add(off), buildChain("down", "a", testPoint("a", a), sharedPoint("s", 50, measured, energy.ShareDistributed, "c2")))
		}
		if got := frozenFindings(r); len(got) != 0 {
			t.Fatalf("frozen = %v with the measured value moving, want none", got)
		}
	})
}

func TestSharedFrozenReportedOnce(t *testing.T) {
	r := newRig()
	for off := time.Duration(0); off <= 20*time.Minute; off += sampleEvery {
		i := int(off / sampleEvery)
		a, b := 80.0, 90.0
		if i%2 == 1 {
			a, b = 160, 40
		}
		c1 := withID("c1", buildChain("down", "a", testPoint("a", a), sharedPoint("s", 40, 200, energy.ShareDistributed, "c2")))
		c2 := withID("c2", buildChain("down", "b", sharedPoint("s", 160, 200, energy.ShareDistributed, "c1"), testPoint("b", b)))
		r.observe(t0.Add(off), c1, c2)
	}

	var frozen []energy.ChainFinding
	for _, f := range r.m.AllFindings() {
		if f.Kind == energy.FindingFrozen {
			frozen = append(frozen, f)
		}
	}
	if len(frozen) != 1 || frozen[0].ChainID != "c1" || frozen[0].From != "s" {
		t.Fatalf("AllFindings frozen = %v, want one on s in c1", frozen)
	}
	if got := r.m.Findings("c2"); len(got) != 0 {
		t.Fatalf("Findings(c2) = %v, want none", got)
	}
	if n := totalN(r.tb, "a", "s") + totalN(r.tb, "s", "b"); n != 0 {
		t.Fatalf("learned %d samples while the shared point is frozen, want 0", n)
	}
}

func TestSharingResetsPair(t *testing.T) {
	pair := energystats.ChainPair{Source: "a", Target: "b"}
	a := testPoint("a", 300)
	plain := testPoint("b", 290)
	shared := plain
	shared.SharedWith = "c2"
	shared.Share = energy.ShareSolo

	learn := func(tb *Table) {
		for i := 0; i < 40; i++ {
			tb.Learn(pair, 300, 300, 290, t0)
		}
		tb.countSign(pair, a, testPoint("b", -290))
	}
	empty := func(tb *Table, step string) {
		t.Helper()
		if n := totalN(tb, "a", "b"); n != 0 {
			t.Fatalf("%s: N = %d, want 0", step, n)
		}
		if _, opposite := signOf(tb, "a", "b"); opposite != 0 {
			t.Fatalf("%s: opposite = %d, want 0", step, opposite)
		}
	}

	tb := NewTable()
	tb.syncPair(pair, a, plain, t0)
	learn(tb)
	if totalN(tb, "a", "b") == 0 {
		t.Fatal("setup learned nothing")
	}
	tb.syncPair(pair, a, shared, t0)
	empty(tb, "sharing")

	learn(tb)
	tb.syncPair(pair, a, plain, t0)
	empty(tb, "unsharing")

	learn(tb)
	shared.Share = energy.ShareDistributed
	tb.syncPair(pair, a, shared, t0)
	learn(tb)
	before := totalN(tb, "a", "b")
	path := filepath.Join(t.TempDir(), "learned.json")
	if err := tb.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded := Load(path, nil)
	loaded.syncPair(pair, a, shared, t0)
	if got := totalN(loaded, "a", "b"); got != before {
		t.Fatalf("restart with a saved shared pair: N = %d, want %d", got, before)
	}
}

func TestSharedSignSuggestsNeighbour(t *testing.T) {
	cs := buildChain("down", "a", testPoint("a", 300), testPoint("b", 290), sharedPoint("s", 280, 290, energy.ShareSolo, "c2"))
	v := newChainView(&cs)
	for _, s := range v.segments {
		if got := signTarget(v, s); got == "s" {
			t.Fatalf("segment %s-%s suggests inverting the shared point", s.a.EntityID, s.b.EntityID)
		}
	}
	// The segment b-s has the shared point farther from the counting point,
	// the suggestion goes to b instead.
	if got := signTarget(v, v.segments[1]); got != "b" {
		t.Fatalf("segment b-s suggests %q, want b", got)
	}
}
