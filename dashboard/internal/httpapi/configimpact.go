package httpapi

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
)

// restartTargetDashboard ist der Dienstname des Dashboards selbst.
const restartTargetDashboard = "dashboard"

// configImpactFallbackAll listet alle Dienste, falls das neue Dokument nicht
// lesbar ist. Sonst gehoeren zu ALL das Dashboard und jeder Schluessel unter
// services des neuen Dokuments.
var configImpactFallbackAll = []string{"apsystems", "automation", "battery_soc", "dashboard", "shelly", "trucki", "tuya"}

// configImpact beschreibt, was nach dem Speichern einer config.json passieren
// muss. Restart und Reload sind sortiert und ohne Duplikate. Live heisst, dass
// das Dashboard die Werte selbst uebernehmen muss (Takt, Diagnosefaktor oder
// Log-Level).
type configImpact struct {
	Restart []string
	Reload  []string
	Live    bool
}

// configChanges bestimmt aus altem und neuem Dokument die Neustart- und
// Reload-Ziele. Fehlt ein gueltiges altes Dokument oder ist das neue kaputt,
// gilt alles als geaendert.
func configChanges(previous, next []byte) configImpact {
	nextDoc, nextOK := parseConfigImpactDocument(next)
	if !nextOK {
		collector := newConfigImpactCollector(configImpactFallbackAll)
		collector.restartAll()
		collector.live = true
		return collector.finish(nil)
	}

	previousDoc, previousOK := parseConfigImpactDocument(previous)
	collector := newConfigImpactCollector(configImpactAllNames(nextDoc))
	if !previousOK {
		collector.restartAll()
		collector.live = true
		return collector.finish(nextDoc)
	}

	diffConfigImpact(collector, previousDoc, nextDoc)
	return collector.finish(nextDoc)
}

