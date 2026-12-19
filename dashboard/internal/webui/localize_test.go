package webui

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

func renderLogin(t *testing.T, mutate func(*http.Request)) string {
	t.Helper()
	request := httptest.NewRequest("GET", "/", nil)
	if mutate != nil {
		mutate(request)
	}
	recorder := httptest.NewRecorder()
	Login(false, nil, "", false, true, true).ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Fatalf("got status %d", recorder.Code)
	}
	return recorder.Body.String()
}

func TestLoginDefaultsToGerman(t *testing.T) {
	if body := renderLogin(t, nil); !strings.Contains(body, `<html lang="de" data-base-path="" data-theme="mint">`) {
		t.Fatalf("unexpected html tag: %s", body)
	}
}

func TestLoginFollowsAcceptLanguage(t *testing.T) {
	body := renderLogin(t, func(r *http.Request) { r.Header.Set("Accept-Language", "en-GB,en;q=0.9") })
	if !strings.Contains(body, `<html lang="en" data-base-path="" data-theme="mint">`) {
		t.Fatalf("Accept-Language en did not select English: %s", body)
	}
}

func TestLanguageCookieBeatsAcceptLanguage(t *testing.T) {
	body := renderLogin(t, func(r *http.Request) {
		r.Header.Set("Accept-Language", "en")
		r.AddCookie(&http.Cookie{Name: "lang", Value: "de"})
	})
	if !strings.Contains(body, `<html lang="de"`) {
		t.Fatalf("cookie de must beat Accept-Language en: %s", body)
	}
}

func TestUnknownLanguageCookieIsIgnored(t *testing.T) {
	body := renderLogin(t, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "lang", Value: "xx"}) })
	if !strings.Contains(body, `<html lang="de"`) {
		t.Fatalf("an unknown cookie must be ignored: %s", body)
	}
}

func TestOverviewLoadsTheCatalogScriptBeforeAnyDeferredScript(t *testing.T) {
	request := httptest.NewRequest("GET", "/", nil)
	request.AddCookie(&http.Cookie{Name: "lang", Value: "en"})
	recorder := httptest.NewRecorder()
	Overview(registry.New(), nil, nil).ServeHTTP(recorder, request)
	body := recorder.Body.String()
	if !strings.Contains(body, `<html lang="en"`) {
		t.Fatalf("overview does not render English: %s", body)
	}
	script := `<script src="/i18n/en.js?v=` + translator.Version() + `"></script>`
	at := strings.Index(body, script)
	if at < 0 {
		t.Fatalf("overview does not load %s", script)
	}
	if first := strings.Index(body, "defer>"); first >= 0 && first < at {
		t.Fatal("the catalog script must precede every deferred script")
	}
}

func TestOverviewPrefixesTheCatalogScriptBehindAProxy(t *testing.T) {
	body := renderWithBasePath(t, Overview(registry.New(), nil, nil), "/node/")
	if !strings.Contains(body, `<script src="/node/i18n/de.js?v=`) {
		t.Fatalf("catalog script is not prefixed: %s", body)
	}
}

func TestLoginTextsFollowTheLanguage(t *testing.T) {
	german := renderLogin(t, nil)
	for _, want := range []string{
		"<title>Anmeldung | Energy Node Dashboard</title>",
		"Bitte anmelden oder als Gast fortfahren.",
		"Benutzername <input",
		"Passwort <input",
		">Anmelden</button>",
		">Als Gast fortfahren</button>",
		`data-failed="Anfrage fehlgeschlagen"`,
	} {
		if !strings.Contains(german, want) {
			t.Errorf("German login page lacks %q", want)
		}
	}
	english := renderLogin(t, func(r *http.Request) { r.Header.Set("Accept-Language", "en") })
	for _, want := range []string{
		"<title>Sign in | Energy Node Dashboard</title>",
		"Please sign in or continue as a guest.",
		"Username <input",
		"Password <input",
		">Sign in</button>",
		">Continue as guest</button>",
		`data-failed="Request failed"`,
	} {
		if !strings.Contains(english, want) {
			t.Errorf("English login page lacks %q", want)
		}
	}
	if strings.Contains(english, "Bitte anmelden") || strings.Contains(english, "Benutzername") {
		t.Errorf("English login page still contains German text: %s", english)
	}
}

func TestLoginOffersTheLanguageSwitcher(t *testing.T) {
	body := renderLogin(t, func(r *http.Request) { r.Header.Set("Accept-Language", "en") })
	for _, want := range []string{
		`<div class="lang-pill" data-tour="language-pill" role="radiogroup" aria-label="Language" style="--lang-count: 2">`,
		`<input type="radio" name="lang" value="de" data-lang-select><span aria-hidden="true">DE</span><span class="visually-hidden">Deutsch</span>`,
		`<input type="radio" name="lang" value="en" data-lang-select checked><span aria-hidden="true">EN</span>`,
		`static/js/core/i18n.js?v=5`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("login page lacks %q", want)
		}
	}
}

