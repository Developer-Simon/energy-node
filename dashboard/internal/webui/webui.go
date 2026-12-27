// Package webui holds the server-side html/template views. Phase 1 adds the
// first one: a plain overview page listing every device/entity found via
// MQTT Discovery, with live value/availability. Templates are embedded into
// the binary via go:embed - no separate codegen toolchain, no CDN
// dependency.
//
// HTMX handles live overview fragments and Alpine.js handles local panel state.
// Both assets are embedded locally so the dashboard has no CDN dependency.
package webui

import (
	"embed"
	"encoding/json"
	"errors"
	"hash/fnv"
	"html/template"
	"io/fs"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/auth"
	"github.com/Developer-Simon/energy-node-dashboard/internal/basepath"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/devicefilter"
	"github.com/Developer-Simon/energy-node-dashboard/internal/diagnostics"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/features"
	"github.com/Developer-Simon/energy-node-dashboard/internal/localize"
	"github.com/Developer-Simon/energy-node-dashboard/internal/numfmt"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

//go:embed templates/*.html catalogs/*.json static/js static/js-deps/*.js static/css/*.css static/img/*
var templateFS embed.FS

var staticFS, _ = fs.Sub(templateFS, "static")

// catalogFS is the root of the embedded message catalogs (de.json, en.json,
// later more). One JSON file per language; the file name is the language code.
var catalogFS, _ = fs.Sub(templateFS, "catalogs")

// translator serves every UI text. The catalogs are embedded, so a load
// failure is a build defect and stops the process at startup.
var translator = mustTranslator()

func mustTranslator() *localize.Translator {
	value, err := localize.New(catalogFS)
	if err != nil {
		panic("webui: " + err.Error())
	}
	return value
}

// templateSets parses a template set once per language, on first use, so a
// language nobody asks for costs no memory on the ARMv6 target.
type templateSets struct {
	build func(lang string) *template.Template
	mu    sync.Mutex
	sets  map[string]*template.Template
}

func newTemplateSets(build func(lang string) *template.Template) *templateSets {
	return &templateSets{build: build, sets: map[string]*template.Template{}}
}

func (s *templateSets) get(lang string) *template.Template {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set, ok := s.sets[lang]; ok {
		return set
	}
	set := s.build(lang)
	s.sets[lang] = set
	return set
}

// cardStyle baut den Inline-Stil einer Rasterzelle: die Typ-Mindesthoehe
// immer, die Zwangshoehe nur wenn gesetzt. Rueckgabetyp template.CSS, weil
// html/template Werte im style-Attribut sonst durch seinen CSS-Filter
// schickt - fuer Custom-Properties ist das Ergebnis unzuverlaessig. Der
// Inhalt stammt hier ausschliesslich aus dem Katalog und einer
// schema-validierten Ganzzahl, ist also nie nutzerkontrolliert.
func cardStyle(item settings.Item) template.CSS {
	// CardTypeForItem statt CardTypeFor: die kompakte Geraetekachel hat eine
	// eigene Mindesthoehe (siehe cardVariants in settings/cardcatalog.go).
	card := settings.CardTypeForItem(item)
	style := "--card-min-height: " + card.MinHeight + ";"
	if item.Height > 0 {
		style += " --card-height: " + forcedHeightRem(item.Height) + ";"
	}
	return template.CSS(style)
}

// forcedHeightRem rechnet Hoeheneinheiten in eine rem-Laenge um: 7rem pro
// Einheit plus .8rem Abstand zwischen den Einheiten, damit Editorhoehe und
// Uebersicht deckungsgleich bleiben.
func forcedHeightRem(units int) string {
	value := float64(units)*7 + float64(units-1)*0.8
	return strconv.FormatFloat(value, 'f', -1, 64) + "rem"
}

func cardFillsHeight(itemType string) bool {
	card, _ := settings.CardTypeFor(itemType)
	return card.FillsHeight
}

// stripDeviceName strips a leading device-name prefix from an entity name
// for display on the device tile, where the device name is already shown in
// the tile header and repeating it on every entity just wastes space. Falls
// back to the full name whenever it doesn't start with the device name,
// since not every MQTT bridge prefixes entity names with the device name.
func stripDeviceName(deviceName, entityName string) string {
	name := strings.TrimSpace(entityName)
	prefix := strings.TrimSpace(deviceName)
	if prefix == "" || !strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
		return name
	}
	if rest := strings.TrimSpace(name[len(prefix):]); rest != "" {
		return rest
	}
	return name
}

// StripDeviceName is the exported form of stripDeviceName for the HTTP API.
func StripDeviceName(deviceName, entityName string) string {
	return stripDeviceName(deviceName, entityName)
}

func buildOverviewTemplate(lang string) *template.Template {
	funcs := template.FuncMap{
		"iconFor":            iconFor,
		"deviceIcon":         deviceIcon,
		"deviceIconMarkup":   deviceIconMarkup,
		"deviceIconSymbol":   deviceIconSymbol,
		"add":                func(a, b int) int { return a + b },
		"energySnapshotJSON": energySnapshotJSON,
		"defaultHiddenCount": defaultHiddenCount,
		"deviceAvailability": deviceAvailability,
		"commandableCount":   commandableCount,
		"localTimestamp":     localTimestamp,
		"localDisplay":       localDisplay,
		"priorityEntities":   priorityEntities,
		"compactCardAuto":    compactCardAuto,
		"compactCardForItem": compactCardForItem,
		"rowIDs":             rowIDs,
		"deviceTileForItem":  deviceTileForItem,
		"deviceTileStatus":   deviceTileStatus,
		"deviceStructure":    DeviceStructureFingerprint,
		"entityGroupForItem": entityGroupForItem,
		"cardStyle":          cardStyle,
		"cardFillsHeight":    cardFillsHeight,
		"stripDeviceName":    stripDeviceName,
		"historyViewCard":    historyViewCard,
		"activePage":         activeLayoutPage,
		"layoutItem":         layoutItem,
		"dict":               templateDict,
	}
	funcs["formatValue"] = func(raw, unit string) string { return numberStyle(lang).Value(raw, unit) }
	funcs["formatEntityValue"] = func(raw, unit string, precision *int) string {
		if precision == nil {
			return numberStyle(lang).Value(raw, unit)
		}
		return numberStyle(lang).ValuePrecision(raw, unit, *precision)
	}
	funcs["formatNumber"] = func(value float64, decimals int) string { return numberStyle(lang).Number(value, decimals) }
	for name, fn := range translator.FuncMap(lang) {
		funcs[name] = fn
	}
	return template.Must(template.New("base.html").Funcs(funcs).ParseFS(templateFS, "templates/base.html", "templates/lang-pill.html", "templates/overview.html", "templates/devices.html", "templates/device-tile.html", "templates/config.html", "templates/revisions.html", "templates/energy.html", "templates/layout-editor.html", "templates/devicemap.html", "templates/settings.html", "templates/settings-subpages.html", "templates/save-bar.html", "templates/automations.html", "templates/automations-rule.html", "templates/automations-rows.html", "templates/automations-scenario.html", "templates/automations-assistant.html", "templates/automations-finding.html", "templates/tiny-tuya.html", "templates/mqtt.html", "templates/homeassistant.html", "templates/tailscale.html", "templates/versions.html", "templates/users.html", "templates/settings-stepper.html", "templates/checklist.html", "templates/highlight-details.html", "templates/diagnostics.html", "templates/network.html", "templates/stats.html", "templates/efficiency.html", "templates/monitoring.html", "templates/ha-select.html"))
}

