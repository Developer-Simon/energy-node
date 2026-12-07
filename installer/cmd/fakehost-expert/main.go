// Command fakehost-expert serves the web UI against the fake host, with the
// expert-mode hooks wired to the real builder: the Python of this PC, the
// builder venv from the two local wheels and the real builder CLI. It is a
// development tool for the expert-mode screens and is not part of the
// installer binary.
//
// Start it from the installer module:
//
//	cd installer && GOTOOLCHAIN=auto go run ./cmd/fakehost-expert \
//	  -expert-builder <builder wheel> -expert-layer <energy_node_common wheel>
//
// The wheels come from scripts/dev/fakehost-expert-wheels.sh.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"

	webui "github.com/Developer-Simon/energy-node-webui"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
	"github.com/Developer-Simon/energy-node-webui/hostapi/hostapitest"
	"github.com/Developer-Simon/energy-node-webui/hostapi/hostapitest/fixtures"
	"github.com/Developer-Simon/energy-node-webui/i18n"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
)

func main() {
	port := flag.Int("port", 8099, "Port auf 127.0.0.1")
	language := flag.String("lang", "de", "Sprache beim ersten Laden")
	builder := flag.String("expert-builder", "", "Wheel des Builders (ha_ports_builder), Pflicht")
	layer := flag.String("expert-layer", "", "Wheel von energy_node_common, Pflicht")
	cache := flag.String("expert-cache", "", "Cache der Probebauten, Standard: Benutzer-Cache unter energy-node-installer-fakehost")
	flag.Parse()

	if *builder == "" || *layer == "" {
		log.Fatal("-expert-builder und -expert-layer gehoeren zusammen und sind Pflicht")
	}
	cacheDir := *cache
	if cacheDir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			log.Fatal(err)
		}
		cacheDir = filepath.Join(base, "energy-node-installer-fakehost")
	}
	w, err := newWiring(*builder, *layer, cacheDir, expert.ExecRunner)
	if err != nil {
		log.Fatal(err)
	}

	catalogs, err := i18n.Load(webui.Catalogs())
	if err != nil {
		log.Fatal(err)
	}
	// Dieselben Vorlagen wie der Testwirt cmd/fakehost (Schritte, Auswahl,
	// Vorprüfung, Home-Assistant-Ports), nur die Expertenports kommen vom echten Builder.
	fake := hostapitest.NewFake()
	fake.ManifestView = fixtures.Manifest(false)
	fake.ManifestView.Arch = devArch
	fake.Description.BundleArch = devArch
	fake.PrecheckView = fixtures.Precheck()
	fake.SelectionView = &hostapi.SelectionView{Steps: fixtures.DefaultSelection(), HAPorts: []string{}, Source: "manifest-default"}
	fake.HAPortsView = fixtures.HAPorts("ha-ports-many")
	fake.ExpertPortsFunc = w.ExpertPorts
	fake.BuildExpertPortFunc = w.BuildExpertPort
	fake.HACSFunc = w.HACS
	fake.BuildHACSFunc = w.BuildHACS

	server, err := hostapi.New(hostapi.Options{Backend: fake, Catalogs: catalogs, Language: *language})
	if err != nil {
		log.Fatal(err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", *port)
	fmt.Printf("http://%s/  (Expertenmodus mit echtem Builder, Cache %s)\n", addr, cacheDir)
	log.Fatal(http.ListenAndServe(addr, server.Handler()))
}