func TestLoginGuestOnlyHintFollowsTheLanguage(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Accept-Language", "en")
	Login(true, nil, "", false, true, true).ServeHTTP(recorder, request)
	if !strings.Contains(recorder.Body.String(), "Functionality is reduced over HTTP.") {
		t.Fatalf("guest-only hint is not English: %s", recorder.Body.String())
	}
}

func renderOverviewWithLang(t *testing.T, lang string) string {
	t.Helper()
	request := httptest.NewRequest("GET", "/", nil)
	if lang != "" {
		request.AddCookie(&http.Cookie{Name: "lang", Value: lang})
	}
	recorder := httptest.NewRecorder()
	Overview(registry.New(), nil, nil).ServeHTTP(recorder, request)
	return recorder.Body.String()
}

func TestMastheadAndStatusBarFollowTheLanguage(t *testing.T) {
	german := renderOverviewWithLang(t, "de")
	for _, want := range []string{
		"<small data-masthead-subtitle>Discovery-getriebene Live-Ansicht und lokaler Gerätemanager</small>",
		`<div id="runtime-status-pop" class="status-pop" role="group" aria-label="Systemstatus"`,
		"x-text=\"chipLabel\"",
		"x-data=\"updateBar()\"",
	} {
		if !strings.Contains(german, want) {
			t.Errorf("German overview lacks %q", want)
		}
	}
	english := renderOverviewWithLang(t, "en")
	for _, want := range []string{
		"<small data-masthead-subtitle>Discovery-driven live view and local device manager</small>",
		`<div id="runtime-status-pop" class="status-pop" role="group" aria-label="System status"`,
	} {
		if !strings.Contains(english, want) {
			t.Errorf("English overview lacks %q", want)
		}
	}
	for _, gone := range []string{"'verbunden'", "'nicht verfügbar'", "' verfügbar'", "'⚠ Unterspannung'"} {
		if strings.Contains(german, gone) {
			t.Errorf("overview still hard-codes %s in an Alpine expression", gone)
		}
	}
}

func TestOverviewOffersTheLanguageSwitcherAndRuntime(t *testing.T) {
	body := renderOverviewWithLang(t, "en")
	for _, want := range []string{
		`<div class="lang-pill" data-tour="language-pill" role="radiogroup" aria-label="Language" style="--lang-count: 2">`,
		`<input type="radio" name="lang" value="en" data-lang-select checked>`,
		`<script src="/static/js/core/i18n.js?v=5"></script>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
	if strings.Index(body, `/i18n/en.js`) > strings.Index(body, `static/js/core/i18n.js`) {
		t.Error("the catalog script must load before i18n.js")
	}
}

func storeWithHiddenLanguageSwitch(t *testing.T) *settings.Store {
	t.Helper()
	store := settings.NewStore(t.TempDir())
	value := settings.Default()
	value.LanguageSwitchHidden = true
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	return store
}

// The setting hides the switcher but keeps it in the page, so saving the
// settings can show it again without a reload.
func TestLanguageSwitchSettingHidesThePill(t *testing.T) {
	store := storeWithHiddenLanguageSwitch(t)
	hidden := `style="--lang-count: 2" hidden>`

	overview := httptest.NewRecorder()
	Overview(registry.New(), config.NewManager(t.TempDir()), store).ServeHTTP(overview, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(overview.Body.String(), hidden) {
		t.Errorf("masthead pill is not hidden: %s", overview.Body.String())
	}

	login := httptest.NewRecorder()
	Login(false, store, "", false, true, true).ServeHTTP(login, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(login.Body.String(), hidden) {
		t.Errorf("login pill is not hidden: %s", login.Body.String())
	}

	if visible := renderLogin(t, nil); strings.Contains(visible, hidden) {
		t.Error("without the setting the pill must be visible")
	}
}

func TestSettingsOfferAFormattingCardWithTheLanguage(t *testing.T) {
	request := httptest.NewRequest("GET", "/?fragment=panel&panel=settings", nil)
	request.AddCookie(&http.Cookie{Name: "lang", Value: "en"})
	recorder := httptest.NewRecorder()
	Overview(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir())).ServeHTTP(recorder, request)
	body := recorder.Body.String()
	for _, want := range []string{
		`<h3 class="setting-card-title">Formatting</h3>`,
		`<input type="radio" name="ui-language" value="de" x-model="uiLanguage"><span>Deutsch</span>`,
		`<input type="radio" name="ui-language" value="en" x-model="uiLanguage"><span>English</span>`,
		`<span>Language switcher in masthead and sign-in</span>`,
		`x-on:change="languageSwitchHidden = !$event.target.checked"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("settings panel lacks %q", want)
		}
	}
	if strings.Contains(body, `name="ui-language" value="en" data-lang-select`) {
		t.Error("the settings radios must not switch immediately")
	}
}

