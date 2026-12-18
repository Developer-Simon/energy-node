package onboarding

import (
	"slices"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

// Step beschreibt einen Schritt der Einrichtungsführung. Installer markiert die
// Schritte, die auch im Installer vorkommen. Needs nennt die Funktion
// (features.Feature), ohne die der Schritt entfällt, leer heißt immer
// vorhanden.
type Step struct {
	ID        string
	Area      string
	Installer bool
	Needs     string
}

// Catalog liefert die Schritte in Anzeigereihenfolge. Ein Schritt mit Needs
// entfällt, wenn has[Needs] nicht gesetzt ist. Der Schritt example steht,
// solange das Beispiel existiert, der Aufrufer setzt has["example"] dafür.
func Catalog(has map[string]bool) []Step {
	steps := []Step{
		{ID: "users", Area: "access", Installer: true, Needs: "local_users"},
		{ID: "guest", Area: "access", Installer: true, Needs: "local_users"},
		{ID: "tailscale", Area: "access", Needs: "tailscale"},
		{ID: "companion", Area: "access", Needs: "companion"},
		{ID: "theme", Area: "display", Installer: true},
		{ID: "title", Area: "display", Installer: true},
		{ID: "statusbar", Area: "display", Installer: true},
		{ID: "tabwidth", Area: "display", Installer: true},
		{ID: "tiles", Area: "display"},
		{ID: "updates", Area: "system", Installer: true, Needs: "update_check"},
		{ID: "metrics", Area: "system", Installer: true, Needs: "node_metrics"},
		{ID: "example", Area: "devices", Needs: "example"},
		{ID: "configservice", Area: "devices", Needs: "device_services"},
		{ID: "config", Area: "devices", Needs: "device_services"},
		{ID: "devices", Area: "devices"},
		{ID: "roles", Area: "devices"},
		{ID: "devicemap", Area: "devices"},
		{ID: "automations", Area: "devices", Needs: "automation"},
	}
	kept := steps[:0]
	for _, step := range steps {
		if step.Needs == "" || has[step.Needs] {
			kept = append(kept, step)
		}
	}
	return kept
}

// DetectInput is everything Detect reads. GuestAccess is the state of the
// guest access switch, true is the default. ExampleEnded is true when the
// example note exists but the example is no longer running.
type DetectInput struct {
	Settings     settings.Settings
	Energy       settings.EnergyConfig
	MQTT         settings.MQTTConfig
	Users        []auth.User
	GuestAccess  bool
	ExampleEnded bool
}

// Detect liefert StepDone für die Schritte, deren Einstellungen vom Standard
// abweichen. Offene Schritte fehlen in der Karte. Geräte einrichten, Geräte,
// Gerätekarte und Kacheln werden nie automatisch erledigt. Metriken gelten als
// erledigt, sobald eine Metrik aus ist, Gastzugang, sobald er abgeschaltet ist,
// der Systemstatus, sobald er vom Standard abweicht, und das Beispiel, sobald
// es beendet ist.
func Detect(in DetectInput) map[string]StepState {
	set := in.Settings
	defaults := settings.Default()
	detected := make(map[string]StepState)
	mark := func(id string, done bool) {
		if done {
			detected[id] = StepDone
		}
	}
	mark("theme", set.Theme != defaults.Theme)
	mark("title", strings.TrimSpace(set.DashboardTitle) != "" ||
		strings.TrimSpace(set.DashboardSubtitle) != "" ||
		set.DashboardTitleHidden || set.DashboardSubtitleHidden)
	mark("statusbar", set.ShowRuntimeStatus != defaults.ShowRuntimeStatus)
	mark("tabwidth", !slices.Equal(set.WidePanels, defaults.WidePanels))
	mark("updates", set.UpdateCheckDisabled)
	mark("roles", hasAssignedRole(in.Energy))
	mark("users", hasNonAdminAccount(in.Users))
	mark("metrics", anyMetricOff(in.MQTT))
	mark("guest", !in.GuestAccess)
	mark("example", in.ExampleEnded)
	return detected
}

// anyMetricOff meldet, ob mindestens eine Metrik ausdrücklich abgeschaltet ist.
func anyMetricOff(mqtt settings.MQTTConfig) bool {
	for _, metric := range nodeagent.Metrics {
		if !mqtt.MetricEnabled(metric) {
			return true
		}
	}
	return false
}

// Merge legt die erkannten Zustände unter die gespeicherten. Gespeichert
// (later, installer, done) gewinnt, erkannt füllt die Lücken.
func Merge(detected map[string]StepState, stored map[string]StepState) map[string]StepState {
	merged := make(map[string]StepState, len(detected)+len(stored))
	for id, state := range detected {
		merged[id] = state
	}
	for id, state := range stored {
		merged[id] = state
	}
	return merged
}

func hasAssignedRole(energy settings.EnergyConfig) bool {
	for _, assignment := range energy.Assignments {
		if assignment.Role != "" {
			return true
		}
	}
	return false
}

// hasNonAdminAccount zählt lokale Konten ohne user_management. Gastkonten
// gehören nicht dazu.
func hasNonAdminAccount(users []auth.User) bool {
	for _, user := range users {
		if !user.Guest && !auth.HasRole(user, auth.RoleUserManagement) {
			return true
		}
	}
	return false
}
