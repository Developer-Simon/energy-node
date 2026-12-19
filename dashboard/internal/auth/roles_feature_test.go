package auth

import (
	"path/filepath"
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

func TestUserManagementExistsOnEveryForm(t *testing.T) {
	for _, form := range []features.Form{features.FormPi, features.FormAddon, features.FormCompose} {
		set := features.Build(features.Inputs{Form: form})
		SetFeatureCheck(func(name string) bool { return set.Has(features.Feature(name)) })
		if !RoleAvailable(RoleUserManagement) {
			t.Errorf("%s: user_management should exist", form)
		}
		if form == features.FormAddon && RoleAvailable(RoleHTTPLogin) {
			t.Errorf("addon: http_login must stay unavailable")
		}
	}
	SetFeatureCheck(nil)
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

func TestGuestPresetKeepsUnavailableRoles(t *testing.T) {
	manager, err := NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	manager.guestRoles = []string{RoleNetwork}
	manager.mu.Unlock()

	SetFeatureCheck(func(f string) bool { return f != "network" })
	t.Cleanup(func() { SetFeatureCheck(nil) })

	if err := manager.SetGuestRoles("admin", []string{RoleViewOverview}); err != nil {
		t.Fatal(err)
	}
	if want := []string{RoleNetwork, RoleViewOverview}; !reflect.DeepEqual(manager.GuestRoles(), want) {
		t.Fatalf("guest preset = %v, want %v", manager.GuestRoles(), want)
	}
}

func TestHAPresetKeepsUnavailableRoles(t *testing.T) {
	manager, err := NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SetHARoles("admin", []string{RoleNetwork}, []string{RoleViewOverview}); err != nil {
		t.Fatal(err)
	}

	SetFeatureCheck(func(f string) bool { return f != "network" })
	t.Cleanup(func() { SetFeatureCheck(nil) })

	if err := manager.SetHARoles("admin", []string{RoleViewOverview}, []string{RoleViewDevices}); err != nil {
		t.Fatal(err)
	}
	admin, user, _ := manager.HARoles()
	if want := []string{RoleNetwork, RoleViewOverview}; !reflect.DeepEqual(admin, want) {
		t.Fatalf("HA admin preset = %v, want %v", admin, want)
	}
	if want := []string{RoleViewDevices}; !reflect.DeepEqual(user, want) {
		t.Fatalf("HA user preset = %v, want %v", user, want)
	}
}
