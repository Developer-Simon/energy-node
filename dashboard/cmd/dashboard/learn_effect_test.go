package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
)

// effectTestRunner builds an effect runner over a fixed rule document and
// counts the day file loads.
func effectTestRunner(t *testing.T, doc []byte, loads *int) *effectRunner {
	t.Helper()
	dir := t.TempDir()
	return &effectRunner{
		store:   autolearn.LoadEffectStore(filepath.Join(dir, "effects.json"), nil),
		readDoc: func() ([]byte, error) { return doc, nil },
		days: func(from, to time.Time) ([]autolearn.DayFile, error) {
			*loads++
			return nil, nil
		},
		candidates: func() []autolearn.Candidate { return nil },
		shown:      func() map[string]autolearn.Shown { return nil },
		season:     autolearn.LoadSeasonStore(filepath.Join(dir, "season.json"), nil),
		enabled:    func() bool { return true },
	}
}

func TestEffectRunnerLoadsDaysOnlyForNewRuleOrDailyRun(t *testing.T) {
	loads := 0
	r := effectTestRunner(t, []byte(effectRuleDoc), &loads)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)

	r.Run(now)
	r.Run(now.Add(time.Minute))
	r.Run(now.Add(2 * time.Minute))
	if loads != 1 {
		t.Fatalf("day file loads over three rounds of one day = %d, want 1 (the new rule)", loads)
	}
	if r.store.Len() != 1 {
		t.Fatalf("entries = %d, want 1 for the learned rule", r.store.Len())
	}

	// The next morning the daily run loads the day files again, once.
	r.Run(time.Date(2026, 11, 26, 4, 0, 0, 0, time.Local))
	if loads != 2 {
		t.Fatalf("day file loads after the daily run = %d, want 2", loads)
	}
}

func TestEffectRunnerUnreadableDocumentKeepsEntries(t *testing.T) {
	loads := 0
	r := effectTestRunner(t, []byte(effectRuleDoc), &loads)
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)
	r.Run(now)

	r.readDoc = func() ([]byte, error) { return nil, os.ErrNotExist }
	r.Run(now.AddDate(0, 0, 1).Add(5 * time.Hour))
	if r.store.Len() != 1 {
		t.Fatalf("entries after an unreadable document = %d, want 1 kept", r.store.Len())
	}
}

func TestEffectRunnerDisabledDoesNothing(t *testing.T) {
	loads := 0
	r := effectTestRunner(t, []byte(effectRuleDoc), &loads)
	r.enabled = func() bool { return false }
	r.Run(time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local))
	if loads != 0 || r.store.Len() != 0 {
		t.Fatalf("disabled runner loads = %d, entries = %d, want none", loads, r.store.Len())
	}
}

func TestEffectRunnerTakesCandidateValuesWhenNotShown(t *testing.T) {
	dir := t.TempDir()
	effects := filepath.Join(dir, "effects.json")
	loads := 0
	r := effectTestRunner(t, []byte(effectRuleDoc), &loads)
	r.store = autolearn.LoadEffectStore(effects, nil)
	r.candidates = func() []autolearn.Candidate {
		return []autolearn.Candidate{{
			Finding: autolearn.Finding{ID: "switchtime:r1:dev-a"},
			Values:  map[string]float64{"time": 1305},
			Spread:  map[string]float64{"time": 10},
		}}
	}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.Local)
	r.Run(now)

	raw, err := os.ReadFile(effects)
	if err != nil {
		t.Fatalf("effects file: %v", err)
	}
	var f struct {
		Entries []struct {
			Rule   string             `json:"rule"`
			Values map[string]float64 `json:"values"`
			Series []float64          `json:"series"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("effects file: %v", err)
	}
	if len(f.Entries) != 1 || f.Entries[0].Rule != "r1" {
		t.Fatalf("entries = %+v, want one entry for r1", f.Entries)
	}
	if f.Entries[0].Values["time"] != 1305 {
		t.Errorf("values = %v, want the candidate time 1305", f.Entries[0].Values)
	}
	if len(f.Entries[0].Series) != 1 {
		t.Errorf("series = %v, want one nightly value after the new entry", f.Entries[0].Series)
	}
}
