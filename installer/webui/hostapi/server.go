package hostapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"

	webui "github.com/Developer-Simon/energy-node-webui"
	"github.com/Developer-Simon/energy-node-webui/i18n"
)

// Options konfiguriert den Server. Backend und Catalogs sind Pflicht.
type Options struct {
	Backend  Backend
	Catalogs *i18n.Set
	// Language ist die aktive Sprache beim ersten Laden. Leer heisst: die
	// Rueckfallsprache.
	Language string
	// LanguageFixed schaltet den Umschalter in der Oberflaeche ab. Der
	// Dashboard-Wirt setzt das (E8): die Sprache waehlt der Betreiber in der
	// Kopfzeile des Dashboards, nicht in diesem Bildschirm.
	LanguageFixed bool
	// LanguageFor loest die Sprache je Anfrage auf, wenn gesetzt. Der
	// Dashboard-Wirt uebergibt hier seine eigene Erkennung (Cookie, dann
	// Accept-Language), damit der Bildschirm der Dashboard-Sprache folgt.
	// Eine Sprache ohne Katalog faellt auf Language zurueck. Nil heisst:
	// immer Language.
	LanguageFor func(*http.Request) string
	// Token ist das Einmal-Token aus der geoeffneten URL. Leer schaltet die
	// Pruefung ab - fuer einen Wirt, der selbst authentifiziert.
	Token string
	// PageToken liefert bei leerem Token pro Anfrage den Wert, den die
	// Oberflaeche in X-Installer-Token mitschickt. Fuer einen Wirt, der selbst
	// authentifiziert und dessen aeusseres Tor bei schreibenden Aufrufen ein
	// Sitzungs-Token verlangt (das Dashboard: CSRF). Geprueft wird hier nichts;
	// ein gesetztes Token gewinnt.
	PageToken func(*http.Request) string
	// BasePath ist der Pfadpraefix, unter dem der Server haengt, ohne
	// abschliessenden Schraegstrich.
	BasePath string
	// InitialBus seeds the server's event bus instead of an empty one.
	// Plan D's dashboard host passes RestoreBus's result here after a
	// self-update restart, so a reconnecting SSE client's ?since= still
	// lines up with events published before the restart. Nil means a
	// fresh, empty bus -- every host but the dashboard's resume path.
	InitialBus *Bus
	// OpenURL opens an address in the default browser of the machine the
	// window runs on. Only the installer sets it: its window is an embedded
	// WebView that cannot open new windows. Nil (the dashboard host) leaves the
	// buttons to window.open.
	OpenURL func(url string) error
	// SaveFile writes a text file (a log, the diagnose report) to the user's
	// Downloads folder and returns its path. Only the installer sets it: its
	// WebView shows no download dialog, so a blob link saves nothing. Nil
	// leaves the download to the browser.
	SaveFile func(filename string, content []byte) (string, error)
}

// Server ist Schicht 2.
type Server struct {
	opts Options
	bus  *Bus
	tmpl *template.Template
	mux  *http.ServeMux
	run  runState
	conn connection
}

// Bootstrap ist die Antwort von GET /api/bootstrap: alles, was die Oberflaeche
// braucht, bevor sie das erste Mal zeichnet.
type Bootstrap struct {
	Host            HostKind          `json:"host"`
	EntryPoints     []string          `json:"entry_points"`
	NeedsConnection bool              `json:"needs_connection"`
	BundleVersion   string            `json:"bundle_version"`
	BundleArch      string            `json:"bundle_arch"`
	AssetVersion    string            `json:"asset_version"`
	Language        string            `json:"language"`
	LanguageFixed   bool              `json:"language_fixed"`
	Languages       []string          `json:"languages"`
	BasePath        string            `json:"base_path"`
	Package         *PackageInfo      `json:"package,omitempty"`
	AutoPrepare     bool              `json:"auto_prepare,omitempty"`
	CanOpenURL      bool              `json:"can_open_url,omitempty"`
	CanSaveFile     bool              `json:"can_save_file,omitempty"`
	UnitLogs        bool              `json:"unit_logs,omitempty"`
	Credentials     *SavedCredentials `json:"credentials,omitempty"`
}

