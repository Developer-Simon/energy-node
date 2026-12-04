// Package settings will manage the dashboard's own settings.json
// (Health-Score threshold, runtime-cache sweep interval, and other
// operational values that are not tied to a device schema). It follows the
// same schema-validation / atomic-write / revisioning rules as the device
// configs in package config, but as its own standalone document.
//
// This package is intentionally empty in Phase 0 (Grundgerüst und Betrieb).
// It is implemented in Phase 2 - Gerätemanager und Layout.
package settings

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/deviceiconname"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/numfmt"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

//go:embed settings.schema.json
var settingsSchema []byte

//go:embed layout.schema.json
var layoutSchema []byte

//go:embed energy.schema.json
var energySchema []byte

//go:embed device-map.schema.json
var deviceMapSchema []byte

//go:embed mqtt.schema.json
var mqttSchema []byte

//go:embed bridge.schema.json
var bridgeSchema []byte

//go:embed device-prefs.schema.json
var devicePrefsSchema []byte

type Settings struct {
	HealthScoreThreshold int    `json:"health_score_threshold"`
	SweepIntervalSeconds int    `json:"sweep_interval_seconds"`
	ShowRuntimeStatus    bool   `json:"show_runtime_status"`
	DeviceViewMode       string `json:"device_view_mode"`
	Theme                string `json:"theme"`
	// NumberFormat and NumberGrouping choose the decimal and group
	// separators for every number the dashboard shows (see internal/numfmt).
	// They are global for the node like Theme, not tied to the UI language.
	NumberFormat                 string   `json:"number_format"`
	NumberGrouping               string   `json:"number_grouping"`
	ShowConfigEntitiesOnTile     bool     `json:"show_config_entities_on_tile"`
	ShowDiagnosticEntitiesOnTile bool     `json:"show_diagnostic_entities_on_tile"`
	LiveUpdateIntervalSeconds    int      `json:"live_update_interval_seconds"`
	WidePanels                   []string `json:"wide_panels"`

	// Verlaufs-Historie. Die Messwerte selbst liegen ausschliesslich in der
	// IndexedDB des Browsers - hier steht nur, wie aufgezeichnet und wie
	// lange aufbewahrt wird, damit die Konfiguration nicht pro Geraet
	// auseinanderlaeuft. Der Go-Prozess speichert weiterhin keine Historie.
	HistorySampleIntervalSeconds int      `json:"history_sample_interval_seconds"`
	HistoryRetentionMode         string   `json:"history_retention_mode"`
	HistoryRetentionHours        int      `json:"history_retention_hours"`
	HistoryBudgetMB              int      `json:"history_budget_mb"`
	HistoryRawWindowHours        int      `json:"history_raw_window_hours"`
	HistoryMinuteWindowDays      int      `json:"history_minute_window_days"`
	HistoryExtraEntities         []string `json:"history_extra_entities"`
	// Invertiert benannt mit Absicht: normalizeSettings erkennt "nicht
	// gesetzt" am Nullwert, und bei einem bool ist das false. Hiesse das
	// Feld ...Enabled mit Vorgabe true, waere ein bewusstes Abschalten von
	// "nicht gesetzt" nicht zu unterscheiden und wuerde jedesmal
	// zurueckgedreht.
	HistoryExchangeDisabled bool          `json:"history_exchange_disabled"`
	HistoryViews            []HistoryView `json:"history_views"`

	// EnergyStatsRecording steuert die eigene Aufzeichnung der
	// Energiestatistik (internal/energystats): "always", "pause_with_companion"
	// oder "off". Leer heisst "always", siehe normalizeSettings.
	EnergyStatsRecording string `json:"energy_stats_recording"`

	// ChainSuggestionsDisabled und ChainLearningDisabled schalten die
	// lernenden Messketten-Funktionen ab (Kachel Lernfunktionen). Invertiert
	// benannt wie HistoryExchangeDisabled: der Nullwert heisst an.
	ChainSuggestionsDisabled bool `json:"chain_suggestions_disabled"`
	ChainLearningDisabled    bool `json:"chain_learning_disabled"`

	// Lernfunktionen der Automationen. AutomationPatternsDisabled schaltet das
	// Muster-Lernen ab (invertiert benannt wie oben). LearningExcludedDevices
	// nimmt Geraete vom Lernen aus, LearningProfileDays sagt, wie viele
	// Tagesprofile bleiben (0 heisst LearningProfileDaysDefault). Quittiert
	// sind die Funktionen, deren Hinweis der Nutzer bestaetigt hat. Unbekannte
	// Schluessel bleiben stehen, damit ein Downgrade keine Quittung verliert.
	// LearningLevel waehlt die Lernstufe, leer heisst "auto".
	AutomationPatternsDisabled bool `json:"automation_patterns_disabled"`
	// AutomationHabitsDisabled, AutomationReliabilityDisabled und
	// AutomationEnergyDisabled schalten die Gruppen unter dem Muster-Lernen
	// getrennt ab (invertiert benannt wie oben). Ohne Muster-Lernen laufen sie
	// nicht, egal wie sie stehen.
	AutomationHabitsDisabled      bool `json:"automation_habits_disabled"`
	AutomationReliabilityDisabled bool `json:"automation_reliability_disabled"`
	AutomationEnergyDisabled      bool `json:"automation_energy_disabled"`
	// LearningSeasonYearDisabled hält die saisonalen Daten (den Himmelsraster
	// der PV) nur so lange wie die Tagesprofile statt ein ganzes Jahr.
	// Invertiert benannt, damit fehlend „ganzes Jahr“ heisst.
	LearningSeasonYearDisabled bool     `json:"learning_season_year_disabled"`
	LearningExcludedDevices    []string `json:"learning_excluded_devices"`
	LearningProfileDays        int      `json:"learning_profile_days"`
	LearningAcknowledged       []string `json:"learning_acknowledged"`
	LearningLevel              string   `json:"learning_level"`
	// LearningMinutesMode, LearningMinutesLocation und LearningMinutesDays
	// steuern die Minutenaufzeichnung. Modus auto folgt dem Lernen, Ort auto
	// folgt der Lage (Laufwerk, wenn eingerichtet, sonst RAM). Leer heisst auto.
	LearningMinutesMode     string `json:"learning_minutes_mode"`
	LearningMinutesLocation string `json:"learning_minutes_location"`
	LearningMinutesDays     int    `json:"learning_minutes_days"`
	// LearningHAReconcileDisabled schaltet den Abgleich mit Home Assistant ab.
	// Invertiert benannt, damit fehlend „an“ heisst. Wirkt nur mit gekoppeltem Companion.
	LearningHAReconcileDisabled bool `json:"learning_ha_reconcile_disabled"`
	// AutomationOutdoorEntity ist die unique_id der Aussentemperatur-Entitaet
	// fuers Saisonlernen. Leer heisst: keine Temperatur wird gesammelt.
	AutomationOutdoorEntity string `json:"automation_outdoor_entity"`

	// ChangelogHistory sagt, wie viele Bundle-Versionen die Versionsseite
	// aus dem Changelog laedt: "recent" (5), "extended" (20) oder "all".
	// Leer heisst "recent", siehe normalizeSettings.
	ChangelogHistory string `json:"changelog_history"`

	// UpdateCheckDisabled schaltet die einmal-taeglich laufende Pruefung auf
	// GitHub ab (siehe internal/updatecheck und main.go). Invertiert benannt
	// aus demselben Grund wie HistoryExchangeDisabled: der Nullwert muss "an"
	// bedeuten, sonst waere ein bewusstes Abschalten von "nicht gesetzt"
	// nicht zu unterscheiden.
	UpdateCheckDisabled bool `json:"update_check_disabled"`

	// LanguageSwitchHidden blendet den Sprachwaehler in der Kopfzeile und auf
	// der Anmeldeseite aus. Die Sprache bleibt unter Einstellungen >
	// Darstellung > Formatierung umschaltbar. Invertiert benannt wie
	// UpdateCheckDisabled: der Nullwert heisst "Waehler sichtbar".
	LanguageSwitchHidden bool `json:"language_switch_hidden"`

	// DashboardTitle und DashboardSubtitle ersetzen Titel und Untertitel der
	// Kopfzeile. Leer heisst Vorgabe: DefaultDashboardTitle bzw. der
	// uebersetzte Katalogtext masthead.subtitle. Der Titel gilt auch fuer den
	// Browser-Tab und die Anmeldeseite. Die beiden ...Hidden-Schalter blenden
	// nur die Kopfzeile aus und sind invertiert benannt wie
	// LanguageSwitchHidden.
	DashboardTitle          string `json:"dashboard_title"`
	DashboardSubtitle       string `json:"dashboard_subtitle"`
	DashboardTitleHidden    bool   `json:"dashboard_title_hidden"`
	DashboardSubtitleHidden bool   `json:"dashboard_subtitle_hidden"`

	// PerformanceTargetPct ist das Budget der Eigenmessung in Prozent der
	// Gesamtlast (siehe internal/performance). 0 heisst Standard je
	// Kernzahl, siehe performance.DefaultTarget.
	PerformanceTargetPct int `json:"performance_target_pct"`
}

// DefaultDashboardTitle steht in der Kopfzeile, solange DashboardTitle leer
// ist. Ein Produktname, deshalb nicht im Uebersetzungskatalog.
const DefaultDashboardTitle = "Energy Node Dashboard"

// HistoryView ist eine gespeicherte Verlaufssicht. Sie liegt serverseitig,
// damit eine am Rechner angelegte Sicht auch am Telefon aufgeht - die Daten
// dahinter sind aber pro Browser, eine Sicht kann dort also leer sein.
//
// RangeHours bleibt auch im custom-Modus gesetzt: eine aeltere Fassung, die
// RangeMode nicht kennt, faellt so auf einen sinnvollen relativen Zeitraum
// zurueck. RangeFrom/RangeTo sind Millisekunden und nur bei custom belegt.
type HistoryView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Series     []string `json:"series"`
	RangeHours int      `json:"range_hours"`
	RangeMode  string   `json:"range_mode,omitempty"`
	RangeFrom  int64    `json:"range_from,omitempty"`
	RangeTo    int64    `json:"range_to,omitempty"`
	Aggregate  string   `json:"aggregate"`
}

const (
	DeviceViewModeControl = "control"
	DeviceViewModeCompact = "compact"

	ThemeMint       = "mint"
	ThemeStromblau  = "stromblau"
	ThemeSignalgelb = "signalgelb"
	ThemeTageslicht = "tageslicht"

	EnergyFlowSpeedReferenceModeRelative = "relative"
	EnergyFlowSpeedReferenceModeFixed    = "fixed"

	HistoryRetentionModeTime = "time"
	HistoryRetentionModeSize = "size"

	HistoryRangeModeRelative = "relative"
	HistoryRangeModeCustom   = "custom"

	EnergyStatsRecordingAlways             = "always"
	EnergyStatsRecordingPauseWithCompanion = "pause_with_companion"
	EnergyStatsRecordingOff                = "off"

	// LearningProfileDaysDefault gilt, wenn LearningProfileDays 0 ist. Die
	// Grenzen spiegeln das Schema (learning_profile_days).
	LearningProfileDaysDefault        = 56
	LearningProfileDaysMin            = 14
	LearningProfileDaysMax            = 365
	LearningLevelAuto                 = "auto"
	LearningMinutesAuto               = "auto"
	LearningMinutesPauseWithCompanion = "pause_with_companion"
	LearningMinutesDaysDefault        = 60
	LearningMinutesDaysMin            = 1
	LearningMinutesDaysMax            = 365

	ChangelogHistoryRecent   = "recent"
	ChangelogHistoryExtended = "extended"
	ChangelogHistoryAll      = "all"
)

type EnergyConfig struct {
	Assignments    map[string]energy.Assignment `json:"assignments"`
	Interpretation energy.Interpretation        `json:"interpretation"`
	// Categories and Groups are omitempty, so existing energy.json files
	// stay byte-identical until the first category or group is saved.
	Categories map[string]energy.Category `json:"categories,omitempty"`
	Groups     map[string]energy.Group    `json:"groups,omitempty"`
	// Hidden is omitempty for the same reason: an empty set is not written.
	Hidden []string `json:"hidden,omitempty"`
	// Chains and RoleNeeded are omitempty too: without them the file stays
	// byte-identical.
	Chains     map[string]energy.Chain `json:"chains,omitempty"`
	RoleNeeded []string                `json:"role_needed,omitempty"`
}

func (c EnergyConfig) Model() energy.Model {
	return energy.Model{Categories: c.Categories, Groups: c.Groups, Chains: c.Chains}
}

type Layout struct {
	Version int    `json:"version"`
	Pages   []Page `json:"pages"`
}

type Page struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Order  int     `json:"order"`
	Groups []Group `json:"groups"`
}

type Group struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Items     []Item   `json:"items"`
	EntityIDs []string `json:"entity_ids,omitempty"`
}

