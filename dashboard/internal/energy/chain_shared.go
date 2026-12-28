package energy

import (
	"maps"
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

// sharedState is what one chain learns about its shared point.
type sharedState struct {
	with     string  // ID of the other chain
	share    string  // ShareSolo, ShareDistributed, ShareIdle or SharePaused
	measured float64 // reading of the shared point, + into the battery
	flow     string  // flow of this chain, down, up or idle

	entity         string  // entity ID of the shared point
	neighbour      int     // index of the neighbour in this chain
	neighbourFresh bool    // the neighbour reads fresh
	neighbourLabel string  // label of the neighbour
	sign           float64 // towardSign of this chain
	into           float64 // neighbour power into the shared point, minus its learned loss
}

// sharedNeighbour returns the index of the point next to the shared point on
// the side the flow arrives from. sign is towardSign of the chain and shared
// point.
func sharedNeighbour(chain Chain, idx int, sign float64) int {
	runsUp := chain.Direction == ChainDirectionReversed || chain.Direction == ChainDirectionFixedUp
	if (sign > 0) != runsUp {
		return idx - 1
	}
	return idx + 1
}

// applySharedPoints splits every shared point once and writes the share of
// each chain into its points, keyed by chain ID and point index. It returns
// the shared state per chain and point index. A shared point that is not fresh
// or whose neighbour of a chain is not fresh pauses the split.
func applySharedPoints(chains map[string]Chain, points map[string][]ChainPointState, insight ChainInsight) map[string]map[int]sharedState {
	out := map[string]map[int]sharedState{}
	for entity, pair := range SharedPoints(chains) {
		var branches [2]sharedBranch
		var idx, neighbour [2]int
		var signs [2]float64
		for i, id := range pair {
			chain := chains[id]
			idx[i] = slices.Index(chain.Points, entity)
			signs[i] = towardSign(chain, entity)
			neighbour[i] = sharedNeighbour(chain, idx[i], signs[i])
			near := points[id][neighbour[i]]

			p := near.Value * signs[i]
			if chain.Direction == ChainDirectionFixedDown || chain.Direction == ChainDirectionFixedUp {
				p = math.Abs(near.Value) * signs[i]
			}
			src, dst := near.EntityID, entity
			if p < 0 {
				src, dst = entity, near.EntityID
			}
			branch := sharedBranch{PowerW: p, Known: near.Freshness == "fresh", Discharges: signs[i] < 0}
			if insight != nil {
				seg := insight.Segment(src, dst, math.Abs(p))
				branch.Learned, branch.LearnedLossW = seg.Learned, seg.LossW
			}
			branches[i] = branch
		}

		shared := points[pair[0]][idx[0]]
		split := sharedSplit{Share: [2]string{SharePaused, SharePaused}}
		if shared.Freshness == "fresh" {
			split = splitShared(shared.Value, branches)
		}

		for i, id := range pair {
			point := &points[id][idx[i]]
			if split.Share[i] != SharePaused {
				value := split.W[i] * signs[i]
				if split.W[i] == 0 {
					value = 0
				}
				point.Value = value
			}
			point.SharedWith = pair[1-i]
			point.Share = split.Share[i]
			point.MeasuredW = shared.Value

			if out[id] == nil {
				out[id] = map[int]sharedState{}
			}
			into := branches[i].PowerW
			if branches[i].Learned {
				into -= branches[i].LearnedLossW
			}
			// A charging side never goes negative, a discharging one never
			// positive, the same rule as distributeShared.
			if branches[i].Discharges {
				into = math.Min(into, 0)
			} else {
				into = math.Max(into, 0)
			}
			out[id][idx[i]] = sharedState{
				with:           pair[1-i],
				share:          split.Share[i],
				measured:       shared.Value,
				flow:           sharedFlow(branches[i], split.W[i], idx[i], neighbour[i]),
				entity:         entity,
				neighbour:      neighbour[i],
				neighbourFresh: branches[i].Known,
				neighbourLabel: points[id][neighbour[i]].Label,
				sign:           signs[i],
				into:           into,
			}
		}
	}
	return out
}

// sharedSide returns the shared state of the entity in the chain.
func sharedSide(all map[string]map[int]sharedState, chainID, entity string) (sharedState, bool) {
	for _, st := range all[chainID] {
		if st.entity == entity {
			return st, true
		}
	}
	return sharedState{}, false
}

// sharedCountingSubstitute is the substitute of a counting shared point that
// is not fresh: the sum of both neighbours toward the point, each corrected by
// its learned loss. Both neighbours must be fresh. It is the same value in both
// chains, the label names the neighbour of the lower chain ID first.
func sharedCountingSubstitute(all map[string]map[int]sharedState, chainID string, points []ChainPointState, countIdx int) (chainSubstitute, string, bool) {
	own := all[chainID][countIdx]
	other, ok := sharedSide(all, own.with, own.entity)
	if !ok || !own.neighbourFresh || !other.neighbourFresh {
		return chainSubstitute{}, "", false
	}
	first, second := points[own.neighbour].Label, other.neighbourLabel
	if chainID > own.with {
		first, second = second, first
	}
	sub := chainSubstitute{value: own.into + other.into, label: first + " + " + second}
	return sub, points[own.neighbour].EntityID, true
}

// sharedNeighbourSubstitute is the substitute of a counting point next to a
// shared point. The shared point is the source: its measured value minus the
// neighbour of the other chain, in the sign of this chain. Needs the shared
// point and the other neighbour fresh. The result is corrected by the learned
// loss on the way.
func sharedNeighbourSubstitute(insight ChainInsight, chain Chain, all map[int]sharedState, global map[string]map[int]sharedState, points []ChainPointState, countIdx int) (chainSubstitute, string, bool) {
	for idx, st := range all {
		if st.neighbour != countIdx {
			continue
		}
		if points[idx].Freshness != "fresh" {
			return chainSubstitute{}, "", false
		}
		other, ok := sharedSide(global, st.with, st.entity)
		if !ok || !other.neighbourFresh {
			return chainSubstitute{}, "", false
		}
		raw := st.sign * (points[idx].MeasuredW - other.into)
		flow := chainFlow(chain.Direction, raw, true)
		value := correctedSubstitute(insight, chain.Points, idx, countIdx, flow, raw)
		return chainSubstitute{value: value, label: points[idx].Label}, points[idx].EntityID, true
	}
	return chainSubstitute{}, "", false
}

// sharedFlow derives the flow of a shared chain from its neighbour. A neighbour
// at or above ChainMinInputW flows toward the shared point, one at or below
// minus ChainMinInputW away from it. Below that, a branch that carries a
// standby discharge flows away, any other branch is idle. A neighbour that is
// not fresh leaves the chain idle.
func sharedFlow(b sharedBranch, w float64, idx, neighbour int) string {
	if !b.Known {
		return "idle"
	}
	toward, away := "up", "down"
	if neighbour < idx {
		toward, away = "down", "up"
	}
	switch {
	case b.PowerW >= ChainMinInputW:
		return toward
	case b.PowerW <= -ChainMinInputW:
		return away
	case w != 0:
		return away
	}
	return "idle"
}

// ChangeChains applies a create, update or delete (next nil) of chain id and
// aligns the counting point of the chain it shares a point with. It returns
// the new chains, the new assignments and the entities that lost their role
// without a new one. The input is not changed.
//
// The counting rule: when the chain already shared the point and its counting
// point changed, the partner follows. Otherwise the changed chain follows the
// partner. A chain that stops counting the shared point counts its other end.
func ChangeChains(chains map[string]Chain, assignments, effective map[string]Assignment, id string, next *Chain) (map[string]Chain, map[string]Assignment, []string) {
	prev, hadPrev := chains[id]
	out := maps.Clone(chains)
	var prevPtr, nextPtr *Chain
	if hadPrev {
		p := prev
		prevPtr = &p
	}
	if next != nil {
		n := *next
		nextPtr = &n
	}

	var shared, partnerID string
	var partnerOld, partner Chain
	paired, followed := false, false
	if nextPtr != nil {
		shared, partnerID, paired = chainPartner(chains, id, nextPtr.Points)
	}
	if paired {
		partnerOld = chains[partnerID]
		partner = partnerOld
		prevShares := hadPrev && slices.Contains(prev.Points, shared)
		if prevShares && prev.Counting != nextPtr.Counting {
			if nextPtr.Counting == shared {
				partner.Counting = shared
			} else if partner.Counting == shared {
				partner.Counting = otherEnd(partner, shared)
			}
		} else if partner.Counting == shared {
			nextPtr.Counting = shared
		} else if nextPtr.Counting == shared {
			nextPtr.Counting = otherEnd(*nextPtr, shared)
			followed = true
		}
		out[partnerID] = partner
	}
	if nextPtr != nil {
		out[id] = *nextPtr
	} else {
		delete(out, id)
	}

	a := assignments
	if paired && partner.Counting != partnerOld.Counting {
		a, _ = ApplyChainChange(a, effective, &partnerOld, &partner)
	}
	a, roleNeeded := ApplyChainChange(a, effective, prevPtr, nextPtr)

	// A point that leaves this chain but stays in another one keeps its role.
	if prevPtr != nil {
		for _, point := range prevPtr.Points {
			if nextPtr != nil && slices.Contains(nextPtr.Points, point) {
				continue
			}
			if !pointInOtherChain(out, id, point) {
				continue
			}
			restoreEntry(a, assignments, point)
			roleNeeded = slices.DeleteFunc(roleNeeded, func(p string) bool { return p == point })
			if nextPtr != nil && point == prevPtr.Counting {
				setRole(a, effective, nextPtr.Counting, "")
			}
		}
	}

	if paired {
		movedAway := partnerOld.Counting == shared || (hadPrev && prev.Counting == shared)
		if nextPtr.Counting == shared {
			if isBatteryFamily(effective[shared].Role) || isBatteryFamily(effective[partnerOld.Counting].Role) || (hadPrev && isBatteryFamily(effective[prev.Counting].Role)) {
				setRole(a, effective, shared, RoleBattery)
			}
		} else if movedAway {
			switch {
			case effective[shared].Role == RoleGrid:
				for _, point := range []string{nextPtr.Counting, partner.Counting} {
					setRole(a, effective, point, "")
					if !slices.Contains(roleNeeded, point) {
						roleNeeded = append(roleNeeded, point)
					}
				}
			case isBatteryFamily(effective[shared].Role):
				setRole(a, effective, nextPtr.Counting, splitRole(*nextPtr, shared))
				setRole(a, effective, partner.Counting, splitRole(partner, shared))
			}
		}
	}
	// The point the follow rule moved the counting to must not stay without a
	// role unlisted.
	if followed && a[nextPtr.Counting].Role == "" && !slices.Contains(roleNeeded, nextPtr.Counting) {
		roleNeeded = append(roleNeeded, nextPtr.Counting)
	}
	return out, a, roleNeeded
}

// chainPartner returns the first point of points that another chain than id
// also lists, and the ID of that chain.
func chainPartner(chains map[string]Chain, id string, points []string) (string, string, bool) {
	for _, other := range sortedChainIDs(chains) {
		if other == id {
			continue
		}
		for _, point := range points {
			if slices.Contains(chains[other].Points, point) {
				return point, other, true
			}
		}
	}
	return "", "", false
}

// otherEnd returns the end of the chain that is not the given end point.
func otherEnd(chain Chain, point string) string {
	if chain.Points[0] == point {
		return chain.Points[len(chain.Points)-1]
	}
	return chain.Points[0]
}

// splitRole is the battery role of a counting point that is not the shared
// battery: charge when a positive reading flows into the battery.
func splitRole(chain Chain, shared string) Role {
	if towardSign(chain, shared) > 0 {
		return RoleBatteryCharge
	}
	return RoleBatteryDischarge
}

func isBatteryFamily(role Role) bool {
	return role == RoleBattery || role == RoleBatteryCharge || role == RoleBatteryDischarge
}

func pointInOtherChain(chains map[string]Chain, id, point string) bool {
	for other, chain := range chains {
		if other != id && slices.Contains(chain.Points, point) {
			return true
		}
	}
	return false
}

// restoreEntry puts back the assignment the point had before the change, or
// removes the entry when it had none.
func restoreEntry(a, original map[string]Assignment, point string) {
	if orig, ok := original[point]; ok {
		a[point] = orig
	} else {
		delete(a, point)
	}
}

// setRole sets the role of the point and keeps its scale and invert.
func setRole(a map[string]Assignment, effective map[string]Assignment, point string, role Role) {
	entry := entryFor(a, effective, point)
	entry.Role = role
	a[point] = entry
}