// New baut den Server und registriert alle Routen.
func New(opts Options) (*Server, error) {
	if opts.Backend == nil {
		return nil, errors.New("hostapi: Options.Backend fehlt")
	}
	if opts.Catalogs == nil {
		return nil, errors.New("hostapi: Options.Catalogs fehlt")
	}
	if opts.Language == "" || !opts.Catalogs.Has(opts.Language) {
		opts.Language = i18n.Fallback
	}
	opts.BasePath = strings.TrimSuffix(opts.BasePath, "/")

	tmpl, err := template.ParseFS(webui.Templates(), "*.html")
	if err != nil {
		return nil, err
	}

	bus := opts.InitialBus
	if bus == nil {
		bus = NewBus(5000)
	}
	s := &Server{opts: opts, bus: bus, tmpl: tmpl, mux: http.NewServeMux()}
	s.routes()
	return s, nil
}

// Bus liefert den Ereignis-Bus. Ein Wirt, der einen Lauf ausserhalb von
// POST /api/run anstoesst (Plan D: die Updater-Unit laeuft weiter, waehrend
// das Dashboard neu startet), speist ihn direkt.
func (s *Server) Bus() *Bus { return s.bus }

// Handler liefert den fertigen HTTP-Handler samt Token-Pruefung.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := s.trimBase(r.URL.Path)
		if !strings.HasPrefix(path, "/assets/") && !s.tokenOK(r) {
			writeError(w, http.StatusUnauthorized, "TOKEN_INVALID", "")
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = path
		s.mux.ServeHTTP(w, r2)
	})
}

func (s *Server) routes() {
	s.mux.Handle("/assets/", webui.StaticHandler("/assets/"))
	s.mux.HandleFunc("/", s.handleShell)
	s.mux.HandleFunc("/api/bootstrap", s.handleBootstrap)
	s.mux.HandleFunc("/api/catalog/", s.handleCatalog)
	s.mux.HandleFunc("/api/connect", s.handleConnect)
	s.mux.HandleFunc("/api/keypair", s.handleKeypair)
	s.mux.HandleFunc("/api/sudo", s.handleSudo)
	s.mux.HandleFunc("/api/open-url", s.handleOpenURL)
	s.mux.HandleFunc("/api/save-file", s.handleSaveFile)
	s.mux.HandleFunc("/api/precheck", s.handlePrecheck)
	s.mux.HandleFunc("/api/manifest", s.handleManifest)
	s.mux.HandleFunc("/api/selection", s.handleSelection)
	s.mux.HandleFunc("/api/plan", s.handlePlan)
	s.mux.HandleFunc("/api/run", s.handleRun)
	s.mux.HandleFunc("/api/cancel", s.handleCancel)
	s.mux.HandleFunc("/api/events", s.handleEvents)
	s.mux.HandleFunc("/api/diagnose", s.handleDiagnose)
	s.mux.HandleFunc("/api/diagnose/stream", s.handleDiagnoseStream)
	s.mux.HandleFunc("/api/hotspot", s.handleHotspot)
	s.mux.HandleFunc("/api/changelog", s.handleChangelog)
	s.mux.HandleFunc("/api/ha-ports", s.handleHAPorts)
	s.mux.HandleFunc("/api/ha-ports/expert", s.handleExpertPorts)
	s.mux.HandleFunc("/api/ha-ports/expert/build", s.handleExpertBuild)
	s.mux.HandleFunc("/api/ha-ports/hacs", s.handleHACS)
	s.mux.HandleFunc("/api/ha-ports/hacs/build", s.handleHACSBuild)
	s.mux.HandleFunc("/api/system-updates", s.handleSystemUpdates)
	s.mux.HandleFunc("/api/system-updates/refresh", s.handleSystemUpdatesRefresh)
	s.mux.HandleFunc("/api/unit-logs", s.handleUnitLogs)
	s.mux.HandleFunc("/api/package", s.handlePackage)
	s.mux.HandleFunc("/api/package/upload", s.handlePackageUpload)
	s.mux.HandleFunc("/api/media/status", s.handleMediaStatus)
	s.mux.HandleFunc("/api/media/catalog", s.handleMediaCatalog)
	s.mux.HandleFunc("/api/media/drives", s.handleMediaDrives)
	s.mux.HandleFunc("/api/media/name", s.handleMediaName)
	s.mux.HandleFunc("/api/media/wifi-check", s.handleMediaWifi)
	s.mux.HandleFunc("/api/media/wifi-networks", s.handleMediaWifiNetworks)
	s.mux.HandleFunc("/api/media/write", s.handleMediaWrite)
	s.mux.HandleFunc("/api/media/job", s.handleMediaJob)
	s.mux.HandleFunc("/api/media/cancel", s.handleMediaCancel)
	s.mux.HandleFunc("/api/media/reachable", s.handleMediaReachable)
}

