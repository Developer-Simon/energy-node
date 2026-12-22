package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/energystats"
	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
	"github.com/Developer-Simon/energy-node-dashboard/internal/storage"
)

func TestStatsMode(t *testing.T) {
	cases := []struct {
		mode   string
		haMode bool
		want   string
	}{
		{energystats.RecordingAlways, false, energystats.RecordingAlways},
		{energystats.RecordingPauseWithCompanion, false, energystats.RecordingPauseWithCompanion},
		{energystats.RecordingPauseWithCompanion, true, energystats.RecordingAlways},
		{energystats.RecordingOff, true, energystats.RecordingOff},
	}
	for _, c := range cases {
		if got := statsMode(c.mode, c.haMode); got != c.want {
			t.Fatalf("statsMode(%q, %v) = %q, want %q", c.mode, c.haMode, got, c.want)
		}
	}
}

func TestMinutePlanPausesInHAMode(t *testing.T) {
	value := settings.Default()
	value.LearningMinutesMode = settings.LearningMinutesAuto
	none := storage.Status{Mode: storage.ModeNone}

	paired := minuteSnapshotFor(value, "", none, t.TempDir(), "", learnrec.Limits{}, true)
	if !paired.plan.PauseMode {
		t.Fatalf("PauseMode = false, want true with companion and no drive")
	}

	unpaired := minuteSnapshotFor(value, "", none, t.TempDir(), "", learnrec.Limits{}, false)
	if unpaired.plan.PauseMode {
		t.Fatalf("PauseMode = true without companion, want false")
	}
}
