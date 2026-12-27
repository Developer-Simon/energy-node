package webui

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/diagnostics"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

var dataFeaturesAttr = regexp.MustCompile(`data-features="([^"]*)"`)

// renderFeatureRequest serves target as an admin with the given feature map
// (nil = the Pi form with everything installed) and no paired Companion.
func renderFeatureRequest(t *testing.T, has map[string]bool, target string) (int, string) {
	t.Helper()
	return renderFeatureRequestPaired(t, has, nil, target)
}

// renderFeatureRequestPaired is renderFeatureRequest with a Companion pairing
// check. paired nil = not paired.
func renderFeatureRequestPaired(t *testing.T, has map[string]bool, paired func() bool, target string) (int, string) {
	t.Helper()
	reg := registry.New()
	handler := OverviewWithOnboarding(reg, config.NewManager(t.TempDir()), settings.NewStore(t.TempDir()), nil, diagnostics.NewEngine(reg, nil), has, nil, nil, paired)
	admin := auth.User{Username: "admin", Roles: auth.AllRoles()}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(auth.WithUser(req.Context(), admin))
	handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func dataFeatures(t *testing.T, body string) string {
	t.Helper()
	m := dataFeaturesAttr.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("body ohne data-features")
	}
	return m[1]
}

func TestAddonRendersWithoutMissingPages(t *testing.T) {
	has := features.Build(features.Inputs{Form: features.FormAddon}).Map()

	code, body := renderFeatureRequest(t, has, "/")
	if code != http.StatusOK {
		t.Fatalf("Status = %d", code)
	}
	if strings.Contains(body, `id="tab-config"`) {
		t.Error("addon hat keine Konfiguration (device_services fehlt), der Reiter darf nicht da sein")
	}
	list := dataFeatures(t, body)
	if !strings.Contains(","+list+",", ",automation,") {
		t.Errorf("data-features = %q, erwartet automation", list)
	}
	if strings.Contains(","+list+",", ",network,") {
		t.Errorf("data-features = %q, network gibt es im addon nicht", list)
	}
	if code, _ := renderFeatureRequest(t, has, "/?fragment=settings-page&page=network"); code != http.StatusNotFound {
		t.Errorf("addon page=network: Status %d, erwartet 404", code)
	}
	_, system := renderFeatureRequest(t, has, "/?fragment=settings-page&page=system")
	if strings.Contains(system, `data-tour="system-timezone"`) {
		t.Error("addon: Zeitzonen-Karte darf nicht da sein")
	}
	if strings.Contains(system, "run('reboot')") {
		t.Error("addon: Neustart des Geräts darf nicht da sein")
	}
}

func TestComposeHidesHostCards(t *testing.T) {
	has := features.Build(features.Inputs{Form: features.FormCompose}).Map()

	_, system := renderFeatureRequest(t, has, "/?fragment=settings-page&page=system")
	if !strings.Contains(system, `data-tour="system-access"`) {
		t.Error("compose: Zugriffs-Karte fehlt")
	}
	if strings.Contains(system, `data-tour="system-timezone"`) {
		t.Error("compose: Zeitzonen-Karte darf nicht da sein")
	}
	_, mqtt := renderFeatureRequest(t, has, "/?fragment=settings-page&page=mqtt")
	if !strings.Contains(mqtt, `id="settings-mqtt-bridge"`) {
		t.Error("compose: Bridge-Bereich fehlt auf der MQTT-Seite")
	}
}

func TestPiRendersAsBefore(t *testing.T) {
	code, body := renderFeatureRequest(t, nil, "/")
	if code != http.StatusOK {
		t.Fatalf("Status = %d", code)
	}
	if !strings.Contains(body, `id="tab-config"`) {
		t.Error("Pi: Reiter Konfiguration fehlt")
	}
	for _, target := range []string{
		"/?fragment=settings-page&page=system",
		"/?fragment=settings-page&page=tiny-tuya",
	} {
		code, page := renderFeatureRequest(t, nil, target)
		if code != http.StatusOK {
			t.Fatalf("%s: Status %d, erwartet 200", target, code)
		}
		if target == "/?fragment=settings-page&page=system" {
			if !strings.Contains(page, `data-tour="system-timezone"`) {
				t.Error("Pi: Zeitzonen-Karte fehlt")
			}
			if !strings.Contains(page, "run('reboot')") {
				t.Error("Pi: Neustart fehlt")
			}
		}
	}
}

