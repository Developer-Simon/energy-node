package hahistory

import (
	"math"
	"sort"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
)

// rowIndex maps a statistic ID and an hour start (Unix seconds) to its row.
type rowIndex map[string]map[int64]StatRow

func indexRows(in map[string][]StatRow) rowIndex {
	out := rowIndex{}
	for id, rows := range in {
		m := make(map[int64]StatRow, len(rows))
		for _, r := range rows {
			m[r.Start.Unix()] = r
		}
		out[id] = m
	}
	return out
}

// counterSum adds the hourly change in Wh of ids at start. ok is false when a
// counter has no row, no change, a non-finite change or a negative change (a
// reset), and when the group is empty.
func (ix rowIndex) counterSum(ids []string, start int64) (float64, bool) {
	if len(ids) == 0 {
		return 0, false
	}
	sum := 0.0
	for _, id := range ids {
		row, ok := ix[id][start]
		if !ok || row.Change == nil {
			return 0, false
		}
		change := *row.Change
		if math.IsNaN(change) || math.IsInf(change, 0) || change < 0 {
			return 0, false
		}
		sum += change
	}
	return sum, true
}

// hoursOf lists the hour starts of all rows, ascending.
func hoursOf(sets ...map[string][]StatRow) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, set := range sets {
		for _, rows := range set {
			for _, r := range rows {
				h := r.Start.Unix()
				if !seen[h] {
					seen[h] = true
					out = append(out, h)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// HourRecords turns the hourly statistics into energy hours in kWh. means holds
// the mean power in W per entity_id, counters the hourly change in Wh per
// statistic ID. Each hour starts from the means, then every counter group
// that is complete replaces its share. An incomplete group keeps the means.
// An hour without a grid value is dropped when a grid role is assigned.
func HourRecords(v View, means, counters map[string][]StatRow, c Counters) []energystats.HARecord {
	meanIx := indexRows(means)
	counterIx := indexRows(counters)
	cfg := v.resolver.Interpretation()

	var out []energystats.HARecord
	for _, start := range hoursOf(means, counters) {
		hour := time.Unix(start, 0).UTC()

		values := map[string]float64{}
		for id, rows := range meanIx {
			row, ok := rows[start]
			if !ok || row.Mean == nil || math.IsNaN(*row.Mean) || math.IsInf(*row.Mean, 0) {
				continue
			}
			values[id] = *row.Mean
		}
		snap := v.At(hour, values)
		if snap.Values == nil {
			snap.Values = map[energy.Role]float64{}
		}

		// Producer categories sit inside the PV counter, so pv keeps the rest.
		producers := 0.0
		storage := []energy.Role{}
		for id, category := range snap.Categories {
			switch category.Base {
			case energy.CategoryProducer:
				producers += snap.Values[energy.CustomRole(id)]
			case energy.CategoryStorage:
				storage = append(storage, energy.CustomRole(id))
			}
		}
		if pv, ok := counterIx.counterSum(c.Solar, start); ok {
			snap.Values[energy.RolePV] = math.Max(pv-producers, 0)
		}

		from, okFrom := counterIx.counterSum(c.GridFrom, start)
		to, okTo := counterIx.counterSum(c.GridTo, start)
		if okFrom && okTo {
			delete(snap.Values, energy.RoleGrid)
			snap.Values[energy.RoleGridImport] = from
			snap.Values[energy.RoleGridExport] = to
		}

		discharge, okDischarge := counterIx.counterSum(c.BatteryFrom, start)
		charge, okCharge := counterIx.counterSum(c.BatteryTo, start)
		if okDischarge && okCharge {
			// The storage categories are part of the battery counters.
			for _, role := range storage {
				delete(snap.Values, role)
			}
			delete(snap.Values, energy.RoleBattery)
			snap.Values[energy.RoleBatteryCharge] = charge
			snap.Values[energy.RoleBatteryDischarge] = discharge
		}

		if v.HasGrid() && !snap.HasValue("grid") && !snap.HasValue("grid_import") && !snap.HasValue("grid_export") {
			continue
		}

		power := energystats.PowerOf(snap.WithInterpretation(cfg))
		roles := make([]string, 0, len(power))
		for role := range power {
			roles = append(roles, role)
		}
		sort.Strings(roles)
		for _, role := range roles {
			// A mean in W over one hour is Wh, the records are kWh.
			out = append(out, energystats.HARecord{Hour: hour, Role: role, KWh: power[role] / 1000})
		}
	}
	return out
}