var overviewSets = newTemplateSets(buildOverviewTemplate)

// templateDict builds a map from key and value pairs, so a shared template
// such as device-icon-picker can take several named arguments.
func templateDict(pairs ...any) (map[string]any, error) {
	if len(pairs)%2 != 0 {
		return nil, errors.New("dict needs key and value pairs")
	}
	values := make(map[string]any, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		key, ok := pairs[i].(string)
		if !ok {
			return nil, errors.New("dict keys must be strings")
		}
		values[key] = pairs[i+1]
	}
	return values, nil
}

// overviewTmpl is the default-language set. Handlers pick the set for the
// request's language via overviewSets; tests that render single partials
// use this one.
var overviewTmpl = overviewSets.get(localize.DefaultLanguage)

// numberSettings mirrors the operator's number format. The template sets
// are parsed once per language, so formatValue/formatNumber cannot capture
// a per-request value. The Overview handler stores the current setting here
// before every render instead. The setting is global for the node, so
// concurrent requests store the same value.
type numberSettings struct{ format, grouping string }

var currentNumberSettings atomic.Pointer[numberSettings]

func setNumberSettings(value settings.Settings) {
	currentNumberSettings.Store(&numberSettings{format: value.NumberFormat, grouping: value.NumberGrouping})
}

func numberStyle(lang string) numfmt.Style {
	format, grouping := numfmt.FormatAuto, numfmt.GroupingMatch
	if current := currentNumberSettings.Load(); current != nil {
		format, grouping = current.format, current.grouping
	}
	return numfmt.Resolve(format, grouping, translator.T(lang, "meta.number.decimal"), translator.T(lang, "meta.number.group"))
}

// flatpickrLocaleScript names the embedded flatpickr locale for lang, or ""
// when there is none. flatpickr's built-in default is English, so English
// needs no file.
func flatpickrLocaleScript(lang string) string {
	name := "flatpickr-l10n-" + lang + ".js"
	if _, err := fs.Stat(staticFS, "js-deps/"+name); err != nil {
		return ""
	}
	return name
}

// diagnosticTextPattern and configTextPattern mirror the fallback heuristics
// in dashboard.js's entityCategory() for entities whose discovery payload
// didn't set entity_category - the two implementations must be kept in sync.
var diagnosticTextPattern = regexp.MustCompile(`(?i)diagnos|diagnostic|error|fault|rssi|signal|uptime|firmware|update|version|status`)
var configTextPattern = regexp.MustCompile(`(?i)config|configuration|setting|einstellung|option|mode|modus`)

// classifyEntityCategory buckets an entity into the same four categories the
// device-detail modal uses (dashboard.js:entityCategory()), so per-tile
// category filtering in the Layout editor can agree with the modal.
func classifyEntityCategory(e registry.EntityView) string {
	switch strings.ToLower(e.EntityCategory) {
	case "diagnostic":
		return "diagnostics"
	case "config":
		return "configuration"
	}
	component := strings.ToLower(e.Component)
	if e.Commandable || component == "button" || component == "number" || component == "select" || component == "text" {
		return "controls"
	}
	text := strings.ToLower(e.Name + " " + e.ObjectID + " " + e.DeviceClass)
	if e.DefaultHidden || diagnosticTextPattern.MatchString(text) {
		return "diagnostics"
	}
	if configTextPattern.MatchString(text) {
		return "configuration"
	}
	return "measurements"
}

// deviceAvailability rolls a device's per-entity availability up into one
// state, mirroring dashboard.js's deviceAvailability getter: offline only
// when availability is known everywhere it is reported and nothing is
// currently available; unknown when no entity reports availability at all.
func deviceAvailability(entities []registry.EntityView) string {
	known := false
	for _, e := range entities {
		if !e.HasAvailability {
			continue
		}
		known = true
		if e.Available {
			return "online"
		}
	}
	if !known {
		return "unknown"
	}
	return "offline"
}

// DeviceTileStatus is the header status dot on a device tile: a class for the
// colour, the modifier class for the accent side rail (empty when the rail
// keeps its default --accent colour) and the number of offline entities. The
// caption comes from the catalog (tile.status.*), in the template and in
// device-structure.js alike.
type DeviceTileStatus struct {
	Class   string `json:"class"`
	Rail    string `json:"rail"`
	Offline int    `json:"offline"`
}

// deviceTileStatus rolls a device's entities into one health verdict for the
// tile header (Spec 2026-08-23 Abschnitt 3.2) and the accent side rail. An
// entity that reports unavailable outranks everything; a replayed (stale)
// value is next; a device that reports availability everywhere and is fully up
// is "ok"; a device that reports no availability at all stays neutral.
func deviceTileStatus(entities []registry.EntityView) DeviceTileStatus {
	offline := 0
	stale := false
	known := false
	for _, e := range entities {
		if e.Stale {
			stale = true
		}
		if !e.HasAvailability {
			continue
		}
		known = true
		if !e.Available {
			offline++
		}
	}
	switch {
	case offline > 0:
		return DeviceTileStatus{Class: "bad", Rail: "is-offline", Offline: offline}
	case stale:
		return DeviceTileStatus{Class: "warn", Rail: "is-degraded"}
	case known:
		return DeviceTileStatus{Class: "ok"}
	default:
		// No availability channel anywhere is the common healthy case for
		// devices whose entities just publish values - keep the theme accent
		// on the rail, only the (small, informative) header dot goes neutral.
		return DeviceTileStatus{Class: "unknown"}
	}
}

// DeviceStructureFingerprint verdichtet, was eine Geraetekachel strukturell
// zeigt: Entitaeten (registry.StructureFingerprint dieses einen Geraets) und
// den Kopf aus Name, Modell und Icon. Ein Messwert aendert ihn nicht. Ein
// Geraet ohne ID (im Layout, aber nicht in der Registry) hat "", damit
// Kachel und SSE-Thema sich einig sind und nichts nachgeladen wird.
func DeviceStructureFingerprint(dev registry.DeviceView) string {
	if dev.ID == "" {
		return ""
	}
	sum := fnv.New64a()
	for _, field := range []string{registry.StructureFingerprint([]registry.DeviceView{dev}), dev.Name, dev.Model, dev.IconName} {
		sum.Write([]byte(field))
		sum.Write([]byte{0})
	}
	return strconv.FormatUint(sum.Sum64(), 16)
}