type Item struct {
	ID                string   `json:"id"`
	Type              string   `json:"type"`
	Ref               string   `json:"ref,omitempty"`
	Span              string   `json:"span"` // "1" ... "6" | "full"
	Visible           bool     `json:"visible"`
	VisibleCategories []string `json:"visible_categories,omitempty"`
	Height            int      `json:"height,omitempty"` // Zwangshoehe in 7-rem-Einheiten, 0 = keine
	FlowScale         string   `json:"flow_scale,omitempty"`

	// Bezugsleistung fuer FlowScale "speed" (Kartenmodus
	// "Animationsgeschwindigkeit", siehe energy-flow.js' flowDuration()).
	// "relative" spiegelt den Breiten-Modus: Referenz ist der jeweils
	// groesste aktive Fluss der Karte, mindestens SpeedReferenceWatts -
	// kleine Anlagen bleiben so lesbar. "fixed" nutzt immer den
	// eingestellten Wert, unabhaengig von der Anlagengroesse. Nur bei
	// FlowScale == "speed" im Editor sichtbar, aber wie FlowScale selbst
	// unabhaengig davon gespeichert.
	SpeedReferenceMode  string `json:"speed_reference_mode,omitempty"`
	SpeedReferenceWatts int    `json:"speed_reference_watts,omitempty"`

	// Konfigurationsoptionen der sechs Energiegrafiken-Alternativen (Port
	// der sechs-Varianten-Exploration, siehe
	// docs/dashboard/overview-cards.md). Jedes
	// Feld ist wie FlowScale ein String-Enum mit "" als Sentinel fuer
	// "nicht gesetzt" - normalizeLayout fuellt den Typ-Default, sobald es
	// den passenden item.Type sieht, und leert das Feld sonst.
	HeightReference string `json:"height_reference,omitempty"` // energy_band: "fill" | "abs"
	ScaleMode       string `json:"scale_mode,omitempty"`       // energy_band: "linear" | "sqrt"
	Unit            string `json:"unit,omitempty"`             // energy_band: "auto" | "w" | "kw"
	BundleThreshold string `json:"bundle_threshold,omitempty"` // energy_band: "0" | "0.03" | "0.08"
	Animate         string `json:"animate,omitempty"`          // energy_band, energy_ring: "on" | "off"
	KPI             string `json:"kpi,omitempty"`              // energy_ring: "autarkie" | "eigen" | "netz" | "last"
	LabelMode       string `json:"label_mode,omitempty"`       // energy_ring: "both" | "pct" | "abs"
	Sort            string `json:"sort,omitempty"`             // energy_board: "fixed" | "power"
	SparkWindow     string `json:"spark_window,omitempty"`     // energy_board: "15" | "60" | "off"
	Dense           string `json:"dense,omitempty"`            // energy_board: "on" | "off"
	ShowInactive    string `json:"show_inactive,omitempty"`    // energy_board: "on" | "off"
	MeasuredSplit   string `json:"measured_split,omitempty"`   // veraltet, wird beim Speichern geleert (siehe normalizeEnergyGraphicOptions)
	DisplayMode     string `json:"display_mode,omitempty"`     // energy_day: "mirror" | "supply" | "demand"
	ShowNow         string `json:"show_now,omitempty"`         // energy_day: "on" | "off"
	StrokeMode      string `json:"stroke_mode,omitempty"`      // energy_schema: "power" | "const"
	EntityLabels    string `json:"entity_labels,omitempty"`    // energy_schema: "power" | "entity"
	HideInactive    string `json:"hide_inactive,omitempty"`    // energy_schema / energy_flow: "on" | "off"
	DisplaySize     string `json:"display_size,omitempty"`     // energy_schema: "xs" | "s" | "m" | "l" | "xl"
	BeamSpan        string `json:"beam_span,omitempty"`        // energy_status: "3000" | "6000" | "11000"
	ShowAdvice      string `json:"show_advice,omitempty"`      // energy_status: "on" | "off"

	// battery_status (nur Display "trajectory"): das Zeitfenster der
	// Trajektorie in Stunden. BatteryWindow gilt fuer Verlauf und
	// Fortschreibung, BatteryProjectionWindow ueberschreibt nur die
	// Fortschreibung - "" heisst hier "folgt BatteryWindow" (echter Wert,
	// kein Sentinel, siehe normalizeEnergyGraphicOptions).
	BatteryWindow           string `json:"battery_window,omitempty"`            // "3" | "6" | "12" | "24"
	BatteryProjectionWindow string `json:"battery_projection_window,omitempty"` // "" | "3" | "6" | "12" | "24"

	// energy_stats: StatsPeriod legt den Zeitraum fest, mit dem die Kachel
	// bei jedem Seitenaufruf startet. "" heisst nicht festgelegt, dann gilt
	// der im Browser gemerkte Zeitraum (echter Wert, kein Sentinel, wie
	// BatteryProjectionWindow). StatsKPIs ist die Auswahl der Kennzahlen in
	// Anzeigereihenfolge, leer heisst die fuenf Standardkennzahlen der
	// Kachel. StatsChart blendet das Balkendiagramm unter den Zahlen ein.
	StatsPeriod string   `json:"stats_period,omitempty"` // "" | "day" | "week" | "month" | "year"
	StatsKPIs   []string `json:"stats_kpis,omitempty"`
	StatsChart  string   `json:"stats_chart,omitempty"` // "on" | "off"

	// device_map: die Karte zeigt die Device-Map im Uebersichtsraster. Die
	// Schalter und Stile wirken nur auf diese Kachel, andere Typen tragen
	// keinen dieser Werte. Leer bei MapEdgeStyle und MapWidth heisst "wie in
	// der Device-Map". MapTap legt fest, was ein Klick auf ein Geraet tut.
	MapWiring          string `json:"map_wiring,omitempty"`           // "on" | "off"
	MapEnergy          string `json:"map_energy,omitempty"`           // "on" | "off"
	MapBalance         string `json:"map_balance,omitempty"`          // "on" | "off"
	MapData            string `json:"map_data,omitempty"`             // "on" | "off"
	MapRoleEdges       string `json:"map_role_edges,omitempty"`       // "on" | "off"
	MapAutomationLinks string `json:"map_automation_links,omitempty"` // "on" | "off"
	MapEdgeStyle       string `json:"map_edge_style,omitempty"`       // "" | "curved" | "straight"
	MapWidth           string `json:"map_width,omitempty"`            // "" | "on" | "off"
	MapTap             string `json:"map_tap,omitempty"`              // "none" | "highlight" | "modal"

	// entity_group, history_view: frei zusammengestellte Liste an Entitaeten - anders als
	// Ref (ein einzelner Bezug) braucht dieser Typ mehrere. Title ist der
	// einzige Item-Typ mit freiem Anzeigetext statt eines vom Ref
	// abgeleiteten Namens.
	EntityRefs []string `json:"entity_refs,omitempty"` // entity_group
	Title      string   `json:"title,omitempty"`       // entity_group, history_view

	// history_view: Ref ist die ID einer gespeicherten Verlaufssicht
	// (Settings.HistoryViews). Ohne Ref traegt die Kachel ihre Einstellung
	// selbst - dann gelten die drei Felder unten, Title ist frei ("" heisst
	// Standardtitel). Mit Ref leert normalizeLayout alle vier.
	HistorySeries     []string `json:"history_series,omitempty"`      // leer = alle aufgezeichneten
	HistoryRangeHours string   `json:"history_range_hours,omitempty"` // "1" | "6" | "24" | "168" | "720" | "2160"
	HistoryAggregate  string   `json:"history_aggregate,omitempty"`   // "avg" | "min" | "max"

	// device: welche der beiden Geraetekacheln die Uebersicht rendert -
	// "detail" ist die device-tile mit allen Entitaeten, "compact" die
	// compact-card des Geraete-Tabs mit bis zu drei Werten. Wie FlowScale
	// ein String-Enum mit "" als Sentinel: normalizeLayout fuellt den
	// Default, sobald es den Typ sieht, und leert das Feld sonst.
	Display string `json:"display,omitempty"` // device: "detail" | "compact"

	// v2-Altlast, ausschliesslich Eingabe. migrateToFlow liest die vier
	// Felder einmal, um Reihenfolge und Groessenklasse abzuleiten, und setzt
	// sie danach auf 0 - omitempty haelt sie damit aus jedem geschriebenen
	// v3-Dokument heraus. Nicht anfassen ausser in der Migration.
	X int `json:"x,omitempty"`
	Y int `json:"y,omitempty"`
	W int `json:"w,omitempty"`
	H int `json:"h,omitempty"`
}

type DeviceMap struct {
	Version    int                  `json:"version"`
	Nodes      []DeviceMapNode      `json:"nodes"`
	Edges      []RelationOverride   `json:"edges,omitempty"`
	EdgeProps  []DeviceMapEdgeProp  `json:"edge_props,omitempty"`
	SubDevices []DeviceMapSubDevice `json:"sub_devices,omitempty"`
	View       DeviceMapView        `json:"view"`
}

// SubDevicePrefix starts the ID of every sub-device and of the virtual node
// that shows it on the map.
const SubDevicePrefix = "sub:"

// DeviceMapSubDevice is a single measurement of a device, shown on the map
// as its own node, for example the power of a washing machine on a plug.
type DeviceMapSubDevice struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Icon     string `json:"icon"`
	DeviceID string `json:"device_id"`
	EntityID string `json:"entity_id"`
}

// SubDeviceLabels maps the entity of each sub-device to its label.
func (m DeviceMap) SubDeviceLabels() map[string]string {
	labels := make(map[string]string, len(m.SubDevices))
	for _, sub := range m.SubDevices {
		labels[sub.EntityID] = sub.Label
	}
	return labels
}

// SubDevice returns the sub-device with the given ID.
func (m DeviceMap) SubDevice(id string) (DeviceMapSubDevice, bool) {
	for _, sub := range m.SubDevices {
		if sub.ID == id {
			return sub, true
		}
	}
	return DeviceMapSubDevice{}, false
}

// DeviceMapEdgeProp is the connection type and flow direction of one
// connected pair. The pair is order-free (see pairKey), so ParentID and
// ChildID name the two ends, not a direction of flow.
type DeviceMapEdgeProp struct {
	ParentID  string `json:"parent_id"`
	ChildID   string `json:"child_id"`
	Type      string `json:"type"`                // energy | data | info
	Direction string `json:"direction,omitempty"` // auto | reversed | fixed_down | fixed_up, only for energy
	Channel   int    `json:"channel,omitempty"`   // 1..16 on the switch that cuts the output, only for energy
}

type DeviceMapNode struct {
	DeviceID  string  `json:"device_id,omitempty"`
	VirtualID string  `json:"virtual_id,omitempty"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
}

type DeviceMapView struct {
	SnapToGrid bool            `json:"snap_to_grid"`
	ShowGrid   bool            `json:"show_grid"`
	GridSize   int             `json:"grid_size"`
	EdgeStyle  string          `json:"edge_style"`
	Layers     DeviceMapLayers `json:"layers"`
	// WiringTypes is the connection type filter of the stored view. A file
	// without "wiring_types" gets all three types shown.
	WiringTypes  DeviceMapWiringTypes `json:"wiring_types"`
	WidthByPower bool                 `json:"width_by_power"`
	// HideAutomationLinks hides the lines to the automation node. Stored
	// inverted, so the zero value (a file without the key) shows them.
	HideAutomationLinks bool `json:"hide_automation_links,omitempty"`
}

// DeviceMapLayers are the four switchable map layers (spec
// 2026-10-07-devicemap-energie-datenfluss-design.md). A value type, not a
// pointer, so DeviceMapView stays comparable; a file without "layers" gets
// the defaults because NewDeviceMap() pre-fills them before decoding.
type DeviceMapLayers struct {
	Wiring  bool `json:"wiring"`
	Energy  bool `json:"energy"`
	Balance bool `json:"balance"`
	Data    bool `json:"data"`
	// Losses is optional in the file: omitted while false, so files written
	// before the layer existed stay byte-identical.
	Losses bool `json:"losses,omitempty"`
}

func DefaultDeviceMapLayers() DeviceMapLayers {
	return DeviceMapLayers{Wiring: true, Energy: true}
}

// DeviceMapWiringTypes says which connection types the stored view shows.
// A value type like DeviceMapLayers, so DeviceMapView stays comparable.
type DeviceMapWiringTypes struct {
	Energy bool `json:"energy"`
	Data   bool `json:"data"`
	Info   bool `json:"info"`
}

func DefaultDeviceMapWiringTypes() DeviceMapWiringTypes {
	return DeviceMapWiringTypes{Energy: true, Data: true, Info: true}
}

// NewDeviceMap is the decode target for every device-map read (file,
// revision, PUT body): fields missing from the JSON keep these defaults.
func NewDeviceMap() DeviceMap {
	return DeviceMap{View: DeviceMapView{
		Layers:      DefaultDeviceMapLayers(),
		WiringTypes: DefaultDeviceMapWiringTypes(),
	}}
}

// DevicePrefs are the per-device display preferences the Devices tab writes:
// which icon a device shows and which of its entities are pinned as
// favourites. Display state, not discovery data - the registry never reads
// it, the presentation layer stamps it onto a snapshot.
type DevicePrefs struct {
	Version int                `json:"version"`
	Devices []DevicePrefsEntry `json:"devices"`
}

// DevicePrefsEntry is one device's record. A record that carries nothing is
// dropped on normalisation, so "reset to default" leaves no trace in the
// file.
type DevicePrefsEntry struct {
	DeviceID string `json:"device_id"`
	// Icon is a catalogue name from webui.DeviceIconCatalogue, e.g.
	// "energy-node:solar-panel". Names saved before the catalogue
	// reorganisation (mdi:...) are migrated on load, see deviceiconname.
	// Empty means the built-in chip. An unknown name renders the fallback
	// rather than failing - same tolerance the entity icons in
	// webui/icons.go already have for unknown HA names.
	Icon string `json:"icon,omitempty"`
	// FavoriteRefs are entity unique IDs, at most maxFavoriteRefs, in the
	// order the user picked them. Empty means the compact card falls back to
	// its automatic selection.
	FavoriteRefs []string `json:"favorite_refs,omitempty"`
	// PinFavorites additionally shows those entities as a block at the top
	// of the device modal. Per device on purpose: a favourite worth pinning
	// on the inverter is noise on a thermometer.
	PinFavorites bool `json:"pin_favorites,omitempty"`
}

const maxFavoriteRefs = 3

type RelationOverride struct {
	ID        string    `json:"id"`
	ChildID   string    `json:"child_id"`
	ParentID  string    `json:"parent_id"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
}

