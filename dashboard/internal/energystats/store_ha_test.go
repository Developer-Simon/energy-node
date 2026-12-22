package energystats

import (
	"testing"
	"time"
)

func TestSetHAReplacesOwnAndSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	h := hourAt("2026-10-05T10:00:00Z")
	store := NewStore(dir)
	store.AddOwn(HourRecord{Hour: h, KWh: map[string]float64{"pv": 0.4}, Covered: 3600})
	if err := store.SetHA([]HARecord{{Hour: h, Role: "pv", KWh: 0.5}, {Hour: h.Add(time.Hour), Role: "pv", KWh: 0.6}}); err != nil {
		t.Fatal(err)
	}
	reloaded := NewStore(dir)
	for _, c := range []struct {
		hour time.Time
		kwh  float64
	}{{h, 0.5}, {h.Add(time.Hour), 0.6}} {
		source, err := reloaded.SourceAt("pv", c.hour)
		if err != nil || source != SourceHA {
			t.Fatalf("%v: Quelle %q, %v", c.hour, source, err)
		}
	}
	var got float64
	reloaded.Each(h, h.Add(time.Hour), func(_ time.Time, m *Month, i int) { got = m.Roles["pv"].KWh[i] })
	if got != 0.5 {
		t.Fatalf("pv = %v", got)
	}
}

func TestHADaysCountsHAHoursPerUTCDay(t *testing.T) {
	store := NewStore(t.TempDir())
	day := hourAt("2026-10-30T00:00:00Z")
	var records []HARecord
	for h := 0; h < 24; h++ {
		records = append(records, HARecord{Hour: day.Add(time.Duration(h) * time.Hour), Role: "pv", KWh: 0.1})
	}
	// Tag 3 liegt im Folgemonat (November), 5 Stunden.
	for h := 0; h < 5; h++ {
		records = append(records, HARecord{Hour: day.Add(48*time.Hour + time.Duration(h)*time.Hour), Role: "pv", KWh: 0.1})
	}
	store.SetHA(records)
	store.AddOwn(HourRecord{Hour: day.Add(24 * time.Hour), KWh: map[string]float64{"pv": 1}, Covered: 3600})

	got, err := store.HADays("pv", day.Add(-24*time.Hour), 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []int{0, 24, 0, 5, 0}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("HADays = %v, erwartet %v", got, want)
		}
	}
	if counts, _ := store.HADays("load_total", day, 2); counts[0] != 0 || counts[1] != 0 {
		t.Fatalf("fremde Rolle = %v", counts)
	}
}

func TestHADaysOverYearsWithoutFilesReadsEachMonthOnce(t *testing.T) {
	store := NewStore(t.TempDir())
	counts, err := store.HADays("pv", hourAt("2016-10-01T00:00:00Z"), 3650)
	if err != nil || len(counts) != 3650 {
		t.Fatalf("len=%d err=%v", len(counts), err)
	}
	if len(store.missing) < 119 || len(store.missing) > 121 {
		t.Fatalf("%d fehlende Monate gemerkt", len(store.missing))
	}
}

func TestSourceAtWithoutDataIsNone(t *testing.T) {
	source, err := NewStore(t.TempDir()).SourceAt("pv", hourAt("2026-10-05T10:00:00Z"))
	if err != nil || source != SourceNone {
		t.Fatalf("%q %v", source, err)
	}
}

func TestFillHAKeepsCoveredHour(t *testing.T) {
	h := hourAt("2026-10-05T10:00:00Z")
	m := NewMonth(h)
	m.AddOwn(h, map[string]float64{"pv": 0.4}, 3300)
	i, _ := m.Index(h)
	if m.FillHA(h, "pv", 0.9) {
		t.Fatal("eigene Stunde mit 3300 s wurde ersetzt")
	}
	if m.FillHA(h, "load", 0.2) {
		t.Fatal("neue Rolle in gedeckter Stunde wurde ergaenzt")
	}
	if _, ok := m.Roles["load"]; ok {
		t.Fatal("Rolle load in gedeckter Stunde angelegt")
	}
	if m.Roles["pv"].KWh[i] != 0.4 || m.Roles["pv"].Source[i] != SourceOwn {
		t.Fatalf("pv = %v, Quelle %q", m.Roles["pv"].KWh[i], m.Roles["pv"].Source[i])
	}
}

func TestFillHAReplacesShortHour(t *testing.T) {
	h := hourAt("2026-10-05T10:00:00Z")
	m := NewMonth(h)
	m.AddOwn(h, map[string]float64{"pv": 0.4}, 1200)
	if !m.FillHA(h, "pv", 0.9) {
		t.Fatal("kurze eigene Stunde blieb stehen")
	}
	i, _ := m.Index(h)
	if m.Roles["pv"].KWh[i] != 0.9 || m.Roles["pv"].Source[i] != SourceHA {
		t.Fatalf("pv = %v, Quelle %q", m.Roles["pv"].KWh[i], m.Roles["pv"].Source[i])
	}
}

func TestFillHAFillsEmptyHour(t *testing.T) {
	h := hourAt("2026-10-05T10:00:00Z")
	m := NewMonth(h)
	if !m.FillHA(h, "pv", 0.7) {
		t.Fatal("leere Stunde wurde nicht gefuellt")
	}
	i, _ := m.Index(h)
	if m.Roles["pv"].KWh[i] != 0.7 || m.Roles["pv"].Source[i] != SourceHA {
		t.Fatalf("pv = %v, Quelle %q", m.Roles["pv"].KWh[i], m.Roles["pv"].Source[i])
	}
}

func TestFillHASameValueWritesNothing(t *testing.T) {
	store := NewStore(t.TempDir())
	h := hourAt("2026-10-05T10:00:00Z")
	if err := store.FillHA([]HARecord{{Hour: h, Role: "pv", KWh: 0.5}}); err != nil {
		t.Fatal(err)
	}
	before := store.Revision()
	if err := store.FillHA([]HARecord{{Hour: h, Role: "pv", KWh: 0.5}}); err != nil {
		t.Fatal(err)
	}
	if store.Revision() != before {
		t.Fatalf("Revision %d, vorher %d", store.Revision(), before)
	}
}

func TestServiceReportsBackfill(t *testing.T) {
	store := NewStore(t.TempDir())
	svc := &Service{Store: store, Location: time.UTC, Backfill: func() SyncStatus { return SyncStatus{Connected: true, MissingDays: 4} }}
	resp, err := svc.Stats("day", "")
	if err != nil || resp.Companion == nil || resp.Companion.MissingDays != 4 || !resp.Companion.Connected {
		t.Fatalf("Companion = %+v, err %v", resp.Companion, err)
	}
}
