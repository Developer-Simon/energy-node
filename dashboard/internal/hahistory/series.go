package hahistory

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
)

const (
	// seriesEndLag keeps the newest bucket clear of data that Home Assistant
	// still writes.
	seriesEndLag = 30 * time.Second
	// roleTTL is how long computed role values of one tier and day are kept.
	roleTTL = 60 * time.Second
	// roleDays is the most days of role values kept at once.
	roleDays = 8
)

// tierSpec is the bucket length and the look-back window of a tier.
type tierSpec struct {
	step   time.Duration
	window time.Duration
}

var seriesTiers = map[string]tierSpec{
	"1m": {step: time.Minute, window: 7 * 24 * time.Hour},
	"5m": {step: 5 * time.Minute, window: 30 * 24 * time.Hour},
}

// roleFrame holds the role series of one bucket. pv is Balance.PV, the value
// the learning functions take for role:pv.
type roleFrame struct {
	ts     int64
	series map[string]float64
	pv     float64
}

// roleDay is the cached role values of one tier and UTC day. It covers the
// window [from, to) that was computed.
type roleDay struct {
	at       time.Time
	from, to time.Time
	frames   []roleFrame
}

// reader answers the history of one series. Entity series come from the
// states or the 5-minute statistics of the entity, role series from the
// energy model evaluated with the values of each bucket.
type reader struct {
	client   Client
	view     View
	entityID func(string) (string, bool)
	now      func() time.Time

	// mu guards days. It is never held during I/O.
	mu   sync.Mutex
	days map[string]roleDay
}

func newReader(c Client, v View, entityID func(string) (string, bool), now func() time.Time) *reader {
	return &reader{client: c, view: v, entityID: entityID, now: now, days: map[string]roleDay{}}
}

// Rows returns the rows of series in tier for [from, to), sorted by time. The
// newest bucket ends 30 s before now. With learn set, the rows follow the
// rules for the learning functions: entities as absolute watts, role:pv from
// the balance. Unknown series or tiers give nil without an error.
func (r *reader) Rows(ctx context.Context, series, tier string, from, to time.Time, learn bool) ([]historyexchange.Row, error) {
	spec, known := seriesTiers[tier]
	if !known || r.entityID == nil {
		return nil, nil
	}
	from, to, ok := r.window(spec, from, to)
	if !ok {
		return nil, nil
	}
	if strings.HasPrefix(series, haPrefix) {
		return r.entityRows(ctx, series, tier, from, to, learn)
	}
	if !strings.HasPrefix(series, "role:") {
		return nil, nil
	}
	if learn && series != "role:pv" && series != "role:battery_soc" {
		return nil, nil
	}
	frames, err := r.roleFrames(ctx, tier, from, to)
	if err != nil {
		return nil, err
	}
	var out []historyexchange.Row
	for _, frame := range frames {
		value, ok := frame.series[series]
		if !ok {
			continue
		}
		if learn && series == "role:pv" {
			value = frame.pv
		}
		out = append(out, historyexchange.Row{
			Series: series, TS: frame.ts, Min: value, Max: value, Avg: value, N: 1, U: roleUnit(series),
		})
	}
	return out, nil
}

// window clips [from, to) to the tier window and to the end lag. ok is false
// when nothing is left.
func (r *reader) window(spec tierSpec, from, to time.Time) (time.Time, time.Time, bool) {
	now := r.now().UTC()
	if end := now.Add(-seriesEndLag); to.After(end) {
		to = end
	}
	if floor := now.Add(-spec.window); from.Before(floor) {
		from = floor
	}
	// Only whole buckets are returned, so the end is cut to the step. The
	// cache of role values then matches requests made within the same step.
	from, to = from.UTC(), to.UTC().Truncate(spec.step)
	return from, to, from.Before(to)
}

// dropRoles forgets the cached role values. The next read computes them again.
func (r *reader) dropRoles() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.days = map[string]roleDay{}
}

// entityRows returns one entity. Its values stay in the unit of the entity,
// for learning they become absolute watts.
func (r *reader) entityRows(ctx context.Context, series, tier string, from, to time.Time, learn bool) ([]historyexchange.Row, error) {
	unit, known := r.view.units[series]
	if !known {
		return nil, nil
	}
	id, ok := r.entityID(series)
	if !ok {
		return nil, nil
	}
	scale, outUnit := 1.0, unit
	if learn {
		watts, ok := energy.PowerW("1", unit)
		if !ok {
			return nil, nil
		}
		scale, outUnit = watts, "W"
	}
	rows, err := r.entityBuckets(ctx, []string{id}, tier, from, to)
	if err != nil {
		return nil, err
	}
	out := rows[id]
	for i := range out {
		row := &out[i]
		row.Series = series
		row.U = outUnit
		if learn {
			avg := math.Round(math.Abs(row.Avg*scale)*1e6) / 1e6
			row.Min, row.Max, row.Avg = avg, avg, avg
		}
	}
	return out, nil
}

