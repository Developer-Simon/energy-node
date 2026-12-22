// Package hahistory reads state history, statistics and energy counters from
// Home Assistant over its websocket API. It asks in small pieces so that large
// answers stay short and a slow call cannot block the others.
package hahistory

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

const (
	maxEntities     = 10
	stateChunk      = 24 * time.Hour
	fiveMinuteChunk = 3 * 24 * time.Hour
	hourChunk       = 90 * 24 * time.Hour
	callTimeout     = 30 * time.Second
)

// Change is one state of an entity. OK is false when the state carries no
// measured value, for example unavailable, unknown or NaN.
type Change struct {
	At    time.Time
	Value float64
	OK    bool
}

// StatRow is one statistics row. Nil fields were not sent by Home Assistant.
type StatRow struct {
	Start                  time.Time
	Mean, Min, Max, Change *float64
}

// Counters lists the statistic IDs of the energy counters, sorted and without
// duplicates.
type Counters struct {
	Solar, GridFrom, GridTo, BatteryFrom, BatteryTo []string
}

// Client reads from Home Assistant.
type Client interface {
	Changes(ctx context.Context, ids []string, from, to time.Time) (map[string][]Change, error)
	Stats(ctx context.Context, ids []string, period string, from, to time.Time) (map[string][]StatRow, error) // "5minute", "hour"
	CounterStats(ctx context.Context, ids []string, from, to time.Time) (map[string][]StatRow, error)         // hour, change, Wh
	Counters(ctx context.Context) (Counters, error)
}

type client struct {
	conn *hasource.Conn
}

// NewClient returns a Client that reads over conn.
func NewClient(conn *hasource.Conn) Client {
	return &client{conn: conn}
}

// window is one time slice [from, to) of a query.
type window struct{ from, to time.Time }

// windows cuts [from, to) into slices of step length. The last one ends at to.
func windows(from, to time.Time, step time.Duration) []window {
	var out []window
	for start := from; start.Before(to); start = start.Add(step) {
		end := start.Add(step)
		if end.After(to) {
			end = to
		}
		out = append(out, window{from: start, to: end})
	}
	return out
}

// batches cuts ids into groups of at most maxEntities.
func batches(ids []string) [][]string {
	var out [][]string
	for len(ids) > 0 {
		n := min(maxEntities, len(ids))
		out = append(out, ids[:n])
		ids = ids[n:]
	}
	return out
}

func rfc(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// call runs one command with its own deadline.
func (c *client) call(ctx context.Context, msg map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	return c.conn.Call(ctx, msg, out)
}

type changeRow struct {
	S  string   `json:"s"`
	LU float64  `json:"lu"`
	LC *float64 `json:"lc"`
}

// change converts a history row. The time is last_changed when Home Assistant
// sends it, otherwise last_updated.
func (r changeRow) change() Change {
	sec := r.LU
	if r.LC != nil {
		sec = *r.LC
	}
	ch := Change{At: fromSeconds(sec)}
	v, err := strconv.ParseFloat(r.S, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return ch
	}
	ch.Value, ch.OK = v, true
	return ch
}

func fromSeconds(sec float64) time.Time {
	whole := math.Floor(sec)
	return time.Unix(int64(whole), int64(math.Round((sec-whole)*1e9))).UTC()
}

// Changes returns the states of each entity in [from, to), sorted by time.
// The state that was valid at the start of a slice is sent again by Home
// Assistant, so a repeat of the state before the slice is dropped.
func (c *client) Changes(ctx context.Context, ids []string, from, to time.Time) (map[string][]Change, error) {
	out := map[string][]Change{}
	for _, win := range windows(from, to, stateChunk) {
		for _, batch := range batches(ids) {
			var res map[string][]changeRow
			msg := map[string]any{
				"type":             "history/history_during_period",
				"start_time":       rfc(win.from),
				"end_time":         rfc(win.to),
				"entity_ids":       batch,
				"minimal_response": true,
				"no_attributes":    true,
			}
			if err := c.call(ctx, msg, &res); err != nil {
				return nil, fmt.Errorf("hahistory: changes: %w", err)
			}
			for id, rows := range res {
				list := make([]Change, 0, len(rows))
				for _, r := range rows {
					list = append(list, r.change())
				}
				if merged := mergeChanges(out[id], list, win.from); len(merged) > 0 {
					out[id] = merged
				}
			}
		}
	}
	for id := range out {
		rows := out[id]
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].At.Before(rows[j].At) })
	}
	return out, nil
}

// mergeChanges appends next to prev. A leading row at start that repeats the
// last state of prev is dropped.
func mergeChanges(prev, next []Change, start time.Time) []Change {
	if len(prev) > 0 && len(next) > 0 && next[0].At.Equal(start) {
		last := prev[len(prev)-1]
		if last.OK == next[0].OK && last.Value == next[0].Value {
			next = next[1:]
		}
	}
	return append(prev, next...)
}

