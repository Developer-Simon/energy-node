package webui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The preview rows and the missing-devices row of the switch dialog are
// <details>. They need the same right-pointing chevron as the device rows,
// rotated while open, and only where a preview area has something to show.
func TestHASwitchDialogRowsShowChevron(t *testing.T) {
	src, err := os.ReadFile("templates/ha-select.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(src)

	areaSummary := regexp.MustCompile(`(?s)<details class="hsw-area".*?<summary[ >].*?</summary>`).FindString(html)
	if areaSummary == "" {
		t.Fatal("hsw-area summary fehlt")
	}
	if !strings.Contains(areaSummary, `class="hs-chev hsw-chev"`) {
		t.Errorf("Vorschau-Zeile ohne Chevron: %s", areaSummary)
	}
	if !strings.Contains(areaSummary, `x-show="canExpand(a)"`) {
		t.Errorf("Chevron der Vorschau-Zeile nicht an Zeilen gebunden: %s", areaSummary)
	}

	missing := regexp.MustCompile(`(?s)<li class="hsw-check"[^>]*>\s*<details>\s*<summary[ >].*?</summary>`).FindString(html)
	if !strings.Contains(missing, `class="hs-chev hsw-chev"`) {
		t.Errorf("Fehlende-Geräte-Zeile ohne Chevron: %s", missing)
	}
}

func TestHASwitchChevronCSS(t *testing.T) {
	src, err := os.ReadFile("static/css/ha-select.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(src)
	if !strings.Contains(css, ".hsw-area[open] .hs-chev") || !strings.Contains(css, "rotate(90deg)") {
		t.Error("Chevron der Vorschau-Zeile dreht sich beim Öffnen nicht")
	}
	reduced := regexp.MustCompile(`(?s)@media \(prefers-reduced-motion: reduce\) \{[^}]*\.hsw-chev[^}]*transition: none`).FindString(css)
	if reduced == "" {
		t.Error("hsw-chev ohne Übergang bei prefers-reduced-motion fehlt")
	}
}
