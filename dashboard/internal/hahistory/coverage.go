package hahistory

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
)

// learnPerRow is what one 5-minute row adds to a learning coverage bucket. The
// learning functions only need to know whether a bucket has data.
const learnPerRow = 5

// learnTier is the grid of the learning coverage. Its rows are read from the
// 5-minute statistics.
const (
	learnTier     = "1m"
	learnReadTier = "5m"
)

// browserTiers are the tiers offered to browsers.
var browserTiers = []string{"1m", "5m"}

// tally is the cached count of one series on one grid. counts is keyed by the
// start of the bucket in ms, at is the time in ms of the last refresh.
type tally struct {
	counts map[int64]int
	at     int64
}

// coverage keeps the coverage grids that the Home Assistant peer offers to
// browsers and to the learning functions. A refresh reads the whole window
// once and afterwards only the last two raster steps.
type coverage struct {
	now func() time.Time

	// mu guards browsers and learn. It is held during the reads of a refresh.
	mu       sync.Mutex
	browsers map[string]*tally // key: tier and series ID
	learn    map[string]*tally // key: series ID
}

func newCoverage(now func() time.Time) *coverage {
	return &coverage{now: now, browsers: map[string]*tally{}, learn: map[string]*tally{}}
}

// Reset drops all cached counts. The next refresh reads the whole window.
func (c *coverage) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.browsers = map[string]*tally{}
	c.learn = map[string]*tally{}
}

// Refresh returns the coverage offered to browsers for the announced series,
// and the coverage offered to the learning functions for all power entities
// and role:pv and role:battery_soc. Series without data are left out. A
// failed read returns an error and keeps the cache of the last refresh.
func (c *coverage) Refresh(ctx context.Context, r *reader, announced []historyexchange.Series) (browsers, learn historyexchange.Coverage, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	nowMs := c.now().UTC().UnixMilli()

	browsers = historyexchange.Coverage{}
	nextBrowsers := map[string]*tally{}
	for _, tier := range browserTiers {
		browsers[tier] = map[string]historyexchange.Census{}
		for _, s := range announced {
			key := tier + "|" + s.ID
			t, err := c.update(ctx, r, c.browsers[key], s.ID, tier, false, nowMs)
			if err != nil {
				return nil, nil, err
			}
			nextBrowsers[key] = t
			if census, ok := t.census(tier, nowMs); ok {
				browsers[tier][s.ID] = census
			}
		}
	}

	learn = historyexchange.Coverage{learnTier: map[string]historyexchange.Census{}}
	nextLearn := map[string]*tally{}
	for _, id := range learnSeries(r) {
		t, err := c.update(ctx, r, c.learn[id], id, learnTier, true, nowMs)
		if err != nil {
			return nil, nil, err
		}
		nextLearn[id] = t
		if census, ok := t.census(learnTier, nowMs); ok {
			learn[learnTier][id] = census
		}
	}

	c.browsers = nextBrowsers
	c.learn = nextLearn
	return browsers, learn, nil
}

// learnSeries lists the series of the learning coverage: every Home Assistant
// entity with a power unit, then role:pv and role:battery_soc.
func learnSeries(r *reader) []string {
	var ids []string
	for uniqueID, unit := range r.view.units {
		if _, ok := energy.PowerW("1", unit); ok {
			ids = append(ids, uniqueID)
		}
	}
	sort.Strings(ids)
	return append(ids, "role:pv", "role:battery_soc")
}

// update returns the tally of one series on the grid of tier at nowMs. Without
// a usable previous tally the whole window is read. Otherwise the counts before
// the buckets that were incomplete at the last refresh are kept, and only those
// buckets are read again.
func (c *coverage) update(ctx context.Context, r *reader, old *tally, series, tier string, learn bool, nowMs int64) (*tally, error) {
	start, step, _ := Raster(tier, nowMs)
	lastStart := nowMs / step * step
	from := start
	next := &tally{counts: map[int64]int{}, at: nowMs}
	if old != nil && old.at <= nowMs && old.at/step*step >= lastStart-step {
		// The rows before the end lag of the last refresh were still
		// incomplete, so their bucket is read again as well.
		from = maxInt64(start, minInt64(lastStart-step, (old.at-seriesEndLag.Milliseconds())/step*step))
		for bucket, n := range old.counts {
			if bucket >= start && bucket < from {
				next.counts[bucket] = n
			}
		}
	}

	readTier := tier
	if learn {
		readTier = learnReadTier
	}
	rows, err := r.Rows(ctx, series, readTier, time.UnixMilli(from).UTC(), time.UnixMilli(nowMs).UTC(), learn)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.TS < from || row.TS < start || row.TS >= nowMs {
			continue
		}
		bucket := row.TS / step * step
		if learn {
			next.counts[bucket] += learnPerRow
		} else {
			next.counts[bucket]++
		}
	}
	return next, nil
}

// census returns the coverage grid of the tally on the grid of tier at nowMs.
// ok is false when the series has no data in the window.
func (t *tally) census(tier string, nowMs int64) (historyexchange.Census, bool) {
	start, step, _ := Raster(tier, nowMs)
	n := int((nowMs - start + step - 1) / step)
	census := historyexchange.Census{From: start, Step: step, N: make([]int, n)}
	total := 0
	for k := range census.N {
		census.N[k] = t.counts[start+int64(k)*step]
		total += census.N[k]
	}
	return census, total > 0
}
