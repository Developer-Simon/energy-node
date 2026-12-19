package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/runtimecache"
)

// liveDashboard is what the running dashboard keeps writing while a drive job
// runs: energy months (the companion backfill), measurement chain hours and
// the runtime cache. It uses the real stores, at the places the dashboard uses.
type liveDashboard struct {
	t      *testing.T
	months *energystats.Store
	chains *energystats.ChainStore
	cache  *runtimecache.Store
	writes int
}

var liveHour = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func newLiveDashboard(t *testing.T, runtimeDir, energyDir, chainDir string) *liveDashboard {
	t.Helper()
	l := &liveDashboard{
		t:      t,
		months: energystats.NewStore(energyDir),
		chains: energystats.NewChainStore(chainDir, nil),
		cache:  runtimecache.NewStore(runtimeDir),
	}
	l.write()
	return l
}

// write changes every file once, so a copy taken before differs afterwards.
func (l *liveDashboard) write() {
	l.t.Helper()
	l.writes++
	if err := l.months.SetHA([]energystats.HARecord{{Hour: liveHour, Role: "pv", KWh: float64(l.writes)}}); err != nil {
		l.t.Fatal(err)
	}
	if err := l.chains.Add(energystats.ChainHour{Hour: liveHour, Standby: map[string]energystats.StandbyEnergy{"x": {KWh: 1, Seconds: 60}}}); err != nil {
		l.t.Fatal(err)
	}
	devices := []registry.DeviceView{{ID: "d", Entities: []registry.EntityView{{UniqueID: "e", HasValue: true, Value: strconv.Itoa(l.writes)}}}}
	if err := l.cache.Sweep(devices, liveHour); err != nil {
		l.t.Fatal(err)
	}
}

// writeAt makes the dashboard write before every named step, which lies between
// a copy pass and its comparison.
func (l *liveDashboard) writeAt(name string) error {
	switch name {
	case "verify", "verify_final", "verify_stage":
		l.write()
	}
	return nil
}

// storedKWh reads the value the stores hold on disk in energyDir.
func storedKWh(t *testing.T, energyDir string) string {
	t.Helper()
	raw := readTestFile(t, filepath.Join(energyDir, "2026-03.json"))
	if !json.Valid([]byte(raw)) {
		t.Fatalf("month file is not JSON: %q", raw)
	}
	return raw
}

func TestSetupWithLiveDashboardWrites(t *testing.T) {
	f := newSetupFixture(t)
	energyDir := filepath.Join(f.runtime, "energystats")
	live := newLiveDashboard(t, f.runtime, energyDir, filepath.Join(f.dataDir, "energystats", "chains"))
	f.hookFn = live.writeAt

	if err := f.svc.Setup(context.Background(), f.request()); err != nil {
		t.Fatalf("Setup: %v", err)
	}
}

func TestSetupLegacyWithLiveDashboardWrites(t *testing.T) {
	f := newLegacySetupFixture(t)
	energyDir := filepath.Join(f.dataDir, "energystats")
	live := newLiveDashboard(t, f.dataDir, energyDir, filepath.Join(energyDir, "chains"))
	f.hookFn = func(name string) error {
		if name == "restart" {
			// Writes after the old files moved aside must not recreate the legacy places.
			live.write()
			assertMissing(t, filepath.Join(energyDir, "2026-03.json"))
			assertMissing(t, filepath.Join(energyDir, "chains", "2026-03.json"))
			assertMissing(t, filepath.Join(f.dataDir, "runtime.json"))
		}
		return live.writeAt(name)
	}

	if err := f.svc.Setup(context.Background(), f.request()); err != nil {
		t.Fatalf("Setup: %v", err)
	}
}