// MQTTConfig is the dashboard's own MQTT broker connection, stored in
// mqtt.json as an alternative to the MQTT login from the central configuration. The broker
// password is deliberately not part of this struct - it lives in
// mqtt_credentials.json (mode 0600) so it never ends up in a revision copy.
type MQTTConfig struct {
	Enabled           bool   `json:"enabled"`
	Host              string `json:"host"`
	Port              int    `json:"port"`
	ClientID          string `json:"client_id"`
	Username          string `json:"username,omitempty"`
	TLS               bool   `json:"tls"`
	TLSInsecure       bool   `json:"tls_insecure"`
	KeepaliveSeconds  int    `json:"keepalive_seconds"`
	CleanSession      bool   `json:"clean_session"`
	DiscoveryPrefix   string `json:"discovery_prefix"`
	ConnectTimeoutSec int    `json:"connect_timeout_seconds"`
	// PublishEnergyDevice steuert, ob das Dashboard seine Energiewerte per
	// HA-MQTT-Discovery als eigenes Gerät anbietet (siehe
	// internal/energydiscovery). Default true; bei false setzt der
	// Connect-Publisher retained Removals auf die Discovery-Topics.
	PublishEnergyDevice bool `json:"publish_energy_device"`
	// Metrics schaltet je Systemmetrik (nodeagent.Metrics) das Publizieren
	// der Node-Diagnose ab. Ein fehlender Schluessel bedeutet an - die
	// Bedeutung von "nicht gesetzt" traegt dieser Default, nicht das Schema
	// (Spec V2).
	Metrics map[string]bool `json:"metrics,omitempty"`
	// EnergySensors schaltet je optionalem Energie-Sensor (Schluessel wie
	// energydiscovery.OptionalSensor.Key, z.B. "wallbox" oder
	// "custom_sauna") das Anbieten per HA-Discovery ab. Ein fehlender
	// Schluessel bedeutet an.
	EnergySensors map[string]bool `json:"energy_sensors,omitempty"`
	// PublishChainSensors schaltet die Messketten-Sensoren (Wirkungsgrad,
	// Verlust, Verlustenergie je Kette) bei der HA-Discovery an. Default aus,
	// ein fehlender Schluessel bedeutet aus.
	PublishChainSensors bool `json:"publish_chain_sensors,omitempty"`
	// SimulationActive ist der Sollzustand des globalen simulation_active-
	// Broadcasts, den das Dashboard retained an
	// outstation/<node>/settings/simulation_active/set schickt. Default false.
	SimulationActive bool `json:"simulation_active"`
}

// MetricEnabled liefert true, solange die Metrik nicht ausdruecklich auf
// false gesetzt ist.
func (m MQTTConfig) MetricEnabled(metric string) bool {
	if m.Metrics == nil {
		return true
	}
	v, ok := m.Metrics[metric]
	return !ok || v
}

// BridgeTopic is one bridged topic pattern in a BridgeConnection, rendered
// as a single `topic <pattern> <direction> <qos>` line.
type BridgeTopic struct {
	Pattern   string `json:"pattern"`
	Direction string `json:"direction"`
	QoS       int    `json:"qos"`
	Comment   string `json:"comment,omitempty"`
}

// BridgeConnection is the typed model of one Mosquitto bridge `connection`
// block. It is rendered server-side into /etc/mosquitto/conf.d/bridge.conf
// by internal/mqttbridge - the browser never submits configuration text.
// The remote password is deliberately not part of this struct; it lives in
// mqtt_bridge_credentials.json (mode 0600), same reasoning as MQTTConfig.
type BridgeConnection struct {
	Enabled          bool          `json:"enabled"`
	Name             string        `json:"name"`
	Address          string        `json:"address"`
	Port             int           `json:"port"`
	RemoteClientID   string        `json:"remote_client_id"`
	RemoteUsername   string        `json:"remote_username,omitempty"`
	Topics           []BridgeTopic `json:"topics"`
	TryPrivate       bool          `json:"try_private"`
	StartTypeAuto    bool          `json:"start_type_auto"`
	RestartTimeout   int           `json:"restart_timeout"`
	KeepaliveSeconds int           `json:"keepalive_seconds"`
	CleanSession     bool          `json:"cleansession"`
}

// BridgeConfig is stored as bridge.json. It models a list of connections so
// a second bridge can be added later without a schema break, but today
// exactly one entry is supported (maxBridgeConnections).
type BridgeConfig struct {
	Connections []BridgeConnection `json:"connections"`
}

type Revision struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Checksum  string    `json:"checksum"`
	CreatedAt time.Time `json:"created_at"`
}

type Store struct {
	mu                sync.Mutex
	dir               string
	sweepDefault      int
	settingsLoaded    bool
	settingsValue     Settings
	energyLoaded      bool
	energyValue       EnergyConfig
	layoutLoaded      bool
	layoutValue       Layout
	deviceMapLoaded   bool
	deviceMapValue    DeviceMap
	devicePrefsLoaded bool
	devicePrefsValue  DevicePrefs
	devicePrefsGen    uint64
	mqttLoaded        bool
	mqttValue         MQTTConfig
	bridgeLoaded      bool
	bridgeValue       BridgeConfig
}

func NewStore(dir string) *Store { return &Store{dir: filepath.Clean(dir)} }

// healthScoreThresholdMin is the smallest health threshold in seconds the
// schema accepts. Loaded values below it are raised to the default.
const healthScoreThresholdMin = 10

func Default() Settings {
	return Settings{
		HealthScoreThreshold: 180, SweepIntervalSeconds: 1800, ShowRuntimeStatus: true,
		DeviceViewMode: DeviceViewModeCompact, Theme: ThemeMint,
		NumberFormat: numfmt.FormatAuto, NumberGrouping: numfmt.GroupingMatch,
		ShowConfigEntitiesOnTile: false, ShowDiagnosticEntitiesOnTile: false,
		LiveUpdateIntervalSeconds: 3, WidePanels: []string{"overview", "devices", "history", "layout", "settings"},
		HistorySampleIntervalSeconds: 10,
		HistoryRetentionMode:         HistoryRetentionModeTime,
		HistoryRetentionHours:        6,
		HistoryBudgetMB:              512,
		HistoryRawWindowHours:        24,
		HistoryMinuteWindowDays:      7,
		HistoryExtraEntities:         []string{},
		HistoryViews:                 []HistoryView{},
		EnergyStatsRecording:         EnergyStatsRecordingAlways,
		ChangelogHistory:             ChangelogHistoryRecent,
		LearningExcludedDevices:      []string{},
		LearningProfileDays:          LearningProfileDaysDefault,
		LearningAcknowledged:         []string{},
		LearningLevel:                LearningLevelAuto,
		LearningMinutesMode:          LearningMinutesAuto,
		LearningMinutesLocation:      LearningMinutesAuto,
		LearningMinutesDays:          LearningMinutesDaysDefault,
	}
}

// LearningFeatures liefert die Schluessel der heute bekannten Lernfunktionen
// in fester Reihenfolge. Nur diese Schluessel gelten als bekannt, andere
// Quittungen bleiben beim Normalisieren trotzdem erhalten.
func LearningFeatures() []string {
	return []string{"chain_suggestions", "chain_learning", "auto_patterns"}
}

func DefaultMQTT() MQTTConfig {
	return MQTTConfig{
		Port:              1883,
		ClientID:          "energy-node-dashboard",
		KeepaliveSeconds:  30,
		CleanSession:      true,
		DiscoveryPrefix:   "homeassistant",
		ConnectTimeoutSec: 10,

		PublishEnergyDevice: true,
	}
}

func (m *MQTTConfig) UnmarshalJSON(data []byte) error {
	type mqttConfigAlias MQTTConfig
	value := DefaultMQTT()
	if err := json.Unmarshal(data, (*mqttConfigAlias)(&value)); err != nil {
		return err
	}
	*m = value
	return nil
}

// DefaultBridgeConnection mirrors DefaultMQTT: it is what a field absent
// from a hand-edited or pre-upgrade bridge.json falls back to, and the
// starting point a fresh connection in the UI is created with.
func DefaultBridgeConnection() BridgeConnection {
	return BridgeConnection{
		Port:             1883,
		TryPrivate:       true,
		StartTypeAuto:    true,
		RestartTimeout:   30,
		KeepaliveSeconds: 60,
	}
}

func (b *BridgeConnection) UnmarshalJSON(data []byte) error {
	type bridgeConnectionAlias BridgeConnection
	value := DefaultBridgeConnection()
	if err := json.Unmarshal(data, (*bridgeConnectionAlias)(&value)); err != nil {
		return err
	}
	*b = value
	return nil
}

func (s *Settings) UnmarshalJSON(data []byte) error {
	type settingsAlias Settings
	value := Default()
	if err := json.Unmarshal(data, (*settingsAlias)(&value)); err != nil {
		return err
	}
	*s = value
	return nil
}

// legacySweepIntervalDefault ist der Wert, den die mitgelieferte
// Konfigurationsvorlage bis 2026-11 vorgab. Bestehende Nodes tragen ihn in
// ihrer config.json, ohne ihn je gewaehlt zu haben. Er zaehlt darum nicht als
// Vorgabe, es gilt Default().
const legacySweepIntervalDefault = 300

// SetSweepIntervalDefault hinterlegt den Startwert, den config.json fuer
// sweep_interval_seconds liefert. Ein in settings.json ausdruecklich
// gesetzter Wert gewinnt - deshalb wird die Schluessel-Anwesenheit am
// Rohdokument geprueft und nicht am entpackten Settings-Wert:
// Settings.UnmarshalJSON startet von Default() und macht einen fehlenden
// Schluessel sonst ununterscheidbar von einem gesetzten Standardwert.
// Der Altwert legacySweepIntervalDefault zaehlt nicht als Vorgabe, es gilt
// dann Default().
func (s *Store) SetSweepIntervalDefault(seconds int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seconds == legacySweepIntervalDefault {
		seconds = 0
	}
	s.sweepDefault = seconds
	s.settingsLoaded = false
}

func (s *Store) LoadSettings() (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settingsLoaded {
		return s.settingsValue, nil
	}
	var value Settings
	data, err := os.ReadFile(filepath.Join(s.dir, "settings.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
		value = Default()
		data = nil
	case err != nil:
		return Settings{}, err
	default:
		if err := json.Unmarshal(data, &value); err != nil {
			return Settings{}, fmt.Errorf("settings.json: invalid JSON: %w", err)
		}
		// Older builds used this value as health points (default 3). Values
		// below the schema minimum are raised here, on load only, so the
		// saved revision stays as it was written.
		if value.HealthScoreThreshold < healthScoreThresholdMin {
			value.HealthScoreThreshold = Default().HealthScoreThreshold
		}
	}
	if s.sweepDefault > 0 && !hasJSONKey(data, "sweep_interval_seconds") {
		value.SweepIntervalSeconds = s.sweepDefault
	}
	value = normalizeSettings(value)
	if err := validateSettings(value); err != nil {
		return Settings{}, err
	}
	s.settingsValue = value
	s.settingsLoaded = true
	return value, nil
}

// hasJSONKey meldet, ob das Rohdokument den Schluessel auf oberster Ebene
// ueberhaupt enthaelt. Fehlende Datei (data == nil) zaehlt als "nicht
// gesetzt".
func hasJSONKey(data []byte, key string) bool {
	if len(data) == 0 {
		return false
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		return false
	}
	_, ok := document[key]
	return ok
}

func (s *Store) SaveSettings(value Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value = normalizeSettings(value)
	if err := validateSettings(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("settings.json", value); err != nil {
		return err
	}
	s.settingsValue = value
	s.settingsLoaded = true
	return nil
}

func (s *Store) SettingsRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("settings")
}

func (s *Store) ReadSettingsRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("settings", revision)
}

// SettingsRevisionValue returns a revision normalized and validated, without
// changing the stored settings. The restore path compares it with the current
// settings before it writes.
func (s *Store) SettingsRevisionValue(revision string) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settingsRevisionLocked(revision)
}

func (s *Store) settingsRevisionLocked(revision string) (Settings, error) {
	data, err := s.readRevisionLocked("settings", revision)
	if err != nil {
		return Settings{}, err
	}
	var value Settings
	if err := json.Unmarshal(data, &value); err != nil {
		return Settings{}, fmt.Errorf("settings revision %q: invalid JSON: %w", revision, err)
	}
	value = normalizeSettings(value)
	if err := validateSettings(value); err != nil {
		return Settings{}, err
	}
	return value, nil
}

func (s *Store) RestoreSettings(revision string) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.settingsRevisionLocked(revision)
	if err != nil {
		return Settings{}, err
	}
	if err := s.saveJSONLocked("settings.json", value); err != nil {
		return Settings{}, err
	}
	s.settingsValue = value
	s.settingsLoaded = true
	return value, nil
}

func (s *Store) LoadEnergy() (EnergyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadEnergyLocked()
}

func (s *Store) loadEnergyLocked() (EnergyConfig, error) {
	if s.energyLoaded {
		return cloneEnergyConfig(s.energyValue), nil
	}
	var value EnergyConfig
	if err := s.loadJSONLocked("energy.json", &value); errors.Is(err, os.ErrNotExist) {
		value = EnergyConfig{Assignments: map[string]energy.Assignment{}}
	} else if err != nil {
		return EnergyConfig{}, err
	}
	value = normalizeEnergy(value)
	if err := validateEnergy(value); err != nil {
		return EnergyConfig{}, err
	}
	s.energyValue = cloneEnergyConfig(value)
	s.energyLoaded = true
	return cloneEnergyConfig(value), nil
}

// PatchEnergy laedt energy.json, laesst mutate den Stand aendern und
// schreibt ihn validiert zurueck, alles unter einer Sperre. Zwei
// gleichzeitige PATCH-Anfragen koennen sich so nicht gegenseitig
// ueberschreiben. Scheitert mutate oder die Validierung, bleibt die Datei
// unberuehrt.
func (s *Store) PatchEnergy(mutate func(*EnergyConfig) error) (EnergyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, err := s.loadEnergyLocked()
	if err != nil {
		return EnergyConfig{}, err
	}
	if err := mutate(&value); err != nil {
		return EnergyConfig{}, err
	}
	value = normalizeEnergy(value)
	if err := validateEnergy(value); err != nil {
		return EnergyConfig{}, err
	}
	if err := s.saveJSONLocked("energy.json", value); err != nil {
		return EnergyConfig{}, err
	}
	s.energyValue = cloneEnergyConfig(value)
	s.energyLoaded = true
	return cloneEnergyConfig(value), nil
}

func (s *Store) SaveEnergy(value EnergyConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value = normalizeEnergy(value)
	if err := validateEnergy(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("energy.json", value); err != nil {
		return err
	}
	s.energyValue = cloneEnergyConfig(value)
	s.energyLoaded = true
	return nil
}

func (s *Store) EnergyRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("energy")
}

func (s *Store) ReadEnergyRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("energy", revision)
}