// configImpactAllNames liefert ALL für ein lesbares Dokument: das Dashboard
// und jeder Schlüssel unter services.
func configImpactAllNames(document map[string]any) []string {
	names := []string{restartTargetDashboard}
	for name := range serviceSections(document) {
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// parseConfigImpactDocument liefert das Dokument als Map. Leere Eingaben,
// kaputtes JSON und JSON ohne Objekt gelten als ungueltig.
func parseConfigImpactDocument(raw []byte) (map[string]any, bool) {
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil || document == nil {
		return nil, false
	}
	return document, true
}

// configImpactCollector sammelt die Ziele, bevor Ausnahmen abgezogen werden.
type configImpactCollector struct {
	all     []string
	restart map[string]bool
	reload  map[string]bool
	live    bool
}

func newConfigImpactCollector(all []string) *configImpactCollector {
	return &configImpactCollector{all: all, restart: map[string]bool{}, reload: map[string]bool{}}
}

func (c *configImpactCollector) restartDashboard() {
	c.restart[restartTargetDashboard] = true
}

func (c *configImpactCollector) restartAll() {
	for _, name := range c.all {
		c.restart[name] = true
	}
}

// finish entfernt deaktivierte Dienste (installed_services auf false) und
// sortiert die Listen. Ein Dienst mit Neustart bekommt zusätzlich config/reload,
// wenn er auch nachgeladen werden muss.
func (c *configImpactCollector) finish(document map[string]any) configImpact {
	disabled := disabledConfigServices(document)
	restart := configImpactNames(c.restart, disabled)
	reload := configImpactNames(c.reload, disabled)
	return configImpact{Restart: restart, Reload: reload, Live: c.live}
}

// disabledConfigServices liefert die Dienste, die unter installed_services
// auf false stehen.
func disabledConfigServices(document map[string]any) map[string]bool {
	disabled := map[string]bool{}
	installed, _ := document["installed_services"].(map[string]any)
	for name, value := range installed {
		if enabled, ok := value.(bool); ok && !enabled {
			disabled[name] = true
		}
	}
	return disabled
}

// configImpactNames sortiert die Namen aus set und entfernt die deaktivierten.
func configImpactNames(set map[string]bool, disabled map[string]bool) []string {
	var names []string
	for name := range set {
		if !disabled[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// diffConfigImpact vergleicht die oberste Ebene der beiden Dokumente.
func diffConfigImpact(c *configImpactCollector, previous, next map[string]any) {
	for _, key := range configImpactKeys(previous, next) {
		before, after := previous[key], next[key]
		if reflect.DeepEqual(before, after) {
			continue
		}
		switch key {
		case "schema_version", "services_version_file":
			// Hat keine Wirkung auf laufende Dienste.
		case "installed_services":
			c.restartDashboard()
		case "mqtt", "paths":
			c.restartAll()
		case "logging":
			diffLoggingImpact(c, before, after, previous, next)
		case "services":
			diffServicesImpact(c, before, after)
		case "dashboard":
			diffDashboardImpact(c, before, after)
		default:
			// Unbekannte oberste Schluessel starten das Dashboard neu.
			c.restartDashboard()
		}
	}
}

// diffLoggingImpact behandelt logging.level: Dienste mit Praefix ha_ starten
// neu, alle anderen laden neu. Andere Felder unter logging starten das
// Dashboard neu.
func diffLoggingImpact(c *configImpactCollector, before, after any, previous, next map[string]any) {
	beforeLogging, _ := before.(map[string]any)
	afterLogging, _ := after.(map[string]any)
	for _, field := range configImpactKeys(beforeLogging, afterLogging) {
		if reflect.DeepEqual(beforeLogging[field], afterLogging[field]) {
			continue
		}
		if field != "level" {
			c.restartDashboard()
			continue
		}
		c.live = true
		for _, name := range configImpactKeys(serviceSections(previous), serviceSections(next)) {
			if strings.HasPrefix(name, "ha_") {
				c.restart[name] = true
			} else {
				c.reload[name] = true
			}
		}
	}
}

// serviceSections liefert den Abschnitt services als Map, sonst leer.
func serviceSections(document map[string]any) map[string]any {
	services, _ := document["services"].(map[string]any)
	return services
}

// diffServicesImpact behandelt den Abschnitt services. Ein neuer oder
// entfernter Dienstabschnitt startet diesen Dienst neu. Takt und
// Diagnosefaktor laden nach und setzen Live, alle anderen Felder starten
// den Dienst neu.
func diffServicesImpact(c *configImpactCollector, before, after any) {
	beforeServices, _ := before.(map[string]any)
	afterServices, _ := after.(map[string]any)
	for _, name := range configImpactKeys(beforeServices, afterServices) {
		beforeSection, beforeOK := beforeServices[name]
		afterSection, afterOK := afterServices[name]
		if !beforeOK || !afterOK {
			c.restart[name] = true
			continue
		}
		if reflect.DeepEqual(beforeSection, afterSection) {
			continue
		}
		beforeFields, _ := beforeSection.(map[string]any)
		afterFields, _ := afterSection.(map[string]any)
		for _, field := range configImpactKeys(beforeFields, afterFields) {
			if reflect.DeepEqual(beforeFields[field], afterFields[field]) {
				continue
			}
			switch {
			case strings.HasPrefix(name, "ha_") && (field == "poll_interval_s" || field == "diagnostic_poll_multiplier"):
				c.restart[name] = true
				c.live = true
			case field == "poll_interval_s" || field == "diagnostic_poll_multiplier":
				c.reload[name] = true
				c.live = true
			case field == "service_id" || (name == "shelly" && (field == "webhook_enabled" || field == "webhook_port")):
				c.restart[name] = true
			default:
				c.reload[name] = true
			}
		}
	}
}

// diffDashboardImpact behandelt den Abschnitt dashboard. Die Takte und der
// Diagnosefaktor des Node setzen nur Live, Log-Level und Geraetekennung
// haben keine Wirkung, node_device_id betrifft alle Dienste, alle anderen
// Felder starten das Dashboard neu.
func diffDashboardImpact(c *configImpactCollector, before, after any) {
	beforeDashboard, _ := before.(map[string]any)
	afterDashboard, _ := after.(map[string]any)
	for _, field := range configImpactKeys(beforeDashboard, afterDashboard) {
		if reflect.DeepEqual(beforeDashboard[field], afterDashboard[field]) {
			continue
		}
		switch field {
		case "node_poll_interval_s", "node_diagnostic_poll_multiplier":
			c.live = true
		case "log_level", "device_identifier":
			// Ohne Wirkung auf laufende Dienste.
		case "node_device_id":
			c.restartAll()
		default:
			c.restartDashboard()
		}
	}
}

// configImpactKeys liefert die sortierte Vereinigung der Schluessel beider
// Maps.
func configImpactKeys[V any](a, b map[string]V) []string {
	var keys []string
	for key := range a {
		keys = append(keys, key)
	}
	for key := range b {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}