func TestAddonOffersIgnoreButNotDiscoveryDelete(t *testing.T) {
	has := features.Build(features.Inputs{Form: features.FormAddon}).Map()
	_, body := renderFeatureRequest(t, has, "/?fragment=panel&panel=devices")
	if !strings.Contains(body, "ignoreDevice(selectedDeviceId)") {
		t.Fatal("addon: Ignorieren fehlt")
	}
	if strings.Contains(body, "openDiscoveryDelete(selectedDeviceId)") {
		t.Error("addon: Löschen darf nicht da sein")
	}
	_, pi := renderFeatureRequest(t, nil, "/?fragment=panel&panel=devices")
	if !strings.Contains(pi, "openDiscoveryDelete(selectedDeviceId)") {
		t.Error("Pi: Löschen fehlt")
	}
}

// The forward switches exist wherever notifications can reach Home Assistant:
// in the add-on with the HA device source (directly), and with a paired
// Companion (Pi, or add-on with a Companion). Otherwise they stay hidden. The
// rule and the scenario editors both carry the per-action switch, so it
// appears once per action-editor site: once for rules and three times for
// scenarios.
func TestHAForwardControls(t *testing.T) {
	catalog := readCatalogs(t)["de"]
	const label = "automations.action.notify.forward_ha_label"
	const settingsID = `id="automations-ha-forward"`
	const helpPlain = "fieldHelp('ha_forward_enabled')"
	const helpDirect = "fieldHelp('ha_forward_enabled_direct')"
	labelText := catalog[label]
	if labelText == "" {
		t.Fatalf("de.json hat keinen Text für %s", label)
	}
	haSource := features.Build(features.Inputs{Form: features.FormAddon, DeviceSource: "ha"}).Map()
	mqttAddon := features.Build(features.Inputs{Form: features.FormAddon}).Map()
	paired := func() bool { return true }

	_, piUnpaired := renderFeatureRequest(t, nil, "/?fragment=panel&panel=automations")
	if strings.Contains(piUnpaired, settingsID) || strings.Contains(piUnpaired, labelText) {
		t.Error("pi ohne Kopplung: Weiterleitung darf nicht stehen")
	}

	_, pi := renderFeatureRequestPaired(t, nil, paired, "/?fragment=panel&panel=automations")
	if !strings.Contains(pi, settingsID) || strings.Count(pi, labelText) != 4 {
		t.Errorf("pi gekoppelt: Weiterleitung fehlt (Schalter %v, Beschriftungen %d, erwartet 4)", strings.Contains(pi, settingsID), strings.Count(pi, labelText))
	}
	if !strings.Contains(pi, helpPlain) || strings.Contains(pi, helpDirect) {
		t.Error("pi gekoppelt: Hilfetext ha_forward_enabled erwartet, ha_forward_enabled_direct nicht")
	}

	_, direct := renderFeatureRequest(t, haSource, "/?fragment=panel&panel=automations")
	if !strings.Contains(direct, settingsID) || strings.Count(direct, labelText) != 4 {
		t.Errorf("addon ha: Weiterleitung fehlt (Schalter %v, Beschriftungen %d, erwartet 4)", strings.Contains(direct, settingsID), strings.Count(direct, labelText))
	}
	if !strings.Contains(direct, helpDirect) || strings.Contains(direct, helpPlain) {
		t.Error("addon ha: Hilfetext ha_forward_enabled_direct erwartet, ha_forward_enabled nicht")
	}

	_, mqtt := renderFeatureRequest(t, mqttAddon, "/?fragment=panel&panel=automations")
	if strings.Contains(mqtt, settingsID) || strings.Contains(mqtt, labelText) {
		t.Error("addon mqtt: Weiterleitung darf nicht stehen")
	}
}
