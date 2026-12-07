package hacs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func smallData(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/hacs_small.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// fakeGetter returns fixed bytes and counts the calls. It never touches the
// network.
type fakeGetter struct {
	data  []byte
	err   error
	calls int
}

func (f *fakeGetter) get(_ context.Context, _ string, _ int64) ([]byte, error) {
	f.calls++
	return f.data, f.err
}

func fixedNow(base time.Time) func() time.Time {
	return func() time.Time { return base }
}

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func TestLoadCachesFor24h(t *testing.T) {
	dir := t.TempDir()
	g := &fakeGetter{data: smallData(t)}

	d, err := Load(context.Background(), dir, g.get, fixedNow(t0))
	if err != nil {
		t.Fatal(err)
	}
	if g.calls != 1 || d.Stale || !d.FetchedAt.Equal(t0) {
		t.Fatalf("first load: calls=%d stale=%v fetched=%v", g.calls, d.Stale, d.FetchedAt)
	}
	if _, err := os.Stat(filepath.Join(dir, "ha-hacs", "data.json")); err != nil {
		t.Fatalf("cache file missing: %v", err)
	}

	if _, err := Load(context.Background(), dir, g.get, fixedNow(t0.Add(23*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if g.calls != 1 {
		t.Fatalf("cache within 24h must not fetch, calls=%d", g.calls)
	}

	d, err = Load(context.Background(), dir, g.get, fixedNow(t0.Add(25*time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if g.calls != 2 || d.Stale {
		t.Fatalf("expired cache must fetch again, calls=%d stale=%v", g.calls, d.Stale)
	}
}

func TestLoadOfflineUsesStaleCache(t *testing.T) {
	dir := t.TempDir()
	online := &fakeGetter{data: smallData(t)}
	if _, err := Load(context.Background(), dir, online.get, fixedNow(t0)); err != nil {
		t.Fatal(err)
	}

	offline := &fakeGetter{err: errors.New("no route to host")}
	d, err := Load(context.Background(), dir, offline.get, fixedNow(t0.Add(48*time.Hour)))
	if err != nil {
		t.Fatalf("offline with cache must not fail: %v", err)
	}
	if !d.Stale || offline.calls != 1 {
		t.Fatalf("want stale cache after one fetch attempt, stale=%v calls=%d", d.Stale, offline.calls)
	}
	if len(d.Entries) != 4 {
		t.Fatalf("stale cache entries = %d, want 4", len(d.Entries))
	}
}

func TestLoadOfflineNoCache(t *testing.T) {
	g := &fakeGetter{err: errors.New("no route to host")}
	_, err := Load(context.Background(), t.TempDir(), g.get, fixedNow(t0))
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("err = %v, want ErrOffline", err)
	}
}

func TestLoadRejectsTooLargeResponse(t *testing.T) {
	g := &fakeGetter{err: ErrTooLarge}
	_, err := Load(context.Background(), t.TempDir(), g.get, fixedNow(t0))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestSearchRanksDomainThenStars(t *testing.T) {
	g := &fakeGetter{data: smallData(t)}
	d, err := Load(context.Background(), t.TempDir(), g.get, fixedNow(t0))
	if err != nil {
		t.Fatal(err)
	}

	// "beta" is the exact domain of 1002 (900 stars). 1005 has beta_battery
	// (only a partial match) and 1003 has "beta" in its description.
	got := d.Search("BETA", 10)
	if len(got) < 3 {
		t.Fatalf("got %d results, want at least 3", len(got))
	}
	if got[0].Domain != "beta" {
		t.Fatalf("first = %q, want exact domain beta", got[0].Domain)
	}
	if got[1].Repo != "example-owner/gamma-tariff" && got[1].Repo != "other-owner/epsilon-battery" {
		t.Fatalf("second = %q", got[1].Repo)
	}
	if got[1].Stars < got[2].Stars {
		t.Fatalf("stars not descending: %d then %d", got[1].Stars, got[2].Stars)
	}
}

func TestSearchLimit(t *testing.T) {
	g := &fakeGetter{data: smallData(t)}
	d, err := Load(context.Background(), t.TempDir(), g.get, fixedNow(t0))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Search("", 2); len(got) != 2 {
		t.Fatalf("limit 2 gave %d", len(got))
	}
	if got := d.Search("", 500); len(got) > 50 {
		t.Fatalf("limit must cap at 50, gave %d", len(got))
	}
}

func TestEntriesWithoutDomainDropped(t *testing.T) {
	g := &fakeGetter{data: smallData(t)}
	d, err := Load(context.Background(), t.TempDir(), g.get, fixedNow(t0))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entries) != 4 {
		t.Fatalf("entries = %d, want 4 (delta-helper has no domain)", len(d.Entries))
	}
	if _, ok := d.Find("example-owner/delta-helper"); ok {
		t.Fatal("entry without domain must not be found")
	}
	e, ok := d.Find("example-owner/alpha-meter")
	if !ok || e.Domain != "alpha_meter" || e.Stars != 120 || e.LastVersion != "v1.2.0" || len(e.Topics) != 2 {
		t.Fatalf("Find alpha-meter = %+v, %v", e, ok)
	}
}
