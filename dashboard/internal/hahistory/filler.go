package hahistory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
)

const (
	backfillDepth     = 3650 * 24 * time.Hour
	recentWindow      = 48 * time.Hour
	chunkPause        = 200 * time.Millisecond
	emptyChunksToStop = 2
)

// HourStore takes energy hours from Home Assistant into the energy statistics.
type HourStore interface {
	FillHA([]energystats.HARecord) error
}

// Filler reads hourly statistics from Home Assistant and writes the finished
// hours into the store. Methods may be called from several goroutines.
type Filler struct {
	store HourStore
	now   func() time.Time
	pause time.Duration

	// run serialises Backfill and Recent, so two runs never overlap.
	run sync.Mutex
	// mu guards the fields below, it is never held during I/O.
	mu           sync.Mutex
	connected    bool
	current      bool
	backfillFrom *time.Time
}

// NewFiller returns a Filler that takes its times from now.
func NewFiller(store HourStore, now func() time.Time) *Filler {
	return &Filler{store: store, now: now, pause: chunkPause}
}

// SetConnected records whether the Home Assistant connection is up.
func (f *Filler) SetConnected(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = on
}

// Status reports the state of the refill. BackfillFrom is set while a
// backfill reads a chunk.
func (f *Filler) Status() energystats.SyncStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := energystats.SyncStatus{Connected: f.connected, Current: f.current}
	if f.backfillFrom != nil {
		from := *f.backfillFrom
		st.BackfillFrom = &from
	}
	return st
}

// Backfill fills the whole window back to backfillDepth, newest chunk first.
// It stops after two empty chunks in a row. Current is set only when it runs
// to the end.
func (f *Filler) Backfill(ctx context.Context, c Client, v View) error {
	f.run.Lock()
	defer f.run.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	f.current = false
	f.mu.Unlock()
	defer f.setBackfillFrom(nil)

	counters, err := c.Counters(ctx)
	if err != nil {
		return fmt.Errorf("hahistory: backfill: %w", err)
	}
	now := f.now().Truncate(time.Hour)
	floor := now.Add(-backfillDepth)
	empty := 0
	first := true
	for to := now; to.After(floor) && empty < emptyChunksToStop; to = to.Add(-hourChunk) {
		if !first {
			if err := sleep(ctx, f.pause); err != nil {
				return err
			}
		}
		first = false

		from := to.Add(-hourChunk)
		if from.Before(floor) {
			from = floor
		}
		f.setBackfillFrom(&from)
		records, err := f.readHours(ctx, c, v, counters, from, to)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(records) == 0 {
			empty++
			continue
		}
		empty = 0
		if err := f.store.FillHA(records); err != nil {
			return fmt.Errorf("hahistory: backfill: %w", err)
		}
	}

	f.mu.Lock()
	f.current = true
	f.mu.Unlock()
	return nil
}

// Recent refills the last 48 hours of finished hours.
func (f *Filler) Recent(ctx context.Context, c Client, v View) error {
	f.run.Lock()
	defer f.run.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	counters, err := c.Counters(ctx)
	if err != nil {
		return fmt.Errorf("hahistory: recent: %w", err)
	}
	to := f.now().Truncate(time.Hour)
	records, err := f.readHours(ctx, c, v, counters, to.Add(-recentWindow), to)
	if err != nil {
		return err
	}
	if len(records) == 0 {
		return nil
	}
	if err := f.store.FillHA(records); err != nil {
		return fmt.Errorf("hahistory: recent: %w", err)
	}
	return nil
}

// readHours returns the energy hours of [from, to) whose hour has ended.
func (f *Filler) readHours(ctx context.Context, c Client, v View, counters Counters, from, to time.Time) ([]energystats.HARecord, error) {
	means, err := c.Stats(ctx, v.EntityIDs(), "hour", from, to)
	if err != nil {
		return nil, fmt.Errorf("hahistory: means: %w", err)
	}
	changes, err := c.CounterStats(ctx, counterIDs(counters), from, to)
	if err != nil {
		return nil, fmt.Errorf("hahistory: counters: %w", err)
	}
	return finished(HourRecords(v, means, changes, counters), f.now()), nil
}

func (f *Filler) setBackfillFrom(from *time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backfillFrom = from
}

// counterIDs lists all counter statistic IDs of c.
func counterIDs(c Counters) []string {
	var out []string
	for _, list := range [][]string{c.Solar, c.GridFrom, c.GridTo, c.BatteryFrom, c.BatteryTo} {
		out = append(out, list...)
	}
	return out
}

// finished keeps the records whose hour has ended by now. A running hour is
// never written, its value is still growing.
func finished(records []energystats.HARecord, now time.Time) []energystats.HARecord {
	var out []energystats.HARecord
	for _, r := range records {
		if !r.Hour.Add(time.Hour).After(now) {
			out = append(out, r)
		}
	}
	return out
}

// sleep waits for d or until ctx is done.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