func (s *Store) RestoreEnergy(revision string) (EnergyConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("energy", revision)
	if err != nil {
		return EnergyConfig{}, err
	}
	var value EnergyConfig
	if err := json.Unmarshal(data, &value); err != nil {
		return EnergyConfig{}, fmt.Errorf("energy revision %q: invalid JSON: %w", revision, err)
	}
	value = normalizeEnergy(value)
	if err := validateEnergy(value); err != nil {
		return EnergyConfig{}, err
	}
	if err := s.saveJSONLocked("energy.json", value); err != nil {
		return EnergyConfig{}, err
	}
	s.energyValue = cloneEnergyConfig(value)
	s.energyLoaded = true
	return cloneEnergyConfig(value), nil
}

func cloneEnergyConfig(value EnergyConfig) EnergyConfig {
	assignments := make(map[string]energy.Assignment, len(value.Assignments))
	for id, assignment := range value.Assignments {
		assignments[id] = assignment
	}
	value.Assignments = assignments
	value.Hidden = cloneStrings(value.Hidden)
	value.RoleNeeded = cloneStrings(value.RoleNeeded)
	if value.Chains != nil {
		chains := make(map[string]energy.Chain, len(value.Chains))
		for id, chain := range value.Chains {
			chain.Points = cloneStrings(chain.Points)
			if chain.Tolerances != nil {
				chain.Tolerances = append([]energy.ChainTolerance{}, chain.Tolerances...)
			}
			chains[id] = chain
		}
		value.Chains = chains
	}
	if value.Categories != nil {
		categories := make(map[string]energy.Category, len(value.Categories))
		for id, category := range value.Categories {
			categories[id] = category
		}
		value.Categories = categories
	}
	if value.Groups != nil {
		groups := make(map[string]energy.Group, len(value.Groups))
		for id, group := range value.Groups {
			group.Members.Devices = cloneStrings(group.Members.Devices)
			group.Members.Groups = cloneStrings(group.Members.Groups)
			groups[id] = group
		}
		value.Groups = groups
	}
	return value
}

// cloneStrings keeps nil as nil, so a copy compares equal to its source.
func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string{}, values...)
}

// cloneLayout deep-copies a Layout so LoadLayout can hand out a cached value
// without callers being able to mutate the Store's copy through slices.
func cloneLayout(value Layout) Layout {
	clone := Layout{Version: value.Version, Pages: make([]Page, len(value.Pages))}
	for pageIndex, page := range value.Pages {
		clonedPage := Page{ID: page.ID, Name: page.Name, Order: page.Order, Groups: make([]Group, len(page.Groups))}
		for groupIndex, group := range page.Groups {
			clonedGroup := Group{
				ID:        group.ID,
				Name:      group.Name,
				Items:     make([]Item, len(group.Items)),
				EntityIDs: append([]string(nil), group.EntityIDs...),
			}
			for itemIndex, item := range group.Items {
				clonedGroup.Items[itemIndex] = Item{
					ID:                      item.ID,
					Type:                    item.Type,
					Ref:                     item.Ref,
					Span:                    item.Span,
					Visible:                 item.Visible,
					VisibleCategories:       append([]string(nil), item.VisibleCategories...),
					Height:                  item.Height,
					X:                       item.X,
					Y:                       item.Y,
					W:                       item.W,
					H:                       item.H,
					FlowScale:               item.FlowScale,
					SpeedReferenceMode:      item.SpeedReferenceMode,
					SpeedReferenceWatts:     item.SpeedReferenceWatts,
					HeightReference:         item.HeightReference,
					ScaleMode:               item.ScaleMode,
					Unit:                    item.Unit,
					BundleThreshold:         item.BundleThreshold,
					Animate:                 item.Animate,
					KPI:                     item.KPI,
					LabelMode:               item.LabelMode,
					Sort:                    item.Sort,
					SparkWindow:             item.SparkWindow,
					Dense:                   item.Dense,
					ShowInactive:            item.ShowInactive,
					MeasuredSplit:           item.MeasuredSplit,
					DisplayMode:             item.DisplayMode,
					ShowNow:                 item.ShowNow,
					StrokeMode:              item.StrokeMode,
					EntityLabels:            item.EntityLabels,
					HideInactive:            item.HideInactive,
					DisplaySize:             item.DisplaySize,
					BeamSpan:                item.BeamSpan,
					ShowAdvice:              item.ShowAdvice,
					BatteryWindow:           item.BatteryWindow,
					BatteryProjectionWindow: item.BatteryProjectionWindow,
					StatsPeriod:             item.StatsPeriod,
					StatsKPIs:               append([]string(nil), item.StatsKPIs...),
					StatsChart:              item.StatsChart,
					MapWiring:               item.MapWiring,
					MapEnergy:               item.MapEnergy,
					MapBalance:              item.MapBalance,
					MapData:                 item.MapData,
					MapRoleEdges:            item.MapRoleEdges,
					MapAutomationLinks:      item.MapAutomationLinks,
					MapEdgeStyle:            item.MapEdgeStyle,
					MapWidth:                item.MapWidth,
					MapTap:                  item.MapTap,
					EntityRefs:              append([]string(nil), item.EntityRefs...),
					Title:                   item.Title,
					Display:                 item.Display,
					HistorySeries:           append([]string(nil), item.HistorySeries...),
					HistoryRangeHours:       item.HistoryRangeHours,
					HistoryAggregate:        item.HistoryAggregate,
				}
			}
			clonedPage.Groups[groupIndex] = clonedGroup
		}
		clone.Pages[pageIndex] = clonedPage
	}
	return clone
}

// LayoutConfigured meldet, ob je ein Layout gespeichert wurde (layout.json
// existiert). Der Overview-Handler unterscheidet damit die frische
// Installation (kein Layout -> Standardraster) vom bewusst leer gespeicherten
// Layout (-> Leerzustand mit Editieren-Knopf, Spec 4.3).
func (s *Store) LayoutConfigured() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(filepath.Join(s.dir, "layout.json")); err == nil {
		return true
	}
	return false
}

func (s *Store) LoadLayout() (Layout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.layoutLoaded {
		return cloneLayout(s.layoutValue), nil
	}
	var value Layout
	if err := s.loadJSONLocked("layout.json", &value); errors.Is(err, os.ErrNotExist) {
		value = Layout{}
	} else if err != nil {
		return Layout{}, err
	} else {
		value = normalizeLayout(value)
		if err := validateLayout(value); err != nil {
			return Layout{}, err
		}
	}
	s.layoutValue = cloneLayout(value)
	s.layoutLoaded = true
	return cloneLayout(value), nil
}

func (s *Store) SaveLayout(value Layout) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value = normalizeLayout(value)
	if err := validateLayout(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("layout.json", value); err != nil {
		return err
	}
	s.layoutValue = cloneLayout(value)
	s.layoutLoaded = true
	return nil
}

func (s *Store) LayoutRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("layout")
}

func (s *Store) ReadLayoutRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("layout", revision)
}

func (s *Store) RestoreLayout(revision string) (Layout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("layout", revision)
	if err != nil {
		return Layout{}, err
	}
	var value Layout
	if err := json.Unmarshal(data, &value); err != nil {
		return Layout{}, fmt.Errorf("layout revision %q: invalid JSON: %w", revision, err)
	}
	value = normalizeLayout(value)
	if err := validateLayout(value); err != nil {
		return Layout{}, err
	}
	if err := s.saveJSONLocked("layout.json", value); err != nil {
		return Layout{}, err
	}
	s.layoutValue = cloneLayout(value)
	s.layoutLoaded = true
	return value, nil
}

// cloneDeviceMap deep-copies a DeviceMap so LoadDeviceMap can hand out a
// cached value without callers being able to mutate the Store's copy
// through slices.
func cloneDeviceMap(value DeviceMap) DeviceMap {
	return DeviceMap{
		Version:    value.Version,
		Nodes:      append([]DeviceMapNode(nil), value.Nodes...),
		Edges:      append([]RelationOverride(nil), value.Edges...),
		EdgeProps:  append([]DeviceMapEdgeProp(nil), value.EdgeProps...),
		SubDevices: append([]DeviceMapSubDevice(nil), value.SubDevices...),
		View:       value.View,
	}
}

func (s *Store) LoadDeviceMap() (DeviceMap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deviceMapLoaded {
		return cloneDeviceMap(s.deviceMapValue), nil
	}
	value := NewDeviceMap()
	if err := s.loadJSONLocked("device-map.json", &value); errors.Is(err, os.ErrNotExist) {
		value = NewDeviceMap()
	} else if err != nil {
		return DeviceMap{}, err
	} else {
		value = normalizeDeviceMap(value)
		if err := validateDeviceMap(value); err != nil {
			return DeviceMap{}, err
		}
	}
	s.deviceMapValue = cloneDeviceMap(value)
	s.deviceMapLoaded = true
	return cloneDeviceMap(value), nil
}

func (s *Store) SaveDeviceMap(value DeviceMap) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value = normalizeDeviceMap(value)
	value.Version = 3
	if err := validateDeviceMap(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("device-map.json", value); err != nil {
		return err
	}
	s.deviceMapValue = cloneDeviceMap(value)
	s.deviceMapLoaded = true
	return nil
}

func (s *Store) DeviceMapRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("device-map")
}

func (s *Store) ReadDeviceMapRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("device-map", revision)
}

// DeviceMapRevisionValue reads a stored revision without saving it, so the
// caller can merge it with the current map before the save.
func (s *Store) DeviceMapRevisionValue(revision string) (DeviceMap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("device-map", revision)
	if err != nil {
		return DeviceMap{}, err
	}
	return parseDeviceMapRevision(revision, data)
}

func (s *Store) RestoreDeviceMap(revision string) (DeviceMap, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("device-map", revision)
	if err != nil {
		return DeviceMap{}, err
	}
	value, err := parseDeviceMapRevision(revision, data)
	if err != nil {
		return DeviceMap{}, err
	}
	if err := s.saveJSONLocked("device-map.json", value); err != nil {
		return DeviceMap{}, err
	}
	s.deviceMapValue = cloneDeviceMap(value)
	s.deviceMapLoaded = true
	return value, nil
}

func parseDeviceMapRevision(revision string, data []byte) (DeviceMap, error) {
	value := NewDeviceMap()
	if err := json.Unmarshal(data, &value); err != nil {
		return DeviceMap{}, fmt.Errorf("device-map revision %q: invalid JSON: %w", revision, err)
	}
	value = normalizeDeviceMap(value)
	value.Version = 3
	if err := validateDeviceMap(value); err != nil {
		return DeviceMap{}, err
	}
	return value, nil
}

func normalizeDeviceMap(value DeviceMap) DeviceMap {
	if value.Version == 0 {
		value.Version = 1
	}
	if value.Nodes == nil {
		value.Nodes = []DeviceMapNode{}
	}
	if value.Edges == nil {
		value.Edges = []RelationOverride{}
	}
	if value.EdgeProps == nil {
		value.EdgeProps = []DeviceMapEdgeProp{}
	}
	// Sub-devices keep a trimmed label and a canonical icon. A node or a
	// pair that points at a sub-device the map no longer has is dropped, so
	// removing a sub-device leaves nothing behind.
	// A new slice, so the caller's sub-devices stay as they were even when
	// the save fails.
	subDevices := make([]DeviceMapSubDevice, 0, len(value.SubDevices))
	subIDs := make(map[string]bool, len(value.SubDevices))
	for _, sub := range value.SubDevices {
		sub.Label = strings.TrimSpace(sub.Label)
		sub.Icon = deviceiconname.Canonical(sub.Icon)
		subDevices = append(subDevices, sub)
		subIDs[sub.ID] = true
	}
	value.SubDevices = subDevices
	nodes := make([]DeviceMapNode, 0, len(value.Nodes))
	for _, node := range value.Nodes {
		if isOrphanSubDevice(node.VirtualID, subIDs) {
			continue
		}
		nodes = append(nodes, node)
	}
	value.Nodes = nodes
	// A pair with a sub-device is always energy without a direction, because
	// a sub-device has no flow direction of its own.
	props := make([]DeviceMapEdgeProp, 0, len(value.EdgeProps))
	for _, prop := range value.EdgeProps {
		if isOrphanSubDevice(prop.ParentID, subIDs) || isOrphanSubDevice(prop.ChildID, subIDs) {
			continue
		}
		if strings.HasPrefix(prop.ParentID, SubDevicePrefix) || strings.HasPrefix(prop.ChildID, SubDevicePrefix) {
			prop.Type = "energy"
			prop.Direction = ""
		}
		props = append(props, prop)
	}
	value.EdgeProps = props
	// A channel only means something on an energy edge, so other edges
	// are saved without one.
	for i := range value.EdgeProps {
		if value.EdgeProps[i].Type != "energy" {
			value.EdgeProps[i].Channel = 0
		}
	}
	if value.View.GridSize == 0 {
		value.View.GridSize = 40
	}
	if value.View.EdgeStyle == "" {
		value.View.EdgeStyle = "curved"
	}
	return value
}

// DiffDeviceMap says which part of a device map a save changes. Both maps
// are normalized first and SubDevices are ignored, because the handler keeps
// the stored sub-devices. view is true when the default view differs. structure
// is true when anything else differs, for example a node position or a
// connection.
func DiffDeviceMap(stored, next DeviceMap) (structure, view bool) {
	stored = normalizeDeviceMap(stored)
	next = normalizeDeviceMap(next)
	view = stored.View != next.View
	stored.View, next.View = DeviceMapView{}, DeviceMapView{}
	stored.SubDevices, next.SubDevices = nil, nil
	structure = !reflect.DeepEqual(stored, next)
	return structure, view
}

// maxSubDeviceLabelRunes is the longest sub-device label, counted in runes.
const maxSubDeviceLabelRunes = 64

// virtualNodePattern names the nodes without a device: the balance, energy
// groups, automation rules, services and sub-devices (spec, section
// "Datenmodell").
var virtualNodePattern = regexp.MustCompile(`^(balance|group:[a-z0-9_]+|rule:\S+|service:\S+|sub:[a-z0-9_]+)$`)

// isOrphanSubDevice reports whether id names a sub-device that is not in
// known.
func isOrphanSubDevice(id string, known map[string]bool) bool {
	return strings.HasPrefix(id, SubDevicePrefix) && !known[id]
}