func TestShellRendersInTheRequestLanguage(t *testing.T) {
	catalogs := readCatalogs(t)
	for _, lang := range []string{"de", "en"} {
		body := renderOverviewWithLang(t, lang)
		for _, key := range []string{"nav.overview", "nav.devices", "nav.history", "panel.devices_loading"} {
			if !strings.Contains(body, html.EscapeString(catalogs[lang][key])) {
				t.Errorf("%s shell misses %s (%q)", lang, key, catalogs[lang][key])
			}
		}
	}
}

// The tile count chips use plural keys: 0 sensors and 1 or 2 entities render
// the catalog's .one/.other forms in both languages.
func TestDeviceTileCountChipsUsePluralForms(t *testing.T) {
	catalogs := readCatalogs(t)
	for _, entityCount := range []int{1, 2} {
		reg := registry.New()
		for i := 0; i < entityCount; i++ {
			reg.UpsertEntity(registry.Discovery{
				Device: registry.DeviceInfo{ID: "node-1", Name: "Node One"},
				Entity: registry.EntityInfo{UniqueID: fmt.Sprintf("node_power_%d", i), ObjectID: fmt.Sprintf("power_%d", i), Component: "sensor", Name: "Leistung"},
			})
		}
		store := settings.NewStore(t.TempDir())
		if err := store.SaveLayout(settings.Layout{Pages: []settings.Page{{
			ID: "overview", Name: "Overview", Order: 0,
			Groups: []settings.Group{{ID: "main", Name: "Main", Items: []settings.Item{
				{ID: "device:node-1", Type: "device", Ref: "node-1", Span: "1", Visible: true},
			}}},
		}}}); err != nil {
			t.Fatal(err)
		}
		for _, lang := range []string{"de", "en"} {
			request := httptest.NewRequest("GET", "/?fragment=overview-live", nil)
			request.AddCookie(&http.Cookie{Name: "lang", Value: lang})
			recorder := httptest.NewRecorder()
			Overview(reg, nil, store).ServeHTTP(recorder, request)
			body := recorder.Body.String()
			form := ".other"
			if entityCount == 1 {
				form = ".one"
			}
			wantEntities := strings.ReplaceAll(catalogs[lang]["tile.entity_count"+form], "{n}", fmt.Sprint(entityCount))
			wantControls := strings.ReplaceAll(catalogs[lang]["tile.control_count.other"], "{n}", "0")
			for _, want := range []string{wantEntities, wantControls} {
				if !strings.Contains(body, `<span class="device-tile-chip">`+html.EscapeString(want)+`</span>`) {
					t.Errorf("%s tile with %d entities misses chip %q", lang, entityCount, want)
				}
			}
		}
	}
}

// A custom title reaches masthead, browser tab and sign-in. The switches hide
// only the masthead parts and keep them in the page for the live update.
func TestMastheadSettingsReachMastheadTabAndLogin(t *testing.T) {
	store := settings.NewStore(t.TempDir())
	value := settings.Default()
	value.DashboardTitle = "Werkstatt <Nord>"
	value.DashboardSubtitle = "Halle 2"
	value.DashboardTitleHidden = true
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}

	overview := httptest.NewRecorder()
	Overview(registry.New(), config.NewManager(t.TempDir()), store).ServeHTTP(overview, httptest.NewRequest("GET", "/", nil))
	body := overview.Body.String()
	for _, want := range []string{
		`<title>Werkstatt &lt;Nord&gt;</title>`,
		`<h1 data-masthead-title hidden>Werkstatt &lt;Nord&gt;</h1>`,
		`<small data-masthead-subtitle>Halle 2</small>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %q", want)
		}
	}

	login := httptest.NewRecorder()
	Login(false, store, "", false, true, true).ServeHTTP(login, httptest.NewRequest("GET", "/", nil))
	if !strings.Contains(login.Body.String(), `<h1>Werkstatt &lt;Nord&gt;</h1>`) {
		t.Errorf("login lacks the custom title: %s", login.Body.String())
	}
}

func TestMastheadDefaultsWithoutSettings(t *testing.T) {
	overview := httptest.NewRecorder()
	Overview(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir())).ServeHTTP(overview, httptest.NewRequest("GET", "/", nil))
	body := overview.Body.String()
	for _, want := range []string{
		`<title>Energy Node Dashboard</title>`,
		`<h1 data-masthead-title>Energy Node Dashboard</h1>`,
		`<small data-masthead-subtitle>Discovery-getriebene Live-Ansicht und lokaler Gerätemanager</small>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("overview lacks %q", want)
		}
	}
	if !strings.Contains(renderLogin(t, nil), `<h1>Energy Node Dashboard</h1>`) {
		t.Error("login without a store must show the default title")
	}
}
