package hostapi

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// adminUserPattern und adminUserReserved spiegeln die Namensregel aus
// webui/static/js/screen-dashboard.js: Kleinbuchstaben, Ziffern, Punkt,
// Unterstrich, Bindestrich, 3 bis 32 Zeichen, kein guest- Praefix, und
// nicht eine der reservierten Kennungen.
var (
	adminUserPattern  = regexp.MustCompile(`^[a-z0-9._-]{3,32}$`)
	adminUserReserved = map[string]bool{"password-policy": true, "companion": true, "ha-roles": true}
)

// HostKind sagt der Oberflaeche, in welchem Wirt sie laeuft. Sie soll daraus
// nur ableiten, was sie zeigt (etwa den Verbindungsbildschirm), nie, wie sie
// mit Schicht 2 redet - das ist in beiden Faellen identisch.
type HostKind string

const (
	HostInstaller HostKind = "installer"
	HostDashboard HostKind = "dashboard"
)

// Description beschreibt den Wirt. Sie geht als Teil von /api/bootstrap hinaus.
type Description struct {
	Host            HostKind `json:"host"`
	EntryPoints     []string `json:"entry_points"`
	NeedsConnection bool     `json:"needs_connection"`
	BundleVersion   string   `json:"bundle_version"`
	// BundleArch ist die Zielarchitektur des Bundles (manifest.arch). Der
	// Verbindungsbildschirm zeigt sie, bevor eine Verbindung besteht.
	BundleArch string `json:"bundle_arch"`
	// Package macht die Paketauswahl auf dem Verbindungsbildschirm moeglich.
	// nil heisst: dieser Wirt hat keine.
	Package *PackageInfo `json:"package,omitempty"`
	// AutoPrepare sagt: dieser Wirt besorgt sein Paket selbst (das Dashboard
	// laedt es von GitHub). Die Shell zeigt dann vor dem ersten Bildschirm des
	// Redeploy den Bildschirm "Paket vorbereiten", der POST /api/run mit
	// mode "prepare" ausloest.
	AutoPrepare bool `json:"auto_prepare,omitempty"`
	// Credentials ist der im Schluesselbund gemerkte Zugang, ohne Passwort.
	// nil heisst: dieser Wirt hat keinen nutzbaren Schluesselbund, der
	// Schalter "Zugangsdaten merken" bleibt verborgen.
	Credentials *SavedCredentials `json:"credentials,omitempty"`
}

// AuthKind ist die Art, wie sich der Installer am Node anmeldet.
type AuthKind string

const (
	AuthPassword AuthKind = "password"
	AuthKey      AuthKind = "key"
	AuthAgent    AuthKind = "agent"
)

// SavedCredentials ist der gemerkte Zugang, wie ihn die Oberflaeche sieht.
// Ein leerer Host heisst: Schluesselbund nutzbar, aber nichts gemerkt.
type SavedCredentials struct {
	Host    string   `json:"host"`
	User    string   `json:"user"`
	Kind    AuthKind `json:"kind"`
	KeyPath string   `json:"key_path"`
	// HasSecret sagt nur, dass ein Passwort gemerkt ist. Das Passwort selbst
	// verlaesst den Wirt nie.
	HasSecret bool `json:"has_secret"`
}

// ConnectRequest ist der Rumpf von POST /api/connect.
type ConnectRequest struct {
	Host string   `json:"host"`
	User string   `json:"user"`
	Kind AuthKind `json:"kind"`
	// Secret ist das Passwort bzw. die Passphrase. Es geht nur hinein, nie
	// hinaus - keine Antwort dieses Pakets traegt es zurueck.
	Secret string `json:"secret"`
	// KeyPath ist der Pfad zu einer privaten Schluesseldatei auf dem Rechner
	// des Betreibers (Kind == AuthKey).
	KeyPath string `json:"key_path"`
	// AcceptFingerprint ist der Fingerabdruck, den der Betreiber im
	// TOFU-Dialog bestaetigt hat. Leer beim ersten Versuch.
	AcceptFingerprint string `json:"accept_fingerprint"`
	// Remember merkt den Zugang nach einer gelungenen Anmeldung im
	// Schluesselbund; false loescht einen gemerkten Eintrag.
	Remember bool `json:"remember"`
	// UseSavedSecret laesst den Wirt das gemerkte Passwort nehmen. Secret
	// ist dann leer.
	UseSavedSecret bool `json:"use_saved_secret"`
}

