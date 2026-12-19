package auth

import (
	"errors"
	"reflect"
)

// usersFileVersion ist die Version, die users.json heute schreibt. Eine
// Datei mit hoeherer Version wird nicht angefasst, siehe Spec Abschnitt 2.
const usersFileVersion = 10

// ErrUnsupportedUsersVersion meldet eine users.json aus einer neueren Version
// des Dashboards. Der Start bricht ab, die Datei bleibt unveraendert.
var ErrUnsupportedUsersVersion = errors.New("users: unsupported file version")

// legacyGuestRoles sind die sechs Gastrollen vor Version 2. Sie gehen in die
// explizite Gastvorgabe der Migration ein (Spec Abschnitt 2, Schritt 4).
var legacyGuestRoles = []string{RoleAutomations, RoleEditLayout, RoleCheckUpdates, RoleEditEnergy, RoleEditDeviceMap, RoleEditDeviceMapView}

// viewRoleKeys liefert die Ansehen-Berechtigungen in Katalogreihenfolge.
func viewRoleKeys() []string {
	var out []string
	for _, info := range roleCatalog {
		if info.Category == CategoryView {
			out = append(out, info.Key)
		}
	}
	return out
}

// migrateV1 bringt die Konten einer Datei der Version 1 nach Version 2 und
// liefert die Gastvorgabe. Die Schritte stehen in Spec Abschnitt 2, sie
// laufen einmal beim Uebergang und nie wieder.
func migrateV1(users map[string]User) []string {
	for name, user := range users {
		roles := append([]string(nil), user.Roles...)
		// Schritt 1: jedes Konto, auch jeder Gast.
		roles = append(roles, viewRoleKeys()...)
		roles = append(roles, RoleOperateDevices, RoleEditSettings, RoleEditConfig)
		// Schritt 2: wer automations hat, bedient sie auch.
		if containsRole(roles, RoleAutomations) {
			roles = append(roles, RoleOperateAutomations)
		}
		// Schritt 3: Nicht-Gast mit system_actions.
		if !user.Guest && containsRole(user.Roles, RoleSystemActions) {
			roles = append(roles, RoleInstallUpdates, RoleUpdateSettings, RoleTailscale, RoleViewLogs, RoleUserManagement)
		}
		// Schritt 5 (Version 3): Einrichten trennen, siehe migrateV2.
		user.Roles = Normalize(migrateV3(migrateV2(roles, user.Guest)))
		users[name] = user
	}
	// Schritt 4: die sechs bisherigen Gastrollen plus die Ergaenzungen aus
	// Schritt 1 und 2, nicht gastfaehige Schluessel fallen heraus.
	guest := append([]string(nil), legacyGuestRoles...)
	guest = append(guest, viewRoleKeys()...)
	guest = append(guest, RoleOperateDevices, RoleEditSettings, RoleEditConfig, RoleOperateAutomations)
	return Normalize(guestAllowedOnly(migrateV3(migrateV2(guest, true))))
}

// migrateV2 bringt die Rollen einer Datei der Version 2 nach Version 3: das
// Einrichten wird von tune_live_updates und edit_settings getrennt (Spec
// Abschnitt 2, Version 3). Die Eingabe sind die rohen Rollen, vor Normalize,
// weil Normalize den entfernten Schluessel tune_live_updates verwerfen wuerde.
// Niemand verliert ein Recht: wer tune_live_updates oder edit_settings hat,
// bekommt edit_setup; wer edit_config hat und kein Gast ist, bekommt
// setup_tiny_tuya. Die Pruefung auf edit_config nimmt die wirksamen Rollen,
// eine ohne view_config verworfene edit_config zaehlt also nicht.
func migrateV2(roles []string, guest bool) []string {
	out := make([]string, 0, len(roles)+2)
	hasSetup := false
	for _, key := range roles {
		if key == "tune_live_updates" {
			hasSetup = true
			continue
		}
		if key == RoleEditSettings {
			hasSetup = true
		}
		out = append(out, key)
	}
	if hasSetup {
		out = append(out, RoleEditSetup)
	}
	if !guest && containsRole(Normalize(roles), RoleEditConfig) {
		out = append(out, RoleSetupTinyTuya)
	}
	return out
}

// migrateV3 bringt die Geraete-Rechte einer Datei der Version 3 nach Version 4:
// wer view_devices hat, bekommt view_device_analysis, wer edit_layout hat,
// bekommt edit_device_appearance. Die Eingabe sind rohe Rollen, es gibt kein
// Normalize, die Aufrufer normalisieren selbst.
func migrateV3(roles []string) []string {
	out := append([]string(nil), roles...)
	if containsRole(roles, RoleViewDevices) {
		out = append(out, RoleViewDeviceAnalysis)
	}
	if containsRole(roles, RoleEditLayout) {
		out = append(out, RoleEditDeviceAppearance)
	}
	return out
}

