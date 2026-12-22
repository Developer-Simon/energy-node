package hahistory_test

import (
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hahistory"
	"github.com/Developer-Simon/energy-node-dashboard/internal/historyexchange"
)

var bucketBase = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

// rowAt returns the row that starts at ts (ms), if there is one.
func rowAt(rows []historyexchange.Row, ts int64) (historyexchange.Row, bool) {
	for _, r := range rows {
		if r.TS == ts {
			return r, true
		}
	}
	return historyexchange.Row{}, false
}

func TestBucketizeHoldsValues(t *testing.T) {
	changes := []hahistory.Change{
		{At: bucketBase, Value: 100, OK: true},
		{At: bucketBase.Add(30 * time.Second), Value: 200, OK: true},
	}
	rows := hahistory.Bucketize(changes, bucketBase, bucketBase.Add(3*time.Minute), time.Minute)

	first, ok := rowAt(rows, bucketBase.UnixMilli())
	if !ok {
		t.Fatalf("no row for 12:00, got %d rows", len(rows))
	}
	if first.Avg != 150 || first.Min != 100 || first.Max != 200 || first.N != 1 {
		t.Fatalf("12:00 = %+v, want avg 150 min 100 max 200 n 1", first)
	}
	second, ok := rowAt(rows, bucketBase.Add(time.Minute).UnixMilli())
	if !ok || second.Avg != 200 || second.Min != 200 || second.Max != 200 {
		t.Fatalf("12:01 = %+v, want 200 throughout", second)
	}
	if first.Series != "" || first.U != "" {
		t.Fatalf("Bucketize must leave Series and U empty, got %q %q", first.Series, first.U)
	}
}

func TestBucketizeSkipsGaps(t *testing.T) {
	changes := []hahistory.Change{
		{At: bucketBase, Value: 100, OK: true},
		{At: bucketBase.Add(30 * time.Second), OK: false},
		{At: bucketBase.Add(4 * time.Minute), Value: 300, OK: true},
	}
	rows := hahistory.Bucketize(changes, bucketBase, bucketBase.Add(6*time.Minute), time.Minute)

	for _, minute := range []int{1, 2, 3} {
		if _, ok := rowAt(rows, bucketBase.Add(time.Duration(minute)*time.Minute).UnixMilli()); ok {
			t.Fatalf("gap bucket %d has a row", minute)
		}
	}
	if r, ok := rowAt(rows, bucketBase.UnixMilli()); !ok || r.Avg != 100 {
		t.Fatalf("12:00 = %+v, want avg 100", r)
	}
	if r, ok := rowAt(rows, bucketBase.Add(4*time.Minute).UnixMilli()); !ok || r.Avg != 300 {
		t.Fatalf("12:04 = %+v, want avg 300", r)
	}
}

func TestBucketizeOnlyWholeBuckets(t *testing.T) {
	changes := []hahistory.Change{{At: bucketBase, Value: 100, OK: true}}
	rows := hahistory.Bucketize(changes, bucketBase, bucketBase.Add(3*time.Minute+40*time.Second), time.Minute)

	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3 (12:00, 12:01, 12:02)", len(rows))
	}
	if last := rows[len(rows)-1].TS; last != bucketBase.Add(2*time.Minute).UnixMilli() {
		t.Fatalf("last row at %d, want 12:02", last)
	}
}

func TestRasterMatchesServer(t *testing.T) {
	const now int64 = 1_798_000_000_123
	cases := []struct {
		tier   string
		step   int64
		window int64
	}{
		{"1m", 3_600_000, 7 * 24 * 3_600_000},
		{"5m", 21_600_000, 30 * 24 * 3_600_000},
	}
	for _, c := range cases {
		from, step, ok := hahistory.Raster(c.tier, now)
		if !ok || step != c.step {
			t.Fatalf("%s: step %d ok %v, want %d true", c.tier, step, ok, c.step)
		}
		if want := (now - c.window) / c.step * c.step; from != want {
			t.Fatalf("%s: from %d, want %d", c.tier, from, want)
		}
	}
	for _, tier := range []string{"1h", "", "2m"} {
		if _, _, ok := hahistory.Raster(tier, now); ok {
			t.Fatalf("tier %q must not be served by Raster", tier)
		}
	}
}

func TestCensusOf(t *testing.T) {
	// Raster 0..35 with step 10 gives four buckets: [0,10) [10,20) [20,30) [30,35).
	census := hahistory.CensusOf([]int64{0, 9, 10, 34, 35, -1}, 0, 10, 35)

	if census.From != 0 || census.Step != 10 {
		t.Fatalf("From %d Step %d, want 0 and 10", census.From, census.Step)
	}
	want := []int{2, 1, 0, 1}
	if len(census.N) != len(want) {
		t.Fatalf("N = %v, want %v", census.N, want)
	}
	for i := range want {
		if census.N[i] != want[i] {
			t.Fatalf("N = %v, want %v", census.N, want)
		}
	}
}