// ConnectResult meldet den Ausgang eines Verbindungsversuchs.
type ConnectResult struct {
	Connected bool   `json:"connected"`
	Host      string `json:"host"`
	User      string `json:"user"`
	// Fingerprint ist gesetzt, wenn der Host-Key unbekannt ist und der
	// Betreiber ihn bestaetigen soll.
	Fingerprint string `json:"fingerprint,omitempty"`
	// CredentialsError ist ein Fehlercode, wenn die Anmeldung gelang, das
	// Merken oder Loeschen im Schluesselbund aber nicht.
	CredentialsError string `json:"credentials_error,omitempty"`
}

// KeypairResult beschreibt ein frisch erzeugtes und auf dem Node hinterlegtes
// Schluesselpaar.
type KeypairResult struct {
	PublicKey   string `json:"public_key"`
	PrivatePath string `json:"private_path"`
	Installed   bool   `json:"installed"`
}

// Precheck ist die Vorpruefung (Vertrag 4 plus der Vergleich gegen das
// Manifest). Kein Feld dieses Typs veraendert etwas auf dem Node.
type Precheck struct {
	OSID                   string `json:"os_id"`
	OSVersionID            string `json:"os_version_id"`
	Arch                   string `json:"arch"`
	PythonABI              string `json:"python_abi"`
	PythonVersion          string `json:"python_version"`
	DiskFreeMB             int64  `json:"disk_free_mb"`
	SudoNopasswd           bool   `json:"sudo_nopasswd"`
	Internet               bool   `json:"internet"`
	Installed              bool   `json:"installed"`
	InstalledBundleVersion string `json:"installed_bundle_version"`
	// OSPrettyName ist PRETTY_NAME aus /etc/os-release, leer wenn unbekannt.
	OSPrettyName string `json:"os_pretty_name"`
	// DiskTotalMB ist die Groesse des Dateisystems, auf dem DiskFreeMB
	// gemessen wurde; 0 heisst unbekannt.
	DiskTotalMB int64 `json:"disk_total_mb"`
	// Timezone ist die Zeitzone des Node, etwa "Europe/Berlin".
	Timezone string `json:"timezone"`
	// Die Bewertung. Codes stammen aus internal/faults und sind sprachneutral;
	// die Oberflaeche uebersetzt sie.
	ArchOK      bool     `json:"arch_ok"`
	PythonABIOK bool     `json:"python_abi_ok"`
	DiskOK      bool     `json:"disk_ok"`
	Blocking    []string `json:"blocking"`
	Warnings    []string `json:"warnings"`
}

