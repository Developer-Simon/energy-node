package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

func TestLoadFeatureSet(t *testing.T) {
	env := func(value string) func(string) string {
		return func(key string) string {
			if key != features.EnvVar {
				t.Fatalf("getenv key = %q, want %q", key, features.EnvVar)
			}
			return value
		}
	}

	t.Run("addon", func(t *testing.T) {
		set, err := loadFeatureSet(env("addon"), appconfig.Config{})
		if err != nil {
			t.Fatalf("loadFeatureSet: %v", err)
		}
		if set.Form() != features.FormAddon {
			t.Errorf("Form() = %q, want addon", set.Form())
		}
	})

	t.Run("unset means pi", func(t *testing.T) {
		set, err := loadFeatureSet(env(""), appconfig.Config{})
		if err != nil {
			t.Fatalf("loadFeatureSet: %v", err)
		}
		if set.Form() != features.FormPi {
			t.Errorf("Form() = %q, want pi", set.Form())
		}
	})

	t.Run("unknown form is an error", func(t *testing.T) {
		if _, err := loadFeatureSet(env("nope"), appconfig.Config{}); err == nil {
			t.Fatal("loadFeatureSet with unknown form returned no error")
		}
	})

	t.Run("installed_services feeds the feature list", func(t *testing.T) {
		cfg := appconfig.Config{InstalledServices: map[string]bool{"tailscale": false}}
		set, err := loadFeatureSet(env(""), cfg)
		if err != nil {
			t.Fatalf("loadFeatureSet: %v", err)
		}
		if set.Has(features.Tailscale) {
			t.Error("Has(Tailscale) = true, want false when tailscale is not installed")
		}
	})
}