// DeviceLive ist der Eintrag eines Geraets im SSE-Thema devices. Der Server
// rechnet alles, device-structure.js patcht nur.
type DeviceLive struct {
	Structure    string           `json:"structure"`
	Availability string           `json:"availability"`
	Status       DeviceTileStatus `json:"status"`
}

func NewDeviceLive(dev registry.DeviceView) DeviceLive {
	return DeviceLive{
		Structure:    DeviceStructureFingerprint(dev),
		Availability: deviceAvailability(dev.Entities),
		Status:       deviceTileStatus(dev.Entities),
	}
}

// CompactRow ist eine Zeile der automatischen Kompaktkarte, wie sie
// compact-card rendert: Label ohne Geraetenamen, Einheit und device_class
// fuer die Formatierung. Den Wert setzt compact-card-values.js.
type CompactRow struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Unit        string `json:"unit"`
	DeviceClass string `json:"device_class"`
}

// CompactRows ist die Zeilenauswahl der automatischen Kompaktkarte
// (priorityEntities, mit Favoriten). Nie nil: eine leere Auswahl soll als []
// im JSON stehen.
func CompactRows(dev registry.DeviceView) []CompactRow {
	picked := priorityEntities(dev)
	rows := make([]CompactRow, 0, len(picked))
	for _, entity := range picked {
		rows = append(rows, CompactRow{
			ID:          entity.UniqueID,
			Label:       stripDeviceName(dev.Name, entity.Name),
			Unit:        entity.UnitOfMeasurement,
			DeviceClass: entity.DeviceClass,
		})
	}
	return rows
}

// CardRefs lists the entity IDs of the automatic compact card rows, in row
// order (priorityEntities, favourites first). Never nil, so the JSON value
// is an empty list rather than null.
func CardRefs(dev registry.DeviceView) []string {
	picked := priorityEntities(dev)
	refs := make([]string, 0, len(picked))
	for _, entity := range picked {
		refs = append(refs, entity.UniqueID)
	}
	return refs
}

// maxCompactRows ist die Zeilenzahl, die auf eine Kompakt-Karte passt -
// dieselbe Obergrenze, die das Layout-Item fuer seine entity_refs kennt.
const maxCompactRows = 3

// ApplyDevicePrefs copies the stored per-device display preferences onto a
// snapshot. Call it right after reg.Snapshot() and before anything reads the
// devices: the compact card's row selection derives from FavoriteRefs, so a
// snapshot that skipped this step would render a card the devices topic does
// not describe - and the live patcher would write values into the wrong rows.
//
// It also stamps SuggestedIcon on every device, with or without a record, so
// the modal's picker knows which icon an empty choice stands for.
func ApplyDevicePrefs(devices []registry.DeviceView, prefs map[string]settings.DevicePrefsEntry) {
	for i := range devices {
		devices[i].SuggestedIcon = suggestedDeviceIcon(devices[i])
		entry, ok := prefs[devices[i].ID]
		if !ok {
			continue
		}
		devices[i].IconName = entry.Icon
		devices[i].FavoriteRefs = append([]string(nil), entry.FavoriteRefs...)
		devices[i].PinFavorites = entry.PinFavorites
	}
}

// resolveEntityRefs turns unique IDs into entities, in the order they were
// picked, capped at maxCompactRows. A ref without a match (entity renamed or
// gone) is skipped silently - the same failure mode as an orphaned
// entity_value ref in the overview layout. Unlike the automatic selection
// this does not require HasValue: an explicitly picked entity stays visible
// while it waits for its first message.
func resolveEntityRefs(dev registry.DeviceView, refs []string) []registry.EntityView {
	byID := make(map[string]registry.EntityView, len(dev.Entities))
	for _, entity := range dev.Entities {
		byID[entity.UniqueID] = entity
	}
	rows := make([]registry.EntityView, 0, len(refs))
	for _, ref := range refs {
		if entity, ok := byID[ref]; ok {
			rows = append(rows, entity)
		}
		if len(rows) == maxCompactRows {
			break
		}
	}
	return rows
}

// priorityEntities picks up to three entities to surface on a compact device
// card. Favourites come first, in the order they were picked; a favourite
// without a match takes no row. The free rows are filled by the automatic
// selection: measurement entities that currently carry a value first
// (registry order), then any other non-hidden entity that carries a value, so
// a device whose only live entities are controls still shows something. An
// entity already picked is skipped. Values only - the template never renders
// an input for these.
func priorityEntities(dev registry.DeviceView) []registry.EntityView {
	const limit = 3
	picked := make([]registry.EntityView, 0, limit)
	seen := make(map[string]bool)
	for _, e := range resolveEntityRefs(dev, dev.FavoriteRefs) {
		if seen[e.UniqueID] {
			continue
		}
		seen[e.UniqueID] = true
		picked = append(picked, e)
	}
	take := func(pred func(registry.EntityView) bool) {
		for _, e := range dev.Entities {
			if len(picked) == limit {
				return
			}
			if seen[e.UniqueID] || e.DefaultHidden || !e.HasValue || !pred(e) {
				continue
			}
			seen[e.UniqueID] = true
			picked = append(picked, e)
		}
	}
	take(func(e registry.EntityView) bool { return classifyEntityCategory(e) == "measurements" })
	take(func(registry.EntityView) bool { return true })
	return picked
}

// compactCardView ist die Render-Form der Kompakt-Karte: das Geraet plus die
// bis zu drei Zeilen, die sie zeigt. Vor 2026-09 waehlte das Template die
// Zeilen selbst (priorityEntities); jetzt entscheidet der Aufrufer, ob die
// Automatik greift (Geraete-Tab, compactCardAuto) oder eine feste Auswahl aus
// dem Layout (Uebersichtskachel, compactCardForItem).
type compactCardView struct {
	Device registry.DeviceView
	Rows   []registry.EntityView
	// Auto: die Zeilen kommen aus priorityEntities, das SSE-Thema devices liefert sie mit
	Auto bool
}

// compactCardAuto ist der unveraenderte Weg: die Zeilen kommen aus
// priorityEntities. Das nutzt der Geraete-Tab (devices-compact).
func compactCardAuto(dev registry.DeviceView) compactCardView {
	return compactCardView{Device: dev, Rows: priorityEntities(dev), Auto: true}
}

// rowIDs ist die Zeilenauswahl einer Kompaktkarte als data-rows. Der Browser
// vergleicht sie mit den rows aus dem SSE-Thema devices.
func rowIDs(rows []registry.EntityView) string {
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.UniqueID
	}
	return strings.Join(ids, ",")
}