// StepView ist ein Schritt, wie ihn die Oberflaeche zeigt.
type StepView struct {
	ID        string `json:"id"`
	ServiceID string `json:"service_id,omitempty"`
	Dir       string `json:"dir,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Optional  bool   `json:"optional"`
	Default   bool   `json:"default"`
	// Kind ist "device" fuer einen Geraete-Dienst, "service" fuer einen
	// anderen Python-Dienst und leer fuer einen Systemschritt.
	Kind string `json:"kind,omitempty"`
	// Requires ist der Schritt, ohne den dieser nicht laeuft (manifest.json,
	// "requires", kommagetrennte Liste wie "81,83" moeglich). Die
	// Konfiguration sperrt den Schalter, solange einer der benoetigten
	// Schritte aus ist.
	Requires string `json:"requires,omitempty"`
	// FirstInstallOnly: die Vorgabe "an" gilt nur bei der Erstinstallation.
	FirstInstallOnly bool `json:"first_install_only,omitempty"`
	// HAPorts markiert den Schritt der Home-Assistant-Ports (Schritt 87): die
	// Oberflaeche zeigt dafuer eine eigene Karte statt eines Schalters.
	HAPorts bool `json:"ha_ports,omitempty"`
}

// ManifestView ist der fuer die Oberflaeche interessante Teil des Manifests.
type ManifestView struct {
	BundleVersion string            `json:"bundle_version"`
	Arch          string            `json:"arch"`
	PythonABI     string            `json:"python_abi"`
	TargetUser    string            `json:"target_user"`
	TargetBase    string            `json:"target_base"`
	Components    map[string]string `json:"components"`
	Steps         []StepView        `json:"steps"`
	HasCaddy      bool              `json:"has_caddy"`
	// BundleBytes ist die Summe der Dateigroessen aus manifest.files.
	BundleBytes int64 `json:"bundle_bytes"`
	// WheelCount, UnitCount und TemplateCount zaehlen die Dateien unter
	// wheels/, die *.service-Dateien und die Dateien unter config/.
	WheelCount    int `json:"wheel_count"`
	UnitCount     int `json:"unit_count"`
	TemplateCount int `json:"template_count"`
}

// SelectionView ist die aktuelle Dienstauswahl samt ihrer Herkunft.
type SelectionView struct {
	Steps map[string]bool `json:"steps"`
	// HAPorts sind die gewaehlten Home-Assistant-Ports (Domains). Nie null:
	// ohne Auswahl ist die Liste leer.
	HAPorts []string `json:"ha_ports"`
	// Source ist "node" (selection.json lag auf dem Geraet),
	// "manifest-default" (Erstinstallation: die Vorgaben des Manifests)
	// oder "pending" (per PUT gespeichert, laeuft mit dem naechsten Lauf).
	Source string `json:"source"`
	// HAPortsExpert sind die Expertenports (Domains, nicht signiert). Nie null.
	HAPortsExpert []string `json:"ha_ports_expert"`
	// ExpertDevices ist die Geraetedatei je Expertenport.
	ExpertDevices map[string]json.RawMessage `json:"ha_ports_expert_devices,omitempty"`
	// HAPortsExpertPolling ist der Abfrage-Block je Expertenport (nicht signiert).
	HAPortsExpertPolling map[string]json.RawMessage `json:"ha_ports_expert_polling,omitempty"`
	// HAPortsExpertSources beschreibt die HACS-Quelle je Expertenport.
	HAPortsExpertSources map[string]ExpertSource `json:"ha_ports_expert_sources,omitempty"`
}

// ExpertSource ist die Quelle eines Expertenports aus einem HACS-Repository.
// ConfirmedCommit ist der bestaetigte Commit, Speichern verlangt Gleichheit mit Commit.
type ExpertSource struct {
	Kind            string `json:"kind"`
	Repo            string `json:"repo"`
	Commit          string `json:"commit"`
	ConfirmedCommit string `json:"confirmed_commit"`
}

// ComponentDelta ist das "von"/"nach" einer Komponente. From ist ein Zeiger,
// weil plan.sh null meldet, wenn es keinen Vorzustand gibt - "unbekannt" ist
// etwas anderes als "leer".
type ComponentDelta struct {
	From *string `json:"from"`
	To   string  `json:"to"`
}

// PlanStep ist ein Schritt in der Vorschau. State ist "pending", "done" oder
// "deselected", wie plan.sh es meldet.
type PlanStep struct {
	ID       string `json:"id"`
	State    string `json:"state"`
	Optional bool   `json:"optional"`
	Selected bool   `json:"selected"`
	Unit     string `json:"unit,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	// Restart says why the unit restarts: "version", "library", "first" or
	// "unknown"; empty when it stays as it is.
	Restart string `json:"restart,omitempty"`
}

// PlanView ist die Antwort von GET /api/plan.
type PlanView struct {
	BundleVersion string                    `json:"bundle_version"`
	Steps         []PlanStep                `json:"steps"`
	Components    map[string]ComponentDelta `json:"components"`
	// ApplySteps sind die Schritte, die ein Lauf im Modus apply-selection
	// fuehren wuerde. Leer, wenn der Modus hier nicht gilt.
	ApplySteps []string `json:"apply_steps,omitempty"`
}

// SystemUpdates sind die ausstehenden Systempakete, simuliert auf den
// vorhandenen Paketlisten (scripts/bootstrap/lib/apt_pending.py, ohne
// apt-get update). CheckedAt ist deren Stand, leer = unbekannt.
type SystemUpdates struct {
	Count     int             `json:"count"`
	CheckedAt string          `json:"checked_at,omitempty"`
	Packages  []SystemPackage `json:"packages,omitempty"`
}

