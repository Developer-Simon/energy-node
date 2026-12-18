package onboarding

import (
	"slices"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

func TestCatalogAddonSteps(t *testing.T) {
	steps := Catalog(features.Build(features.Inputs{Form: features.FormAddon}).Map())
	want := []string{"theme", "title", "statusbar", "tabwidth", "tiles", "devices", "roles", "devicemap", "automations"}
	if got := stepIDs(steps); !slices.Equal(got, want) {
		t.Fatalf("addon step IDs = %v, want %v", got, want)
	}
}

func TestCatalogPiUnchanged(t *testing.T) {
	has := features.Default().Map()
	has["example"] = true
	want := []string{
		"users", "guest", "tailscale", "companion",
		"theme", "title", "statusbar", "tabwidth", "tiles",
		"updates", "metrics", "example",
		"configservice", "config", "devices", "roles", "devicemap", "automations",
	}
	if got := stepIDs(Catalog(has)); !slices.Equal(got, want) {
		t.Fatalf("pi step IDs = %v, want %v", got, want)
	}
}