// compactCardForItem beruecksichtigt die feste Zeilenauswahl eines
// Layout-Items. Ist item.EntityRefs gesetzt, sind das genau die Zeilen - in
// der gewaehlten Reihenfolge, ein Ref ohne Treffer faellt still weg (wie ein
// verwaister entity_value-Ref). Leer heisst: zurueck zur Automatik.
func compactCardForItem(dev registry.DeviceView, item settings.Item) compactCardView {
	if len(item.EntityRefs) == 0 {
		return compactCardAuto(dev)
	}
	return compactCardView{Device: dev, Rows: resolveEntityRefs(dev, item.EntityRefs), Auto: false}
}

// deviceTileForItem returns dev unchanged when visibleCategories is empty
// (the layout item has no per-tile override, so the tile follows the global
// HiddenOnTile computation like the Devices panel). Otherwise it returns a
// copy of dev whose entities are restricted to the given categories,
// overriding the global per-category tile settings for this one tile.
func deviceTileForItem(dev registry.DeviceView, visibleCategories []string) registry.DeviceView {
	if len(visibleCategories) == 0 {
		return dev
	}
	allowed := make(map[string]bool, len(visibleCategories))
	for _, category := range visibleCategories {
		allowed[category] = true
	}
	filtered := dev
	filtered.Entities = append([]registry.EntityView(nil), dev.Entities...)
	for i := range filtered.Entities {
		entity := &filtered.Entities[i]
		entity.HiddenOnTile = entity.DefaultHidden || !allowed[classifyEntityCategory(*entity)]
	}
	return filtered
}

func buildLoginTemplate(lang string) *template.Template {
	return template.Must(template.New("login.html").Funcs(translator.FuncMap(lang)).ParseFS(templateFS, "templates/login.html", "templates/lang-pill.html"))
}

var loginSets = newTemplateSets(buildLoginTemplate)

// entityGroupView is the render-ready shape of an "entity_group" item: the
// user-chosen title plus the resolved entities, in the order they were
// picked. A ref without a match (deleted/renamed entity) is skipped
// silently - the same failure mode as a single "entity_value" item's missing Ref,
// which the "with index" lookup in overview.html already treats as absent.
type entityGroupView struct {
	Title    string
	Entities []registry.EntityView
}

func entityGroupForItem(item settings.Item, entities map[string]registry.EntityView) entityGroupView {
	view := entityGroupView{Title: item.Title, Entities: make([]registry.EntityView, 0, len(item.EntityRefs))}
	for _, ref := range item.EntityRefs {
		if entity, ok := entities[ref]; ok {
			view.Entities = append(view.Entities, entity)
		}
	}
	return view
}

func defaultHiddenCount(entities []registry.EntityView) int {
	count := 0
	for _, entity := range entities {
		if entity.DefaultHidden {
			count++
		}
	}
	return count
}

func commandableCount(entities []registry.EntityView) int {
	count := 0
	for _, entity := range entities {
		if entity.Commandable {
			count++
		}
	}
	return count
}

func localTimestamp(value time.Time) string {
	return value.Format("2006-01-02T15:04:05.999999999Z07:00")
}

func localDisplay(value time.Time) string {
	return value.Format("2006-01-02 15:04:05")
}

// energySnapshotJSON embeds an energy.Snapshot as the payload of a
// <script type="application/json"> element so energy-flow.js can draw its
// first frame without a round-trip to /api/v1/energy. "</" is escaped to
// "<\/" because <script> is an HTML raw-text element - the parser ends the
// element at the first literal "</script", even inside a JSON string, and
// entity/source strings ultimately originate from MQTT discovery payloads.
func energySnapshotJSON(snapshot energy.Snapshot) template.JS {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return template.JS("{}")
	}
	return template.JS(strings.ReplaceAll(string(data), "</", "<\\/"))
}

func defaultLayout(devices []registry.DeviceView) settings.Layout {
	items := []settings.Item{
		{ID: "energy-flow", Type: "energy_flow", Span: "full", Visible: true},
		{ID: "diagnostics", Type: "diagnostics", Span: "full", Visible: true},
	}
	for _, device := range devices {
		items = append(items, settings.Item{ID: "device:" + device.ID, Type: "device", Ref: device.ID, Span: "1", Visible: true})
	}
	return settings.Layout{
		Version: 2,
		Pages: []settings.Page{{
			ID:    "overview",
			Name:  "",
			Order: 0,
			Groups: []settings.Group{{
				ID:    "dashboard",
				Name:  "Dashboard",
				Items: items,
			}},
		}},
	}
}

// energyCardScripts ordnet jedem nachladbaren Kartentyp seine Skripte zu,
// in Ladereihenfolge. energy_flow fehlt: energy-flow.js laedt immer.
// history_view braucht ApexCharts und das gemeinsame Diagramm-Modul vor dem
// eigenen Controller. energy_stats laedt ApexCharts fuer das optionale
// Balkendiagramm immer mit. energy-model.js steht nicht in der Liste,
// base.html laedt es fuer jede Karte dieser Gruppe ohnehin mit. Die URLs
// muessen buchstabengleich mit data-panel-script des Verlaufs-Panels sein,
// sonst laedt das Panel sie ein zweites Mal (loadSingleAsset, dashboard.js).
// device_map laedt Cytoscape und den Graphen-Stapel des Energie-Panels mit.
// devicemap-viewport.js und devicemap-card.js fehlen dort, sie tragen ?v=1.
var energyCardScripts = map[string][]string{
	"energy_band":    {"/static/js/energy/energy-band.js?v=2"},
	"energy_ring":    {"/static/js/energy/energy-ring.js?v=2"},
	"energy_board":   {"/static/js/energy/energy-board.js?v=3"},
	"energy_day":     {"/static/js/energy/energy-day.js?v=3"},
	"energy_schema":  {"/static/js/energy/energy-schema.js?v=2"},
	"energy_status":  {"/static/js/energy/energy-status.js?v=2"},
	"energy_stats":   {"/static/js-deps/apexcharts.min.js", "/static/js/energy/energy-stats-model.js?v=5", "/static/js/energy/energy-stats-card.js?v=5"},
	"battery_status": {"/static/js/energy/battery-status.js?v=2"},
	"history_view":   {"/static/js-deps/apexcharts.min.js", "/static/js/history/history-chart.js?v=5", "/static/js/history/history-view-card.js?v=2"},
	"device_map": {
		"/static/js-deps/cytoscape.min.js",
		"/static/js/devicemap/devicemap-model.js?v=16",
		"/static/js/devicemap/devicemap-subdevices.js?v=1",
		"/static/js/energy/energy-chains.js?v=2",
		"/static/js/devicemap/devicemap-graph.js?v=12",
		"/static/js/devicemap/devicemap-wiring.js?v=3",
		"/static/js/devicemap/devicemap-dataflow.js?v=5",
		"/static/js/devicemap/devicemap-node-svg.js?v=7",
		"/static/js/devicemap/devicemap-labels.js?v=6",
		"/static/js/devicemap/devicemap-switch.js?v=2",
		"/static/js/devicemap/devicemap-live.js?v=1",
		"/static/js/devicemap/devicemap-viewport.js?v=1",
		"/static/js/devicemap/devicemap-card.js?v=1",
	},
}

