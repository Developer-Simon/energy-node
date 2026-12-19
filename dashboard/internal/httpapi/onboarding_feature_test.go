package httpapi

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/versions"
)

// piHas is the feature map of the Pi form with everything installed.
func piHas() map[string]bool {
	return features.Default().Map()
}

func TestTourDropsStepsOfMissingFeatures(t *testing.T) {
	has := features.Build(features.Inputs{Form: features.FormAddon}).Map()
	user := auth.User{Roles: []string{"network"}}
	tour := &versions.HighlightTour{Steps: []versions.TourStep{
		{Page: "tailscale", Target: "known", Device: "any", Need: "network"},
		{Page: "backup", Target: "known", Device: "any"},
	}}
	got := onboardingTourFor(user, has, tour, nil, anyTourCondition)
	if got == nil || len(got.Steps) != 1 || got.Steps[0].Page != "backup" {
		t.Fatalf("tour = %+v, want only the backup step", got)
	}
}

func TestTourOfOnlyMissingStepsIsLimited(t *testing.T) {
	has := features.Build(features.Inputs{Form: features.FormAddon}).Map()
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	tour := &versions.HighlightTour{Steps: []versions.TourStep{
		{Page: "network", Target: "known", Device: "any"},
	}}
	if !tourLimitedFor(user, has, tour) {
		t.Fatal("limited = false, want true for a tour whose only page is missing on the addon")
	}
}

// Ohne Benutzerverwaltung (Add-on) zählt, wer das System bedienen darf, für die
// Einrichtung als Admin.
func TestOnboardingAdminWithoutUserManagement(t *testing.T) {
	admin := auth.User{Roles: []string{auth.RoleSystemActions}}
	if got := onboardingRoleOf(admin); got != onboardingRoleUser {
		t.Fatalf("with user management: role %q, want user", got)
	}
	auth.SetFeatureCheck(func(f string) bool { return f != "local_users" })
	t.Cleanup(func() { auth.SetFeatureCheck(nil) })
	// user_management now exists on every form, so the local_users check no
	// longer removes it: the system-actions account stays a user.
	if got := onboardingRoleOf(admin); got != onboardingRoleUser {
		t.Fatalf("with local_users off: role %q, want user", got)
	}
	if got := onboardingRoleOf(auth.User{Roles: []string{auth.RoleViewOverview}}); got != onboardingRoleUser {
		t.Fatalf("plain user: role %q, want user", got)
	}
}

func TestTourHomeAssistantStepNeedsCompanionOrLogin(t *testing.T) {
	user := auth.User{Roles: []string{auth.RoleViewOverview}}
	tour := &versions.HighlightTour{Steps: []versions.TourStep{
		{Page: "homeassistant", Target: "known", Device: "any"},
	}}
	addon := features.Build(features.Inputs{Form: features.FormAddon}).Map()
	for name, has := range map[string]map[string]bool{"pi": piHas(), "addon": addon} {
		if got := onboardingTourFor(user, has, tour, nil, anyTourCondition); got == nil || len(got.Steps) != 1 {
			t.Errorf("%s: tour = %+v, want the homeassistant step", name, got)
		}
	}
	if got := onboardingTourFor(user, map[string]bool{}, tour, nil, anyTourCondition); got != nil {
		t.Errorf("ohne companion und ha_login: tour = %+v, want none", got)
	}
}