func TestFailedSetupWritesHeldDataAgain(t *testing.T) {
	f := newSetupFixture(t)
	energyDir := filepath.Join(f.runtime, "energystats")
	live := newLiveDashboard(t, f.runtime, energyDir, filepath.Join(f.dataDir, "energystats", "chains"))
	f.hookFn = func(name string) error {
		if name == "save" {
			live.write()
			return errInjected
		}
		return nil
	}
	before := storedKWh(t, energyDir)

	if err := f.svc.Setup(context.Background(), f.request()); CodeOf(err) != CodeSaveFailed {
		t.Fatalf("Setup = %v, want %s", err, CodeSaveFailed)
	}
	if err := live.months.Reload(); err != nil {
		t.Fatal(err)
	}
	if after := storedKWh(t, energyDir); after == before || !strings.Contains(after, "null,2,null") {
		t.Fatalf("the write made during the job is lost: %s", after)
	}
}

func TestReplaceWithLiveDashboardWrites(t *testing.T) {
	f := newReplaceOkFixture(t)
	energyDir := filepath.Join(f.runtime, "energystats")
	live := newLiveDashboard(t, f.runtime, energyDir, filepath.Join(f.dataDir, "energystats", "chains"))
	f.hookFn = live.writeAt

	if err := f.svc.Replace(context.Background(), liveReplaceRequest); err != nil {
		t.Fatalf("Replace: %v", err)
	}
}

func TestReplaceMissingDriveWithLiveDashboardWrites(t *testing.T) {
	f := newReplaceMissingFixture(t, true)
	energyDir := filepath.Join(f.runtime, "energystats")
	live := newLiveDashboard(t, f.runtime, energyDir, filepath.Join(f.dataDir, "energystats", "chains"))
	f.hookFn = live.writeAt

	if err := f.svc.Replace(context.Background(), liveReplaceRequest); err != nil {
		t.Fatalf("Replace: %v", err)
	}
}

var liveReplaceRequest = ReplaceRequest{Kname: "sdb", Format: true, UseData: true, UseBackups: true, Fallback: FallbackSystem}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s was written after it moved aside: %v", path, err)
	}
}

func TestRemoveWithLiveDashboardWrites(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run("legacy="+strconv.FormatBool(legacy), func(t *testing.T) {
			f := newSetupFixture(t)
			if legacy {
				f = newLegacySetupFixture(t)
			}
			ctx := context.Background()
			if err := f.svc.Setup(ctx, f.request()); err != nil {
				t.Fatalf("Setup: %v", err)
			}
			if err := f.svc.Finish(ctx); err != nil {
				t.Fatalf("Finish: %v", err)
			}
			// After the restart the dashboard writes through the runtime path onto the drive.
			live := newLiveDashboard(t, f.runtime, filepath.Join(f.runtime, "energystats"), filepath.Join(f.dataDir, "energystats", "chains"))
			f.hookFn = live.writeAt

			if err := f.svc.Remove(ctx); err != nil {
				t.Fatalf("Remove: %v", err)
			}
		})
	}
}

// The services still run during the first pass, so their files change between
// the copy and the comparison.
func TestSetupWithRunningServices(t *testing.T) {
	f := newLegacySetupFixture(t)
	history := filepath.Join(f.svc.Legacy.DevicesDir, automationHistoryFile)
	f.hookFn = func(name string) error {
		if name == "verify" {
			writeTestFile(t, history, `{"entries":[1,2]}`)
		}
		return nil
	}
	if err := f.svc.Setup(context.Background(), f.request()); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if got := readTestFile(t, filepath.Join(DriveRuntimeDir(f.svc.Paths), automationHistoryFile)); got != `{"entries":[1,2]}` {
		t.Fatalf("drive history = %q, want the last state", got)
	}
}

func TestRemoveWithRunningServices(t *testing.T) {
	f := newSetupFixture(t)
	ctx := context.Background()
	if err := f.svc.Setup(ctx, f.request()); err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if err := f.svc.Finish(ctx); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	f.hookFn = func(name string) error {
		if name == "verify" {
			writeTestFile(t, filepath.Join(f.runtime, "a.json"), "alpha-new")
		}
		return nil
	}
	if err := f.svc.Remove(ctx); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if got := readTestFile(t, filepath.Join(f.fallback, "a.json")); got != "alpha-new" {
		t.Fatalf("fallback copy = %q, want the last state", got)
	}
}
