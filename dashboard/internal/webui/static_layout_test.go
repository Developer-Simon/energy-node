package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// scriptAreas are the folders under static/js. New scripts go into one of
// them, the root of static/js stays empty.
var scriptAreas = map[string]bool{
	"core": true, "shared": true, "devices": true, "automations": true,
	"devicemap": true, "energy": true, "history": true, "onboarding": true,
	"monitoring": true, "settings": true, "users": true, "pages": true,
}

func TestScriptsLiveInAreaFolders(t *testing.T) {
	var stray []string
	count := 0
	err := fs.WalkDir(templateFS, "static/js", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") {
			return err
		}
		count++
		parts := strings.Split(strings.TrimPrefix(p, "static/js/"), "/")
		if len(parts) != 2 || !scriptAreas[parts[0]] {
			stray = append(stray, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count < 100 {
		t.Fatalf("only %d scripts found under static/js", count)
	}
	if len(stray) > 0 {
		sort.Strings(stray)
		t.Fatalf("scripts outside an area folder: %s", strings.Join(stray, ", "))
	}
}

func TestStaticServesAreaScript(t *testing.T) {
	rec := httptest.NewRecorder()
	Static().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/js/core/i18n.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "I18n") {
		t.Fatal("body does not look like i18n.js")
	}
}

var staticRefRE = regexp.MustCompile(`/static/((?:js|js-deps|css|img)/[A-Za-z0-9._/-]+)`)

func TestStaticReferencesResolve(t *testing.T) {
	sources := map[string]string{}
	err := fs.WalkDir(templateFS, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(templateFS, p)
		sources[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("webui.go")
	if err != nil {
		t.Fatal(err)
	}
	sources["webui.go"] = string(b)
	var bad []string
	for file, text := range sources {
		for _, m := range staticRefRE.FindAllStringSubmatch(text, -1) {
			if strings.HasSuffix(m[1], "/") {
				continue
			}
			if _, err := fs.Stat(staticFS, m[1]); err != nil {
				bad = append(bad, file+": "+m[1])
			}
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		t.Fatalf("static references without an embedded file:\n%s", strings.Join(bad, "\n"))
	}
}
