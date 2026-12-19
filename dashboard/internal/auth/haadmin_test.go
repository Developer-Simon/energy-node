package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeSupervisor spielt den Supervisor-WebSocket nach. users ist die Antwort
// auf config/auth/list. authOK false liefert auth_invalid statt auth_ok.
type fakeSupervisor struct {
	users   []map[string]any
	authOK  bool
	conns   atomic.Int32
	srv     *httptest.Server
	gotAuth atomic.Value // Token aus der auth-Nachricht
}

func newFakeSupervisor(t *testing.T, users []map[string]any, authOK bool) *fakeSupervisor {
	t.Helper()
	f := &fakeSupervisor{users: users, authOK: authOK}
	upgrader := websocket.Upgrader{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.conns.Add(1)
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteJSON(map[string]any{"type": "auth_required"})
		var msg map[string]any
		if err := c.ReadJSON(&msg); err != nil {
			return
		}
		if tok, ok := msg["access_token"].(string); ok {
			f.gotAuth.Store(tok)
		}
		if !f.authOK {
			_ = c.WriteJSON(map[string]any{"type": "auth_invalid", "message": "Invalid access token"})
			return
		}
		_ = c.WriteJSON(map[string]any{"type": "auth_ok"})
		var req map[string]any
		if err := c.ReadJSON(&req); err != nil {
			return
		}
		_ = c.WriteJSON(map[string]any{
			"id":      req["id"],
			"type":    "result",
			"success": true,
			"result":  f.users,
		})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// wsURL ist die URL, wie sie SupervisorAdmins.URL erwartet.
func (f *fakeSupervisor) wsURL() string {
	return "ws" + strings.TrimPrefix(f.srv.URL, "http") + "/core/websocket"
}

func adminUsers() []map[string]any {
	return []map[string]any{
		{"id": "a", "username": "simon", "name": "Simon", "group_ids": []string{"system-admin"}},
		{"id": "b", "username": "gast", "name": "Gast", "group_ids": []string{"system-users"}},
	}
}

func TestGroupsAreAdmin(t *testing.T) {
	cases := map[string]bool{
		"system-admin":               true,
		"system-users":               false,
		"":                           false,
		"system-users, system-admin": true,
		"system-admin-x":             false,
	}
	for in, want := range cases {
		if got := GroupsAreAdmin(in); got != want {
			t.Errorf("GroupsAreAdmin(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSupervisorAdminsReadsGroupIDs(t *testing.T) {
	f := newFakeSupervisor(t, adminUsers(), true)
	s := &SupervisorAdmins{URL: f.wsURL(), Token: "tok", TTL: time.Minute, FailTTL: time.Minute}
	ctx := context.Background()

	if !s.IsAdmin(ctx, "a", "simon") {
		t.Error("IsAdmin(a) = false, want true (group system-admin)")
	}
	if s.IsAdmin(ctx, "b", "gast") {
		t.Error("IsAdmin(b) = true, want false (group system-users)")
	}
	if got, _ := f.gotAuth.Load().(string); got != "tok" {
		t.Errorf("token in auth message = %q, want %q", got, "tok")
	}
}

func TestSupervisorAdminsCachesTheList(t *testing.T) {
	f := newFakeSupervisor(t, adminUsers(), true)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s := &SupervisorAdmins{
		URL: f.wsURL(), Token: "tok",
		TTL: 5 * time.Minute, FailTTL: time.Minute,
		Now: func() time.Time { return now },
	}
	ctx := context.Background()

	s.IsAdmin(ctx, "a", "simon")
	s.IsAdmin(ctx, "b", "gast")
	if n := f.conns.Load(); n != 1 {
		t.Fatalf("connections within TTL = %d, want 1", n)
	}

	now = now.Add(5*time.Minute + time.Second)
	s.IsAdmin(ctx, "a", "simon")
	if n := f.conns.Load(); n != 2 {
		t.Fatalf("connections after TTL = %d, want 2", n)
	}
}

func TestSupervisorAdminsFallsBackToNames(t *testing.T) {
	f := newFakeSupervisor(t, nil, false)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s := &SupervisorAdmins{
		URL: f.wsURL(), Token: "bad",
		Fallback: []string{"simon"},
		TTL:      5 * time.Minute, FailTTL: time.Minute,
		Now: func() time.Time { return now },
	}
	ctx := context.Background()

	if !s.IsAdmin(ctx, "x", "Simon") {
		t.Error("IsAdmin(x, Simon) = false, want true (fallback, case ignored)")
	}
	if s.IsAdmin(ctx, "y", "gast") {
		t.Error("IsAdmin(y, gast) = true, want false")
	}
	if n := f.conns.Load(); n != 1 {
		t.Fatalf("connections after failed auth = %d, want 1", n)
	}

	now = now.Add(30 * time.Second)
	s.IsAdmin(ctx, "x", "Simon")
	if n := f.conns.Load(); n != 1 {
		t.Fatalf("connections within FailTTL = %d, want 1", n)
	}
}

func TestReadAddonAdminNames(t *testing.T) {
	dir := t.TempDir()

	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"admin_users":["simon"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	names, err := ReadAddonAdminNames(good)
	if err != nil || len(names) != 1 || names[0] != "simon" {
		t.Fatalf("ReadAddonAdminNames(good) = %v, %v; want [simon], nil", names, err)
	}

	names, err = ReadAddonAdminNames(filepath.Join(dir, "missing.json"))
	if err != nil || names != nil {
		t.Fatalf("ReadAddonAdminNames(missing) = %v, %v; want nil, nil", names, err)
	}

	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte(`{"admin_users":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadAddonAdminNames(broken); err == nil {
		t.Fatal("ReadAddonAdminNames(broken) error = nil, want error")
	}
}