// entityBuckets returns the buckets of each entity_id. In tier 5m an entity
// with 5-minute statistics uses them, any other entity is read from its states.
func (r *reader) entityBuckets(ctx context.Context, ids []string, tier string, from, to time.Time) (map[string][]historyexchange.Row, error) {
	out := map[string][]historyexchange.Row{}
	if len(ids) == 0 {
		return out, nil
	}
	spec := seriesTiers[tier]
	pending := ids
	if tier == "5m" {
		stats, err := r.client.Stats(ctx, ids, "5minute", from, to)
		if err != nil {
			return nil, err
		}
		pending = nil
		for _, id := range ids {
			if rows := statRows(stats[id], spec.step, from, to); len(rows) > 0 {
				out[id] = rows
			} else {
				pending = append(pending, id)
			}
		}
	}
	if len(pending) == 0 {
		return out, nil
	}
	changes, err := r.client.Changes(ctx, pending, from, to)
	if err != nil {
		return nil, err
	}
	for _, id := range pending {
		if rows := Bucketize(changes[id], from, to, spec.step); len(rows) > 0 {
			out[id] = rows
		}
	}
	return out, nil
}

// statRows turns the statistics rows that lie inside [from, to) into buckets.
// A missing min or max is replaced by the mean.
func statRows(list []StatRow, step time.Duration, from, to time.Time) []historyexchange.Row {
	var out []historyexchange.Row
	for _, s := range list {
		if s.Mean == nil || s.Start.Before(from) || s.Start.Add(step).After(to) {
			continue
		}
		low, high := *s.Mean, *s.Mean
		if s.Min != nil {
			low = *s.Min
		}
		if s.Max != nil {
			high = *s.Max
		}
		out = append(out, historyexchange.Row{
			TS: s.Start.UnixMilli(), Min: low, Max: high, Avg: *s.Mean, N: 1,
		})
	}
	return out
}

// roleUnit is the unit of a role series. The battery state of charge is in
// percent, every other role is power in watts.
func roleUnit(series string) string {
	if series == "role:battery_soc" {
		return "%"
	}
	return "W"
}

// roleFrames returns the role frames of [from, to) day by day. A day that is
// cached and fresh is taken from the cache, the rest is computed.
func (r *reader) roleFrames(ctx context.Context, tier string, from, to time.Time) ([]roleFrame, error) {
	var out []roleFrame
	for day := from.Truncate(24 * time.Hour); day.Before(to); day = day.Add(24 * time.Hour) {
		winFrom, winTo := maxTime(from, day), minTime(to, day.Add(24*time.Hour))
		frames, ok := r.cachedDay(tier, day, winFrom, winTo)
		if !ok {
			computed, err := r.computeRoles(ctx, tier, winFrom, winTo)
			if err != nil {
				return nil, err
			}
			r.storeDay(tier, day, winFrom, winTo, computed)
			frames = computed
		}
		out = append(out, frames...)
	}
	return out, nil
}

// cachedDay returns the frames of [winFrom, winTo) from the cache. ok is false
// when the entry is missing, expired or does not cover the window.
func (r *reader) cachedDay(tier string, day, winFrom, winTo time.Time) ([]roleFrame, bool) {
	key := dayKey(tier, day)
	r.mu.Lock()
	entry, found := r.days[key]
	r.mu.Unlock()
	if !found || r.now().Sub(entry.at) >= roleTTL || entry.from.After(winFrom) || entry.to.Before(winTo) {
		return nil, false
	}
	var out []roleFrame
	for _, frame := range entry.frames {
		if frame.ts >= winFrom.UnixMilli() && frame.ts < winTo.UnixMilli() {
			out = append(out, frame)
		}
	}
	return out, true
}

// storeDay caches the frames of one day. The oldest entry is dropped when
// more than roleDays days are kept.
func (r *reader) storeDay(tier string, day, winFrom, winTo time.Time, frames []roleFrame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.days[dayKey(tier, day)] = roleDay{at: r.now(), from: winFrom, to: winTo, frames: frames}
	for len(r.days) > roleDays {
		var oldest string
		var oldestAt time.Time
		for key, entry := range r.days {
			if oldest == "" || entry.at.Before(oldestAt) {
				oldest, oldestAt = key, entry.at
			}
		}
		delete(r.days, oldest)
	}
}

func dayKey(tier string, day time.Time) string {
	return tier + "|" + day.Format(time.DateOnly)
}

// computeRoles evaluates the energy model for every bucket of [from, to). Only
// buckets in which at least one role entity has a value produce a frame.
func (r *reader) computeRoles(ctx context.Context, tier string, from, to time.Time) ([]roleFrame, error) {
	ids := r.view.EntityIDs()
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := r.entityBuckets(ctx, ids, tier, from, to)
	if err != nil {
		return nil, err
	}
	values := map[int64]map[string]float64{}
	for id, list := range rows {
		for _, row := range list {
			bucket := values[row.TS]
			if bucket == nil {
				bucket = map[string]float64{}
				values[row.TS] = bucket
			}
			bucket[id] = row.Avg
		}
	}
	stamps := make([]int64, 0, len(values))
	for ts := range values {
		stamps = append(stamps, ts)
	}
	sort.Slice(stamps, func(i, j int) bool { return stamps[i] < stamps[j] })

	frames := make([]roleFrame, 0, len(stamps))
	for _, ts := range stamps {
		snapshot := r.view.At(time.UnixMilli(ts).UTC(), values[ts])
		frames = append(frames, roleFrame{
			ts:     ts,
			series: RoleSeries(snapshot),
			pv:     snapshot.Balance.PV,
		})
	}
	return frames, nil
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