// SystemPackage ist ein ausstehendes Update. From ist leer bei einem Paket,
// das apt neu installieren wuerde.
type SystemPackage struct {
	Name string `json:"name"`
	From string `json:"from,omitempty"`
	To   string `json:"to"`
}

// RunMode unterscheidet die drei Einstiegspunkte. Sie fuehren nicht zu
// verschiedenen Codepfaden, sondern nur zu verschiedenen Schrittlisten.
type RunMode string

const (
	ModeInstall  RunMode = "install"
	ModeRedeploy RunMode = "redeploy"
	ModeRepair   RunMode = "repair"
	// ModeApplySelection faehrt nur die Schritte, die sich zur gemerkten
	// Auswahl geaendert haben.
	ModeApplySelection RunMode = "apply-selection"
)

// RunRequest ist der Rumpf von POST /api/run.
type RunRequest struct {
	Mode RunMode `json:"mode"`
	// Only faehrt genau einen Schritt - der Reparaturknopf der Diagnose.
	Only string `json:"only,omitempty"`
	// ForceFullTransfer skips the incremental delta transfer for mode
	// "prepare" and always replaces the node's bundle directory whole --
	// either because the operator asked for it up front (the connect
	// screen's checkbox) or because a previous delta attempt's
	// verification failed and they confirmed the retry (the prepare
	// screen's recommendation dialog, on PACKAGE_VERIFY_FAILED_DELTA).
	ForceFullTransfer bool `json:"force_full_transfer,omitempty"`
	// AllowOnlineDeps erlaubt, die Python-Abhaengigkeiten auf dem Node aus dem
	// Netz zu holen, wenn dessen Python-ABI nicht zu den Wheels des Pakets
	// passt. Der Betreiber gibt das im Dialog des Vorbereiten-Bildschirms
	// frei, nachdem PYTHON_ABI_MISMATCH gemeldet wurde.
	AllowOnlineDeps bool `json:"allow_online_deps,omitempty"`
	// PackageChoices beantwortet die Rueckfrage PACKAGE_UNAVAILABLE je
	// Paketname: "repo" installiert es vom Hersteller auf dem Node, "skip"
	// schaltet den Schritt ab, der es braucht. Gilt fuer die Sitzung.
	PackageChoices map[string]string `json:"package_choices,omitempty"`
	// Secrets gehen hinein und nie wieder hinaus.
	MQTTPassword  string `json:"mqtt_password,omitempty"`
	AdminPassword string `json:"admin_password,omitempty"`
	// HotspotPassword ist das Passwort des Notfall-Hotspots (Schritt 67). Nur
	// mode "install" nutzt es; leer heisst: ein Passwort wird erzeugt.
	HotspotPassword string `json:"hotspot_password,omitempty"`
	// DashboardPrefs sind die Vorgaben des Dashboard-Schritts (Schema wie
	// der Zustand der Oberflaeche). Die Passwoerter darin sind Geheimnisse;
	// Secrets() meldet sie an den Redactor, DashboardSeed() reicht sie als
	// Seed-Datei an den Node weiter.
	DashboardPrefs json.RawMessage `json:"dashboard_prefs,omitempty"`
	TargetUser     string          `json:"target_user,omitempty"`
	TargetBase     string          `json:"target_base,omitempty"`
	// MQTTUser ist der Broker-Benutzer, den Schritt 20 anlegt.
	MQTTUser string `json:"mqtt_user,omitempty"`
	// RestartAll starts every service unit again, not only the ones whose
	// version changed (the redeploy page's "Restart all services" switch).
	RestartAll bool `json:"restart_all,omitempty"`
	// RunID ist die ID, unter der StartRun den Lauf meldet. Ein Wirt, dessen
	// Prozess den Lauf nicht ueberlebt (Plan D: Schritt 60 ersetzt das
	// Dashboard), legt sie beim Auftrag ab und nimmt ihn unter derselben ID
	// wieder auf - sonst verwirft die offene Seite dessen run-finished.
	RunID string `json:"-"`
}

// Secrets liefert die Werte, die aus jeder Ausgabe gefiltert werden muessen:
// die Passwoerter (MQTT, Admin, Hotspot) und die Benutzerpasswoerter aus
// DashboardPrefs.
func (r RunRequest) Secrets() []string {
	_, passwords := r.dashboardPrefs()
	secrets := []string{r.MQTTPassword, r.AdminPassword}
	if r.HotspotPassword != "" {
		secrets = append(secrets, r.HotspotPassword)
	}
	return append(secrets, passwords...)
}

