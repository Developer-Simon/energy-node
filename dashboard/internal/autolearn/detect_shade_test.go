package autolearn

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/sun"
)

// shadeSite is Berlin, the site of the shade tests.
var shadeSite = &sun.Location{Lat: 52.52, Lon: 13.405}

// shadeModel is a south facing roof, marked as safe as the fit would report it.
func shadeModel() PVModel {
	return PVModel{Surfaces: []Surface{{PMax: 6000, TiltDeg: 30, AzimuthDeg: 180}}, CapW: 6000, Safe: true}
}

// shadeFixture fills a raster patch from az 190 to 250 and el 3 to 48 with the
// clear sky value of m times factor(i, j), where i and j are the cell indices.
// It also returns one clear day file per day of 2026. A day has PV power and a
// weather factor of 0.9 in all quarters where the sun stands in the patch.
func shadeFixture(t *testing.T, m PVModel, factor func(i, j int) float64) (*Raster, []DayFile) {
	t.Helper()
	r := NewRaster(5, 3)
	for i := 38; i < 50; i++ {
		for j := 1; j < 16; j++ {
			az := float64(i)*5 + 2.5
			el := float64(j)*3 + 1.5
			w := factor(i, j) * m.Best(az, el, nil)
			if w <= 0 {
				continue
			}
			r.Add(az, el, w, "2026-06-01")
			r.Add(az, el, w, "2026-06-02")
		}
	}

	loc := berlinLoc(t)
	midnight, err := time.ParseInLocation(dayLayout, "2026-01-01", loc)
	if err != nil {
		t.Fatal(err)
	}
	var days []DayFile
	for d := 0; d < 365; d++ {
		day := midnight.AddDate(0, 0, d)
		f := DayFile{V: dayFileVersion, Day: day.Format(dayLayout), Devices: map[string]*DeviceDay{}}
		for q := 0; q < dayQuarters; q++ {
			f.Site.Seen[q] = 1
			k := float32(0.9)
			f.Site.K[q] = &k
			az, el := sun.Position(shadeQuarterTime(day, q), shadeSite.Lat, shadeSite.Lon)
			if el >= pvRasterMinElDeg && az >= 190 && az < 250 {
				f.Site.PV[q] = 1000
			}
		}
		days = append(days, f)
	}
	return r, days
}

// shadeStore returns a store that holds the roof model m and no shade.
func shadeStore(t *testing.T, m PVModel) *PVModelStore {
	t.Helper()
	store := NewPVModelStore(filepath.Join(t.TempDir(), "pvmodel.json"))
	store.Set(m)
	return store
}

// runShade runs the shade detector over the fixture of the year 2026.
func runShade(t *testing.T, r *Raster, m PVModel, days []DayFile) []Candidate {
	t.Helper()
	return runShadeStore(t, r, shadeStore(t, m), days)
}

// runShadeStore runs the shade detector with the given store over the fixture of the year 2026.
func runShadeStore(t *testing.T, r *Raster, store *PVModelStore, days []DayFile) []Candidate {
	t.Helper()
	loc := berlinLoc(t)
	in := &Input{
		Now:  time.Date(2026, 12, 31, 12, 0, 0, 0, loc),
		Loc:  loc,
		Days: days,
		Doc:  Doc{Location: shadeSite},
	}
	det := NewShadeDetector(func() *Raster { return r }, store)
	return det.Run(context.Background(), in, "")
}

// shadeInCell marks the cells of a shade at az 210 to 230 and el 12 to 18.
func shadeInCell(i, j int) bool {
	return i >= 42 && i <= 45 && j >= 4 && j <= 5
}

func TestShadeFindsRecurringShade(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if shadeInCell(i, j) {
			return 0.4
		}
		return 0.95
	})
	cands := runShade(t, r, m, days)
	if len(cands) != 1 {
		t.Fatalf("got %d candidates, want 1", len(cands))
	}
	f := cands[0].Finding
	if f.ID != "shade:220:15" {
		t.Errorf("ID = %q, want shade:220:15", f.ID)
	}
	weeks, ok := f.Summary.Params["weeks"].([]int)
	if !ok || len(weeks) == 0 {
		t.Errorf("weeks = %v, want a non-empty week list", f.Summary.Params["weeks"])
	}
	if f.Evidence.Shape != "curve" {
		t.Errorf("Shape = %q, want curve", f.Evidence.Shape)
	}
	if len(f.Evidence.Quarters) != 96 || len(f.Evidence.SollQ) != 96 || len(f.Evidence.BestQ) != 96 {
		t.Errorf("curve lengths = %d/%d/%d, want 96 each",
			len(f.Evidence.Quarters), len(f.Evidence.SollQ), len(f.Evidence.BestQ))
	}
	if len(f.Apply) != 0 {
		t.Errorf("Apply = %v, want none", f.Apply)
	}
}