// requiredEnergyCardScripts liefert die Skripte aller sichtbaren Karten
// dieser Gruppe, in Layout-Reihenfolge und ohne Doppelte. Frueher sortiert -
// seit history_view eine Liste mit Abhaengigkeiten mitbringt, waere eine
// Sortierung falsch (history-chart.js vor apexcharts.min.js). basePath
// prefixes the returned <script src> values; it is "" for direct access.
func requiredEnergyCardScripts(layout settings.Layout, basePath string) []string {
	seen := map[string]bool{}
	var scripts []string
	for _, page := range layout.Pages {
		for _, group := range page.Groups {
			for _, item := range group.Items {
				if !item.Visible {
					continue
				}
				for _, script := range energyCardScripts[item.Type] {
					if seen[script] {
						continue
					}
					seen[script] = true
					scripts = append(scripts, basepath.Join(basePath, script))
				}
			}
		}
	}
	return scripts
}

func devicesByID(devices []registry.DeviceView) map[string]registry.DeviceView {
	result := make(map[string]registry.DeviceView, len(devices))
	for _, device := range devices {
		result[device.ID] = device
	}
	return result
}

func entitiesByID(devices []registry.DeviceView) map[string]registry.EntityView {
	result := map[string]registry.EntityView{}
	for _, device := range devices {
		for _, entity := range device.Entities {
			result[entity.UniqueID] = entity
		}
	}
	return result
}

// Overview renders the Phase 1 server-side overview page.
func Overview(reg *registry.Registry, configs *config.Manager, store *settings.Store) http.HandlerFunc {
	return OverviewWithDeviceFilter(reg, configs, store, nil)
}

// activeLayoutPage liefert die Seite, die die Uebersicht rendert. Ohne
// Treffer die erste Seite, damit eine unbekannte Seiten-ID (alte
// Lesezeichen, geloeschte Seite) nicht zu einer leeren Uebersicht fuehrt.
func activeLayoutPage(layout settings.Layout, id string) *settings.Page {
	if id != "" {
		for i := range layout.Pages {
			if layout.Pages[i].ID == id {
				return &layout.Pages[i]
			}
		}
		// Fallback fuer alte Lesezeichen mit dem Seitennamen statt der ID.
		for i := range layout.Pages {
			if layout.Pages[i].Name == id {
				return &layout.Pages[i]
			}
		}
	}
	if len(layout.Pages) > 0 {
		return &layout.Pages[0]
	}
	return nil
}

// findLayoutItem sucht ein sichtbares Item auf der Seite, die die Uebersicht
// fuer pageID rendern wuerde.
func findLayoutItem(layout settings.Layout, pageID, itemID string) (settings.Item, bool) {
	page := activeLayoutPage(layout, pageID)
	if page == nil || itemID == "" {
		return settings.Item{}, false
	}
	for _, group := range page.Groups {
		for _, item := range group.Items {
			if item.ID == itemID && item.Visible && item.Type != "energy_summary" {
				return item, true
			}
		}
	}
	return settings.Item{}, false
}

// layoutItemView traegt ein Rasterfeld samt der Daten der ganzen Seite in
// das Template "layout-item". Raster und Einzelfragment rendern damit
// dasselbe Markup.
type layoutItemView struct {
	Root any
	Item settings.Item
}

func layoutItem(root any, item settings.Item) layoutItemView {
	return layoutItemView{Root: root, Item: item}
}

// panelViewRole nennt je Template die Ansicht, die sein Abruf braucht. Fehlt
// sie, antwortet der Handler mit 403, bevor irgendwelche Daten geladen werden.
// settings und base fehlen: sie sind immer erlaubt (base filtert selbst).
var panelViewRole = map[string]string{
	"devices":              auth.RoleViewDevices,
	"history":              auth.RoleViewHistory,
	"stats":                auth.RoleViewStats,
	"efficiency":           auth.RoleViewEfficiency,
	"monitoring":           auth.RoleViewMonitoring,
	"diagnostics":          auth.RoleViewDiagnostics,
	"config":               auth.RoleViewConfig,
	"energy":               auth.RoleViewEnergy,
	"devicemap":            auth.RoleViewDeviceMap,
	"automations":          auth.RoleViewAutomations,
	"layout-editor":        auth.RoleViewOverview,
	"overview-live":        auth.RoleViewOverview,
	"layout-item-fragment": auth.RoleViewOverview,
	"devices-live":         auth.RoleViewDevices,
	"device-card-fragment": auth.RoleViewDevices,
}

// initialPanel waehlt den Reiter, der beim Laden aktiv ist: Uebersicht, wenn
// erlaubt, sonst der erste erlaubte Reiter in fester Reihenfolge, zuletzt die
// Einstellungen. config, energy und devicemap gibt es nur mit Manager,
// automations nur mit installiertem Dienst, efficiency nur mit Messketten.
func initialPanel(can map[string]bool, manager, automationsInstalled, hasChains, deviceServices bool) string {
	if can[auth.RoleViewOverview] {
		return "overview-panel"
	}
	candidates := []struct {
		panel, role string
		available   bool
	}{
		{"devices-panel", auth.RoleViewDevices, true},
		{"history-panel", auth.RoleViewHistory, true},
		{"stats-panel", auth.RoleViewStats, true},
		{"efficiency-panel", auth.RoleViewEfficiency, manager && hasChains},
		{"config-panel", auth.RoleViewConfig, manager && deviceServices},
		{"energy-panel", auth.RoleViewEnergy, manager},
		{"devicemap-panel", auth.RoleViewDeviceMap, manager},
		{"monitoring-panel", auth.RoleViewMonitoring, true},
		{"diagnostics-panel", auth.RoleViewDiagnostics, manager},
		{"automations-panel", auth.RoleViewAutomations, automationsInstalled},
	}
	for _, candidate := range candidates {
		if candidate.available && can[candidate.role] {
			return candidate.panel
		}
	}
	return "settings-panel"
}

