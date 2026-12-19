package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// AdminResolver answers whether a Home Assistant user is an admin.
type AdminResolver interface {
	IsAdmin(ctx context.Context, userID, username string) bool
}

// SupervisorAdmins fragt den Supervisor, welche Home-Assistant-Benutzer
// Administratoren sind. Die Benutzerliste wird TTL lang zwischengespeichert,
// nach einem Fehler wird FailTTL lang nicht erneut gefragt. Dann gilt nur
// Fallback (Vergleich des Benutzernamens ohne Groß- und Kleinschreibung).
type SupervisorAdmins struct {
	URL      string        // "ws://supervisor/core/websocket"
	Token    string        // SUPERVISOR_TOKEN
	Fallback []string      // admin_users from the add-on options
	TTL      time.Duration // 5 * time.Minute
	FailTTL  time.Duration // time.Minute
	Now      func() time.Time

	mu        sync.Mutex
	admins    map[string]bool // Benutzer-ID → Admin, aus der letzten erfolgreichen Liste
	loaded    bool
	expiresAt time.Time
}

// IsAdmin meldet, ob der Benutzer Admin ist.
func (s *SupervisorAdmins) IsAdmin(ctx context.Context, userID, username string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.expiresAt.IsZero() || !s.now().Before(s.expiresAt) {
		s.refresh(ctx)
	}
	if s.loaded && s.admins[userID] {
		return true
	}
	return s.fallbackMatch(username)
}

func (s *SupervisorAdmins) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// refresh holt die Benutzerliste. Bei Erfolg gilt sie TTL lang, bei Fehler
// wird FailTTL lang kein neuer Versuch gemacht. Aufrufer hält s.mu.
func (s *SupervisorAdmins) refresh(ctx context.Context) {
	admins, err := s.fetchAdmins(ctx)
	now := s.now()
	if err != nil {
		s.loaded = false
		s.admins = nil
		s.expiresAt = now.Add(s.FailTTL)
		return
	}
	s.loaded = true
	s.admins = admins
	s.expiresAt = now.Add(s.TTL)
}

func (s *SupervisorAdmins) fetchAdmins(ctx context.Context) (map[string]bool, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, s.URL, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))

	var hello struct {
		Type string `json:"type"`
	}
	if err := conn.ReadJSON(&hello); err != nil {
		return nil, err
	}
	if hello.Type != "auth_required" {
		return nil, fmt.Errorf("supervisor: unexpected message %q", hello.Type)
	}
	if err := conn.WriteJSON(map[string]string{"type": "auth", "access_token": s.Token}); err != nil {
		return nil, err
	}
	var authReply struct {
		Type string `json:"type"`
	}
	if err := conn.ReadJSON(&authReply); err != nil {
		return nil, err
	}
	if authReply.Type != "auth_ok" {
		return nil, fmt.Errorf("supervisor: auth rejected (%q)", authReply.Type)
	}
	if err := conn.WriteJSON(map[string]any{"id": 1, "type": "config/auth/list"}); err != nil {
		return nil, err
	}
	var reply struct {
		ID      int    `json:"id"`
		Type    string `json:"type"`
		Success bool   `json:"success"`
		Result  []struct {
			ID       string   `json:"id"`
			GroupIDs []string `json:"group_ids"`
		} `json:"result"`
	}
	if err := conn.ReadJSON(&reply); err != nil {
		return nil, err
	}
	if reply.Type != "result" || !reply.Success {
		return nil, errors.New("supervisor: config/auth/list failed")
	}

	admins := make(map[string]bool, len(reply.Result))
	for _, u := range reply.Result {
		for _, g := range u.GroupIDs {
			if g == "system-admin" {
				admins[u.ID] = true
				break
			}
		}
	}
	return admins, nil
}

func (s *SupervisorAdmins) fallbackMatch(username string) bool {
	for _, name := range s.Fallback {
		if strings.EqualFold(name, username) {
			return true
		}
	}
	return false
}

// GroupsAreAdmin reports whether an X-Remote-User-Groups value names
// system-admin. Values are split at commas and trimmed, the match is exact.
func GroupsAreAdmin(header string) bool {
	for _, g := range strings.Split(header, ",") {
		if strings.TrimSpace(g) == "system-admin" {
			return true
		}
	}
	return false
}

// ReadAddonAdminNames reads admin_users from the add-on options file. A
// missing file or field gives nil.
func ReadAddonAdminNames(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var opts struct {
		AdminUsers []string `json:"admin_users"`
	}
	if err := json.Unmarshal(data, &opts); err != nil {
		return nil, err
	}
	return opts.AdminUsers, nil
}
