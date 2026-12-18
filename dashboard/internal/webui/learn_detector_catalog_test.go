package webui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// detectorNameLiteral matches the Name of an autolearn Detector literal. The registered detectors
// in cmd/dashboard are all of these literals, so the scan covers every name that can show up in
// the monitoring notice.
var detectorNameLiteral = regexp.MustCompile(`Detector\{\s+Name:\s+"([a-z_]+)"`)

// detectorNames returns the names of all detector literals in internal/autolearn.
func detectorNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "autolearn"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join("..", "autolearn", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range detectorNameLiteral.FindAllStringSubmatch(string(src), -1) {
			names = append(names, match[1])
		}
	}
	return names
}

// TestEveryRegisteredDetectorHasName checks that each detector has a name in de and en. The
// monitoring notice shows the name of a paused detector under automations.learn.detector.<name>.
func TestEveryRegisteredDetectorHasName(t *testing.T) {
	catalogs := readCatalogs(t)
	names := detectorNames(t)
	if len(names) < 20 {
		t.Fatalf("found only %d detector names, the scan is broken", len(names))
	}
	for _, lang := range []string{"de", "en"} {
		for _, name := range names {
			key := "automations.learn.detector." + name
			if strings.TrimSpace(catalogs[lang][key]) == "" {
				t.Errorf("%s.json lacks %q, the monitoring notice names the detector %s", lang, key, name)
			}
		}
	}
}
