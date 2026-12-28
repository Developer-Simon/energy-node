package chainsuggest

import (
	"math"
	"sort"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
)

// Suggestion ist ein vorgeschlagenes Messketten-Paar. A steht netzseitig vorn,
// also mit dem hoeheren Mittelwert.
type Suggestion struct {
	A       string  `json:"a"`
	B       string  `json:"b"`
	DeviceA string  `json:"device_a"`
	DeviceB string  `json:"device_b"`
	R       float64 `json:"r"`
	Days    int     `json:"days"`
	Minutes int     `json:"minutes"`
	MeanAW  float64 `json:"mean_a_w"`
	MeanBW  float64 `json:"mean_b_w"`
	Edge    bool    `json:"edge"`
	ChainID string  `json:"chain_id,omitempty"`
	// CanShare is true when the point of the chain sits at one end of it and
	// the chain shares no point yet, so the point can start a second chain.
	CanShare bool `json:"can_share,omitempty"`
}

// candidate ist ein Vorschlag mit seinem Paarschluessel, dessen IDs die
// Sortierung nach Entitaets-ID tragen (lo kleiner als hi).
type candidate struct {
	s      Suggestion
	lo, hi string
}

// pairTotals fasst die Tagessummen eines Paares ueber das Fenster zusammen.
type pairTotals struct {
	days int
	sums
}

func (s *sums) add(o *sums) {
	s.n += o.n
	s.sa += o.sa
	s.sb += o.sb
	s.saa += o.saa
	s.sbb += o.sbb
	s.sab += o.sab
	s.sad += o.sad
}

// Suggestions liefert die Kettenvorschlaege aus den gesammelten Summen. edge
// meldet, ob eine Energie-Verbindung die beiden Geraete verbindet. Die Funktion
// veraendert nichts.
func (c *Collector) Suggestions(model energy.Model, edge func(deviceA, deviceB string) bool) []Suggestion {
	c.mu.Lock()
	defer c.mu.Unlock()

	totals := map[pairKey]*pairTotals{}
	for key, s := range c.sums {
		pk := pairKey{a: key.a, b: key.b}
		t := totals[pk]
		if t == nil {
			t = &pairTotals{}
			totals[pk] = t
		}
		t.days++
		t.add(s)
	}

	shared := energy.SharedPoints(model.Chains)
	var cands []candidate
	for pk, t := range totals {
		if c.dismissed[pk] {
			continue
		}
		if t.days < c.th.MinDays || t.n < c.th.MinActiveMinutes {
			continue
		}
		devA, okA := c.owner[pk.a]
		devB, okB := c.owner[pk.b]
		if !okA || !okB {
			continue
		}
		chainA, chainValA, inA := model.ChainOf(pk.a)
		chainB, chainValB, inB := model.ChainOf(pk.b)
		if inA && inB {
			continue
		}
		chainID, chainVal, inPoint := "", energy.Chain{}, ""
		if inA {
			chainID, chainVal, inPoint = chainA, chainValA, pk.a
		}
		if inB {
			chainID, chainVal, inPoint = chainB, chainValB, pk.b
		}
		// A point that already shares two chains takes no further suggestion.
		if _, ok := shared[inPoint]; inPoint != "" && ok {
			continue
		}
		canShare := inPoint != "" && atChainEnd(chainVal, inPoint) && !sharesAny(chainVal, shared)

		isEdge := edge != nil && edge(devA, devB)
		minR := c.th.MinR
		if isEdge {
			minR = c.th.MinREdge
		}

		n := float64(t.n)
		ma, mb := t.sa/n, t.sb/n
		varA := t.saa/n - ma*ma
		varB := t.sbb/n - mb*mb
		if math.Sqrt(math.Max(varA, 0)) < c.th.MinStdW || math.Sqrt(math.Max(varB, 0)) < c.th.MinStdW {
			continue
		}
		if t.sad/n < c.th.MinMeanAbsDiffW {
			continue
		}
		hi, lo := math.Max(ma, mb), math.Min(ma, mb)
		if hi <= 0 || lo/hi < c.th.MinRatio {
			continue
		}
		den := (n*t.saa - t.sa*t.sa) * (n*t.sbb - t.sb*t.sb)
		if den <= 0 {
			continue
		}
		r := (n*t.sab - t.sa*t.sb) / math.Sqrt(den)
		if math.IsNaN(r) || math.IsInf(r, 0) || r < minR {
			continue
		}

		s := Suggestion{
			A: pk.a, B: pk.b, DeviceA: devA, DeviceB: devB,
			R: r, Days: t.days, Minutes: t.n,
			MeanAW: ma, MeanBW: mb,
			Edge: isEdge, ChainID: chainID, CanShare: canShare,
		}
		if mb > ma {
			s.A, s.B = s.B, s.A
			s.DeviceA, s.DeviceB = s.DeviceB, s.DeviceA
			s.MeanAW, s.MeanBW = s.MeanBW, s.MeanAW
		}
		cands = append(cands, candidate{s: s, lo: pk.a, hi: pk.b})
	}

	// Sortierung: Kante zuerst, dann r absteigend, dann die Entitaets-IDs als
	// Zeichenketten aufsteigend (vor dem Tausch nach Mittelwert).
	sort.Slice(cands, func(i, j int) bool {
		x, y := cands[i], cands[j]
		if x.s.Edge != y.s.Edge {
			return x.s.Edge
		}
		if x.s.R != y.s.R {
			return x.s.R > y.s.R
		}
		if x.lo != y.lo {
			return x.lo < y.lo
		}
		return x.hi < y.hi
	})

	// Der beste Vorschlag gewinnt, eine Entitaet erscheint hoechstens einmal.
	used := map[string]bool{}
	out := []Suggestion{}
	for _, cd := range cands {
		s := cd.s
		if len(out) >= c.th.MaxSuggestions {
			break
		}
		if used[s.A] || used[s.B] {
			continue
		}
		used[s.A], used[s.B] = true, true
		s.R = round(s.R, 3)
		s.MeanAW = round(s.MeanAW, 1)
		s.MeanBW = round(s.MeanBW, 1)
		out = append(out, s)
	}
	return out
}

// atChainEnd reports whether the point is the first or the last point of the chain.
func atChainEnd(chain energy.Chain, point string) bool {
	n := len(chain.Points)
	return n > 0 && (chain.Points[0] == point || chain.Points[n-1] == point)
}

// sharesAny reports whether one point of the chain is shared with another chain.
func sharesAny(chain energy.Chain, shared map[string][2]string) bool {
	for _, point := range chain.Points {
		if _, ok := shared[point]; ok {
			return true
		}
	}
	return false
}

func round(x float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(x*p) / p
}
