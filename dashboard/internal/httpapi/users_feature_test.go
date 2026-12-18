package httpapi

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
)

// Ein Konto behält ein Recht, das die Form nicht hat, auch wenn die Oberfläche
// es beim Speichern nicht mitschickt.
func TestSavingAccountKeepsUnavailableRoles(t *testing.T) {
	router, manager := newRestrictedTestRouter(t, nil)
	adminCookie, adminCSRF := sessionFor(t, router, "admin", usersAdminPassword)
	createRestrictedTestAccount(t, manager, "anna", []string{auth.RoleNetwork})

	auth.SetFeatureCheck(func(f string) bool { return f != "network" })
	t.Cleanup(func() { auth.SetFeatureCheck(nil) })

	recorder := usersCall(router, http.MethodPut, "/api/v1/users/anna", `{"roles":["view_overview"],"disabled":false}`, adminCookie, adminCSRF, true)
	wantUsersStatus(t, recorder, http.StatusOK)

	for _, user := range manager.Users() {
		if user.Username != "anna" {
			continue
		}
		want := []string{auth.RoleNetwork, auth.RoleViewOverview}
		if !reflect.DeepEqual(user.Roles, want) {
			t.Fatalf("stored roles = %v, want %v", user.Roles, want)
		}
		return
	}
	t.Fatal("anna is not stored")
}
