package auth

import (
	"sort"
	"sync"
)

// Kategorien der Berechtigungen. Sie bestimmen nur die Gruppierung in der
// Oberflaeche, die Texte kommen aus dem i18n-Katalog.
const (
	CategoryView    = "view"
	CategoryOperate = "operate"
	CategoryDesign  = "design"
	CategorySetup   = "setup"
	CategoryUpdates = "updates"
	CategorySystem  = "system"
)

// Ansehen-Berechtigungen: jede Seite hat eine eigene.
const (
	RoleViewOverview    = "view_overview"
	RoleViewDevices     = "view_devices"
	RoleViewHistory     = "view_history"
	RoleViewStats       = "view_stats"
	RoleViewEfficiency  = "view_efficiency"
	RoleViewEnergy      = "view_energy"
	RoleViewDeviceMap   = "view_device_map"
	RoleViewConfig      = "view_config"
	RoleViewAutomations = "view_automations"
	RoleViewDiagnostics = "view_diagnostics"
	RoleViewMonitoring  = "view_monitoring"
)

// Bedienen, Gestalten, Einrichten, Updates und System.
const (
	RoleOperateDevices     = "operate_devices"
	RoleOperateAutomations = "operate_automations"
	RoleEditSettings       = "edit_settings"
	RoleEditSetup          = "edit_setup"
	RoleEditConfig         = "edit_config"
	RoleSetupTinyTuya      = "setup_tiny_tuya"
	RoleInstallUpdates     = "install_updates"
	RoleUpdateSettings     = "update_settings"
	RoleViewLogs           = "view_logs"
	RoleTailscale          = "tailscale"
	RoleNetwork            = "network"
	RoleUserManagement     = "user_management"
	RoleBackupExport       = "backup_export"
	RoleBackupImport       = "backup_import"
	RoleBackupSecrets      = "backup_secrets"
	RoleStorageManage      = "storage_manage"
	RoleHTTPLogin          = "http_login"
)

// RoleInfo beschreibt eine Berechtigung im Katalog. Requires ist die
// Ansehen-Berechtigung, ohne die Key nicht gilt, sonst leer. HAAllowed ist nur
// fuer http_login false.
type RoleInfo struct {
	Key          string
	Category     string
	Requires     string
	HTTPSOnly    bool
	GuestAllowed bool
	HAAllowed    bool
	// Elevated markiert die erhöhten Berechtigungen, die die Oberfläche
	// hervorhebt.
	Elevated bool
	// Feature ist der Funktionsschluessel aus internal/features, von dem das
	// Recht abhaengt. Leer heisst: keine Formbindung.
	Feature string
}