// templateNameForRequest maps the fragment/panel query parameters to the
// template definition that serves them (see overviewTmpl's ParseFS call for
// the full set). Returning ok=false means "unknown panel", a 404.
func templateNameForRequest(r *http.Request) (name string, ok bool) {
	switch r.URL.Query().Get("fragment") {
	case "overview-live":
		return "overview-live", true
	case "devices-live":
		return "devices-live", true
	case "layout-item":
		return "layout-item-fragment", true
	case "device-card":
		return "device-card-fragment", true
	case "panel":
		switch panel := r.URL.Query().Get("panel"); panel {
		case "devices", "history", "stats", "efficiency", "monitoring", "diagnostics", "config", "energy", "devicemap", "settings", "automations", "layout-editor":
			return panel, true
		default:
			return "", false
		}
	case "settings-page":
		page := r.URL.Query().Get("page")
		if !settingsSubpagePages[page] {
			return "", false
		}
		return "settings-sub-" + page, true
	default:
		return "base", true
	}
}

// settingsSubpagePages nennt die Unterseiten der Einstellungen, die als eigene
// Fragmente (fragment=settings-page&page=...) geladen werden.
var settingsSubpagePages = map[string]bool{
	"mqtt": true, "tailscale": true, "tiny-tuya": true, "versions": true,
	"users": true, "checklist": true, "backup": true, "system": true,
	"storage": true, "network": true, "performance": true, "homeassistant": true,
}

// settingsSubpageAllowed sagt, ob eine Unterseite der Einstellungen für diesen
// Abruf existiert. Die Funktion muss in der Feature-Liste stehen, Benutzer braucht ein
// Konto mit Benutzerverwaltung oder ein eigenes, Sicherung ein Export- oder
// Importrecht, Leistung das Recht view_diagnostics. Alle übrigen Seiten sind
// immer erlaubt.
func settingsSubpageAllowed(page string, has map[string]bool, can map[string]bool, backupSee map[string]bool, canManageUsers, hasUser, hasOwnAccount bool) bool {
	switch page {
	case "mqtt":
		return has["mqtt_page"]
	case "homeassistant":
		return has["companion"] || has["ha_login"]
	case "tailscale":
		return has["tailscale"]
	case "tiny-tuya":
		return has["tinytuya"]
	case "users":
		return has["local_users"] && (canManageUsers || hasUser)
	case "backup":
		return backupSee[auth.RoleBackupExport] || backupSee[auth.RoleBackupImport]
	case "storage":
		return has["storage"] && can[auth.RoleStorageManage]
	case "network":
		return has["network"] && can[auth.RoleNetwork]
	case "performance":
		return can[auth.RoleViewDiagnostics]
	}
	return true
}