func validateDeviceMap(value DeviceMap) error {
	value = normalizeDeviceMap(value)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, deviceMapSchema); err != nil {
		return err
	}
	subIDs := map[string]bool{}
	subEntities := map[string]bool{}
	for _, sub := range value.SubDevices {
		if labelRunes := utf8.RuneCountInString(sub.Label); labelRunes < 1 || labelRunes > maxSubDeviceLabelRunes {
			return uierror.New("error.sub_device_label_invalid", fmt.Sprintf("device-map sub-device %q needs a label of 1 to %d characters", sub.ID, maxSubDeviceLabelRunes), nil)
		}
		if subIDs[sub.ID] || subEntities[sub.EntityID] {
			return uierror.New("error.sub_device_duplicate", fmt.Sprintf("device-map sub-device %q is defined more than once", sub.ID), nil)
		}
		subIDs[sub.ID] = true
		subEntities[sub.EntityID] = true
	}
	seenNodes := map[string]bool{}
	for _, node := range value.Nodes {
		if (node.DeviceID == "") == (node.VirtualID == "") {
			return errors.New("device-map node needs exactly one of device_id and virtual_id")
		}
		key := node.DeviceID
		if node.VirtualID != "" {
			if !virtualNodePattern.MatchString(node.VirtualID) {
				return fmt.Errorf("device-map virtual node %q is invalid", node.VirtualID)
			}
			key = node.VirtualID
		}
		if seenNodes[key] {
			return fmt.Errorf("duplicate device-map node %q", key)
		}
		seenNodes[key] = true
	}
	seenEdges := map[string]bool{}
	for _, edge := range value.Edges {
		if strings.HasPrefix(edge.ParentID, SubDevicePrefix) || strings.HasPrefix(edge.ChildID, SubDevicePrefix) {
			return uierror.New("error.sub_device_edge_invalid", fmt.Sprintf("device-map edge %q cannot use a sub-device", edge.ID), nil)
		}
		if seenEdges[edge.ID] {
			return fmt.Errorf("duplicate device-map edge %q", edge.ID)
		}
		seenEdges[edge.ID] = true
	}
	seenPairs := map[string]bool{}
	for _, prop := range value.EdgeProps {
		if prop.ParentID == prop.ChildID {
			return fmt.Errorf("device-map edge_props pair %q points at itself", prop.ParentID)
		}
		if prop.Direction != "" && prop.Type != "energy" {
			return fmt.Errorf("device-map edge_props %s/%s: a direction needs type energy", prop.ParentID, prop.ChildID)
		}
		key := pairKey(prop.ParentID, prop.ChildID)
		if seenPairs[key] {
			return fmt.Errorf("duplicate device-map edge_props pair %s", key)
		}
		seenPairs[key] = true
	}
	return nil
}

// pairKey is order-free, like relationKey in devicemap-graph.js: one set of
// properties per connected pair, whichever end is the parent.
func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "::" + b
}

func normalizeDevicePrefs(value DevicePrefs) DevicePrefs {
	if value.Version == 0 {
		value.Version = 1
	}
	byID := make(map[string]DevicePrefsEntry, len(value.Devices))
	for _, entry := range value.Devices {
		entry.DeviceID = strings.TrimSpace(entry.DeviceID)
		if entry.DeviceID == "" {
			continue
		}
		entry.Icon = deviceiconname.Canonical(entry.Icon)
		entry.FavoriteRefs = normalizeFavoriteRefs(entry.FavoriteRefs)
		// Ein Eintrag ohne Inhalt ist dasselbe wie kein Eintrag. So waechst
		// die Datei nicht um einen Datensatz je Geraet, das einmal geoeffnet
		// und auf Standard belassen wurde - und "zuruecksetzen" ist einfach
		// ein leerer Eintrag.
		if entry.Icon == "" && len(entry.FavoriteRefs) == 0 && !entry.PinFavorites {
			delete(byID, entry.DeviceID)
			continue
		}
		// Der spaetere Eintrag gewinnt: genau das liefert ein zusammen-
		// fuehrendes Speichern (SaveDevicePrefsEntry haengt hinten an).
		byID[entry.DeviceID] = entry
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	entries := make([]DevicePrefsEntry, 0, len(ids))
	for _, id := range ids {
		entries = append(entries, byID[id])
	}
	value.Devices = entries
	return value
}

func normalizeFavoriteRefs(refs []string) []string {
	result := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		ref = strings.TrimSpace(ref)
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		result = append(result, ref)
		if len(result) == maxFavoriteRefs {
			break
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func validateDevicePrefs(value DevicePrefs) error {
	value = normalizeDevicePrefs(value)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, devicePrefsSchema); err != nil {
		return err
	}
	// config.ValidateDocument kennt kein "pattern" - der Icon-Name wird
	// deshalb hier geprueft und nicht im Schema.
	for _, entry := range value.Devices {
		if entry.Icon != "" && !deviceiconname.Valid(entry.Icon) {
			return fmt.Errorf("device %q has an unsupported icon name %q", entry.DeviceID, entry.Icon)
		}
	}
	return nil
}

func cloneDevicePrefs(value DevicePrefs) DevicePrefs {
	entries := make([]DevicePrefsEntry, len(value.Devices))
	for i, entry := range value.Devices {
		entry.FavoriteRefs = append([]string(nil), entry.FavoriteRefs...)
		entries[i] = entry
	}
	return DevicePrefs{Version: value.Version, Devices: entries}
}

func (s *Store) LoadDevicePrefs() (DevicePrefs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadDevicePrefsLocked()
}

func (s *Store) loadDevicePrefsLocked() (DevicePrefs, error) {
	if s.devicePrefsLoaded {
		return cloneDevicePrefs(s.devicePrefsValue), nil
	}
	var value DevicePrefs
	if err := s.loadJSONLocked("device-prefs.json", &value); errors.Is(err, os.ErrNotExist) {
		value = normalizeDevicePrefs(DevicePrefs{})
	} else if err != nil {
		return DevicePrefs{}, err
	} else {
		value = normalizeDevicePrefs(value)
		if err := validateDevicePrefs(value); err != nil {
			return DevicePrefs{}, err
		}
	}
	s.devicePrefsValue = cloneDevicePrefs(value)
	s.devicePrefsLoaded = true
	return cloneDevicePrefs(value), nil
}

func (s *Store) SaveDevicePrefs(value DevicePrefs) (DevicePrefs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveDevicePrefsLocked(value)
}

func (s *Store) saveDevicePrefsLocked(value DevicePrefs) (DevicePrefs, error) {
	value = normalizeDevicePrefs(value)
	if err := validateDevicePrefs(value); err != nil {
		return DevicePrefs{}, err
	}
	if err := s.saveJSONLocked("device-prefs.json", value); err != nil {
		return DevicePrefs{}, err
	}
	s.devicePrefsValue = cloneDevicePrefs(value)
	s.devicePrefsLoaded = true
	s.devicePrefsGen++
	return value, nil
}

// SaveDevicePrefsEntry merges one device's record into the document. The
// read-modify-write runs under the store's lock, so two browser tabs editing
// two different devices cannot overwrite each other's record.
func (s *Store) SaveDevicePrefsEntry(entry DevicePrefsEntry) (DevicePrefs, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.loadDevicePrefsLocked()
	if err != nil {
		return DevicePrefs{}, err
	}
	current.Devices = append(current.Devices, entry)
	return s.saveDevicePrefsLocked(current)
}

// DevicePrefsByID is the lookup shape the render paths want.
func (s *Store) DevicePrefsByID() (map[string]DevicePrefsEntry, error) {
	value, err := s.LoadDevicePrefs()
	if err != nil {
		return nil, err
	}
	result := make(map[string]DevicePrefsEntry, len(value.Devices))
	for _, entry := range value.Devices {
		result[entry.DeviceID] = entry
	}
	return result, nil
}

// DevicePrefsGeneration counts successful saves of device-prefs.json. The
// SSE event cache keys on it next to the registry version: a preference
// change moves a compact card's row selection without touching the registry,
// so without this the cache would keep serving a body built for the old
// selection (see httpapi.eventCache.bodies).
func (s *Store) DevicePrefsGeneration() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.devicePrefsGen
}

func (s *Store) LoadMQTT() (MQTTConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mqttLoaded {
		return s.mqttValue, nil
	}
	value := DefaultMQTT()
	if err := s.loadJSONLocked("mqtt.json", &value); err != nil && !errors.Is(err, os.ErrNotExist) {
		return MQTTConfig{}, err
	}
	if err := validateMQTT(value); err != nil {
		return MQTTConfig{}, err
	}
	s.mqttValue = value
	s.mqttLoaded = true
	return value, nil
}

func (s *Store) SaveMQTT(value MQTTConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateMQTT(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("mqtt.json", value); err != nil {
		return err
	}
	s.mqttValue = value
	s.mqttLoaded = true
	return nil
}

func (s *Store) MQTTRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("mqtt")
}

func (s *Store) ReadMQTTRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("mqtt", revision)
}

func (s *Store) RestoreMQTT(revision string) (MQTTConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("mqtt", revision)
	if err != nil {
		return MQTTConfig{}, err
	}
	value := DefaultMQTT()
	if err := json.Unmarshal(data, &value); err != nil {
		return MQTTConfig{}, fmt.Errorf("mqtt revision %q: invalid JSON: %w", revision, err)
	}
	if err := validateMQTT(value); err != nil {
		return MQTTConfig{}, err
	}
	if err := s.saveJSONLocked("mqtt.json", value); err != nil {
		return MQTTConfig{}, err
	}
	s.mqttValue = value
	s.mqttLoaded = true
	return value, nil
}

// validateMQTT rejects the values a JSON-schema type/range check cannot
// express: characters that could break out of the field they are stored in.
// This document itself never reaches a shell or a config file the way the
// mosquitto bridge config does, but the client_id and discovery_prefix are
// used to build MQTT topic filters, so control characters and stray '/'
// segments are rejected the same defensive way.
func validateMQTT(value MQTTConfig) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, mqttSchema); err != nil {
		return err
	}
	if value.Host != "" && !isCleanHost(value.Host) {
		return uierror.New("error.mqtt_rejected.host",
			"mqtt: host must not contain whitespace, control characters or slashes",
			nil)
	}
	if value.ClientID != "" && !mqttClientIDPattern.MatchString(value.ClientID) {
		return uierror.New("error.mqtt_rejected.client_id",
			"mqtt: client_id must match ^[A-Za-z0-9._-]{1,64}$",
			nil)
	}
	if hasControlChars(value.Username) {
		return uierror.New("error.mqtt_rejected.username",
			"mqtt: username must not contain control characters",
			nil)
	}
	if err := validateDiscoveryPrefix(value.DiscoveryPrefix); err != nil {
		return err
	}
	return nil
}

var mqttClientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func isCleanHost(value string) bool {
	if len(value) > 253 {
		return false
	}
	for _, r := range value {
		if r <= 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func hasControlChars(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validateDiscoveryPrefix(value string) error {
	if value == "" {
		return uierror.New("error.mqtt_rejected.discovery_prefix_empty",
			"mqtt: discovery_prefix must not be empty",
			nil)
	}
	if strings.HasPrefix(value, "/") || strings.HasSuffix(value, "/") {
		return uierror.New("error.mqtt_rejected.discovery_prefix_slash",
			"mqtt: discovery_prefix must not start or end with '/'",
			nil)
	}
	if strings.ContainsAny(value, "#+ \t\r\n") {
		return uierror.New("error.mqtt_rejected.discovery_prefix_wildcard",
			"mqtt: discovery_prefix must not contain '#', '+' or whitespace",
			nil)
	}
	if hasControlChars(value) {
		return uierror.New("error.mqtt_rejected.discovery_prefix_control",
			"mqtt: discovery_prefix must not contain control characters",
			nil)
	}
	return nil
}

// cloneBridgeConfig deep-copies a BridgeConfig so LoadBridge can hand out a
// cached value without callers being able to mutate the Store's copy
// through slices, same reasoning as cloneDeviceMap.
func cloneBridgeConfig(value BridgeConfig) BridgeConfig {
	connections := make([]BridgeConnection, len(value.Connections))
	for i, connection := range value.Connections {
		connections[i] = connection
		connections[i].Topics = append([]BridgeTopic(nil), connection.Topics...)
	}
	return BridgeConfig{Connections: connections}
}

func (s *Store) LoadBridge() (BridgeConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bridgeLoaded {
		return cloneBridgeConfig(s.bridgeValue), nil
	}
	var value BridgeConfig
	if err := s.loadJSONLocked("bridge.json", &value); errors.Is(err, os.ErrNotExist) {
		value = BridgeConfig{}
	} else if err != nil {
		return BridgeConfig{}, err
	}
	if value.Connections == nil {
		value.Connections = []BridgeConnection{}
	}
	if err := validateBridge(value); err != nil {
		return BridgeConfig{}, err
	}
	s.bridgeValue = cloneBridgeConfig(value)
	s.bridgeLoaded = true
	return cloneBridgeConfig(value), nil
}

func (s *Store) SaveBridge(value BridgeConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if value.Connections == nil {
		value.Connections = []BridgeConnection{}
	}
	if err := validateBridge(value); err != nil {
		return err
	}
	if err := s.saveJSONLocked("bridge.json", value); err != nil {
		return err
	}
	s.bridgeValue = cloneBridgeConfig(value)
	s.bridgeLoaded = true
	return nil
}

func (s *Store) BridgeRevisions() ([]Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revisionsLocked("bridge")
}

func (s *Store) ReadBridgeRevision(revision string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readRevisionLocked("bridge", revision)
}

func (s *Store) RestoreBridge(revision string) (BridgeConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := s.readRevisionLocked("bridge", revision)
	if err != nil {
		return BridgeConfig{}, err
	}
	var value BridgeConfig
	if err := json.Unmarshal(data, &value); err != nil {
		return BridgeConfig{}, fmt.Errorf("bridge revision %q: invalid JSON: %w", revision, err)
	}
	if value.Connections == nil {
		value.Connections = []BridgeConnection{}
	}
	if err := validateBridge(value); err != nil {
		return BridgeConfig{}, err
	}
	if err := s.saveJSONLocked("bridge.json", value); err != nil {
		return BridgeConfig{}, err
	}
	s.bridgeValue = cloneBridgeConfig(value)
	s.bridgeLoaded = true
	return value, nil
}

// bridgeNamePattern matches connection names and remote client IDs - the
// same shape as an MQTT client ID, since both end up as bare tokens in a
// Mosquitto directive line with no quoting available.
var bridgeNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// bridgeTopicPattern is intentionally narrower than a full MQTT topic
// filter: it is the actual injection defense for the rendered `topic` line,
// on top of the '#'-placement and control-character checks below.
var bridgeTopicPattern = regexp.MustCompile(`^[A-Za-z0-9/_+#.-]+$`)

const maxBridgeConnections = 1

// validateBridge rejects anything the JSON schema's type/range checks
// cannot express: the actual injection defense for the rendered
// bridge.conf. Every string field that ends up in the file is checked for
// control characters/newlines here, on top of the schema's structural
// checks - see the doc comment on validateMQTT for the same reasoning.
func validateBridge(value BridgeConfig) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, bridgeSchema); err != nil {
		return err
	}
	if len(value.Connections) > maxBridgeConnections {
		return uierror.New("error.bridge_rejected.max_connections",
			fmt.Sprintf("bridge: only %d connection(s) are supported today", maxBridgeConnections),
			map[string]any{"max": maxBridgeConnections})
	}
	for _, connection := range value.Connections {
		if err := validateBridgeConnection(connection); err != nil {
			return err
		}
	}
	return nil
}

func validateBridgeConnection(value BridgeConnection) error {
	if !bridgeNamePattern.MatchString(value.Name) {
		return uierror.New("error.bridge_rejected.name",
			"bridge: name must match ^[A-Za-z0-9._-]{1,64}$",
			nil)
	}
	if !bridgeNamePattern.MatchString(value.RemoteClientID) {
		return uierror.New("error.bridge_rejected.remote_client_id",
			"bridge: remote_client_id must match ^[A-Za-z0-9._-]{1,64}$",
			nil)
	}
	if value.Address == "" || !isCleanHost(value.Address) {
		return uierror.New("error.bridge_rejected.address",
			"bridge: address must not be empty, contain whitespace, control characters or slashes",
			nil)
	}
	if hasControlChars(value.RemoteUsername) {
		return uierror.New("error.bridge_rejected.remote_username",
			"bridge: remote_username must not contain control characters",
			nil)
	}
	if len(value.Topics) == 0 {
		return uierror.New("error.bridge_rejected.topics_empty",
			"bridge: at least one topic is required",
			nil)
	}
	if len(value.Topics) > 32 {
		return uierror.New("error.bridge_rejected.topics_max",
			"bridge: at most 32 topics are supported",
			nil)
	}
	for _, topic := range value.Topics {
		if err := validateBridgeTopic(topic); err != nil {
			return err
		}
	}
	return nil
}

func validateBridgeTopic(value BridgeTopic) error {
	if value.Pattern == "" || !bridgeTopicPattern.MatchString(value.Pattern) {
		return uierror.New("error.bridge_rejected.topic_pattern",
			"bridge: topic pattern must only contain [A-Za-z0-9/_+#.-] and must not be empty",
			nil)
	}
	if value.Pattern == "#" {
		return uierror.New("error.bridge_rejected.topic_wildcard",
			"bridge: topic pattern must not be the bare broker-wide wildcard '#'",
			nil)
	}
	for i, segment := range strings.Split(value.Pattern, "/") {
		if strings.Contains(segment, "#") && (segment != "#" || i != len(strings.Split(value.Pattern, "/"))-1) {
			return uierror.New("error.bridge_rejected.topic_hash_position",
				"bridge: '#' is only allowed as the last topic segment",
				nil)
		}
	}
	switch value.Direction {
	case "in", "out", "both":
	default:
		return uierror.New("error.bridge_rejected.direction",
			"bridge: direction must be one of in, out, both",
			nil)
	}
	if value.QoS < 0 || value.QoS > 2 {
		return uierror.New("error.bridge_rejected.qos",
			"bridge: qos must be between 0 and 2",
			nil)
	}
	if hasControlChars(value.Comment) {
		return uierror.New("error.bridge_rejected.comment",
			"bridge: comment must not contain control characters",
			nil)
	}
	return nil
}

// ValidateBridgeConnection re-runs the field-level BridgeConnection checks
// outside of Store.SaveBridge/LoadBridge. internal/mqttbridge calls this as
// defense in depth immediately before rendering, on top of the validation
// already performed on every path that reads or writes bridge.json.
func ValidateBridgeConnection(value BridgeConnection) error {
	return validateBridgeConnection(value)
}

// BridgeAddressWarningKey returns the localization key for the address warning,
// or an empty string if there is no warning. Contains the only copy of the IP
// classification logic.
func BridgeAddressWarningKey(address string) string {
	host := address
	if h, _, err := net.SplitHostPort(address); err == nil {
		host = h
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.To4() == nil {
		return "bridge.address_warning.not_ipv4"
	}
	v4 := ip.To4()
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return ""
	}
	if ip.IsPrivate() {
		return ""
	}
	return "bridge.address_warning.outside_tailnet"
}

// BridgeAddressWarning returns a non-fatal hint (not a validation error)
// when an address is neither a Tailscale CGNAT address (100.64.0.0/10) nor
// an RFC1918 private address - the bridge is meant to run inside the
// Tailnet. Empty means no warning. Derives the text from the key returned
// by BridgeAddressWarningKey.
func BridgeAddressWarning(address string) string {
	key := BridgeAddressWarningKey(address)
	texts := map[string]string{
		"bridge.address_warning.not_ipv4":        "Die Adresse ist keine erkennbare IPv4-Adresse. Die Warnung gilt nur für Tailscale- und private Adressen.",
		"bridge.address_warning.outside_tailnet": "Die Adresse liegt weder im Tailscale-Bereich (100.64.0.0/10) noch in einem privaten Netz (RFC 1918). Die Bridge erwartet eine Verbindung im Tailnet.",
	}
	return texts[key]
}

func (s *Store) loadJSONLocked(name string, target any) error {
	data, err := os.ReadFile(filepath.Join(s.dir, name))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, target); err != nil {
		return fmt.Errorf("%s: invalid JSON: %w", name, err)
	}
	return nil
}

// revisionLimit begrenzt, wie viele Revisionen je Dokument aufbewahrt
// werden. Das Zielgeraet ist ein Raspberry Pi mit SD-Karte; ohne Grenze
// wuechse revisions/ mit jedem Speichervorgang unbegrenzt weiter.
const revisionLimit = 20