type statRow struct {
	Start  int64    `json:"start"`
	Mean   *float64 `json:"mean"`
	Min    *float64 `json:"min"`
	Max    *float64 `json:"max"`
	Change *float64 `json:"change"`
}

// statistics asks for each period slice and entity batch and merges the rows.
// extra adds command fields such as units and types.
func (c *client) statistics(ctx context.Context, ids []string, period string, chunk time.Duration, from, to time.Time, extra map[string]any) (map[string][]StatRow, error) {
	out := map[string][]StatRow{}
	for _, win := range windows(from, to, chunk) {
		for _, batch := range batches(ids) {
			var res map[string][]statRow
			msg := map[string]any{
				"type":          "recorder/statistics_during_period",
				"start_time":    rfc(win.from),
				"end_time":      rfc(win.to),
				"statistic_ids": batch,
				"period":        period,
			}
			for k, v := range extra {
				msg[k] = v
			}
			if err := c.call(ctx, msg, &res); err != nil {
				return nil, fmt.Errorf("hahistory: statistics: %w", err)
			}
			for id, rows := range res {
				for _, r := range rows {
					out[id] = append(out[id], StatRow{
						Start:  time.UnixMilli(r.Start).UTC(),
						Mean:   r.Mean,
						Min:    r.Min,
						Max:    r.Max,
						Change: r.Change,
					})
				}
			}
		}
	}
	for id := range out {
		rows := out[id]
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Start.Before(rows[j].Start) })
	}
	return out, nil
}

// Stats returns the statistics rows of ids for period "5minute" or "hour".
func (c *client) Stats(ctx context.Context, ids []string, period string, from, to time.Time) (map[string][]StatRow, error) {
	var chunk time.Duration
	switch period {
	case "5minute":
		chunk = fiveMinuteChunk
	case "hour":
		chunk = hourChunk
	default:
		return nil, fmt.Errorf("hahistory: unsupported period %q", period)
	}
	return c.statistics(ctx, ids, period, chunk, from, to, nil)
}

// CounterStats returns the hourly change of energy counters in Wh.
func (c *client) CounterStats(ctx context.Context, ids []string, from, to time.Time) (map[string][]StatRow, error) {
	extra := map[string]any{
		"units": map[string]string{"energy": "Wh"},
		"types": []string{"change"},
	}
	return c.statistics(ctx, ids, "hour", hourChunk, from, to, extra)
}

type prefsFlowFrom struct {
	StatEnergyFrom *string `json:"stat_energy_from"`
}

type prefsFlowTo struct {
	StatEnergyTo *string `json:"stat_energy_to"`
}

type prefsSource struct {
	Type           string          `json:"type"`
	StatEnergyFrom *string         `json:"stat_energy_from"`
	StatEnergyTo   *string         `json:"stat_energy_to"`
	FlowFrom       []prefsFlowFrom `json:"flow_from"`
	FlowTo         []prefsFlowTo   `json:"flow_to"`
}

type prefs struct {
	EnergySources []prefsSource `json:"energy_sources"`
}

func addID(set map[string]bool, id *string) {
	if id != nil && *id != "" {
		set[*id] = true
	}
}

func sortedKeys(set map[string]bool) []string {
	var out []string
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Counters reads the energy sources from the energy preferences. Both the
// current and the older grid layout are understood. Without preferences the
// result is empty.
func (c *client) Counters(ctx context.Context) (Counters, error) {
	var p prefs
	err := c.call(ctx, map[string]any{"type": "energy/get_prefs"}, &p)
	var re *hasource.ResultError
	if errors.As(err, &re) && re.Code == "not_found" {
		return Counters{}, nil
	}
	if err != nil {
		return Counters{}, fmt.Errorf("hahistory: counters: %w", err)
	}

	solar := map[string]bool{}
	gridFrom := map[string]bool{}
	gridTo := map[string]bool{}
	batteryFrom := map[string]bool{}
	batteryTo := map[string]bool{}
	for _, s := range p.EnergySources {
		switch s.Type {
		case "solar":
			addID(solar, s.StatEnergyFrom)
		case "grid":
			addID(gridFrom, s.StatEnergyFrom)
			addID(gridTo, s.StatEnergyTo)
			for _, f := range s.FlowFrom {
				addID(gridFrom, f.StatEnergyFrom)
			}
			for _, f := range s.FlowTo {
				addID(gridTo, f.StatEnergyTo)
			}
		case "battery":
			addID(batteryFrom, s.StatEnergyFrom)
			addID(batteryTo, s.StatEnergyTo)
		}
	}
	return Counters{
		Solar:       sortedKeys(solar),
		GridFrom:    sortedKeys(gridFrom),
		GridTo:      sortedKeys(gridTo),
		BatteryFrom: sortedKeys(batteryFrom),
		BatteryTo:   sortedKeys(batteryTo),
	}, nil
}