// migrateV6 bringt die Rollen einer Datei der Version 6 nach Version 7: wer
// view_stats hat, bekommt view_efficiency. Ein Eintrag, der schon da ist,
// wird nicht doppelt angehaengt. Die Eingabe sind rohe Rollen, die Aufrufer
// normalisieren selbst.
func migrateV6(roles []string) []string {
	out := append([]string(nil), roles...)
	if containsRole(roles, RoleViewStats) && !containsRole(roles, RoleViewEfficiency) {
		out = append(out, RoleViewEfficiency)
	}
	return out
}

// migrateV8 bringt die Rollen einer Datei der Version 8 nach Version 9: wer
// view_energy oder view_automations hat, bekommt view_monitoring. Ein Eintrag,
// der schon da ist, wird nicht doppelt angehaengt. Die Eingabe sind rohe
// Rollen, die Aufrufer normalisieren selbst.
func migrateV8(roles []string) []string {
	out := append([]string(nil), roles...)
	if (containsRole(roles, RoleViewEnergy) || containsRole(roles, RoleViewAutomations)) && !containsRole(roles, RoleViewMonitoring) {
		out = append(out, RoleViewMonitoring)
	}
	return out
}

// withoutRole liefert eine Kopie ohne den Schluessel.
func withoutRole(roles []string, role string) []string {
	out := make([]string, 0, len(roles))
	for _, key := range roles {
		if key != role {
			out = append(out, key)
		}
	}
	return out
}

// legacyDefaultGuestRoles ist die bisherige Gastvorgabe: die Migration
// angewandt auf einen Gast mit der alten Rollenliste. Version 5 erkennt daran
// unveraenderte Vorgaben (migrateV4Locked).
func legacyDefaultGuestRoles() []string {
	return migrateV1(map[string]User{"guest": {Username: "guest", Guest: true, Roles: legacyGuestRoles}})
}

// defaultGuestRoles ist die Gastvorgabe einer neuen Installation: nur ansehen,
// keine Bearbeitung. Normalisiert, wie die Vorgabe nach einem Neustart aus
// users.json kommt, damit Migration und Neuinstallation gleich vergleichen.
func defaultGuestRoles() []string {
	return Normalize([]string{RoleViewDevices, RoleViewDeviceMap, RoleViewEnergy, RoleViewHistory, RoleViewOverview, RoleViewStats, RoleViewEfficiency, RoleViewMonitoring})
}

// defaultHAUserRoles ist die Vorgabe fuer HA-Konten ohne HA-Admin: Ansehen und
// Bedienen, dazu Gestalten, Einstellungen und Update-Pruefung, kein Einrichten.
func defaultHAUserRoles() []string {
	return Normalize([]string{
		RoleViewOverview, RoleViewDevices, RoleViewDeviceAnalysis, RoleViewHistory, RoleViewStats, RoleViewEfficiency,
		RoleViewEnergy, RoleViewDeviceMap, RoleViewConfig, RoleViewAutomations, RoleViewDiagnostics, RoleViewMonitoring,
		RoleOperateDevices, RoleOperateAutomations, RoleEditLayout, RoleEditDeviceAppearance,
		RoleEditDeviceMapView, RoleEditSettings, RoleCheckUpdates,
	})
}

// defaultHAAdminRoles ist die Vorgabe fuer HA-Konten mit HA-Admin: alle
// HA-tauglichen Berechtigungen ohne die erhoehten.
func defaultHAAdminRoles() []string {
	var out []string
	for _, info := range roleCatalog {
		if info.HAAllowed && !info.Elevated {
			out = append(out, info.Key)
		}
	}
	return Normalize(out)
}

// ingressAdminRoles ist die Vorgabe fuer HA-Admins im Add-on: alle
// HA-tauglichen Berechtigungen, auch die erhoehten.
func ingressAdminRoles() []string {
	var out []string
	for _, info := range roleCatalog {
		if info.HAAllowed {
			out = append(out, info.Key)
		}
	}
	return Normalize(out)
}