// roleCatalog steht in Anzeigereihenfolge, wie die Tabelle in der Spec,
// Abschnitt 1.
var roleCatalog = []RoleInfo{
	{Key: RoleViewOverview, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewDevices, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewDeviceAnalysis, Category: CategoryView, Requires: RoleViewDevices, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewHistory, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewStats, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewEfficiency, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewDeviceMap, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewMonitoring, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewConfig, Category: CategoryView, GuestAllowed: true, HAAllowed: true, Feature: "device_services"},
	{Key: RoleViewEnergy, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewDiagnostics, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleViewAutomations, Category: CategoryView, GuestAllowed: true, HAAllowed: true},
	{Key: RoleOperateDevices, Category: CategoryOperate, Requires: RoleViewDevices, GuestAllowed: true, HAAllowed: true},
	{Key: RoleOperateAutomations, Category: CategoryOperate, Requires: RoleViewAutomations, GuestAllowed: true, HAAllowed: true},
	{Key: "edit_layout", Category: CategoryDesign, Requires: RoleViewOverview, GuestAllowed: true, HAAllowed: true},
	{Key: RoleEditDeviceAppearance, Category: CategoryDesign, Requires: RoleViewDevices, GuestAllowed: true, HAAllowed: true},
	{Key: "edit_device_map_view", Category: CategoryDesign, Requires: RoleViewDeviceMap, GuestAllowed: true, HAAllowed: true},
	{Key: RoleEditSettings, Category: CategoryDesign, GuestAllowed: true, HAAllowed: true},
	{Key: "automations", Category: CategorySetup, Requires: RoleViewAutomations, GuestAllowed: true, HAAllowed: true},
	{Key: "edit_energy", Category: CategorySetup, Requires: RoleViewEnergy, GuestAllowed: true, HAAllowed: true},
	{Key: "edit_device_map", Category: CategorySetup, Requires: RoleViewDeviceMap, GuestAllowed: true, HAAllowed: true},
	{Key: RoleEditConfig, Category: CategorySetup, Requires: RoleViewConfig, GuestAllowed: true, HAAllowed: true, Feature: "device_services"},
	{Key: "delete_device_discovery", Category: CategorySetup, Requires: RoleViewDevices, GuestAllowed: true, HAAllowed: true},
	{Key: "mqtt_config", Category: CategorySetup, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	{Key: RoleEditSetup, Category: CategorySetup, GuestAllowed: true, HAAllowed: true},
	{Key: RoleSetupTinyTuya, Category: CategorySetup, HTTPSOnly: true, HAAllowed: true, Elevated: true, Feature: "tinytuya"},
	{Key: RoleTailscale, Category: CategorySetup, HTTPSOnly: true, HAAllowed: true, Elevated: true, Feature: "tailscale"},
	{Key: RoleNetwork, Category: CategorySetup, HTTPSOnly: true, HAAllowed: true, Elevated: true, Feature: "network"},
	{Key: "check_updates", Category: CategoryUpdates, GuestAllowed: true, HAAllowed: true, Feature: "update_check"},
	{Key: RoleInstallUpdates, Category: CategoryUpdates, HAAllowed: true, Feature: "update_install"},
	{Key: RoleUpdateSettings, Category: CategoryUpdates, HTTPSOnly: true, HAAllowed: true, Elevated: true, Feature: "update_install"},
	{Key: RoleViewLogs, Category: CategorySystem, Requires: RoleViewDiagnostics, HTTPSOnly: true, HAAllowed: true},
	{Key: "system_actions", Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	// user_management exists on every form. In the add-on it covers the Home Assistant presets and accounts, local accounts do not exist there.
	{Key: RoleUserManagement, Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	{Key: RoleBackupExport, Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	{Key: RoleBackupImport, Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	{Key: RoleBackupSecrets, Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true},
	{Key: RoleStorageManage, Category: CategorySystem, HTTPSOnly: true, HAAllowed: true, Elevated: true, Feature: "storage"},
	{Key: RoleHTTPLogin, Category: CategorySystem, Feature: "local_users"},
}

// featureCheck sagt, ob eine Funktion auf diesem Knoten angeboten wird. nil
// heisst: alles erlaubt.
var (
	featureCheckMu sync.RWMutex
	featureCheck   func(feature string) bool
)

// SetFeatureCheck setzt die Funktionspruefung einmal beim Start. Rechte, deren
// Funktion fehlt, verschwinden aus Roles, AllRoles und ViewRoles, bleiben aber
// gespeichert. nil erlaubt alles.
func SetFeatureCheck(allowed func(feature string) bool) {
	featureCheckMu.Lock()
	defer featureCheckMu.Unlock()
	featureCheck = allowed
}

// RoleAvailable meldet, ob das Recht auf diesem Knoten vergeben werden kann.
func RoleAvailable(key string) bool {
	info, _ := RoleByKey(key)
	if info.Feature == "" {
		return true
	}
	featureCheckMu.RLock()
	check := featureCheck
	featureCheckMu.RUnlock()
	return check == nil || check(info.Feature)
}

// KeepUnavailable liefert die eingereichten Rechte plus alle gespeicherten
// Rechte, die auf diesem Knoten nicht verfuegbar sind, normalisiert. So geht
// ein Recht beim Speichern nicht verloren, das die Form nicht anbietet.
func KeepUnavailable(stored, submitted []string) []string {
	out := append([]string(nil), submitted...)
	for _, key := range stored {
		if !RoleAvailable(key) {
			out = append(out, key)
		}
	}
	return Normalize(out)
}

// Roles liefert eine Kopie des Katalogs in Anzeigereihenfolge, ohne die
// Rechte, die auf diesem Knoten nicht verfuegbar sind.
func Roles() []RoleInfo {
	out := make([]RoleInfo, 0, len(roleCatalog))
	for _, info := range roleCatalog {
		if RoleAvailable(info.Key) {
			out = append(out, info)
		}
	}
	return out
}

// AllRoles liefert die verfuegbaren Schluessel in Katalogreihenfolge.
func AllRoles() []string {
	out := make([]string, 0, len(roleCatalog))
	for _, info := range roleCatalog {
		if RoleAvailable(info.Key) {
			out = append(out, info.Key)
		}
	}
	return out
}

// RoleByKey sucht eine Berechtigung im Katalog.
func RoleByKey(key string) (RoleInfo, bool) {
	for _, info := range roleCatalog {
		if info.Key == key {
			return info, true
		}
	}
	return RoleInfo{}, false
}

// ValidRole meldet, ob der Schluessel im Katalog steht.
func ValidRole(key string) bool {
	_, ok := RoleByKey(key)
	return ok
}

// Normalize dedupliziert, entfernt unbekannte Schluessel und Berechtigungen
// ohne ihre Voraussetzung und sortiert das Ergebnis.
func Normalize(roles []string) []string {
	present := make(map[string]bool, len(roles))
	for _, key := range roles {
		if ValidRole(key) {
			present[key] = true
		}
	}
	out := make([]string, 0, len(present))
	for key := range present {
		info, _ := RoleByKey(key)
		if info.Requires != "" && !present[info.Requires] {
			continue
		}
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// ViewRoles liefert die Ansehen-Berechtigungen in Katalogreihenfolge.
func ViewRoles() []string {
	out := make([]string, 0, len(roleCatalog))
	for _, info := range roleCatalog {
		if info.Category == CategoryView && RoleAvailable(info.Key) {
			out = append(out, info.Key)
		}
	}
	return out
}

// HasAnyView meldet, ob der Benutzer mindestens eine Ansehen-Berechtigung hat.
func HasAnyView(user User) bool {
	for _, role := range ViewRoles() {
		if containsRole(user.Roles, role) {
			return true
		}
	}
	return false
}
