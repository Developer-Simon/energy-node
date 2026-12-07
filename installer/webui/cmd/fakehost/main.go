// Command fakehost serviert die Oberflaeche gegen das Attrappen-Backend mit
// den Daten der Vorlagen. Zwei Zwecke: die Browser-Tests aus Plan C-II und
// die Arbeit an einem Bildschirm ohne Raspberry Pi in Reichweite.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	webui "github.com/Developer-Simon/energy-node-webui"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
	"github.com/Developer-Simon/energy-node-webui/hostapi/hostapitest"
	"github.com/Developer-Simon/energy-node-webui/i18n"
)

// debugHandler wraps the main HTTP handler and adds a debug endpoint
// to expose backend state for e2e tests.
func debugHandler(mainHandler http.Handler, backend *hostapitest.FakeBackend) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/debug/state" && r.Method == http.MethodGet {
			state := struct {
				UploadedName string `json:"uploaded_name"`
			}{
				UploadedName: backend.GetUploadedName(),
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(state)
			return
		}
		mainHandler.ServeHTTP(w, r)
	})
}

func main() {
	port := flag.Int("port", 8099, "Port auf 127.0.0.1")
	language := flag.String("lang", "de", "Sprache beim ersten Laden")
	scenario := flag.String("scenario", "vorlage", "vorlage (Erstinstallation), vorlage-update, updater (vorlage-update als Lauf des Dashboard-Updaters: Dashboard-Wirt, abgewaehlte Schritte fehlen) oder mqtt-denied (Diagnose meldet den abgelehnten MQTT-Login, bis Schritt 20 mit einem Passwort repariert ist), ha-ports-offline (Katalog der Home-Assistant-Ports nicht erreichbar) ha-ports-armv6 (Node ohne Port-Build) oder ha-ports-many (lange Liste fuer den Dialog Alle anzeigen), ha-expert-ok (Expertenmodus baut sauber), ha-expert-no-python (kein Python auf dem PC) oder ha-expert-missing-names (Probebau abgelehnt, Bericht mit Issue-Link), ha-hacs-ok (HACS-Repository mit Release), ha-hacs-no-release (ohne Release und Lizenz), ha-hacs-rate-limit (GitHub-Limit erreicht), ha-hacs-offline (Verzeichnis nicht erreichbar) oder ha-hacs-update (gebauter Port mit neuerer Version)")
	dashboard := flag.Bool("dashboard", false, "als Dashboard-Wirt auftreten: kein Verbindungsbildschirm, feste Sprache")
	trusted := flag.Bool("trusted", false, "Host-Schluessel gilt als bekannt: kein Fingerabdruck-Dialog")
	hold := flag.String("hold-step", "", "an diesem Schritt bis zum Abbrechen warten")
	failStep := flag.String("fail-step", "", "diesen Schritt fehlschlagen lassen, Format <id>:<CODE>")
	delay := flag.Duration("step-delay", 150*time.Millisecond, "Pause je Schritt")
	systemUpdates := flag.Bool("system-updates", false, "Systempakete auf Abfrage und in der Diagnose: drei ausstehende Updates")
	nodePackage := flag.Bool("node-package", false, "das vorbereitete Paket ist das des Nodes: Vorschau ohne Versionsdelta, und 'Dienste aendern' erscheint, sobald die gemerkte Auswahl abweicht")
	abiMismatch := flag.Bool("abi-mismatch", false, "das Gerät hat Python 3.13, das Paket 3.11: Vorbereiten scheitert, bis die Online-Installation freigegeben ist")
	deltaFails := flag.Bool("delta-verify-fails", false, "die Teilübertragung besteht die Prüfung nicht: Vorbereiten scheitert, bis das ganze Paket neu übertragen wird")
	packageOffline := flag.String("package-offline", "", "diese Pakete lassen sich nicht herunterladen, Format caddy[,tailscale]: Vorbereiten fragt, bis je Paket geantwortet ist")
	diagnoseDelay := flag.Duration("diagnose-delay", 0, "Pause zwischen den Abschnitten der Diagnose im Strom, apt wartet das Achtfache (0: die Diagnose kommt auf einmal)")
	mediaPlatform := flag.String("media-platform", "", "Plattform des Mediums: windows (Webseite und winget-Befehl), darwin (Webseite und Homebrew-Befehl) oder leer fuer Linux")
	mediaImagerMissing := flag.Bool("media-imager-missing", false, "kein Raspberry Pi Imager gefunden: die Fehlerkarte erscheint")
	flag.Parse()
	if *mediaPlatform != "" && *mediaPlatform != "windows" && *mediaPlatform != "darwin" {
		log.Fatalf("-media-platform: %q ist unbekannt, erlaubt sind windows, darwin oder leer", *mediaPlatform)
	}
	// Den Updater gibt es nur im Dashboard: das Szenario bringt den Wirt mit.
	if *scenario == "updater" {
		*dashboard = true
	}

	catalogs, err := i18n.Load(webui.Catalogs())
	if err != nil {
		log.Fatal(err)
	}
	opts := options{mediaPlatform: *mediaPlatform, mediaImagerMissing: *mediaImagerMissing, dashboard: *dashboard, trusted: *trusted, holdStep: *hold, stepDelay: *delay, systemUpdates: *systemUpdates, nodePackage: *nodePackage, abiMismatch: *abiMismatch, deltaVerifyFails: *deltaFails, packageOffline: splitPackageList(*packageOffline), english: *language == "en", diagnoseDelay: *diagnoseDelay}
	if *failStep != "" {
		opts.failStep, opts.failCode = splitFailSpec(*failStep)
	}
	stagedBackend := newScenario(*scenario, opts)
	server, err := hostapi.New(hostapi.Options{
		Backend:       stagedBackend,
		Catalogs:      catalogs,
		Language:      *language,
		LanguageFixed: *dashboard,
	})
	if err != nil {
		log.Fatal(err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	fmt.Printf("http://%s/\n", addr)
	handler := debugHandler(server.Handler(), stagedBackend.FakeBackend)
	log.Fatal(http.ListenAndServe(addr, handler))
}

// splitPackageList zerlegt "caddy,tailscale" in die Paketnamen, leer gibt nil.
func splitPackageList(spec string) []string {
	if spec == "" {
		return nil
	}
	return strings.Split(spec, ",")
}

// splitFailSpec zerlegt "50:PIP_EXTERNALLY_MANAGED".
func splitFailSpec(spec string) (string, string) {
	id, code, found := strings.Cut(spec, ":")
	if !found || code == "" {
		return id, "UNIT_START_FAILED"
	}
	return id, code
}
