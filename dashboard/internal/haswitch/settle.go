package haswitch

import (
	"context"
	"fmt"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
)

// failedApplyMissing ist der Fehlercode, wenn das Einspielen kein Ergebnis hinterlassen hat.
const failedApplyMissing = "apply_missing"

// SettleDeps sind die Systemzugriffe, die Settle nach dem Neustart braucht.
type SettleDeps struct {
	DataDir     string
	ApplyConfig func(ctx context.Context, config []byte) error // StageAndApplyAppConfig
	Restart     func(ctx context.Context) error                // RestartDashboard
	Now         func() time.Time
}

// Settle wertet einen Wechsel der Datenquelle aus, der vor dem Neustart vorgemerkt wurde.
// Ohne Marke geschieht nichts. Ist das Einspielen gelungen, wird der Zustand gesetzt.
// Sonst kommt die alte Konfiguration zurück, der Fehler wird gemerkt und das Dashboard
// startet neu. Schlägt das Zurückschreiben fehl, bleibt die Marke für den nächsten Start.
func Settle(ctx context.Context, d SettleDeps) error {
	marker, previous, pending, err := ReadMarker(d.DataDir)
	if err != nil {
		return err
	}
	if !pending {
		return nil
	}
	res, err := backup.ReadResult(d.DataDir)
	if err != nil {
		return err
	}

	if res != nil && res.OK && res.FinishedAt.After(marker.At) {
		return settleSucceeded(d.DataDir, marker)
	}

	code := failedApplyMissing
	if res != nil && res.FinishedAt.After(marker.At) && res.Code != "" {
		code = res.Code
	}
	if err := d.ApplyConfig(ctx, previous); err != nil {
		return fmt.Errorf("haswitch: alte Konfiguration nicht zurückgeschrieben: %w", err)
	}
	s, err := LoadState(d.DataDir)
	if err != nil {
		return err
	}
	s.Failed = code
	if err := SaveState(d.DataDir, s); err != nil {
		return err
	}
	if err := RemoveMarker(d.DataDir); err != nil {
		return err
	}
	return d.Restart(ctx)
}

// settleSucceeded schreibt den Zustand nach einem gelungenen Einspielen und räumt die Marke weg.
func settleSucceeded(dataDir string, marker Marker) error {
	var s State
	switch marker.Target {
	case "ha":
		s = State{
			Version:       1,
			SwitchedAt:    marker.At,
			Archive:       marker.Archive,
			Devices:       marker.Devices,
			DisabledRules: marker.DisabledRules,
		}
	case "mqtt":
		s = State{Version: 1, Dismissed: true}
	default:
		if err := RemoveMarker(dataDir); err != nil {
			return err
		}
		return fmt.Errorf("haswitch: unbekanntes Ziel %q in der Marke", marker.Target)
	}
	if err := SaveState(dataDir, s); err != nil {
		return err
	}
	return RemoveMarker(dataDir)
}