// featureNames returns the names of the features that are true, sorted, joined
// by commas. The body's data-features attribute carries it to features.js.
func featureNames(has map[string]bool) string {
	names := make([]string, 0, len(has))
	for name, on := range has {
		if on {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func OverviewWithDeviceFilter(reg *registry.Registry, configs *config.Manager, store *settings.Store, ignored *devicefilter.Store) http.HandlerFunc {
	return OverviewWithDeviceFilterAndEngine(reg, configs, store, ignored, diagnostics.NewEngine(reg, store), nil)
}

// OverviewWithDeviceFilterAndEngine is OverviewWithDeviceFilter with an
// explicit diagnostics engine and the feature list of the node (has, keyed by
// features.Feature names). nil means features.Default(): the Pi form with
// everything installed, so callers that don't care can keep passing nil.
func OverviewWithDeviceFilterAndEngine(reg *registry.Registry, configs *config.Manager, store *settings.Store, ignored *devicefilter.Store, engine *diagnostics.Engine, has map[string]bool) http.HandlerFunc {
	return OverviewWithOnboarding(reg, configs, store, ignored, engine, has, nil, nil, nil)
}

// OverviewWithOnboarding is OverviewWithDeviceFilterAndEngine plus setupPending,
// which reports whether the installation's initial setup is still open. While
// it is, a guest sees the guest note above the overview. nil means no note.
// exampleActive reports whether the example is running (example.Active). It
// shows the example note to accounts with mqtt_config, also during the setup.
// nil means no example note. companionPaired reports whether a Companion is
// paired, evaluated per request. nil means not paired.
func OverviewWithOnboarding(reg *registry.Registry, configs *config.Manager, store *settings.Store, ignored *devicefilter.Store, engine *diagnostics.Engine, has map[string]bool, setupPending func() bool, exampleActive func() bool, companionPaired func() bool) http.HandlerFunc {
	if has == nil {
		has = features.Default().Map()
	}
	featureList := featureNames(has)
	resolver := energy.NewResolver(nil)
	var resolverMu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		templateName, ok := templateNameForRequest(r)
		if !ok {
			http.Error(w, "unknown panel", http.StatusNotFound)
			return
		}
		// Der Bearbeitungsmodus haengt an der Rolle edit_layout. Ist die
		// Authentifizierung ganz aus (kein Nutzer im Context, z.B. Tests oder
		// eine Instanz ohne auth.Manager), bleibt er offen wie bisher; sonst
		// entscheidet die Rolle - die jeder Gast mitbekommt (siehe
		// auth.ContinueAsGuest), also aendert sich fuer heutige Instanzen
		// nichts. .Manager (configs+store vorhanden) bleibt die zusaetzliche
		// Deployment-Voraussetzung.
		user, hasUser := auth.UserFromContext(r.Context())
		canEditLayout := configs != nil && store != nil && (!hasUser || auth.HasRole(user, auth.RoleEditLayout))
		// Der Reiter Benutzer gibt es nur mit user_management. Ohne Nutzer im
		// Context (Tests, Instanz ohne auth.Manager) gibt es ihn nicht.
		canManageUsers := hasUser && auth.HasRole(user, auth.RoleUserManagement)
		// Jedes eigene Konto (kein Gast) hat die Benutzer-Seite mit der
		// Kontokarte; die Konten-Liste bleibt user_management vorbehalten.
		hasOwnAccount := hasUser && !user.Guest
		// Ohne Nutzer im Context (Tests, Instanz ohne auth.Manager) ist jede
		// Ansicht erlaubt; sonst entscheidet die Rolle.
		can := make(map[string]bool, len(auth.AllRoles()))
		for _, key := range auth.AllRoles() {
			can[key] = !hasUser || auth.HasRole(user, key)
		}
		// Backup ist nur über HTTPS nutzbar. Ist es freigegeben, aber für diese
		// Anfrage zurückgehalten, bleibt die Seite sichtbar, mit Hinweis und
		// gesperrten Eingaben. backupSee gilt für Sichtbarkeit, can für Nutzung.
		backupSee := map[string]bool{}
		backupBlocked := false
		for _, key := range []string{auth.RoleBackupExport, auth.RoleBackupImport} {
			backupSee[key] = can[key]
		}
		for _, key := range auth.WithheldFromContext(r.Context()) {
			if key == auth.RoleBackupExport || key == auth.RoleBackupImport {
				backupSee[key] = true
				backupBlocked = true
			}
		}
		// Ein Konto ohne jede Ansehen-Berechtigung sieht nur den Hinweis
		// und landet darauf, statt ohne Erklaerung auf den Einstellungen.
		noViewAccess := hasUser && !auth.HasAnyView(user)
		manager := configs != nil && store != nil

		// Ein Panel oder Live-Fragment ohne seine Ansicht gibt es nicht, und
		// zwar vor jeder Datenbeschaffung.
		if required, gated := panelViewRole[templateName]; gated && !can[required] {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// Das Editor-Fragment ist die einzige layout-veraendernde Oberflaeche
		// und darf ohne die Rolle gar nicht erst rendern.
		if templateName == "layout-editor" && !canEditLayout {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		// Every fragment/panel is rendered through the same handler, but most
		// of them only need a slice of the full page's data: "devices-live"
		// never touches .Energy or .Layout, "energy" never touches .Devices'
		// tile-visibility flags, and panels like "settings" or "history" are
		// entirely client-rendered and need none of it. Loading/aggregating
		// only what the requested template actually reads keeps SSE-driven
		// live-fragment requests (up to 1/s) from paying for a full registry
		// snapshot, layout load and energy aggregation every time.
		itemFragment := templateName == "layout-item-fragment"
		cardFragment := templateName == "device-card-fragment"
		// base braucht die Uebersicht nur mit view_overview; ohne sie laden wir
		// weder Kacheln, Energie-Aggregat noch Layout.
		baseOverview := templateName == "base" && can[auth.RoleViewOverview]
		needsTiles := baseOverview || templateName == "overview-live" || templateName == "devices-live" || templateName == "devices" || itemFragment || cardFragment
		needsEnergyAggregate := baseOverview || templateName == "overview-live" || templateName == "energy" || itemFragment
		needsLayout := baseOverview || templateName == "overview-live" || itemFragment
		needsDevices := needsTiles || needsEnergyAggregate

		showRuntimeStatus := true
		deviceViewMode := settings.DeviceViewModeCompact
		theme := settings.ThemeMint
		numberFormat, numberGrouping := numfmt.FormatAuto, numfmt.GroupingMatch
		showConfigEntitiesOnTile := false
		showDiagnosticEntitiesOnTile := false
		widePanels := settings.Default().WidePanels
		showLanguageSwitch := true
		masthead := mastheadView{Title: settings.DefaultDashboardTitle, ShowTitle: true, ShowSubtitle: true}
		historyViews := []settings.HistoryView{}
		if store != nil {
			if value, err := store.LoadSettings(); err == nil {
				showRuntimeStatus = value.ShowRuntimeStatus
				deviceViewMode = value.DeviceViewMode
				theme = value.Theme
				numberFormat, numberGrouping = value.NumberFormat, value.NumberGrouping
				showConfigEntitiesOnTile = value.ShowConfigEntitiesOnTile
				showDiagnosticEntitiesOnTile = value.ShowDiagnosticEntitiesOnTile
				widePanels = value.WidePanels
				showLanguageSwitch = !value.LanguageSwitchHidden
				masthead = mastheadFrom(value)
				historyViews = value.HistoryViews
			}
		}
		if requestedMode := r.URL.Query().Get("view_mode"); requestedMode == settings.DeviceViewModeControl || requestedMode == settings.DeviceViewModeCompact {
			deviceViewMode = requestedMode
		}
		// Das Kachel-Fragment des Geraete-Tabs nennt seine Ansicht selbst.
		if cardFragment {
			if mode := r.URL.Query().Get("mode"); mode == settings.DeviceViewModeControl || mode == settings.DeviceViewModeCompact {
				deviceViewMode = mode
			}
		}
		if theme == "" {
			theme = settings.ThemeMint
		}

		var devices []registry.DeviceView
		if needsDevices {
			devices = reg.Snapshot()
			// Vor jeder Auswertung: die Zeilenauswahl der Kompakt-Karte und
			// beide Strukturfingerabdruecke haengen daran (ApplyDevicePrefs).
			if store != nil {
				if prefs, err := store.DevicePrefsByID(); err == nil {
					ApplyDevicePrefs(devices, prefs)
				}
			}
		}
		if needsTiles {
			for i := range devices {
				for j := range devices[i].Entities {
					entity := &devices[i].Entities[j]
					entity.HiddenOnTile = entity.DefaultHidden ||
						(entity.EntityCategory == "config" && !showConfigEntitiesOnTile) ||
						(entity.EntityCategory == "diagnostic" && !showDiagnosticEntitiesOnTile)
					// Ohne operate_devices zeigen Kacheln nur Werte, keine Schalter.
					if !can[auth.RoleOperateDevices] {
						entity.Commandable = false
					}
				}
			}
		}

		lang := localize.Resolve(r, translator.Languages())

		// Eine Unterseite der Einstellungen ohne ihr Recht oder ihren Dienst
		// gibt es nicht. Ihr Abruf braucht keine Daten (wie "settings").
		if page, isSubpage := strings.CutPrefix(templateName, "settings-sub-"); isSubpage && !settingsSubpageAllowed(page, has, can, backupSee, canManageUsers, hasUser, hasOwnAccount) {
			http.NotFound(w, r)
			return
		}
		setNumberSettings(settings.Settings{NumberFormat: numberFormat, NumberGrouping: numberGrouping})
		// Messketten bestimmen, ob der Reiter Effizienz da ist. Ohne Store
		// (Tests, Instanz ohne Einstellungen) gibt es keine Ketten.
		hasChains := false
		if store != nil {
			if value, err := store.LoadEnergy(); err == nil {
				hasChains = len(value.Chains) > 0
			}
		}
		initial := initialPanel(can, manager, has["automation"], hasChains, has["device_services"])
		if noViewAccess {
			initial = "no-access-panel"
		}
		// Der Gast-Hinweis steht serverseitig im Seitenkopf, solange die
		// Ersteinrichtung offen ist. Gäste sehen die Anlage sonst leer.
		onboardingGuestNote := hasUser && user.Guest && setupPending != nil && setupPending()
		// Der Beispiel-Hinweis steht, solange die Simulation laeuft, auch
		// waehrend der Ersteinrichtung. Er braucht das Recht mqtt_config, weil
		// er die Simulation abschaltet.
		exampleNote := exampleActive != nil && can[auth.RoleMQTTConfig] && exampleActive()
		// Die Weiterleitung an Home Assistant zeigt sich mit der Quelle HA
		// oder mit gekoppeltem Companion, überall gleich.
		notifyHA := has["ha_source"] || (has["companion"] && companionPaired != nil && companionPaired())
		view := map[string]any{
			"BasePath":           basepath.From(r),
			"Manager":            manager,
			"Can":                can,
			"BackupSee":          backupSee,
			"BackupBlocked":      backupBlocked,
			"InitialPanel":       initial,
			"HasChains":          hasChains,
			"NoViewAccess":       noViewAccess,
			"CanEditLayout":      canEditLayout,
			"CanManageUsers":     canManageUsers,
			"HasOwnAccount":      hasOwnAccount,
			"HasUser":            hasUser,
			"ShowRuntimeStatus":  showRuntimeStatus,
			"DeviceViewMode":     deviceViewMode,
			"Theme":              theme,
			"IgnoredDevices":     []devicefilter.Summary{},
			"WidePanels":         strings.Join(widePanels, ","),
			"Has":                has,
			"NotifyHA":           notifyHA,
			"FeatureList":        featureList,
			"Lang":               lang,
			"Languages":          translator.Options(lang),
			"CatalogVersion":     translator.Version(),
			"ShowLanguageSwitch": showLanguageSwitch,
			"Masthead":           masthead,

			"OnboardingGuestNote":   onboardingGuestNote,
			"ExampleNote":           exampleNote,
			"NumberFormat":          numberFormat,
			"NumberGrouping":        numberGrouping,
			"FlatpickrLocaleScript": flatpickrLocaleScript(lang),
		}
		if needsDevices {
			view["Devices"] = devices
		}
		if needsEnergyAggregate {
			if store != nil {
				if value, err := store.LoadEnergy(); err == nil {
					resolverMu.Lock()
					resolver.SetOverrides(value.Assignments)
					resolver.SetInterpretation(value.Interpretation)
					resolver.SetModel(value.Model())
					resolverMu.Unlock()
				}
				if deviceMap, err := store.LoadDeviceMap(); err == nil {
					resolverMu.Lock()
					resolver.SetLabels(deviceMap.SubDeviceLabels())
					resolverMu.Unlock()
				}
			}
			resolverMu.Lock()
			interpretation := resolver.Interpretation()
			resolverMu.Unlock()
			snapshot := energy.Aggregate(devices, resolver, time.Now().UTC())
			view["Energy"] = snapshot.WithInterpretation(interpretation)
		}
		if needsLayout {
			// Frische Installation ohne layout.json: Standardraster. Ein
			// bewusst leer gespeichertes Layout dagegen fuehrt in den
			// Leerzustand mit Editieren-Knopf (Spec 4.3) - darum kein
			// len(Pages) > 0 mehr, sondern die Existenzpruefung.
			layout := defaultLayout(devices)
			if store != nil && store.LayoutConfigured() {
				if value, err := store.LoadLayout(); err == nil {
					layout = value
				}
			}
			view["Layout"] = layout
			if itemFragment {
				item, ok := findLayoutItem(layout, r.URL.Query().Get("page"), r.URL.Query().Get("item"))
				if !ok {
					http.Error(w, "unknown layout item", http.StatusNotFound)
					return
				}
				view["FragmentItem"] = item
			}
			view["ActivePage"] = r.URL.Query().Get("page")
			view["LayoutDevices"] = devicesByID(devices)
			view["LayoutEntities"] = entitiesByID(devices)
			view["HistoryViews"] = historyViews
			view["EnergyCardScripts"] = requiredEnergyCardScripts(layout, basepath.From(r))
			now := time.Now().UTC()
			view["Diagnostics"] = diagnostics.Summarize(engine.Evaluate(now), engine.Health(now), devices)
		}
		if cardFragment {
			id := r.URL.Query().Get("id")
			found := false
			for _, device := range devices {
				if device.ID == id {
					view["FragmentDevice"] = device
					found = true
					break
				}
			}
			if !found {
				http.Error(w, "unknown device", http.StatusNotFound)
				return
			}
		}
		if ignored != nil {
			view["IgnoredDevices"] = ignored.Summaries()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := overviewSets.get(lang).ExecuteTemplate(w, templateName, view); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}
}

func Static() http.Handler {
	files := http.StripPrefix("/static/", http.FileServer(http.FS(staticFS)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		files.ServeHTTP(w, r)
	})
}

// mastheadView ist die Kopfzeile aus den Einstellungen. Ein leerer Subtitle
// heisst Katalogtext (masthead.subtitle), den das Template selbst uebersetzt.
// Ausgeblendetes bleibt mit hidden im Dokument, damit das Speichern der
// Einstellungen es ohne Neuladen wieder zeigen kann.
type mastheadView struct {
	Title        string
	Subtitle     string
	ShowTitle    bool
	ShowSubtitle bool
}

func mastheadFrom(value settings.Settings) mastheadView {
	view := mastheadView{
		Title:        value.DashboardTitle,
		Subtitle:     value.DashboardSubtitle,
		ShowTitle:    !value.DashboardTitleHidden,
		ShowSubtitle: !value.DashboardSubtitleHidden,
	}
	if view.Title == "" {
		view.Title = settings.DefaultDashboardTitle
	}
	return view
}

// Die Anmeldeseite rendert ohne base.html und braucht das Theme deshalb
// selbst - der Store ist hier der einzige Weg daran, weil noch keine
// Sitzung existiert.
// Login renders the sign-in page. overHTTP marks a request that is not
// secure: the form stays usable there, and the page explains the reduced
// functionality instead of disabling it. guestAccess shows the guest button;
// without it the page offers only the sign-in form.
func Login(overHTTP bool, store *settings.Store, adminAuthWarningKey string, haPaired, guestAccess, localUsers bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		theme := settings.ThemeMint
		showLanguageSwitch := true
		title := settings.DefaultDashboardTitle
		if store != nil {
			if value, err := store.LoadSettings(); err == nil {
				if value.Theme != "" {
					theme = value.Theme
				}
				showLanguageSwitch = !value.LanguageSwitchHidden
				title = mastheadFrom(value).Title
			}
		}
		lang := localize.Resolve(r, translator.Languages())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data := map[string]any{"OverHTTP": overHTTP, "BasePath": basepath.From(r), "Theme": theme, "AdminAuthWarningKey": adminAuthWarningKey, "HAPaired": haPaired, "GuestAccess": guestAccess, "LocalUsers": localUsers, "Lang": lang, "Languages": translator.Options(lang), "ShowLanguageSwitch": showLanguageSwitch, "DashboardTitle": title, "BrandIcon": makeIcon("mdi:lightning-bolt", iconPaths["mdi:lightning-bolt"], false).SVG}
		if err := loginSets.get(lang).ExecuteTemplate(w, "login", data); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
}

// I18nScript serves /i18n/<lang>.js, the catalog the browser runtime reads.
func I18nScript() http.Handler { return translator.ScriptHandler() }

// Languages lists the UI languages the dashboard ships catalogs for. The
// redeploy screen resolves its language against the same list.
func Languages() []string { return translator.Languages() }