// migrateV4Locked wendet die Regeln der Version 5 an: eine unveraenderte
// Gastvorgabe (genau die alte Standardliste) wird durch die neue ersetzt.
// Der Vergleich ignoriert view_efficiency: die alte Liste kennt das Recht
// nicht, die Vorlage aber schon, und Version 7 ergaenzt es erst danach.
// Gastkonten mit genau der alten Liste bekommen die neue Vorgabe, unabhaengig
// davon, ob die Gastvorgabe ersetzt wurde. Die HA-Vorgaben werden nur
// gemeinsam ersetzt, wenn beide Seiten unveraendert sind. Eigene HA-Konten
// bleiben unberuehrt. Liefert, ob die Gastvorgabe ersetzt wurde.
func (m *Manager) migrateV4Locked() (guestReplaced bool) {
	legacy := legacyDefaultGuestRoles()
	if sameRoles(withoutRole(m.guestRoles, RoleViewEfficiency), withoutRole(legacy, RoleViewEfficiency)) {
		m.guestRoles = defaultGuestRoles()
		guestReplaced = true
	}
	for name, user := range m.users {
		if user.Guest && sameRoles(withoutRole(user.Roles, RoleViewEfficiency), withoutRole(legacy, RoleViewEfficiency)) {
			user.Roles = defaultGuestRoles()
			m.users[name] = user
		}
	}
	if m.haRoles != nil && sameRoles(withoutRole(m.haRoles.Admin, RoleViewEfficiency), withoutRole(legacy, RoleViewEfficiency)) && sameRoles(withoutRole(m.haRoles.User, RoleViewEfficiency), withoutRole(legacy, RoleViewEfficiency)) {
		m.haRoles.Admin = defaultHAAdminRoles()
		m.haRoles.User = defaultHAUserRoles()
	}
	return guestReplaced
}

// backupRoleKeys sind die Backup-Rechte, die Version 6 bestehenden Admins gibt.
var backupRoleKeys = []string{RoleBackupExport, RoleBackupImport, RoleBackupSecrets}

// migrateV5 gibt jedem bestehenden Admin die Backup-Rechte. Admin ist ein
// Nicht-Gast mit system_actions, wie in migrateV1. Die erhoehten Rechte stehen
// nicht in den HA-Vorgaben, die bleiben unberuehrt.
func migrateV5(users map[string]User) {
	grantToAdmins(users, backupRoleKeys)
}

// storageRoleKeys sind die Speicher-Rechte, die Version 8 bestehenden Admins gibt.
var storageRoleKeys = []string{RoleStorageManage}

// migrateV7 gibt bestehenden Admins das Recht storage_manage, nach derselben
// Regel wie migrateV5.
func migrateV7(users map[string]User) {
	grantToAdmins(users, storageRoleKeys)
}

// migrateV9 gibt bestehenden Admins das Recht network. Das Recht kam erst nach
// den Rechten von Backup und Speicher dazu und wurde nie vergeben. Abgeleitet
// wird es aus dem bisherigen System- und Einrichtrecht: Admin ist ein
// Nicht-Gast mit system_actions, dazu muss er edit_setup haben.
func migrateV9(users map[string]User) {
	for name, user := range users {
		if user.Guest || !containsRole(user.Roles, RoleSystemActions) || !containsRole(user.Roles, RoleEditSetup) {
			continue
		}
		user.Roles = Normalize(append(append([]string(nil), user.Roles...), RoleNetwork))
		users[name] = user
	}
}

// grantToAdmins fuegt keys den Konten hinzu, die Admin sind.
func grantToAdmins(users map[string]User, keys []string) {
	for name, user := range users {
		if user.Guest || !containsRole(user.Roles, RoleSystemActions) {
			continue
		}
		user.Roles = Normalize(append(append([]string(nil), user.Roles...), keys...))
		users[name] = user
	}
}

// sameRoles vergleicht zwei Rollenlisten nach Normalize, die Reihenfolge und
// doppelte oder ungueltige Schluessel zaehlen nicht.
func sameRoles(a, b []string) bool {
	return reflect.DeepEqual(Normalize(a), Normalize(b))
}

// AdminRoles liefert die Rechte des Kontos aus auth.pw (alle ausser http_login).
func AdminRoles() []string { return bootstrapAdminRoles() }

// bootstrapAdminRoles sind alle Berechtigungen ausser http_login.
func bootstrapAdminRoles() []string {
	var out []string
	for _, key := range AllRoles() {
		if key != RoleHTTPLogin {
			out = append(out, key)
		}
	}
	return out
}

// guestAllowedOnly behaelt nur die Schluessel, die fuer Gaeste erlaubt sind.
func guestAllowedOnly(roles []string) []string {
	out := make([]string, 0, len(roles))
	for _, key := range roles {
		if info, ok := RoleByKey(key); ok && info.GuestAllowed {
			out = append(out, key)
		}
	}
	return out
}

// MigrationNotice meldet, ob der Hinweis zur Gastvorgabe noch offen ist. Er
// gilt nach einer Migration bis zum ersten SetGuestRoles.
func (m *Manager) MigrationNotice() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.guestRolesReviewed
}
