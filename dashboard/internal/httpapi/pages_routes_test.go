package httpapi

import (
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/netmgr"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

var (
	panelSrcPattern    = regexp.MustCompile(`data-panel-src="([^"]*)"`)
	settingsMapPattern = regexp.MustCompile(`(?s)var settingsSubpagePages = map\[string\]bool\{(.*?)\}`)
	settingsKeyPattern = regexp.MustCompile(`"([a-z-]+)"\s*:\s*true`)
	scriptPattern      = regexp.MustCompile(`/static/js/([A-Za-z0-9_.-]+\.js)`)
	apiPattern         = regexp.MustCompile(`/api/v1/[A-Za-z0-9_./-]*`)
	apiIfPattern       = regexp.MustCompile(`apiIf\(\s*['"]([a-z_]+)['"]\s*,\s*['"](/api/v1/[A-Za-z0-9_./-]*)['"]`)
)

// newPageTestRouter builds an authenticated router of the given feature set.
// The start page reads Features, the routes read FeatureSet.
func newPageTestRouter(t *testing.T, set features.Set) http.Handler {
	t.Helper()
	router, _ := pageTestRouter(t, set)
	return router
}

// pageTestRouter is newPageTestRouter and also returns the manager of the router.
func pageTestRouter(t *testing.T, set features.Set) (http.Handler, *auth.Manager) {
	t.Helper()
	manager, err := auth.NewManager(filepath.Join(t.TempDir(), "users.json"), "admin", "secret")
	if err != nil {
		t.Fatal(err)
	}
	client := netmgr.NewClient(nil, "/usr/local/bin/energy-node-dashboard-system-action", t.TempDir())
	auth.SetFeatureCheck(func(f string) bool { return set.Has(features.Feature(f)) })
	t.Cleanup(func() { auth.SetFeatureCheck(nil) })
	return NewAuthenticatedRouter(registry.New(), config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, nil, nil, nil, nil, RouterDependencies{Auth: manager, Network: client, FeatureSet: set, Features: set.Map()}), manager
}

// settingsSubpageNames reads the keys of settingsSubpagePages from the webui source.
func settingsSubpageNames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "webui", "webui.go"))
	if err != nil {
		t.Fatal(err)
	}
	block := settingsMapPattern.FindSubmatch(raw)
	if block == nil {
		t.Fatal("settingsSubpagePages not found in webui.go")
	}
	var names []string
	for _, m := range settingsKeyPattern.FindAllSubmatch(block[1], -1) {
		names = append(names, string(m[1]))
	}
	if len(names) == 0 {
		t.Fatal("settingsSubpagePages has no keys")
	}
	return names
}

// matchesAvailable reports whether the address L is served by one of the
// available patterns P: equal, P ends in "/" and L starts with P, or P starts with L.
func matchesAvailable(address string, patterns []string) bool {
	for _, p := range patterns {
		if p == address {
			return true
		}
		if strings.HasSuffix(p, "/") && strings.HasPrefix(address, p) {
			return true
		}
		if strings.HasPrefix(p, address) {
			return true
		}
	}
	return false
}

// getPage fetches path as the admin and fails on any answer but 200.
func getPage(t *testing.T, router http.Handler, cookie *http.Cookie, path string) string {
	t.Helper()
	recorder := usersCall(router, http.MethodGet, path, "", cookie, "", true)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s status %d: %s", path, recorder.Code, recorder.Body.String())
	}
	return recorder.Body.String()
}

// TestPagesUseOnlyAvailableRoutes: every page of a form calls only routes that
// the form offers. A call to a missing route is reported with form, script and address.
func TestPagesUseOnlyAvailableRoutes(t *testing.T) {
	subpages := settingsSubpageNames(t)
	for _, form := range []features.Form{features.FormPi, features.FormAddon, features.FormCompose} {
		t.Run(string(form), func(t *testing.T) {
			set := features.Build(features.Inputs{Form: form})
			router, manager := pageTestRouter(t, set)
			cookie, _ := directSession(t, manager, "admin", usersAdminPassword)

			start := getPage(t, router, cookie, "/")
			bodies := []string{start}
			for _, m := range panelSrcPattern.FindAllStringSubmatch(start, -1) {
				bodies = append(bodies, getPage(t, router, cookie, html.UnescapeString(m[1])))
			}
			for _, page := range subpages {
				recorder := usersCall(router, http.MethodGet, "/?fragment=settings-page&page="+page, "", cookie, "", true)
				if recorder.Code == http.StatusNotFound {
					continue
				}
				if recorder.Code != http.StatusOK {
					t.Errorf("form %s: settings page %s status %d", form, page, recorder.Code)
					continue
				}
				bodies = append(bodies, recorder.Body.String())
			}

			var allowed []string
			for pattern, ok := range availablePatterns(set) {
				if ok {
					allowed = append(allowed, pattern)
				}
			}

			scripts := map[string]bool{}
			for _, body := range bodies {
				for _, m := range scriptPattern.FindAllStringSubmatch(body, -1) {
					scripts[m[1]] = true
				}
			}
			names := make([]string, 0, len(scripts))
			for name := range scripts {
				names = append(names, name)
			}
			sort.Strings(names)

			for _, name := range names {
				raw, err := os.ReadFile(filepath.Join("..", "webui", "static", "js", name))
				if err != nil {
					t.Errorf("form %s: script %s: %v", form, name, err)
					continue
				}
				src := string(raw)
				// apiIf(feature, path) calls are skipped when the form lacks the feature.
				guarded := map[int]string{}
				for _, m := range apiIfPattern.FindAllStringSubmatchIndex(src, -1) {
					guarded[m[4]] = src[m[2]:m[3]]
				}
				for _, loc := range apiPattern.FindAllStringIndex(src, -1) {
					if feature, ok := guarded[loc[0]]; ok && !set.Has(features.Feature(feature)) {
						continue
					}
					address := src[loc[0]:loc[1]]
					if !matchesAvailable(address, allowed) {
						t.Errorf("form %s: script %s calls %s, which this form has no route for", form, name, address)
					}
				}
			}
		})
	}
}
