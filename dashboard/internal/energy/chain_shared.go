package energy

import (
	"math"
	"slices"
)

// SharedPoints maps each entity listed in two chains to both chain IDs, sorted.
func SharedPoints(chains map[string]Chain) map[string][2]string {
	owners := map[string][]string{}
	for _, id := range sortedChainIDs(chains) {
		seen := map[string]bool{}
		for _, point := range chains[id].Points {
			if seen[point] {
				continue
			}
			seen[point] = true
			owners[point] = append(owners[point], id)
		}
	}
	out := map[string][2]string{}
	for point, ids := range owners {
		if len(ids) == 2 {
			out[point] = [2]string{ids[0], ids[1]}
		}
	}
	return out
}

// towardSign is +1 when a positive reading of the chain flows toward the shared
// point, -1 when it flows away. auto and fixed_down: positive runs down the
// points. reversed and fixed_up: positive runs up. A shared point in the middle
// of a chain counts as reached from the upstream side. Returns 0 when the point
// is not part of the chain.
func towardSign(chain Chain, shared string) float64 {
	idx := slices.Index(chain.Points, shared)
	if idx < 0 {
		return 0
	}
	runsUp := chain.Direction == ChainDirectionReversed || chain.Direction == ChainDirectionFixedUp
	arrives := idx > 0
	if runsUp {
		arrives = idx < len(chain.Points)-1
	}
	if arrives {
		return 1
	}
	return -1
}

type sharedBranch struct {
	PowerW       float64 // reading next to the shared point, + into the battery
	Known        bool    // that reading is fresh
	LearnedLossW float64
	Learned      bool
	Discharges   bool // towardSign is -1
}

const (
	ShareSolo        = "solo"        // only this chain runs, a real measurement
	ShareDistributed = "distributed" // both run, the value is a share
	ShareIdle        = "idle"        // the other chain runs, or none
	SharePaused      = "paused"      // a neighbour is not fresh, no assignment
)

type sharedSplit struct {
	W     [2]float64 // + into the battery
	Share [2]string
}

// splitShared divides the measured value of the shared point between its two
// chains. V = p1 + p2 - B and Wi = pi - V*gi/(g1+g2). gi is the learned loss
// when both are learned and their sum is positive, otherwise |pi|. Only a
// distributed value is clamped so that it keeps the direction of its branch.
func splitShared(measuredW float64, branches [2]sharedBranch) sharedSplit {
	out := sharedSplit{Share: [2]string{ShareIdle, ShareIdle}}
	if !branches[0].Known || !branches[1].Known {
		out.Share = [2]string{SharePaused, SharePaused}
		return out
	}

	var runs [2]bool
	for i, b := range branches {
		runs[i] = math.Abs(b.PowerW) >= ChainMinInputW
	}
	switch {
	case runs[0] && runs[1]:
		return distributeShared(measuredW, branches)
	case runs[0] || runs[1]:
		i := 0
		if runs[1] {
			i = 1
		}
		out.W[i] = measuredW
		out.Share[i] = ShareSolo
		return out
	}

	// Nothing runs: standby discharge goes to the only branch that discharges.
	if measuredW < 0 && branches[0].Discharges != branches[1].Discharges {
		i := 0
		if branches[1].Discharges {
			i = 1
		}
		out.W[i] = measuredW
	}
	return out
}

func distributeShared(measuredW float64, branches [2]sharedBranch) sharedSplit {
	p := [2]float64{branches[0].PowerW, branches[1].PowerW}
	v := p[0] + p[1] - measuredW

	learnedSum := branches[0].LearnedLossW + branches[1].LearnedLossW
	useLearned := branches[0].Learned && branches[1].Learned && learnedSum > 0
	var g [2]float64
	for i, b := range branches {
		if useLearned {
			g[i] = math.Max(b.LearnedLossW, 0)
		} else {
			g[i] = math.Abs(p[i])
		}
	}
	total := g[0] + g[1]

	out := sharedSplit{Share: [2]string{ShareDistributed, ShareDistributed}}
	for i := range 2 {
		w := p[i] - v*g[i]/total
		// A charging branch never goes negative, a discharging one never positive.
		if branches[i].Discharges {
			w = math.Min(w, 0)
		} else {
			w = math.Max(w, 0)
		}
		out.W[i] = w
	}
	return out
}
