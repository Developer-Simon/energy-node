package hahistory

import (
	"math"
	"sort"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
)

// rasterSpec mirrors rasterFor in httpapi/history_exchange.go. Both sides
// must carry the same numbers, or the coverage grids do not line up.
type rasterSpec struct {
	step   int64
	window int64
}

var rasters = map[string]rasterSpec{
	"1m": {step: 3_600_000, window: 7 * 24 * 3_600_000},
	"5m": {step: 21_600_000, window: 30 * 24 * 3_600_000},
}

// Raster returns the start and step of the coverage grid for tier at now (ms).
// Only 1m and 5m have a grid here, every other tier reports ok false.
func Raster(tier string, now int64) (from, step int64, ok bool) {
	spec, known := rasters[tier]
	if !known {
		return 0, 0, false
	}
	return (now - spec.window) / spec.step * spec.step, spec.step, true
}

// Bucketize turns state changes into time-weighted buckets of step length over
// [from, to). A value holds until the next change, the last one until to. Only
// buckets that lie wholly inside [from, to) are returned, because a partial
// bucket would stay incomplete for good. Changes without a measured value end
// the value before them, so gaps produce no rows. Series and U stay empty.
// changes must be sorted by time.
func Bucketize(changes []Change, from, to time.Time, step time.Duration) []historyexchange.Row {
	stepMs := step.Milliseconds()
	if stepMs <= 0 || len(changes) == 0 {
		return nil
	}
	fromMs, toMs := from.UnixMilli(), to.UnixMilli()
	// Times are after 1970, so plain integer division rounds the way we need.
	first := (fromMs + stepMs - 1) / stepMs * stepMs
	last := toMs / stepMs * stepMs
	if last <= first {
		return nil
	}

	type slot struct {
		min, max, weighted, duration float64 // duration in ms
	}
	acc := map[int64]*slot{}
	for index, change := range changes {
		if !change.OK {
			continue
		}
		begin := change.At.UnixMilli()
		if begin < first {
			begin = first
		}
		until := toMs
		if index+1 < len(changes) {
			until = changes[index+1].At.UnixMilli()
		}
		finish := until
		if finish > last {
			finish = last
		}
		if finish <= begin {
			continue
		}
		value := change.Value
		for bucket := begin / stepMs * stepMs; bucket < finish; bucket += stepMs {
			overlap := minInt64(finish, bucket+stepMs) - maxInt64(begin, bucket)
			if overlap <= 0 {
				continue
			}
			entry := acc[bucket]
			if entry == nil {
				entry = &slot{min: value, max: value}
				acc[bucket] = entry
			}
			entry.min = math.Min(entry.min, value)
			entry.max = math.Max(entry.max, value)
			entry.weighted += value * float64(overlap)
			entry.duration += float64(overlap)
		}
	}

	buckets := make([]int64, 0, len(acc))
	for bucket := range acc {
		buckets = append(buckets, bucket)
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i] < buckets[j] })

	rows := make([]historyexchange.Row, 0, len(buckets))
	for _, bucket := range buckets {
		entry := acc[bucket]
		rows = append(rows, historyexchange.Row{
			TS:  bucket,
			Min: entry.min,
			Max: entry.max,
			Avg: math.Round(entry.weighted/entry.duration*1e6) / 1e6,
			N:   1,
		})
	}
	return rows
}

// CensusOf counts the timestamps (ms) per bucket of the grid that starts at
// from with step length and ends at now. Timestamps outside [from, now) are
// ignored, as in the coverage grid of the server.
func CensusOf(ts []int64, from, step, now int64) historyexchange.Census {
	census := historyexchange.Census{From: from, Step: step, N: []int{}}
	if step <= 0 || now <= from {
		return census
	}
	buckets := (now - from + step - 1) / step
	counts := make([]int, buckets)
	for _, moment := range ts {
		if moment < from || moment >= now {
			continue
		}
		counts[(moment-from)/step]++
	}
	census.N = counts
	return census
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