// ValidHotspotPassword prueft das Hotspot-Passwort nach derselben Regel wie
// der Helper: 8 bis 63 druckbare ASCII-Zeichen (0x20 bis 0x7e) oder genau 64
// Hex-Ziffern. Leer ist gueltig und heisst "nicht vorgegeben".
func ValidHotspotPassword(s string) bool {
	if s == "" {
		return true
	}
	if len(s) == 64 && isHexString(s) {
		return true
	}
	if len(s) < 8 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

// isHexString meldet, ob s nur aus Hex-Ziffern besteht.
func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// DashboardSeed liefert den Inhalt von onboarding-seed.json: die Vorgaben
// plus version 1. Nil, wenn keine (lesbaren) Vorgaben kamen.
func (r RunRequest) DashboardSeed() []byte {
	fields, _ := r.dashboardPrefs()
	if fields == nil {
		return nil
	}
	fields["version"] = json.RawMessage("1")
	data, err := json.Marshal(fields)
	if err != nil {
		return nil
	}
	return data
}

// AdminUser liefert den Benutzernamen des Admin-Kontos aus DashboardPrefs,
// getrimmt. Leer, wenn das Feld fehlt, unlesbar ist oder gegen die
// Namensregel verstoesst. Der Name ist kein Geheimnis und fliesst nicht in
// Secrets() ein.
func (r RunRequest) AdminUser() string {
	fields, _ := r.dashboardPrefs()
	raw, ok := fields["admin_user"]
	if !ok {
		return ""
	}
	var name string
	if err := json.Unmarshal(raw, &name); err != nil {
		return ""
	}
	name = strings.TrimSpace(name)
	if !adminUserPattern.MatchString(name) || strings.HasPrefix(name, "guest-") || adminUserReserved[name] {
		return ""
	}
	return name
}

// dashboardPrefs zerlegt DashboardPrefs tolerant: ein Rumpf, der nicht
// passt, liefert weder Seed noch Passwoerter, statt zu paniken.
func (r RunRequest) dashboardPrefs() (map[string]json.RawMessage, []string) {
	if len(r.DashboardPrefs) == 0 {
		return nil, nil
	}
	var wire struct {
		Users []struct {
			Password string `json:"password"`
		} `json:"users"`
	}
	if err := json.Unmarshal(r.DashboardPrefs, &wire); err != nil {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(r.DashboardPrefs, &fields); err != nil || fields == nil {
		return nil, nil
	}
	passwords := make([]string, 0, len(wire.Users))
	for _, user := range wire.Users {
		passwords = append(passwords, user.Password)
	}
	return fields, passwords
}

// Check ist eine Zeile der Diagnose-Pruefliste.
type Check struct {
	Name        string `json:"name"`
	OK          bool   `json:"ok"`
	Detail      string `json:"detail"`
	RetryStepID string `json:"retry_step_id,omitempty"`
	// Group ordnet die Zeile einer Karte zu: "services", "system", "config".
	Group string `json:"group"`
	// Subject ist das Gepruefte ohne Praefix: Unit-Name, Port, Dateiname.
	Subject string `json:"subject"`
	// Severity "warn" macht aus einer fehlgeschlagenen Pruefung einen Hinweis.
	Severity string `json:"severity,omitempty"`
	// Needs nennt die Eingabe, die eine Reparatur vom Betreiber verlangt,
	// etwa "mqtt_password".
	Needs string `json:"needs,omitempty"`
}

// HAPortsView ist das Angebot der Home-Assistant-Ports. Status ist "ok",
// "offline" (Katalog nicht erreichbar), "invalid" (Katalog fehlerhaft) oder
// "arch_unsupported" (armv6). Ports ist nie nil.
type HAPortsView struct {
	Status string       `json:"status"`
	Ports  []HAPortView `json:"ports"`
}

// HAPortView ist ein Port im Angebot. Reason nennt, warum er auf diesem Node
// nicht laeuft (leer, wenn Available). Installed ist die installierte Version,
// leer wenn keine.
type HAPortView struct {
	Domain      string            `json:"domain"`
	Version     string            `json:"version"`
	Title       map[string]string `json:"title"`
	Description map[string]string `json:"description"`
	// Icon ist der Pfad (d-Attribut, Raster 24x24) des Symbols, leer ohne.
	Icon            string `json:"icon,omitempty"`
	Available       bool   `json:"available"`
	Reason          string `json:"reason"`
	Installed       string `json:"installed"`
	UpdateAvailable bool   `json:"update_available"`
}

// ExpertPortsView ist das Angebot des Expertenmodus. Status ist "ok",
// "no_python" (kein Python 3.12 oder neuer auf dem PC), "arch_unsupported",
// "offline" (Katalog nicht erreichbar). Pretest sagt, ob der PC-Python fuer
// den Vorab-Test ausreicht (3.13 oder neuer). Components und Builds sind nie nil.
type ExpertPortsView struct {
	Status     string                  `json:"status"`
	Python     string                  `json:"python"`
	Pretest    bool                    `json:"pretest"`
	Components []ExpertComponent       `json:"components"`
	Builds     map[string]ExpertReport `json:"builds"`
}

// ExpertComponent ist eine Integration, die der Bauer kennt. Curated heisst,
// sie gehoert zu den Ports aus dem Katalog und laesst sich nicht als Expertenport bauen.
type ExpertComponent struct {
	Domain  string `json:"domain"`
	Curated bool   `json:"curated"`
}

// ExpertReport ist der Bericht eines Probebaus (Vertrag: Builder-Bericht).
// Status ist "ok", "rejected" oder "failed". Reason, IssueURL und PortDir
// sind null, wenn es nichts gibt.
type ExpertReport struct {
	Status       string   `json:"status"`
	Domain       string   `json:"domain"`
	Reason       *string  `json:"reason"`
	Detail       string   `json:"detail"`
	Warnings     []string `json:"warnings"`
	MissingNames []string `json:"missing_names"`
	Pretest      string   `json:"pretest"`
	IssueURL     *string  `json:"issue_url"`
	PortDir      *string  `json:"port_dir"`
	// DevicesHint sagt, was der Nutzer beim Geraet eintragen muss. Nil bei
	// Berichten ohne Hinweis (aeltere Builder).
	DevicesHint *DevicesHint `json:"devices_hint"`
	// PollingHint sagt, welche Abfrageintervalle der Port hat und welche
	// Vorschlaege gelten. Nil bei Berichten ohne Hinweis.
	PollingHint *PollingHint `json:"polling_hint"`
	// Stale sagt, dass ein Build aus dem Cache mit anderen Wheels gebaut wurde
	// als die aktuellen. Ein veralteter Build ist kein Fehler.
	Stale bool `json:"stale"`
	// Source ist gesetzt, wenn der Build aus einem HACS-Repository stammt.
	Source *ExpertReportSource `json:"source"`
	// Domains listet die Komponenten, wenn das Repository mehrere enthaelt (MULTIPLE_DOMAINS).
	Domains []string `json:"domains"`
}

// ExpertReportSource ist die Herkunft eines HACS-Builds. Ref und License sind
// null, wenn das Repository keines hat.
type ExpertReportSource struct {
	Kind          string  `json:"kind"`
	Repo          string  `json:"repo"`
	Listed        bool    `json:"listed"`
	Ref           *string `json:"ref"`
	Commit        string  `json:"commit"`
	Release       bool    `json:"release"`
	ArchiveSHA256 string  `json:"archive_sha256"`
	License       *string `json:"license"`
}

// HACSView ist die Antwort von GET /api/ha-ports/hacs. Status ist "ok",
// "offline", "no_python" oder "arch_unsupported". FetchedAt ist der Zeitstempel
// des Verzeichnisses (RFC 3339), leer ohne Verzeichnis. Results, Builds und
// Updates sind nie nil; Updates nennt je Domain den Text-Schluessel.
type HACSView struct {
	Status    string                  `json:"status"`
	Stale     bool                    `json:"stale"`
	FetchedAt string                  `json:"fetched_at"`
	Results   []HACSEntry             `json:"results"`
	Builds    map[string]ExpertReport `json:"builds"`
	Updates   map[string]string       `json:"updates"`
}

// HACSEntry ist ein Eintrag des HACS-Verzeichnisses.
type HACSEntry struct {
	Repo        string   `json:"repo"`
	Domain      string   `json:"domain"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Stars       int      `json:"stars"`
	LastVersion string   `json:"last_version"`
	LastCommit  string   `json:"last_commit"`
	Topics      []string `json:"topics"`
}

// HACSBuildRequest ist ein Probebau aus einem HACS-Repository. Ref und Domain
// sind leer, wenn der Nutzer keine angegeben hat.
type HACSBuildRequest struct {
	Repo   string
	Ref    string
	Domain string
}

// DevicesHint sind die Angaben, die ein Expertenport beim Geraet braucht,
// und Warnungen dazu. Die Oberflaeche zeigt sie vor dem Einrichten an.
type DevicesHint struct {
	Keys     []HintKey `json:"keys"`
	Warnings []string  `json:"warnings"`
}

// HintKey ist ein Schluessel der Geraeteangaben. Where nennt den Ort in der
// Geraetedatei, Secret markiert Geheimnisse, Default ist der Vorschlag als JSON.
type HintKey struct {
	Key         string          `json:"key"`
	Where       string          `json:"where"`
	Required    bool            `json:"required"`
	Default     json.RawMessage `json:"default"`
	Secret      bool            `json:"secret"`
	Label       *string         `json:"label"`
	Description *string         `json:"description"`
}

// PollingHint beschreibt die Abfrageintervalle eines Expertenports: die
// Koordinatoren mit ihrem Intervall (nil, wenn er keines hat), die
// Schluessel in der Geraetedatei und der Vorschlag dazu.
type PollingHint struct {
	Coordinators []PollingCoordinator `json:"coordinators"`
	Keys         []PollingKey         `json:"keys"`
	Suggestion   PollingSuggestion    `json:"suggestion"`
}

// PollingCoordinator ist ein Koordinator des Ports mit seinem Intervall in Sekunden.
type PollingCoordinator struct {
	Name      string   `json:"name"`
	IntervalS *float64 `json:"interval_s"`
}

// PollingKey ist ein Abfrageintervall-Schluessel der Geraetedatei, Default ist der Vorschlag.
type PollingKey struct {
	Key     string   `json:"key"`
	Where   string   `json:"where"`
	Default *float64 `json:"default"`
}

// PollingSuggestion sind die Vorschlaege fuer das Abfrageintervall und die
// Diagnose. Beide sind nil, wenn es keinen gibt.
type PollingSuggestion struct {
	Interval   *PollingSuggested `json:"interval"`
	Diagnostic *PollingSuggested `json:"diagnostic"`
}

// PollingSuggested ist ein Vorschlag fuer einen Koordinator. DefaultS gilt
// fuer das Intervall, DefaultMultiplier fuer die Diagnose.
type PollingSuggested struct {
	Target            string   `json:"target"`
	DefaultS          *float64 `json:"default_s,omitempty"`
	DefaultMultiplier *float64 `json:"default_multiplier,omitempty"`
}

// HotspotView ist die Antwort von GET /api/hotspot: Name und Passwort des
// Notfall-Hotspots, nur fuer den Ergebnisbildschirm nach einer Installation.
// Das Passwort ist das eigene Hotspot-Passwort des Nodes, kein Kundenpasswort.
type HotspotView struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
}

// DiagnoseView ist die Antwort von GET /api/diagnose.
type DiagnoseView struct {
	BundleVersion string            `json:"bundle_version"`
	Units         map[string]string `json:"units"`
	Ports         map[string]bool   `json:"ports"`
	Checks        []Check           `json:"checks"`
	// Versions und Devices sind Information, keine Pruefung: was laut
	// installed-manifest.json installiert ist, und die konfigurierten
	// Geraete je Dienst-Unit (nil = Geraetedatei nicht lesbar).
	Versions *DiagnoseVersions        `json:"versions,omitempty"`
	Devices  map[string][]DeviceEntry `json:"devices,omitempty"`
	// RebootRequired: der Node wartet auf einen Neustart (Schritt 15).
	RebootRequired bool `json:"reboot_required,omitempty"`
	// SystemUpdates: ausstehende Systempakete samt Liste, nur Information.
	SystemUpdates *SystemUpdates `json:"system_updates,omitempty"`
}

// DiagnoseVersions sind die installierten Versionen: Components wie im
// Manifest (bootstrap, services, Wheels, Abhaengigkeiten), Services je Unit.
type DiagnoseVersions struct {
	Components map[string]string `json:"components"`
	Services   map[string]string `json:"services"`
}

// DeviceEntry ist ein Geraet aus der *_devices.json eines Dienstes.
type DeviceEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Sink nimmt entgegen, was waehrend eines Laufs passiert. Der Server baut
// daraus den Ereignisstrom; ein Backend ruft nur diese Methoden auf und
// weiss nichts von SSE.
type Sink interface {
	// Marker meldet einen ##STEP-Marker. state ist "begin", "ok", "skip" oder
	// "fail"; detail traegt den Grund bzw. den Fehlercode.
	Marker(stepID, state, detail string)
	// Log meldet eine Zeile Menschentext eines Schritts.
	Log(stepID, line string)
	// Message meldet eine uebersetzte Nachricht eines Schritts: einen Schluessel
	// aus dem Katalog plus ihre Platzhalter.
	Message(stepID, key string, args map[string]string)
}

// Backend ist die einzige Naht zwischen Schicht 2 und dem Wirt.
type Backend interface {
	Describe() Description
	Connect(ctx context.Context, req ConnectRequest) (ConnectResult, error)
	GenerateKeypair(ctx context.Context) (KeypairResult, error)
	// EnableSudo richtet mit dem sudo-Passwort passwortloses sudo fuer den
	// angemeldeten Benutzer ein. Das Passwort wird nicht gemerkt.
	EnableSudo(ctx context.Context, password string) error
	Precheck(ctx context.Context) (*Precheck, error)
	Manifest(ctx context.Context) (*ManifestView, error)
	Selection(ctx context.Context) (*SelectionView, error)
	// SaveSelection speichert die Auswahl. expert nil heisst: die Expertenports
	// bleiben, wie sie sind. Sonst ersetzen expert und devices sie.
	// sources nil heisst: die HACS-Quellen bleiben, wie sie sind.
	// polling nil heisst: die Abfrage-Bloecke bleiben, eine leere Map loescht sie.
	SaveSelection(ctx context.Context, steps map[string]bool, haPorts, expert []string, devices map[string]json.RawMessage, sources map[string]ExpertSource, polling map[string]json.RawMessage) error
	Plan(ctx context.Context) (*PlanView, error)
	Run(ctx context.Context, req RunRequest, sink Sink) error
	Diagnose(ctx context.Context) (*DiagnoseView, error)
	// Hotspot liefert den Notfall-Hotspot; nil ohne hotspot.json.
	Hotspot(ctx context.Context) (*HotspotView, error)
	// HAPorts liefert das Angebot der Home-Assistant-Ports fuer den Node.
	HAPorts(ctx context.Context) (*HAPortsView, error)
	// ExpertPorts liefert das Angebot des Expertenmodus.
	ExpertPorts(ctx context.Context) (*ExpertPortsView, error)
	// BuildExpertPort baut einen Expertenport probeweise. Ein zweiter Bau
	// waehrend des ersten liefert den Fehler BUSY.
	BuildExpertPort(ctx context.Context, domain string) (*ExpertReport, error)
	// HACS sucht im HACS-Verzeichnis (q leer: die ersten Eintraege) und liefert
	// die HACS-Builds des Nodes samt Update-Hinweisen.
	HACS(ctx context.Context, query string) (*HACSView, error)
	// BuildHACS baut einen Expertenport aus einem HACS-Repository probeweise.
	// Dieselbe Sperre wie BuildExpertPort: ein zweiter Bau liefert BUSY.
	BuildHACS(ctx context.Context, req HACSBuildRequest) (*ExpertReport, error)
}

// Error ist ein Backend-Fehler mit sprachneutralem Code. Der Server bildet ihn
// auf {"error":…,"detail":…} ab; alles andere wird BACKEND_ERROR.
type Error struct {
	Code   string
	Detail string
	Status int
	// Args sind strukturierte Zusatzwerte fuer die Oberflaeche, etwa die
	// Paketnamen bei PACKAGE_UNAVAILABLE. Sie landen als "args" im Fehler.
	Args map[string]string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}
