package auth

import (
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
)

func TestUnavailableRolesDisappearButStayStored(t *testing.T) {
	SetFeatureCheck(func(f string) bool { return f != "network" })
	t.Cleanup(func() { SetFeatureCheck(nil) })

	for _, info := range Roles() {
		if info.Key == RoleNetwork {
			t.Fatal("Roles() still lists network")
		}
	}
	for _, key := range AllRoles() {
		if key == RoleNetwork {
			t.Fatal("AllRoles() still lists network")
		}
	}
	if HasRole(User{Roles: []string{RoleNetwork}}, RoleNetwork) {
		t.Fatal("HasRole(network) must be false without the feature")
	}
	effective := EffectiveUser(Session{User: User{Roles: []string{RoleNetwork, RoleViewOverview}}}, true)
	if want := []string{RoleViewOverview}; !reflect.DeepEqual(effective.Roles, want) {
		t.Fatalf("EffectiveUser roles = %v, want %v", effective.Roles, want)
	}
	if got := Normalize([]string{RoleNetwork}); !reflect.DeepEqual(got, []string{RoleNetwork}) {
		t.Fatalf("Normalize must keep network, got %v", got)
	}
	got := KeepUnavailable([]string{RoleNetwork, RoleViewOverview}, []string{RoleViewDevices})
	if want := []string{RoleNetwork, RoleViewDevices}; !reflect.DeepEqual(got, want) {
		t.Fatalf("KeepUnavailable = %v, want %v", got, want)
	}
}

func TestFeatureCheckNilKeepsEverything(t *testing.T) {
	SetFeatureCheck(nil)
	if n := len(Roles()); n != len(roleCatalog) {
		t.Fatalf("Roles() = %d entries, want %d", n, len(roleCatalog))
	}
	if !RoleAvailable(RoleNetwork) {
		t.Fatal("network must be available without a feature check")
	}
}

func TestEveryFeatureRoleNamesAKnownFeature(t *testing.T) {
	known := features.Default().Map()
	for _, info := range roleCatalog {
		if info.Feature == "" {
			continue
		}
		if _, ok := known[info.Feature]; !ok {
			t.Errorf("role %s names unknown feature %q", info.Key, info.Feature)
		}
	}
}