func (s *Server) trimBase(path string) string {
	if s.opts.BasePath == "" {
		return path
	}
	if trimmed := strings.TrimPrefix(path, s.opts.BasePath); trimmed != path {
		if trimmed == "" {
			return "/"
		}
		return trimmed
	}
	return path
}

func (s *Server) tokenOK(r *http.Request) bool {
	if s.opts.Token == "" {
		return true
	}
	given := r.Header.Get("X-Installer-Token")
	if given == "" {
		given = r.URL.Query().Get("token")
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.opts.Token)) == 1
}

// language ist die Sprache dieser Anfrage: LanguageFor, wenn gesetzt und
// ein Katalog dafuer geladen ist, sonst Language.
func (s *Server) language(r *http.Request) string {
	if s.opts.LanguageFor != nil {
		if lang := s.opts.LanguageFor(r); lang != "" && s.opts.Catalogs.Has(lang) {
			return lang
		}
	}
	return s.opts.Language
}

func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeError(w, http.StatusNotFound, "NOT_FOUND", r.URL.Path)
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", r.Method)
		return
	}
	lang := s.language(r)
	title, _ := s.opts.Catalogs.Lookup(lang, "app.title")
	token := s.opts.Token
	if token == "" && s.opts.PageToken != nil {
		token = s.opts.PageToken(r)
	}
	data := map[string]any{
		"Title":        title,
		"Language":     lang,
		"Token":        token,
		"BasePath":     s.opts.BasePath,
		"AssetVersion": webui.AssetVersion(),
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.tmpl.ExecuteTemplate(w, "index", data); err != nil {
		// Der Kopf steht schon; mehr als abbrechen geht hier nicht.
		return
	}
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", r.Method)
		return
	}
	description := s.opts.Backend.Describe()
	_, unitLogs := s.opts.Backend.(UnitLogsProvider)
	writeJSON(w, http.StatusOK, Bootstrap{
		Host:            description.Host,
		EntryPoints:     description.EntryPoints,
		NeedsConnection: description.NeedsConnection,
		BundleVersion:   description.BundleVersion,
		BundleArch:      description.BundleArch,
		AssetVersion:    webui.AssetVersion(),
		Language:        s.language(r),
		LanguageFixed:   s.opts.LanguageFixed,
		Languages:       s.opts.Catalogs.Languages(),
		BasePath:        s.opts.BasePath,
		Package:         description.Package,
		AutoPrepare:     description.AutoPrepare,
		CanOpenURL:      s.opts.OpenURL != nil,
		CanSaveFile:     s.opts.SaveFile != nil,
		UnitLogs:        unitLogs,
		Credentials:     description.Credentials,
	})
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", r.Method)
		return
	}
	lang := strings.TrimPrefix(r.URL.Path, "/api/catalog/")
	// Eine unbekannte Sprache bekommt den englischen Katalog, keinen Fehler:
	// eine Oberflaeche ohne Texte waere unbedienbar, eine auf Englisch nicht.
	writeJSON(w, http.StatusOK, s.opts.Catalogs.Merged(lang))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// writeError schreibt die einheitliche Fehlerform. code ist sprachneutral,
// detail ist unuebersetzter Zusatz und darf leer sein.
func writeError(w http.ResponseWriter, status int, code, detail string) {
	writeJSON(w, status, map[string]string{"error": code, "detail": detail})
}

// writeBackendError bildet einen Backend-Fehler auf die Fehlerform ab.
func writeBackendError(w http.ResponseWriter, err error) {
	var typed *Error
	if errors.As(err, &typed) {
		status := typed.Status
		if status == 0 {
			status = http.StatusInternalServerError
		}
		if len(typed.Args) > 0 {
			writeJSON(w, status, map[string]any{"error": typed.Code, "detail": typed.Detail, "args": typed.Args})
			return
		}
		writeError(w, status, typed.Code, typed.Detail)
		return
	}
	writeError(w, http.StatusInternalServerError, "BACKEND_ERROR", err.Error())
}