func TestShadeUniformLoweringGivesNone(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 { return 0.5 })
	if cands := runShade(t, r, m, days); len(cands) != 0 {
		t.Fatalf("got %d candidates, want 0", len(cands))
	}
}

func TestShadeSingleCellGivesNone(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if i == 44 && j == 4 {
			return 0.4
		}
		return 0.95
	})
	if cands := runShade(t, r, m, days); len(cands) != 0 {
		t.Fatalf("got %d candidates, want 0", len(cands))
	}
}

func TestShadeUnsafeModelGivesNone(t *testing.T) {
	m := shadeModel()
	m.Safe = false
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if shadeInCell(i, j) {
			return 0.4
		}
		return 0.95
	})
	if cands := runShade(t, r, m, days); len(cands) != 0 {
		t.Fatalf("got %d candidates, want 0", len(cands))
	}
}

func TestShadeRunStoresShadeCells(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if shadeInCell(i, j) {
			return 0.4
		}
		return 0.95
	})
	store := shadeStore(t, m)
	if cands := runShadeStore(t, r, store, days); len(cands) != 1 {
		t.Fatalf("got %d candidates, want 1", len(cands))
	}
	got, _ := store.Model()
	want := map[[2]int]bool{}
	for i := 42; i <= 45; i++ {
		for j := 4; j <= 5; j++ {
			want[[2]int{i, j}] = true
		}
	}
	if len(got.Shade) != len(want) {
		t.Fatalf("Shade has %d cells %v, want %d", len(got.Shade), got.Shade, len(want))
	}
	for _, k := range got.Shade {
		if !want[k] {
			t.Errorf("Shade cell %v is not in the shade", k)
		}
	}
}

func TestShadeRunClearsVanishedShade(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if shadeInCell(i, j) {
			return 0.4
		}
		return 0.95
	})
	store := shadeStore(t, m)
	runShadeStore(t, r, store, days)
	if got, _ := store.Model(); len(got.Shade) == 0 {
		t.Fatal("first run stored no shade cells")
	}

	flat, flatDays := shadeFixture(t, m, func(i, j int) float64 { return 0.95 })
	runShadeStore(t, flat, store, flatDays)
	got, _ := store.Model()
	if len(got.Shade) != 0 {
		t.Fatalf("Shade = %v after the shade vanished, want empty", got.Shade)
	}
	// A cell that was shaded before now gives the larger of its raster value and the model.
	az, el := 212.5, 13.5
	w, ok := flat.Cell(az, el)
	if !ok {
		t.Fatal("flat raster has no value in the former shade")
	}
	want := got.Best(az, el, nil)
	if w > want {
		want = w
	}
	if best := got.Best(az, el, flat); !nearly(best, want) {
		t.Errorf("Best in the former shade = %v, want %v", best, want)
	}
}

// The second run must show the same best curve as the first one. The model
// keeps the shade cells of the first run, so the best curve must not use them.
// Today is 2026-02-01, so the evidence day is 2026-01-31, the last clear day
// before today. Its afternoon sun crosses the shade in quarters of the day.
func TestShadeEvidenceSecondRunKeepsBest(t *testing.T) {
	m := shadeModel()
	r, days := shadeFixture(t, m, func(i, j int) float64 {
		if shadeInCell(i, j) {
			return 0.4
		}
		return 0.95
	})
	store := shadeStore(t, m)
	loc := berlinLoc(t)
	now := time.Date(2026, 2, 1, 12, 0, 0, 0, loc)
	in := &Input{Now: now, Loc: loc, Days: days, Doc: Doc{Location: shadeSite}}
	det := NewShadeDetector(func() *Raster { return r }, store)
	first := det.Run(context.Background(), in, "")
	second := det.Run(context.Background(), in, "")
	if len(first) != 1 || len(second) != 1 {
		t.Fatalf("got %d and %d candidates, want 1 and 1", len(first), len(second))
	}
	a := first[0].Finding.Evidence
	b := second[0].Finding.Evidence
	for q := range b.BestQ {
		if a.BestQ[q] != b.BestQ[q] {
			t.Errorf("quarter %d: second run BestQ = %v, first run %v", q, b.BestQ[q], a.BestQ[q])
		}
	}

	midnight, err := time.ParseInLocation(dayLayout, "2026-01-31", loc)
	if err != nil {
		t.Fatal(err)
	}
	shaded := false
	for q := range b.BestQ {
		az, el := sun.Position(shadeQuarterTime(midnight, q), shadeSite.Lat, shadeSite.Lon)
		w, ok := r.Cell(az, el)
		key := r.index(az, el)
		if !ok || !shadeInCell(key[0], key[1]) {
			continue
		}
		shaded = true
		if float64(b.BestQ[q]) <= w {
			t.Errorf("quarter %d in the shade: BestQ = %v, want above the cell value %v", q, b.BestQ[q], w)
		}
	}
	if !shaded {
		t.Fatal("no quarter of the evidence day lies in a shade cell")
	}
}