// pruneRevisionsLocked entfernt die aeltesten Revisionen, bis hoechstens
// revisionLimit uebrig sind. revisionsLocked liefert nach Namen sortiert,
// und die Namen sind UTC-Zeitstempel - die aeltesten stehen also vorn.
func (s *Store) pruneRevisionsLocked(name string) error {
	revisions, err := s.revisionsLocked(name)
	if err != nil {
		return err
	}
	for i := 0; i+revisionLimit < len(revisions); i++ {
		if err := os.Remove(revisions[i].Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *Store) saveJSONLocked(name string, value any) error {
	path := filepath.Join(s.dir, name)
	old, err := os.ReadFile(path)
	if err == nil {
		revisionDir := filepath.Join(s.dir, "revisions", name[:len(name)-len(filepath.Ext(name))])
		if err := os.MkdirAll(revisionDir, 0750); err != nil {
			return err
		}
		revision := filepath.Join(revisionDir, time.Now().UTC().Format("2006-01-02T15-04-05.000000000Z")+".json")
		if err := atomicWrite(revision, old); err != nil {
			return err
		}
		if err := s.pruneRevisionsLocked(name[:len(name)-len(filepath.Ext(name))]); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(path, data)
}

func validateSettings(value Settings) error {
	value = normalizeSettings(value)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return config.ValidateDocument(data, settingsSchema)
}

func normalizeSettings(value Settings) Settings {
	// Legacy stores may still hold the retired "analysis" view. The device
	// modal now covers what that view did, so fold it into the control tiles
	// before the schema (enum: control|compact) rejects it.
	if value.DeviceViewMode == "analysis" {
		value.DeviceViewMode = DeviceViewModeControl
	}
	if value.DeviceViewMode == "" {
		value.DeviceViewMode = DeviceViewModeCompact
	}
	if value.Theme == "" {
		value.Theme = ThemeMint
	}
	if value.NumberFormat == "" {
		value.NumberFormat = numfmt.FormatAuto
	}
	if value.NumberGrouping == "" {
		value.NumberGrouping = numfmt.GroupingMatch
	}
	if value.LiveUpdateIntervalSeconds == 0 {
		value.LiveUpdateIntervalSeconds = Default().LiveUpdateIntervalSeconds
	}
	if value.WidePanels == nil {
		value.WidePanels = Default().WidePanels
	}
	if value.HistorySampleIntervalSeconds == 0 {
		value.HistorySampleIntervalSeconds = Default().HistorySampleIntervalSeconds
	}
	if value.HistoryRetentionMode == "" {
		value.HistoryRetentionMode = HistoryRetentionModeTime
	}
	if value.HistoryRetentionHours == 0 {
		value.HistoryRetentionHours = Default().HistoryRetentionHours
	}
	if value.HistoryBudgetMB == 0 {
		value.HistoryBudgetMB = Default().HistoryBudgetMB
	}
	if value.HistoryRawWindowHours == 0 {
		value.HistoryRawWindowHours = Default().HistoryRawWindowHours
	}
	if value.HistoryMinuteWindowDays == 0 {
		value.HistoryMinuteWindowDays = Default().HistoryMinuteWindowDays
	}
	if value.EnergyStatsRecording == "" {
		value.EnergyStatsRecording = EnergyStatsRecordingAlways
	}
	if value.ChangelogHistory == "" {
		value.ChangelogHistory = ChangelogHistoryRecent
	}
	if value.LearningProfileDays == 0 {
		value.LearningProfileDays = LearningProfileDaysDefault
	}
	if value.LearningLevel == "" {
		value.LearningLevel = LearningLevelAuto
	}
	if value.LearningMinutesMode == "" {
		value.LearningMinutesMode = LearningMinutesAuto
	}
	if value.LearningMinutesLocation == "" {
		value.LearningMinutesLocation = LearningMinutesAuto
	}
	if value.LearningMinutesDays == 0 {
		value.LearningMinutesDays = LearningMinutesDaysDefault
	}
	if value.LearningExcludedDevices == nil {
		value.LearningExcludedDevices = []string{}
	}
	value.LearningAcknowledged = uniqueStrings(value.LearningAcknowledged)
	value.AutomationOutdoorEntity = strings.TrimSpace(value.AutomationOutdoorEntity)
	value.DashboardTitle = strings.TrimSpace(value.DashboardTitle)
	value.DashboardSubtitle = strings.TrimSpace(value.DashboardSubtitle)
	if value.HistoryExtraEntities == nil {
		value.HistoryExtraEntities = []string{}
	}
	if value.HistoryViews == nil {
		value.HistoryViews = []HistoryView{}
	}
	// Ein fester Bereich braucht beide Grenzen in der richtigen Reihenfolge.
	// Fehlt eine, gilt die Sicht als relativ - range_hours ist ja immer da.
	value.HistoryViews = append(make([]HistoryView, 0, len(value.HistoryViews)), value.HistoryViews...)
	for index := range value.HistoryViews {
		view := &value.HistoryViews[index]
		if view.RangeMode == HistoryRangeModeCustom && view.RangeFrom > 0 && view.RangeTo > view.RangeFrom {
			continue
		}
		if view.RangeMode == HistoryRangeModeCustom {
			view.RangeMode = HistoryRangeModeRelative
		}
		view.RangeFrom, view.RangeTo = 0, 0
	}
	return value
}

// uniqueStrings keeps the first occurrence of every entry and never returns nil.
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func normalizeEnergy(value EnergyConfig) EnergyConfig {
	if value.Assignments == nil {
		value.Assignments = map[string]energy.Assignment{}
	}
	value = migrateCombinedLoadMode(value)
	value.Interpretation = value.Interpretation.Normalized()
	// Channel gilt nur fuer den Schaltkanal. Andere Rollen verlieren es,
	// damit ein altes Feld nie in der gespeicherten Datei landet.
	assignments := make(map[string]energy.Assignment, len(value.Assignments))
	for id, assignment := range value.Assignments {
		if assignment.Role != energy.RoleSwitch {
			assignment.Channel = 0
		}
		assignments[id] = assignment
	}
	value.Assignments = assignments
	// A reference point of a measurement chain has no role of its own: its
	// power is already in the counting point. Scale and invert stay. A
	// reference point without an entry gets one, so the heuristic does not
	// classify it again.
	for id := range value.Model().ReferencePoints() {
		assignment := value.Assignments[id]
		assignment.Role = ""
		value.Assignments[id] = assignment
	}
	// An entry with a stored role is shown by its role, so it never stays
	// hidden. Sorted and unique, so the file does not depend on request order.
	hidden := make([]string, 0, len(value.Hidden))
	for _, id := range value.Hidden {
		if id == "" || value.Assignments[id].Role != "" {
			continue
		}
		hidden = append(hidden, id)
	}
	slices.Sort(hidden)
	hidden = slices.Compact(hidden)
	if len(hidden) == 0 {
		hidden = nil
	}
	value.Hidden = hidden
	// Only the entities that still need a role: no entry with a role, not
	// hidden, not a chain point. Sorted and unique, like Hidden.
	chainPoints := map[string]bool{}
	for _, chain := range value.Chains {
		for _, point := range chain.Points {
			chainPoints[point] = true
		}
	}
	needed := make([]string, 0, len(value.RoleNeeded))
	for _, id := range value.RoleNeeded {
		if id == "" || value.Assignments[id].Role != "" || slices.Contains(value.Hidden, id) || chainPoints[id] {
			continue
		}
		needed = append(needed, id)
	}
	slices.Sort(needed)
	needed = slices.Compact(needed)
	if len(needed) == 0 {
		needed = nil
	}
	value.RoleNeeded = needed
	if len(value.Categories) == 0 {
		value.Categories = nil
	} else {
		categories := make(map[string]energy.Category, len(value.Categories))
		for id, category := range value.Categories {
			category.Icon = deviceiconname.Canonical(category.Icon)
			categories[id] = category
		}
		value.Categories = categories
	}
	if len(value.Groups) == 0 {
		value.Groups = nil
		return value
	}
	groups := make(map[string]energy.Group, len(value.Groups))
	for id, group := range value.Groups {
		if group.Members.Devices == nil {
			group.Members.Devices = []string{}
		}
		if group.Members.Groups == nil {
			group.Members.Groups = []string{}
		}
		groups[id] = group
	}
	value.Groups = groups
	return value
}

// migrateCombinedLoadMode baut den bis 2026-10 gueltigen Lastmodus
// "combined" um. Dort meinte die Rolle "load" einen gemessenen
// Teilverbraucher, seitdem immer den Hauszaehler. Jede gespeicherte
// load-Zuordnung wird deshalb eine eigene Verbraucher-Kategorie (so bleibt
// die Einzelanzeige erhalten), und der Modus wird auto. Nur per Heuristik
// erkannte load-Entitaeten stehen nicht in den Zuordnungen und bleiben
// Hauszaehler. Ohne "combined" kehrt die Funktion unveraendert zurueck.
func migrateCombinedLoadMode(value EnergyConfig) EnergyConfig {
	if value.Interpretation.LoadMode != energy.LegacyLoadModeCombined {
		return value
	}
	value.Interpretation.LoadMode = energy.LoadModeAuto
	var entityIDs []string
	for id, assignment := range value.Assignments {
		if assignment.Role == energy.RoleLoad {
			entityIDs = append(entityIDs, id)
		}
	}
	if len(entityIDs) == 0 {
		return value
	}
	sort.Strings(entityIDs)
	categories := make(map[string]energy.Category, len(value.Categories)+len(entityIDs))
	for id, category := range value.Categories {
		categories[id] = category
	}
	assignments := make(map[string]energy.Assignment, len(value.Assignments))
	for id, assignment := range value.Assignments {
		assignments[id] = assignment
	}
	for i, entityID := range entityIDs {
		categoryID := uniqueCategoryID(categories, "gemessen_"+energyIDSlug(entityID))
		categories[categoryID] = energy.Category{
			Label: entityID,
			Base:  energy.CategoryConsumer,
			Color: fmt.Sprintf("cat_%d", i%6+1),
			Icon:  deviceiconname.Prefix + "plug-smart",
		}
		assignment := assignments[entityID]
		assignment.Role = energy.Role("custom:" + categoryID)
		assignments[entityID] = assignment
	}
	value.Assignments = assignments
	value.Categories = categories
	return value
}

var energyIDInvalid = regexp.MustCompile(`[^a-z0-9_]+`)

// energyIDSlug macht aus einer Entitaets-ID den Teil einer Kategorie-ID
// (^[a-z0-9_]+$, hoechstens 40 Zeichen). Bleibt nichts uebrig, heisst er
// "verbraucher".
func energyIDSlug(text string) string {
	slug := strings.Trim(energyIDInvalid.ReplaceAllString(strings.ToLower(text), "_"), "_")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "_")
	}
	if slug == "" {
		return "verbraucher"
	}
	return slug
}

// uniqueCategoryID haengt _2, _3, ... an, bis id frei ist.
func uniqueCategoryID(categories map[string]energy.Category, id string) string {
	if _, taken := categories[id]; !taken {
		return id
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s_%d", id, n)
		if _, taken := categories[candidate]; !taken {
			return candidate
		}
	}
}

func validateEnergy(value EnergyConfig) error {
	value = normalizeEnergy(value)
	// Before the schema: its maximum would reject 17 as a generic error,
	// and the channel needs the typed key the catalogs translate.
	for _, assignment := range value.Assignments {
		if assignment.Channel < 0 || assignment.Channel > 16 {
			return energyRejected("channel_invalid", fmt.Sprintf("energy: channel %d is outside 1 to 16", assignment.Channel), map[string]any{"channel": assignment.Channel})
		}
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, energySchema); err != nil {
		return err
	}
	// config.ValidateDocument does not evaluate the schema of
	// additionalProperties, so the assignment values are checked here.
	for id, assignment := range value.Assignments {
		if assignment.Scale < 0 || assignment.CapacityKWh < 0 {
			return fmt.Errorf("assignment %q has a negative scale or capacity", id)
		}
	}
	if err := validateEnergyModel(value); err != nil {
		return err
	}
	return value.Interpretation.Validate()
}

var energyIDPattern = regexp.MustCompile(`^[a-z0-9_]+$`)

var standardEnergyRoles = map[energy.Role]bool{
	"": true, energy.RolePV: true, energy.RoleBattery: true, energy.RoleBatteryCharge: true, energy.RoleBatteryDischarge: true,
	energy.RoleGrid: true, energy.RoleGridImport: true, energy.RoleGridExport: true, energy.RoleLoad: true,
	energy.RoleWallbox: true, energy.RoleHeatPump: true, energy.RoleBatterySoC: true,
	energy.RoleSwitch: true,
}

func energyRejected(name, text string, params map[string]any) error {
	return uierror.New("error.energy_roles_rejected."+name, text, params)
}

// validateEnergyModel covers what the schema validator cannot express:
// the allowed role values, ids, category references, unique group
// membership, cycles and nested group roles. Member roles need the
// registry and are checked in internal/httpapi (energy.ValidateMemberRoles).
func validateEnergyModel(value EnergyConfig) error {
	for _, ids := range [][]string{mapKeys(value.Categories), mapKeys(value.Groups), mapKeys(value.Chains)} {
		for _, id := range ids {
			if !energyIDPattern.MatchString(id) {
				return energyRejected("id_invalid", fmt.Sprintf("energy: invalid id %q", id), map[string]any{"id": id})
			}
		}
	}
	checkRole := func(role energy.Role) error {
		if standardEnergyRoles[role] {
			return nil
		}
		id, ok := role.CategoryID()
		if !ok {
			return energyRejected("role_unknown", fmt.Sprintf("energy: unknown role %q", role), map[string]any{"role": string(role)})
		}
		if _, known := value.Categories[id]; !known {
			return energyRejected("category_unknown", fmt.Sprintf("energy: unknown category %q", id), map[string]any{"category": id})
		}
		return nil
	}
	for _, assignment := range value.Assignments {
		if err := checkRole(assignment.Role); err != nil {
			return err
		}
	}
	if err := validateChains(value.Chains); err != nil {
		return err
	}
	memberOf := map[string]string{}
	for _, id := range mapKeys(value.Groups) {
		group := value.Groups[id]
		if group.Role != "" {
			if err := checkRole(group.Role); err != nil {
				return err
			}
			categoryID, isCustom := group.Role.CategoryID()
			if !isCustom || value.Categories[categoryID].Base != energy.CategoryConsumer {
				return energyRejected("group_role_invalid", fmt.Sprintf("energy: group %q needs a consumer category as role", id), map[string]any{"group": group.Label})
			}
		}
		for _, device := range group.Members.Devices {
			if other, taken := memberOf["device:"+device]; taken && other != id {
				return energyRejected("group_duplicate_member", fmt.Sprintf("energy: %q is in two groups", device), map[string]any{"member": device})
			}
			memberOf["device:"+device] = id
		}
		for _, child := range group.Members.Groups {
			if _, known := value.Groups[child]; !known {
				return energyRejected("group_unknown_member", fmt.Sprintf("energy: group %q lists unknown group %q", id, child), map[string]any{"group": group.Label, "member": child})
			}
			if other, taken := memberOf["group:"+child]; taken && other != id {
				return energyRejected("group_duplicate_member", fmt.Sprintf("energy: %q is in two groups", child), map[string]any{"member": child})
			}
			memberOf["group:"+child] = id
		}
	}
	for _, id := range mapKeys(value.Groups) {
		seen := map[string]bool{id: true}
		for current := "group:" + id; ; {
			parent, ok := memberOf[current]
			if !ok {
				break
			}
			if seen[parent] {
				return energyRejected("group_cycle", fmt.Sprintf("energy: groups around %q form a cycle", id), map[string]any{"group": value.Groups[id].Label})
			}
			seen[parent] = true
			current = "group:" + parent
		}
	}
	for _, id := range mapKeys(value.Groups) {
		group := value.Groups[id]
		if group.Role == "" {
			continue
		}
		for current := "group:" + id; ; {
			parent, ok := memberOf[current]
			if !ok {
				break
			}
			if value.Groups[parent].Role != "" {
				return energyRejected("group_nested_role", fmt.Sprintf("energy: group %q with a role sits in group %q with a role", id, parent),
					map[string]any{"group": group.Label, "parent": value.Groups[parent].Label})
			}
			current = "group:" + parent
		}
	}
	return nil
}

// validateChains checks each measurement chain: a name, at least two
// measuring points, no entity in two chains or twice in one, a counting
// point among the points, a known direction and valid tolerances.
func validateChains(chains map[string]energy.Chain) error {
	owner := map[string]string{}
	for _, id := range mapKeys(chains) {
		chain := chains[id]
		if strings.TrimSpace(chain.Label) == "" {
			return energyRejected("chain_label_missing", fmt.Sprintf("energy: chain %q has no label", id), map[string]any{"chain": chain.Label})
		}
		if len(chain.Points) < 2 {
			return energyRejected("chain_too_few_points", fmt.Sprintf("energy: chain %q has fewer than two points", chain.Label), map[string]any{"chain": chain.Label})
		}
		for _, point := range chain.Points {
			if _, taken := owner[point]; taken {
				return energyRejected("chain_point_taken", fmt.Sprintf("energy: %q is in two chains", point), map[string]any{"chain": chain.Label, "entity": point})
			}
			owner[point] = id
		}
		counted := false
		for _, point := range chain.Points {
			if point == chain.Counting {
				counted = true
			}
		}
		if !counted {
			return energyRejected("chain_counting_invalid", fmt.Sprintf("energy: chain %q counts %q, which is no point of it", chain.Label, chain.Counting), map[string]any{"chain": chain.Label})
		}
		switch chain.Direction {
		case "", energy.ChainDirectionAuto, energy.ChainDirectionReversed, energy.ChainDirectionFixedDown, energy.ChainDirectionFixedUp:
		default:
			return energyRejected("chain_direction_invalid", fmt.Sprintf("energy: chain %q has direction %q", chain.Label, chain.Direction), map[string]any{"chain": chain.Label})
		}
		for _, tolerance := range chain.Tolerances {
			if !validChainTolerance(chain.Points, tolerance) {
				return energyRejected("chain_tolerance_invalid", fmt.Sprintf("energy: chain %q has an invalid tolerance between %q and %q", chain.Label, tolerance.A, tolerance.B), map[string]any{"chain": chain.Label})
			}
		}
	}
	return nil
}

// validChainTolerance reports whether a tolerance names two adjacent points of
// the chain, sets W or Pct and sets no negative value.
func validChainTolerance(points []string, t energy.ChainTolerance) bool {
	i, j := slices.Index(points, t.A), slices.Index(points, t.B)
	if i < 0 || j < 0 || (i-j != 1 && j-i != 1) {
		return false
	}
	if t.W == nil && t.Pct == nil {
		return false
	}
	return (t.W == nil || *t.W >= 0) && (t.Pct == nil || *t.Pct >= 0)
}

// mapKeys returns the keys sorted, so the first reported error does not
// depend on map iteration order.
func mapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func validateLayout(value Layout) error {
	value = normalizeLayout(value)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := config.ValidateDocument(data, layoutSchema); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, page := range value.Pages {
		if page.ID == "" {
			return errors.New("layout pages require id")
		}
		if seen[page.ID] {
			return fmt.Errorf("duplicate layout page %q", page.ID)
		}
		seen[page.ID] = true
		for _, group := range page.Groups {
			if group.ID == "" || group.Name == "" {
				return errors.New("layout groups require id and name")
			}
			for _, item := range group.Items {
				if item.ID == "" || item.Type == "" {
					return errors.New("layout items require id and type")
				}
				if seen[item.ID] {
					return fmt.Errorf("duplicate layout item %q", item.ID)
				}
				seen[item.ID] = true
				card, known := CardTypeFor(item.Type)
				if !known {
					return fmt.Errorf("layout item %q has unknown type %q", item.ID, item.Type)
				}
				if spanTracks(item.Span) < card.MinSpan {
					return fmt.Errorf("layout item %q (%s) needs span %d or more, got %q",
						item.ID, item.Type, card.MinSpan, item.Span)
				}
			}
		}
	}
	return nil
}

func normalizeLayout(value Layout) Layout {
	migrate := value.Version < 3
	value.Version = 3
	if value.Pages == nil {
		value.Pages = []Page{}
	}
	for pageIndex := range value.Pages {
		if value.Pages[pageIndex].Name == "Übersicht" {
			value.Pages[pageIndex].Name = ""
		}
		if value.Pages[pageIndex].Groups == nil {
			value.Pages[pageIndex].Groups = []Group{}
		}
		for groupIndex := range value.Pages[pageIndex].Groups {
			group := &value.Pages[pageIndex].Groups[groupIndex]
			if group.Items == nil {
				group.Items = []Item{}
			}
			for _, entityID := range group.EntityIDs {
				entityCard, _ := CardTypeFor("entity_value")
				group.Items = append(group.Items, Item{
					ID:      "entity:" + entityID,
					Type:    "entity_value",
					Ref:     entityID,
					Span:    entityCard.DefaultSpan,
					Visible: true,
				})
			}
			group.EntityIDs = nil
			for itemIndex := range group.Items {
				item := &group.Items[itemIndex]
				// Der Kartentyp "entity" ist abgeschafft (Spec 2026-08-23,
				// Abschnitt 4): auf dem Dashboard zeigte er Quelle,
				// Freshness und Zuletzt-gesehen - Diagnosefelder an der
				// Werkstattwand -, und er war die letzte Karte, deren Wert
				// nur der volle Fragment-Tausch nachzog. entity_value
				// leistet auf demselben Ref strikt dasselbe besser. Die
				// Umschrift steht hier und nur hier: LoadLayout, SaveLayout,
				// RestoreLayout und validateLayout laufen alle durch
				// normalizeLayout, also erreicht der alte Typ weder das
				// Schema-Enum noch ein Template.
				if item.Type == "entity" {
					item.Type = "entity_value"
				}
				if item.ID == "" {
					item.ID = item.Type + ":" + item.Ref
				}
				if item.Span == "" {
					card, _ := CardTypeFor(item.Type)
					item.Span = card.DefaultSpan
				}
				if item.Type == "energy_flow" {
					if item.FlowScale == "" {
						item.FlowScale = "width"
					}
					// Wie FlowScale: nur Leerstrings (fehlendes Feld) werden
					// befuellt, ein ungueltiger Wert bleibt stehen und faellt
					// validateLayout()'s Schema-Enum zum Opfer statt still
					// korrigiert zu werden.
					if item.SpeedReferenceMode == "" {
						item.SpeedReferenceMode = EnergyFlowSpeedReferenceModeRelative
					}
					if item.SpeedReferenceWatts <= 0 {
						item.SpeedReferenceWatts = 1000
					}
				} else {
					item.FlowScale = ""
					item.SpeedReferenceMode = ""
					item.SpeedReferenceWatts = 0
				}
				if item.Type == "entity_group" {
					if item.Title == "Entitäten" {
						item.Title = ""
					}
					if item.EntityRefs == nil {
						item.EntityRefs = []string{}
					}
				} else {
					// history_view traegt einen freien Titel wie entity_group,
					// aber keine Entitaeten. Ob er bleibt, entscheidet
					// normalizeEnergyGraphicOptions (nur ohne Ref).
					if item.Type != "history_view" {
						item.Title = ""
					}
					// device: die kompakte Kachel darf bis zu drei Entitaeten
					// ihres Geraets fest zeigen (entity_refs, dasselbe Feld wie
					// entity_group). Leer heisst "priorityEntities-Automatik" -
					// deshalb kein []string{} wie bei entity_group, sondern nil.
					// Jeder andere Typ und die Detailkachel tragen die Auswahl
					// nicht, also weg damit.
					if item.Type == "device" && item.Display == "compact" && len(item.EntityRefs) > 0 {
						if len(item.EntityRefs) > 3 {
							item.EntityRefs = item.EntityRefs[:3]
						}
					} else {
						item.EntityRefs = nil
					}
				}
				// Zwei Typen mit Darstellungsvarianten, als eine if/else-if/else-Kette:
				// nur der "sonst"-Zweig leert Display, und der steht damit fuer
				// battery_status gar nicht erst zur Wahl. Eine fruehere Fassung
				// setzte beide als getrennte if-Bloecke - der device-Block hat dann
				// jedes fremde Display schon geleert, bevor der battery_status-Block
				// seinen eigenen Default darauf setzen konnte, und verlor damit eine
				// bereits gewaehlte "trajectory".
				if item.Type == "device" {
					if item.Display == "" {
						item.Display = "detail"
					}
				} else if item.Type == "battery_status" {
					defaultString(&item.Display, []string{"column", "trajectory"}, "column")
				} else {
					item.Display = ""
				}
				normalizeEnergyGraphicOptions(item)
			}
			if migrate {
				migrateToFlow(group.Items)
			}
		}
	}
	return value
}

// defaultString setzt *field auf def, wenn es leer oder nicht der erlaubten
// Menge zugehoerig ist - ein unbekannter Wert (z.B. aus einem aelteren
// Enum-Stand) faellt damit auf den Default zurueck statt einen ungueltigen
// Wert durchzureichen.
func defaultString(field *string, allowed []string, def string) {
	for _, v := range allowed {
		if *field == v {
			return
		}
	}
	*field = def
}

// normalizeEnergyGraphicOptions setzt die Konfigurationsoptionen der sechs
// Energiegrafiken-Alternativen auf ihren Typ-Default, sobald item.Type
// passt, und leert sie sonst - dasselbe Muster wie FlowScale fuer
// energy_flow. Siehe docs/dashboard/overview-cards.md.
func normalizeEnergyGraphicOptions(item *Item) {
	if item.Type == "energy_band" {
		defaultString(&item.HeightReference, []string{"fill", "abs"}, "fill")
		defaultString(&item.ScaleMode, []string{"linear", "sqrt"}, "linear")
		defaultString(&item.Unit, []string{"auto", "w", "kw"}, "auto")
		defaultString(&item.BundleThreshold, []string{"0", "0.03", "0.08"}, "0")
	} else {
		item.HeightReference, item.ScaleMode, item.Unit, item.BundleThreshold = "", "", "", ""
	}

	if item.Type == "energy_band" || item.Type == "energy_ring" {
		defaultString(&item.Animate, []string{"on", "off"}, "on")
	} else if item.Type == "energy_schema" {
		defaultString(&item.Animate, []string{"on", "off"}, "off")
	} else {
		item.Animate = ""
	}

	if item.Type == "energy_ring" {
		defaultString(&item.KPI, []string{"autarkie", "eigen", "netz", "last"}, "autarkie")
		defaultString(&item.LabelMode, []string{"both", "pct", "abs"}, "both")
	} else {
		item.KPI, item.LabelMode = "", ""
	}

	if item.Type == "energy_board" {
		defaultString(&item.Sort, []string{"fixed", "power"}, "fixed")
		defaultString(&item.SparkWindow, []string{"15", "60", "off"}, "15")
		defaultString(&item.Dense, []string{"on", "off"}, "off")
		defaultString(&item.ShowInactive, []string{"on", "off"}, "on")
	} else {
		item.Sort, item.SparkWindow, item.Dense, item.ShowInactive = "", "", "", ""
	}

	// measured_split gab es bis 2026-10 (gemessene Teilverbraucher im Modus
	// combined). Alte Layouts tragen es noch, das Schema laesst es deshalb
	// zu, gespeichert wird es nie mehr.
	item.MeasuredSplit = ""

	if item.Type == "energy_day" {
		defaultString(&item.DisplayMode, []string{"mirror", "supply", "demand"}, "mirror")
		defaultString(&item.ShowNow, []string{"on", "off"}, "on")
	} else {
		item.DisplayMode, item.ShowNow = "", ""
	}

	if item.Type == "energy_schema" {
		defaultString(&item.StrokeMode, []string{"power", "const"}, "power")
		defaultString(&item.EntityLabels, []string{"power", "entity"}, "power")
		defaultString(&item.DisplaySize, []string{"xs", "s", "m", "l", "xl"}, "m")
	} else {
		item.StrokeMode, item.EntityLabels, item.DisplaySize = "", "", ""
	}

	// hide_inactive: energy_schema blendet inaktive Abzweige aus, energy_flow
	// inaktive Verbraucher in der Lasten-Kachel (siehe energy-flow.js
	// loadConsumers()).
	if item.Type == "energy_schema" || item.Type == "energy_flow" {
		defaultString(&item.HideInactive, []string{"on", "off"}, "off")
	} else {
		item.HideInactive = ""
	}

	if item.Type == "energy_status" {
		defaultString(&item.BeamSpan, []string{"3000", "6000", "11000"}, "6000")
		defaultString(&item.ShowAdvice, []string{"on", "off"}, "on")
	} else {
		item.BeamSpan, item.ShowAdvice = "", ""
	}

	// Nur die Trajektorie hat eine Zeitachse. BatteryWindow faellt bei
	// Unbekanntem auf "6", BatteryProjectionWindow auf "" (folgt dem
	// Fenster) - anders als die uebrigen Optionen ist "" hier ein gueltiger
	// Wert und kein "noch nicht gesetzt".
	if item.Type == "battery_status" && item.Display == "trajectory" {
		defaultString(&item.BatteryWindow, []string{"3", "6", "12", "24"}, "6")
		if item.BatteryProjectionWindow != "" {
			defaultString(&item.BatteryProjectionWindow, []string{"3", "6", "12", "24"}, "")
		}
	} else {
		item.BatteryWindow, item.BatteryProjectionWindow = "", ""
	}

	// energy_stats: ein unbekannter Zeitraum faellt auf "nicht festgelegt",
	// unbekannte und doppelte Kennzahlen fallen weg, die Reihenfolge bleibt.
	if item.Type == "energy_stats" {
		if item.StatsPeriod != "" {
			defaultString(&item.StatsPeriod, []string{"day", "week", "month", "year"}, "")
		}
		item.StatsKPIs = normalizeStatsKPIs(item.StatsKPIs)
		defaultString(&item.StatsChart, []string{"on", "off"}, "off")
	} else {
		item.StatsPeriod, item.StatsKPIs, item.StatsChart = "", nil, ""
	}

	// device_map: jeder Schalter faellt auf seine Vorgabe, Stil und Breite
	// bleiben leer, wenn sie leer sind ("wie in der Device-Map"). Andere
	// Typen tragen keine Map-Felder.
	if item.Type == "device_map" {
		defaultString(&item.MapWiring, []string{"on", "off"}, "off")
		defaultString(&item.MapEnergy, []string{"on", "off"}, "on")
		defaultString(&item.MapBalance, []string{"on", "off"}, "on")
		defaultString(&item.MapData, []string{"on", "off"}, "off")
		defaultString(&item.MapRoleEdges, []string{"on", "off"}, "off")
		defaultString(&item.MapAutomationLinks, []string{"on", "off"}, "off")
		if item.MapEdgeStyle != "" {
			defaultString(&item.MapEdgeStyle, []string{"curved", "straight"}, "")
		}
		if item.MapWidth != "" {
			defaultString(&item.MapWidth, []string{"on", "off"}, "")
		}
		defaultString(&item.MapTap, []string{"none", "highlight", "modal"}, "highlight")
	} else {
		item.MapWiring, item.MapEnergy, item.MapBalance, item.MapData = "", "", "", ""
		item.MapRoleEdges, item.MapAutomationLinks, item.MapEdgeStyle, item.MapWidth, item.MapTap = "", "", "", "", ""
	}

	// history_view: gebunden (Ref gesetzt) liefert die Sicht Serien, Zeitraum,
	// Kennwert und Namen - die Kachel traegt nichts davon selbst. Ohne Ref
	// fuellt defaultString die beiden Enums, die Serienliste bleibt wie sie
	// ist (leer heisst alle aufgezeichneten).
	if item.Type == "history_view" && item.Ref == "" {
		defaultString(&item.HistoryRangeHours, []string{"1", "6", "24", "168", "720", "2160"}, "24")
		defaultString(&item.HistoryAggregate, []string{"avg", "min", "max"}, "avg")
		if len(item.HistorySeries) == 0 {
			item.HistorySeries = nil
		}
	} else {
		if item.Type == "history_view" {
			item.Title = ""
		}
		item.HistorySeries, item.HistoryRangeHours, item.HistoryAggregate = nil, "", ""
	}
}

// statsKPIs sind die Kennzahlen der Kachel energy_stats. Muss zu KPI in
// energy-stats-model.js passen.
var statsKPIs = []string{"consumption", "pv", "grid_import", "grid_export", "battery_charge", "battery_discharge", "autarky", "self_consumption"}

// normalizeStatsKPIs behaelt nur bekannte Kennzahlen, jede einmal, in der
// gewaehlten Reihenfolge. Leer bleibt nil, damit omitempty greift.
func normalizeStatsKPIs(ids []string) []string {
	var result []string
	for _, id := range ids {
		if !slices.Contains(statsKPIs, id) || slices.Contains(result, id) {
			continue
		}
		result = append(result, id)
	}
	return result
}

// migrateToFlow hebt eine Gruppe vom v2-Koordinatenraster auf das v3-
// Fliessraster: aus (y, x) wird Reihenfolge, aus w die Groessenklasse, h
// faellt weg. Loest migrateItemGeometry ab, das den umgekehrten Weg ging.
//
// Zu h: die heutigen Werte stammen fast ausnahmslos aus defaultItemHeight() -
// eine automatische Vergabe, keine Nutzerentscheidung. Sie mitzuschleppen
// wuerde den Ist-Zustand einfrieren und die inhaltsgetriebene Hoehe genau
// dort aushebeln, wo sie wirken soll. Der Preis ist, dass die Uebersicht nach
// der Migration anders aussieht als davor. Das ist gewollt (Spec F).
func migrateToFlow(items []Item) {
	// Stabil, damit v1-Dokumente - alle Items auf (0,0) - ihre
	// Dokumentreihenfolge behalten.
	sort.SliceStable(items, func(a, b int) bool {
		if items[a].Y != items[b].Y {
			return items[a].Y < items[b].Y
		}
		return items[a].X < items[b].X
	})
	for itemIndex := range items {
		item := &items[itemIndex]
		if item.W != 0 {
			item.Span = spanForWidth(item.W)
		}
		card, _ := CardTypeFor(item.Type)
		if spanTracks(item.Span) < card.MinSpan {
			item.Span = strconv.Itoa(card.MinSpan)
		}
		item.X, item.Y, item.W, item.H = 0, 0, 0, 0
	}
}

// spanForWidth uebersetzt eine v2-Breite in eine v3-Groessenklasse. 4 wird
// bewusst zu "full" und nicht zu "4": im v2-Raster *bedeutete* es "volle
// Breite", und die Absicht zu erhalten ist richtiger als die Zahl.
func spanForWidth(width int) string {
	if width >= 4 {
		return "full"
	}
	return strconv.Itoa(width)
}

// spanTracks liefert die Spurenzahl einer Groessenklasse fuer den Vergleich
// mit MinSpan. "full" belegt immer alle Spuren und erfuellt damit jedes
// Minimum - math.MaxInt waere ehrlicher, 99 ist lesbarer und liegt weit
// oberhalb jeder denkbaren Spurenzahl.
func spanTracks(span string) int {
	if span == "full" {
		return 99
	}
	tracks, err := strconv.Atoi(span)
	if err != nil {
		return 1
	}
	return tracks
}

func (s *Store) revisionsLocked(name string) ([]Revision, error) {
	dir := filepath.Join(s.dir, "revisions", name)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Revision{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]Revision, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		result = append(result, Revision{Name: entry.Name(), Path: path, Checksum: checksum(data), CreatedAt: info.ModTime()})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func (s *Store) readRevisionLocked(name, revision string) (json.RawMessage, error) {
	if revision == "" || filepath.Base(revision) != revision || !strings.HasSuffix(revision, ".json") {
		return nil, errors.New("invalid revision name")
	}
	return os.ReadFile(filepath.Join(s.dir, "revisions", name, revision))
}
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".dashboard-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}

func checksum(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
