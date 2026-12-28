package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
	"github.com/Developer-Simon/energy-node-dashboard/internal/uierror"
)

func TestStorePersistsSettingsAndLayout(t *testing.T) {
	store := NewStore(t.TempDir())
	if got, err := store.LoadSettings(); err != nil {
		t.Fatal(err)
	} else if !reflect.DeepEqual(got, Default()) {
		t.Fatalf("got %#v, want defaults", got)
	}
	if err := store.SaveSettings(Settings{HealthScoreThreshold: 30, SweepIntervalSeconds: 120, ShowRuntimeStatus: false}); err != nil {
		t.Fatal(err)
	}
	if got, err := store.LoadSettings(); err != nil {
		t.Fatal(err)
	} else if got.ShowRuntimeStatus {
		t.Fatal("runtime status unexpectedly enabled after saving false")
	}
	if err := store.SaveLayout(Layout{Pages: []Page{{ID: "overview", Name: "Overview", Groups: []Group{{ID: "main", Name: "Main"}}}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveLayout(Layout{Pages: []Page{{ID: "", Name: "invalid"}}}); err == nil {
		t.Fatal("expected invalid layout to be rejected")
	}
}

func TestPageWithEmptyNameValidates(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Pages: []Page{{ID: "overview", Name: "", Groups: []Group{{ID: "main", Name: "Main"}}}}}
	if err := store.SaveLayout(layout); err != nil {
		t.Fatalf("page with empty name should validate, got error: %v", err)
	}
}

func TestPageIDIsRequired(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Pages: []Page{{ID: "", Name: "Overview", Groups: []Group{{ID: "main", Name: "Main"}}}}}
	err := store.SaveLayout(layout)
	if err == nil {
		t.Fatal("page without ID should be rejected")
	}
}

func TestLoadLayoutNormalizesDefaultPageName(t *testing.T) {
	dir := t.TempDir()
	stored := `{"version":2,"pages":[{"id":"overview","name":"Übersicht","order":0,"groups":[{"id":"dashboard","name":"Dashboard","items":[]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(stored), 0600); err != nil {
		t.Fatal(err)
	}

	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}

	if layout.Pages[0].Name != "" {
		t.Fatalf("page with Name %q should be normalized to empty string", layout.Pages[0].Name)
	}
	if layout.Pages[0].ID != "overview" {
		t.Fatalf("page ID should remain %q, got %q", "overview", layout.Pages[0].ID)
	}
}

func TestLoadLayoutKeepsCustomPageNames(t *testing.T) {
	dir := t.TempDir()
	stored := `{"version":2,"pages":[{"id":"p1","name":"Custom Page","order":0,"groups":[{"id":"g1","name":"Group","items":[]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(stored), 0600); err != nil {
		t.Fatal(err)
	}

	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}

	if layout.Pages[0].Name != "Custom Page" {
		t.Fatalf("custom page name should remain unchanged, got %q", layout.Pages[0].Name)
	}
}

func TestLoadLayoutMigratesLegacyEntityIDs(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"pages":[{"id":"overview","name":"Overview","order":0,"groups":[{"id":"main","name":"Main","entity_ids":["sensor.power"]}]}],"favorites":[]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}

	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	if layout.Version != 3 || len(layout.Pages[0].Groups[0].Items) != 1 {
		t.Fatalf("migrated layout = %#v", layout)
	}
	item := layout.Pages[0].Groups[0].Items[0]
	if item.ID != "entity:sensor.power" || item.Type != "entity_value" || item.Ref != "sensor.power" || item.Span != "1" || !item.Visible {
		t.Fatalf("migrated item = %#v", item)
	}
}

// TestLoadLayoutMigratesEntityCardsToEntityValue deckt die Abschaffung des
// Kartentyps "entity" ab (Spec 2026-08-23, Abschnitt 4): ein gespeichertes
// Layout mit dieser Karte muss weiter laden - aber als Wert-Karte auf
// demselben Ref, damit niemand eine Kachel verliert. Nach dem Zurueckschreiben
// steht der alte Typ nirgends mehr im Dokument.
func TestLoadLayoutMigratesEntityCardsToEntityValue(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":3,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[
		{"id":"entity:ent1","type":"entity","ref":"ent1","span":"1","visible":true},
		{"id":"wert","type":"entity_value","ref":"ent2","span":"1","visible":true}
	]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	layout, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	items := layout.Pages[0].Groups[0].Items
	if len(items) != 2 {
		t.Fatalf("items = %#v, want 2", items)
	}
	if items[0].Type != "entity_value" || items[0].Ref != "ent1" || items[0].ID != "entity:ent1" {
		t.Fatalf("migrated item = %#v, want entity_value auf ent1 unter unveraenderter ID", items[0])
	}
	if items[1].Type != "entity_value" || items[1].Ref != "ent2" {
		t.Fatalf("bestehende Wert-Karte veraendert: %#v", items[1])
	}

	if err := store.SaveLayout(layout); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(dir + "/layout.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(written), `"type":"entity"`) {
		t.Fatalf("geschriebenes Dokument enthaelt weiterhin den Kartentyp entity: %s", written)
	}
}

// TestCardTypeForRejectsRemovedEntityType: der Typ ist aus dem Katalog raus.
// Damit weist validateLayout() ihn ab - erreichen kann ihn nichts mehr, weil
// jeder Validierungspfad ueber normalizeLayout() laeuft (siehe oben).
func TestCardTypeForRejectsRemovedEntityType(t *testing.T) {
	if _, ok := CardTypeFor("entity"); ok {
		t.Fatal("Kartentyp entity steht noch im Katalog")
	}
}

func TestSaveLayoutAcceptsAValidFlowScaleAndRejectsAnInvalidOne(t *testing.T) {
	base := func(flowScale string) Layout {
		return Layout{Pages: []Page{{
			ID: "overview", Name: "Overview", Order: 0,
			Groups: []Group{{ID: "main", Name: "Main", Items: []Item{
				{ID: "item", Type: "energy_flow", Span: "full", Visible: true, FlowScale: flowScale},
			}}},
		}}}
	}
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(base("speed")); err != nil {
		t.Fatalf("SaveLayout(flow_scale=speed) = %v, want nil", err)
	}
	if err := store.SaveLayout(base("bogus")); err == nil {
		t.Fatal("SaveLayout accepted an unknown flow_scale value")
	}
}

func TestStoreDefaultsMissingDeviceViewToCompact(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"health_score_threshold":3,"sweep_interval_seconds":300,"show_discovery_tooltips":true,"show_runtime_status":false}`
	if err := os.WriteFile(dir+"/settings.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if value.DeviceViewMode != DeviceViewModeCompact || value.ShowRuntimeStatus {
		t.Fatalf("migrated settings = %#v", value)
	}
}

func TestStoreMigratesLegacyAnalysisViewToControl(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"health_score_threshold":3,"sweep_interval_seconds":300,"show_discovery_tooltips":true,"show_runtime_status":true,"device_view_mode":"analysis"}`
	if err := os.WriteFile(dir+"/settings.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatalf("legacy analysis value must load, not error: %v", err)
	}
	if value.DeviceViewMode != DeviceViewModeControl {
		t.Fatalf("legacy analysis view should migrate to control, got %q", value.DeviceViewMode)
	}
}

func TestStoreRejectsUnknownDeviceViewMode(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveSettings(Settings{
		HealthScoreThreshold: 60, SweepIntervalSeconds: 300,
		ShowRuntimeStatus: true, DeviceViewMode: "unknown",
	}); err == nil {
		t.Fatal("unknown device view mode was accepted")
	}
}

func TestStorePersistsEnergyAssignments(t *testing.T) {
	store := NewStore(t.TempDir())
	want := EnergyConfig{Assignments: map[string]energy.Assignment{
		"meter_power": {Role: energy.RoleGridImport, Scale: 0.5, Invert: true},
	}}
	if err := store.SaveEnergy(want); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignments["meter_power"] != want.Assignments["meter_power"] {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestNormalizeEnergyHiddenSortsDedupesAndDropsAssigned(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(EnergyConfig{
		Assignments: map[string]energy.Assignment{"pv": {Role: energy.RolePV}, "none": {Role: ""}},
		Hidden:      []string{"z", "pv", "a", "z", "none", ""},
	}); err != nil {
		t.Fatal(err)
	}
	saved, _ := store.LoadEnergy()
	if !slices.Equal(saved.Hidden, []string{"a", "none", "z"}) {
		t.Fatalf("hidden = %v", saved.Hidden)
	}
}

func TestEnergyWithoutHiddenOmitsTheKey(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{}, Hidden: []string{}}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(store.dir, "energy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hidden") {
		t.Fatalf("energy.json must stay byte-identical without hidden entries: %s", data)
	}
}

func TestLoadEnergyBackfillsInterpretationDefaultsForALegacyFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/energy.json", []byte(`{"assignments":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Interpretation != energy.DefaultInterpretation() {
		t.Fatalf("interpretation = %#v, want defaults %#v", got.Interpretation, energy.DefaultInterpretation())
	}
}

func TestLoadEnergyKeepsOtherFieldsForAPartiallySpecifiedInterpretation(t *testing.T) {
	dir := t.TempDir()
	body := `{"assignments":{},"interpretation":{"gap_mode":"diagnostic"}}`
	if err := os.WriteFile(dir+"/energy.json", []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	want := energy.DefaultInterpretation()
	want.GapMode = energy.GapModeDiagnostic
	if got.Interpretation != want {
		t.Fatalf("interpretation = %#v, want %#v", got.Interpretation, want)
	}
}

func TestSaveEnergyRejectsAnUnknownGapMode(t *testing.T) {
	store := NewStore(t.TempDir())
	value := EnergyConfig{Assignments: map[string]energy.Assignment{}, Interpretation: energy.Interpretation{
		GapMode: "bogus", LoadMode: energy.LoadModeAuto, GapToleranceMode: energy.ToleranceModeAbsolute, GapToleranceW: 25, GapTolerancePercent: 2,
	}}
	if err := store.SaveEnergy(value); err == nil {
		t.Fatal("expected an unknown gap_mode to be rejected")
	}
}

func TestStorePersistsEnergyInterpretation(t *testing.T) {
	store := NewStore(t.TempDir())
	want := EnergyConfig{Assignments: map[string]energy.Assignment{}, Interpretation: energy.Interpretation{
		GapMode: energy.GapModeDiagnostic, LoadMode: energy.LoadModeCalculated, GapToleranceMode: energy.ToleranceModePercent, GapToleranceW: 25, GapTolerancePercent: 5,
		SurplusThresholdW: 800, ImportThresholdW: 1500,
	}}
	if err := store.SaveEnergy(want); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Interpretation != want.Interpretation {
		t.Fatalf("got %#v, want %#v", got.Interpretation, want.Interpretation)
	}
}

func TestLayoutRevisionsCanBeReadAndRestored(t *testing.T) {
	store := NewStore(t.TempDir())
	first := Layout{Pages: []Page{{ID: "overview", Name: "Overview", Order: 0, Groups: []Group{}}}}
	second := Layout{Pages: []Page{{ID: "energy", Name: "Energy", Order: 0, Groups: []Group{}}}}
	if err := store.SaveLayout(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveLayout(second); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.LayoutRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d layout revisions, want 1", len(revisions))
	}
	data, err := store.ReadLayoutRevision(revisions[0].Name)
	if err != nil || !json.Valid(data) {
		t.Fatalf("read layout revision: %v, %s", err, data)
	}
	restored, err := store.RestoreLayout(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Pages[0].ID != "overview" {
		t.Fatalf("restored layout %#v, want first layout", restored)
	}
	if revisions, err = store.LayoutRevisions(); err != nil || len(revisions) != 2 {
		t.Fatalf("got %d revisions after restore, err %v; want 2", len(revisions), err)
	}
}

func TestStorePersistsDeviceMap(t *testing.T) {
	store := NewStore(t.TempDir())
	if got, err := store.LoadDeviceMap(); err != nil {
		t.Fatal(err)
	} else if len(got.Nodes) != 0 || len(got.Edges) != 0 {
		t.Fatalf("got %#v, want no nodes/edges before anything is saved", got)
	}

	value := DeviceMap{
		Version: 1,
		Nodes:   []DeviceMapNode{{DeviceID: "shelly_1", X: 12.5, Y: -4}},
		Edges:   []RelationOverride{{ID: "relation-1", ChildID: "shelly_1", ParentID: "bridge_1", Kind: "via_device", CreatedAt: time.Now().UTC()}},
	}
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].DeviceID != "shelly_1" || got.Nodes[0].X != 12.5 {
		t.Fatalf("got %#v, want persisted node", got)
	}
	if len(got.Edges) != 1 || got.Edges[0].ID != "relation-1" {
		t.Fatalf("got %#v, want persisted edge", got)
	}
	if got.View.GridSize != 40 || got.View.EdgeStyle != "curved" {
		t.Fatalf("got view %#v, want defaulted grid_size=40, edge_style=curved for a document saved without one", got.View)
	}

	viewed := DeviceMap{
		Version: 1,
		View:    DeviceMapView{SnapToGrid: true, ShowGrid: true, GridSize: 20, EdgeStyle: "curved"},
	}
	if err := store.SaveDeviceMap(viewed); err != nil {
		t.Fatal(err)
	}
	if got, err = store.LoadDeviceMap(); err != nil {
		t.Fatal(err)
	} else if got.View != (DeviceMapView{SnapToGrid: true, ShowGrid: true, GridSize: 20, EdgeStyle: "curved"}) {
		t.Fatalf("got view %#v, want the saved view round-tripped", got.View)
	}

	if err := store.SaveDeviceMap(DeviceMap{View: DeviceMapView{EdgeStyle: "diagonal"}}); err == nil {
		t.Fatal("expected an unknown edge_style to be rejected by the schema")
	}

	if err := store.SaveDeviceMap(DeviceMap{Nodes: []DeviceMapNode{{DeviceID: "dup"}, {DeviceID: "dup"}}}); err == nil {
		t.Fatal("expected duplicate device-map node to be rejected")
	}
	if err := store.SaveDeviceMap(DeviceMap{Edges: []RelationOverride{{ID: "dup", ChildID: "a", ParentID: "b", Kind: "via_device"}, {ID: "dup", ChildID: "c", ParentID: "d", Kind: "via_device"}}}); err == nil {
		t.Fatal("expected duplicate device-map edge id to be rejected")
	}
}

func TestDeviceMapRevisionsCanBeReadAndRestored(t *testing.T) {
	store := NewStore(t.TempDir())
	first := DeviceMap{Version: 1, Nodes: []DeviceMapNode{{DeviceID: "device_a", X: 1, Y: 1}}}
	second := DeviceMap{Version: 1, Nodes: []DeviceMapNode{{DeviceID: "device_b", X: 2, Y: 2}}}
	if err := store.SaveDeviceMap(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDeviceMap(second); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.DeviceMapRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d device-map revisions, want 1", len(revisions))
	}
	data, err := store.ReadDeviceMapRevision(revisions[0].Name)
	if err != nil || !json.Valid(data) {
		t.Fatalf("read device-map revision: %v, %s", err, data)
	}
	restored, err := store.RestoreDeviceMap(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Nodes) != 1 || restored.Nodes[0].DeviceID != "device_a" {
		t.Fatalf("restored device-map %#v, want first device-map", restored)
	}
	if revisions, err = store.DeviceMapRevisions(); err != nil || len(revisions) != 2 {
		t.Fatalf("got %d revisions after restore, err %v; want 2", len(revisions), err)
	}
}

func TestHealthScoreThresholdDefaultIsSeconds(t *testing.T) {
	if got := Default().HealthScoreThreshold; got != 180 {
		t.Fatalf("default health score threshold = %d, want 180", got)
	}
}

func TestLoadRaisesHealthScoreThresholdBelowMinimum(t *testing.T) {
	cases := map[string]struct{ saved, want int }{
		"legacy minutes value raised": {saved: 3, want: 180},
		"minimum kept":                {saved: 10, want: 10},
		"large value kept":            {saved: 600, want: 600},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			legacy := fmt.Sprintf(`{"health_score_threshold":%d,"sweep_interval_seconds":300,"show_runtime_status":true,"device_view_mode":"control","theme":"mint"}`, tc.saved)
			if err := os.WriteFile(dir+"/settings.json", []byte(legacy), 0600); err != nil {
				t.Fatal(err)
			}
			value, err := NewStore(dir).LoadSettings()
			if err != nil {
				t.Fatalf("LoadSettings: %v", err)
			}
			if value.HealthScoreThreshold != tc.want {
				t.Fatalf("threshold = %d, want %d", value.HealthScoreThreshold, tc.want)
			}
		})
	}
}

func TestSchemaDeclaresDashboardDefaults(t *testing.T) {
	var schema struct {
		Properties map[string]struct {
			Default any `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties["health_score_threshold"].Default; got != float64(180) {
		t.Fatalf("health score default = %#v, want 180", got)
	}
	if got := schema.Properties["sweep_interval_seconds"].Default; got != float64(1800) {
		t.Fatalf("sweep interval default = %#v, want 1800", got)
	}
	if got := schema.Properties["show_runtime_status"].Default; got != true {
		t.Fatalf("runtime status default = %#v, want true", got)
	}
}

func TestSchemaDeclaresDeviceViewModeEnum(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	mode := stringEnum(t, schema.Properties["device_view_mode"])
	if len(mode) != 2 || mode[0] != DeviceViewModeControl || mode[1] != DeviceViewModeCompact {
		t.Fatalf("device_view_mode enum = %v", mode)
	}
}

// TestSaveLayoutAcceptsTheSixAlternativeEnergyGraphicTypes covers the item
// types added for docs/dashboard/overview-cards.md: each is a singleton
// type with no per-item configuration (same as energy_flow), so accepting
// it is purely a layout.schema.json enum change - the rest of Item,
// cloneLayout, normalizeLayout and validateLayout are untouched.
func TestSaveLayoutAcceptsTheSixAlternativeEnergyGraphicTypes(t *testing.T) {
	for _, itemType := range []string{"energy_band", "energy_ring", "energy_board", "energy_day", "energy_schema", "energy_status"} {
		t.Run(itemType, func(t *testing.T) {
			store := NewStore(t.TempDir())
			layout := Layout{Pages: []Page{{
				ID: "overview", Name: "Overview", Order: 0,
				Groups: []Group{{ID: "main", Name: "Main", Items: []Item{{ID: "item", Type: itemType, Span: "full", Visible: true}}}},
			}}}
			if err := store.SaveLayout(layout); err != nil {
				t.Fatalf("SaveLayout(%s) = %v, want nil", itemType, err)
			}
			got, err := store.LoadLayout()
			if err != nil {
				t.Fatal(err)
			}
			if got.Pages[0].Groups[0].Items[0].Type != itemType {
				t.Fatalf("loaded item type = %q, want %q", got.Pages[0].Groups[0].Items[0].Type, itemType)
			}
		})
	}
}

func TestSaveLayoutRejectsAnUnknownItemType(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Pages: []Page{{
		ID: "overview", Name: "Overview", Order: 0,
		Groups: []Group{{ID: "main", Name: "Main", Items: []Item{{ID: "item", Type: "energy_bogus", Span: "full", Visible: true}}}},
	}}}
	if err := store.SaveLayout(layout); err == nil {
		t.Fatal("SaveLayout accepted an unknown item type")
	}
}

func TestSaveLayoutAcceptsEntityValueAndEntityGroupTypes(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Pages: []Page{{
		ID: "overview", Name: "Overview", Order: 0,
		Groups: []Group{{ID: "main", Name: "Main", Items: []Item{
			{ID: "value", Type: "entity_value", Ref: "sensor.battery_soc", Span: "1", Visible: true},
			{ID: "group", Type: "entity_group", Span: "1", Visible: true, Title: "Temperatursensoren", EntityRefs: []string{"sensor.energy_temp", "sensor.lager_temp"}},
		}}},
	}}}
	if err := store.SaveLayout(layout); err != nil {
		t.Fatalf("SaveLayout(entity_value, entity_group) = %v, want nil", err)
	}
	got, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	items := got.Pages[0].Groups[0].Items
	if items[0].Type != "entity_value" || items[0].Ref != "sensor.battery_soc" {
		t.Fatalf("entity_value item = %#v", items[0])
	}
	group := items[1]
	if group.Type != "entity_group" || group.Title != "Temperatursensoren" {
		t.Fatalf("entity_group item = %#v", group)
	}
	if len(group.EntityRefs) != 2 || group.EntityRefs[0] != "sensor.energy_temp" || group.EntityRefs[1] != "sensor.lager_temp" {
		t.Fatalf("entity_group.EntityRefs = %#v, want the two refs in order", group.EntityRefs)
	}
}

// TestNormalizeLayoutEntityGroupTitleAndRefsAreTypeScoped spiegelt
// TestLayoutDefaultsEnergyGraphicOptionsPerType: Title bekommt einen Default,
// wenn er beim Speichern leer war, und beide Felder bleiben leer/nil bei
// jedem anderen Kartentyp - selbst wenn ihn jemand direkt in die Item-Werte
// schreibt, statt ueber den Editor.
func TestNormalizeLayoutEntityGroupTitleAndRefsAreTypeScoped(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "group", Type: "entity_group", Span: "1", Visible: true},
			{ID: "value", Type: "entity_value", Ref: "sensor.x", Span: "1", Visible: true, Title: "sollte verschwinden", EntityRefs: []string{"sensor.x"}},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	group, value := loaded.Pages[0].Groups[0].Items[0], loaded.Pages[0].Groups[0].Items[1]
	// Der Standardtitel wird seit der Lokalisierung (A3.2) leer gespeichert;
	// die Anzeige uebersetzt den leeren Titel selbst (t('overview.entity_group.default_title')).
	if group.Title != "" {
		t.Fatalf("entity_group ohne Titel = %q, want \"\" (Anzeige uebernimmt den Rueckfall)", group.Title)
	}
	if value.Title != "" || len(value.EntityRefs) != 0 {
		t.Fatalf("entity_value darf keine entity_group-Felder tragen: %#v", value)
	}
}

func TestNormalizeLayoutDefaultsBatteryStatusDisplay(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			{ID: "a", Type: "battery_status", Span: "1", Visible: true},
			{ID: "b", Type: "battery_status", Display: "trajectory", Span: "2", Visible: true},
			{ID: "c", Type: "battery_status", Display: "compact", Span: "1", Visible: true},
		},
	}}}}})
	items := layout.Pages[0].Groups[0].Items
	if items[0].Display != "column" {
		t.Fatalf("Display ohne Wert = %q, want \"column\"", items[0].Display)
	}
	if items[1].Display != "trajectory" {
		t.Fatalf("Display trajectory = %q, want \"trajectory\"", items[1].Display)
	}
	// "compact" gehoert dem Geraetetyp, nicht dieser Karte.
	if items[2].Display != "column" {
		t.Fatalf("fremdes Display = %q, want \"column\"", items[2].Display)
	}
}

func TestNormalizeLayoutBatteryTrajectoryWindow(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			// Trajektorie ohne Angabe -> Sechs-Stunden-Default, Projektion folgt.
			{ID: "a", Type: "battery_status", Display: "trajectory", Span: "2", Visible: true},
			// Eigene Werte, Projektion abweichend.
			{ID: "b", Type: "battery_status", Display: "trajectory", Span: "2", Visible: true, BatteryWindow: "24", BatteryProjectionWindow: "3"},
			// Unbekannte Werte fallen zurueck: window auf den Default, eine
			// ungueltige Projektion auf "" (= folgt dem Fenster).
			{ID: "c", Type: "battery_status", Display: "trajectory", Span: "2", Visible: true, BatteryWindow: "7", BatteryProjectionWindow: "99"},
			// Die Saeule kennt kein Zeitfenster.
			{ID: "d", Type: "battery_status", Display: "column", Span: "1", Visible: true, BatteryWindow: "12"},
		},
	}}}}})
	items := layout.Pages[0].Groups[0].Items
	if items[0].BatteryWindow != "6" || items[0].BatteryProjectionWindow != "" {
		t.Fatalf("trajectory default = %q/%q, want \"6\"/\"\"", items[0].BatteryWindow, items[0].BatteryProjectionWindow)
	}
	if items[1].BatteryWindow != "24" || items[1].BatteryProjectionWindow != "3" {
		t.Fatalf("trajectory explizit = %q/%q, want \"24\"/\"3\"", items[1].BatteryWindow, items[1].BatteryProjectionWindow)
	}
	if items[2].BatteryWindow != "6" || items[2].BatteryProjectionWindow != "" {
		t.Fatalf("trajectory fallback = %q/%q, want \"6\"/\"\"", items[2].BatteryWindow, items[2].BatteryProjectionWindow)
	}
	if items[3].BatteryWindow != "" || items[3].BatteryProjectionWindow != "" {
		t.Fatalf("Saeule traegt ein Zeitfenster: %q/%q", items[3].BatteryWindow, items[3].BatteryProjectionWindow)
	}
}

func TestNormalizeLayoutEnergyStatsOptions(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			// Ohne Angabe: kein fester Zeitraum, Standardkennzahlen, kein Diagramm.
			{ID: "a", Type: "energy_stats", Span: "1", Visible: true},
			// Eigene Werte, Unbekanntes und Doppeltes faellt aus der Liste.
			{ID: "b", Type: "energy_stats", Span: "1", Visible: true, StatsPeriod: "month", StatsKPIs: []string{"autarky", "pv", "nope", "pv"}, StatsChart: "on"},
			// Unbekannte Werte fallen zurueck.
			{ID: "c", Type: "energy_stats", Span: "1", Visible: true, StatsPeriod: "decade", StatsKPIs: []string{"nope"}, StatsChart: "maybe"},
			// Andere Typen tragen die Optionen nicht.
			{ID: "d", Type: "diagnostics", Span: "1", Visible: true, StatsPeriod: "day", StatsKPIs: []string{"pv"}, StatsChart: "on"},
		},
	}}}}})
	items := layout.Pages[0].Groups[0].Items
	if items[0].StatsPeriod != "" || items[0].StatsKPIs != nil || items[0].StatsChart != "off" {
		t.Fatalf("default = %q/%v/%q, want \"\"/nil/\"off\"", items[0].StatsPeriod, items[0].StatsKPIs, items[0].StatsChart)
	}
	if items[1].StatsPeriod != "month" || !slices.Equal(items[1].StatsKPIs, []string{"autarky", "pv"}) || items[1].StatsChart != "on" {
		t.Fatalf("explizit = %q/%v/%q, want \"month\"/[autarky pv]/\"on\"", items[1].StatsPeriod, items[1].StatsKPIs, items[1].StatsChart)
	}
	if items[2].StatsPeriod != "" || items[2].StatsKPIs != nil || items[2].StatsChart != "off" {
		t.Fatalf("fallback = %q/%v/%q, want \"\"/nil/\"off\"", items[2].StatsPeriod, items[2].StatsKPIs, items[2].StatsChart)
	}
	if items[3].StatsPeriod != "" || items[3].StatsKPIs != nil || items[3].StatsChart != "" {
		t.Fatalf("fremder Typ traegt Optionen: %q/%v/%q", items[3].StatsPeriod, items[3].StatsKPIs, items[3].StatsChart)
	}
}

func TestStoreDefaultsThemeToMint(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"health_score_threshold":3,"sweep_interval_seconds":300,"show_discovery_tooltips":true,"show_runtime_status":false,"device_view_mode":"control"}`
	if err := os.WriteFile(dir+"/settings.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if value.Theme != ThemeMint {
		t.Fatalf("migrated theme = %q, want %q", value.Theme, ThemeMint)
	}
}

func TestStoreRejectsUnknownTheme(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveSettings(Settings{
		HealthScoreThreshold: 60, SweepIntervalSeconds: 300,
		ShowRuntimeStatus: true,
		DeviceViewMode:    DeviceViewModeControl, Theme: "kupferwerk",
	}); err == nil {
		t.Fatal("unknown theme was accepted")
	}
}

func TestStorePersistsTheme(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveSettings(Settings{
		HealthScoreThreshold: 60, SweepIntervalSeconds: 300,
		ShowRuntimeStatus: true,
		DeviceViewMode:    DeviceViewModeControl, Theme: ThemeTageslicht,
	}); err != nil {
		t.Fatal(err)
	}
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if value.Theme != ThemeTageslicht {
		t.Fatalf("theme = %q, want %q", value.Theme, ThemeTageslicht)
	}
}

func TestSchemaDeclaresThemeEnum(t *testing.T) {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	theme := stringEnum(t, schema.Properties["theme"])
	want := []string{ThemeMint, ThemeStromblau, ThemeSignalgelb, ThemeTageslicht}
	if len(theme) != len(want) {
		t.Fatalf("theme enum = %#v", theme)
	}
	for i := range want {
		if theme[i] != want[i] {
			t.Fatalf("theme enum = %#v, want %#v", theme, want)
		}
	}
}

func TestNormalizeLayoutDefaultsEnergyFlowSpeedReferenceToRelative1000W(t *testing.T) {
	dir := t.TempDir()
	// Legacy layout.json ohne die neuen Felder - normalizeLayout() muss sie
	// beim Laden nachtragen, genau wie es fuer FlowScale schon tut.
	legacy := `{"version":3,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[{"id":"item","type":"energy_flow","span":"full","visible":true,"flow_scale":"speed"}]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	item := layout.Pages[0].Groups[0].Items[0]
	if item.SpeedReferenceMode != EnergyFlowSpeedReferenceModeRelative {
		t.Fatalf("defaulted speed_reference_mode = %q, want %q", item.SpeedReferenceMode, EnergyFlowSpeedReferenceModeRelative)
	}
	if item.SpeedReferenceWatts != 1000 {
		t.Fatalf("defaulted speed_reference_watts = %d, want 1000", item.SpeedReferenceWatts)
	}
}

func TestSaveLayoutAcceptsAValidSpeedReferenceModeAndRejectsAnInvalidOne(t *testing.T) {
	base := func(mode string) Layout {
		return Layout{Pages: []Page{{
			ID: "overview", Name: "Overview", Order: 0,
			Groups: []Group{{ID: "main", Name: "Main", Items: []Item{
				{ID: "item", Type: "energy_flow", Span: "full", Visible: true, FlowScale: "speed", SpeedReferenceMode: mode, SpeedReferenceWatts: 1000},
			}}},
		}}}
	}
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(base(EnergyFlowSpeedReferenceModeFixed)); err != nil {
		t.Fatalf("SaveLayout(speed_reference_mode=fixed) = %v, want nil", err)
	}
	if err := store.SaveLayout(base("bogus")); err == nil {
		t.Fatal("SaveLayout accepted an unknown speed_reference_mode value")
	}
}

func TestSaveLayoutPersistsSpeedReferenceFixedModeAndWatts(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Pages: []Page{{
		ID: "overview", Name: "Overview", Order: 0,
		Groups: []Group{{ID: "main", Name: "Main", Items: []Item{
			{ID: "item", Type: "energy_flow", Span: "full", Visible: true, FlowScale: "speed", SpeedReferenceMode: EnergyFlowSpeedReferenceModeFixed, SpeedReferenceWatts: 3000},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	layout, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	item := layout.Pages[0].Groups[0].Items[0]
	if item.SpeedReferenceMode != EnergyFlowSpeedReferenceModeFixed || item.SpeedReferenceWatts != 3000 {
		t.Fatalf("speed reference = %q/%d, want fixed/3000", item.SpeedReferenceMode, item.SpeedReferenceWatts)
	}
}

func TestStorePersistsBatterySoCCapacity(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	want := EnergyConfig{Assignments: map[string]energy.Assignment{
		"bank_a_soc": {Role: energy.RoleBatterySoC, CapacityKWh: 12.8},
	}}
	if err := store.SaveEnergy(want); err != nil {
		t.Fatalf("SaveEnergy: %v", err)
	}
	// Frischer Store, damit wirklich von der Platte gelesen wird und nicht
	// aus dem Cache in s.energyValue.
	got, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatalf("LoadEnergy: %v", err)
	}
	if got.Assignments["bank_a_soc"] != want.Assignments["bank_a_soc"] {
		t.Fatalf("assignment = %#v, want %#v", got.Assignments["bank_a_soc"], want.Assignments["bank_a_soc"])
	}
}

// TestLayoutMigratesV2GeometryToFlowOrder deckt den Kern von Spec F ab: aus
// (y, x) wird Reihenfolge, aus w wird die Groessenklasse, h faellt ersatzlos
// weg und keines der vier Felder steht danach noch im geschriebenen JSON.
func TestLayoutMigratesV2GeometryToFlowOrder(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":2,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[
		{"id":"c","type":"entity","ref":"e3","span":"1","visible":true,"x":2,"y":1,"w":1,"h":1},
		{"id":"a","type":"entity","ref":"e1","span":"1","visible":true,"x":0,"y":0,"w":1,"h":2},
		{"id":"b","type":"energy_board","ref":"","span":"2","visible":true,"x":1,"y":0,"w":3,"h":1}
	]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	layout, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	if layout.Version != 3 {
		t.Fatalf("version = %d, want 3", layout.Version)
	}
	items := layout.Pages[0].Groups[0].Items
	gotOrder := []string{items[0].ID, items[1].ID, items[2].ID}
	if gotOrder[0] != "a" || gotOrder[1] != "b" || gotOrder[2] != "c" {
		t.Fatalf("Reihenfolge = %v, want [a b c]", gotOrder)
	}
	if items[2].Span != "1" || items[1].Span != "3" {
		t.Fatalf("Spannweiten = %q/%q, want 1/3", items[2].Span, items[1].Span)
	}
	for _, item := range items {
		if item.X != 0 || item.Y != 0 || item.W != 0 || item.H != 0 {
			t.Fatalf("Altgeometrie ueberlebt: %#v", item)
		}
		if item.Height != 0 {
			t.Fatalf("h wurde als Zwangshoehe uebernommen: %#v", item)
		}
	}

	// Das wieder geschriebene Dokument darf keines der vier Felder tragen.
	if err := store.SaveLayout(layout); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(dir + "/layout.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"x"`, `"y"`, `"w"`, `"h"`} {
		if strings.Contains(string(written), field) {
			t.Fatalf("geschriebenes v3-Dokument enthaelt %s: %s", field, written)
		}
	}
}

// TestLayoutMigrationKeepsV1DocumentOrder: v1-Dokumente haben ueberhaupt keine
// Geometrie, alle Items liegen damit auf (0,0). Nur eine *stabile* Sortierung
// haelt dort die Dokumentreihenfolge.
func TestLayoutMigrationKeepsV1DocumentOrder(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":2,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[
		{"id":"eins","type":"entity","ref":"e1","span":"1","visible":true},
		{"id":"zwei","type":"entity","ref":"e2","span":"1","visible":true},
		{"id":"drei","type":"entity","ref":"e3","span":"1","visible":true}
	]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	items := layout.Pages[0].Groups[0].Items
	for index, want := range []string{"eins", "zwei", "drei"} {
		if items[index].ID != want {
			t.Fatalf("Position %d = %q, want %q", index, items[index].ID, want)
		}
	}
}

// TestLayoutMigrationMapsFullWidth: w=4 bedeutete im v2-Raster "volle Breite",
// nicht "vier Spuren". Die Absicht wiegt schwerer als die Zahl.
func TestLayoutMigrationMapsFullWidth(t *testing.T) {
	for _, testCase := range []struct {
		width int
		want  string
	}{
		{1, "1"}, {2, "2"}, {3, "3"}, {4, "full"},
	} {
		dir := t.TempDir()
		legacy := fmt.Sprintf(`{"version":2,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[
			{"id":"a","type":"diagnostics","span":"1","visible":true,"x":0,"y":0,"w":%d,"h":1}
		]}]}]}`, testCase.width)
		if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
			t.Fatal(err)
		}
		layout, err := NewStore(dir).LoadLayout()
		if err != nil {
			t.Fatalf("w=%d: %v", testCase.width, err)
		}
		if got := layout.Pages[0].Groups[0].Items[0].Span; got != testCase.want {
			t.Errorf("w=%d migriert zu %q, want %q", testCase.width, got, testCase.want)
		}
	}
}

// TestLayoutMigrationClampsToMinSpan: eine energy_band-Kachel, die im alten
// Raster eine Spalte breit war, wird hochgeklemmt statt abgewiesen - sonst
// waere ein bestehendes Layout nach dem Update nicht mehr ladbar.
func TestLayoutMigrationClampsToMinSpan(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":2,"pages":[{"id":"p","name":"P","order":0,"groups":[{"id":"g","name":"G","items":[
		{"id":"a","type":"energy_band","span":"1","visible":true,"x":0,"y":0,"w":1,"h":1}
	]}]}]}`
	if err := os.WriteFile(dir+"/layout.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	layout, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatalf("hochklemmbares Layout wurde abgewiesen: %v", err)
	}
	if got := layout.Pages[0].Groups[0].Items[0].Span; got != "2" {
		t.Fatalf("span = %q, want 2", got)
	}
}

// TestLayoutRejectsSpanBelowMinimum: in einem *v3*-Dokument gibt es kein
// Hochklemmen mehr - wer span "1" fuer energy_flow schickt, bekommt einen
// Fehler, in dem Item-ID und Typ stehen.
func TestLayoutRejectsSpanBelowMinimum(t *testing.T) {
	store := NewStore(t.TempDir())
	err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "flow", Type: "energy_flow", Span: "1", Visible: true},
		}}},
	}}})
	if err == nil {
		t.Fatal("zu schmale Spannweite wurde angenommen")
	}
	for _, fragment := range []string{"flow", "energy_flow"} {
		if !strings.Contains(err.Error(), fragment) {
			t.Fatalf("Fehlertext %q nennt %q nicht", err, fragment)
		}
	}
}

func TestLayoutRejectsUnknownItemType(t *testing.T) {
	store := NewStore(t.TempDir())
	err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "x", Type: "gibt-es-nicht", Span: "1", Visible: true},
		}}},
	}}})
	if err == nil {
		t.Fatal("unbekannter Item-Typ wurde angenommen")
	}
}

// TestLayoutSaveLoadIsStable: ein zweiter Durchlauf durch
// normalizeLayout/validateLayout darf nichts mehr aendern. Das ist die
// Zusage, dass die Migration einmal laeuft und nicht bei jedem Speichern.
func TestLayoutSaveLoadIsStable(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "sum", Type: "energy_summary", Span: "full", Visible: true},
			{ID: "board", Type: "energy_board", Span: "3", Visible: true, Height: 3},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	first, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	if err := NewStore(dir).SaveLayout(first); err != nil {
		t.Fatal(err)
	}
	second, err := NewStore(dir).LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("zweiter Durchlauf aenderte das Layout:\n%#v\n%#v", first, second)
	}
}

// TestLayoutDefaultsEnergyGraphicOptionsPerType prueft
// normalizeEnergyGraphicOptions (siehe
// docs/dashboard/overview-cards.md): ein leeres
// Feld bekommt den Typ-Default, sobald item.Type passt.
func TestLayoutDefaultsEnergyGraphicOptionsPerType(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "band", Type: "energy_band", Span: "2", Visible: true},
			{ID: "status", Type: "energy_status", Span: "1", Visible: true},
			{ID: "schema", Type: "energy_schema", Span: "2", Visible: true},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	items := loaded.Pages[0].Groups[0].Items
	band, status, schema := items[0], items[1], items[2]
	if band.HeightReference != "fill" || band.ScaleMode != "linear" || band.Unit != "auto" || band.BundleThreshold != "0" || band.Animate != "on" {
		t.Fatalf("energy_band defaults not applied: %#v", band)
	}
	if status.BeamSpan != "6000" || status.ShowAdvice != "on" {
		t.Fatalf("energy_status defaults not applied: %#v", status)
	}
	// energy_schema animiert per Vorgabe nicht (anders als energy_band/
	// energy_ring) - ein bewegter Pfeil auf jeder frisch angelegten Karte
	// waere ueberraschend, siehe Spec Abschnitt 3.
	if schema.StrokeMode != "power" || schema.EntityLabels != "power" || schema.HideInactive != "off" || schema.DisplaySize != "m" || schema.Animate != "off" {
		t.Fatalf("energy_schema defaults not applied: %#v", schema)
	}
	// Felder des jeweils anderen Kartentyps bleiben leer.
	if band.BeamSpan != "" || band.ShowAdvice != "" {
		t.Fatalf("energy_band must not carry energy_status fields: %#v", band)
	}
	if status.HeightReference != "" || status.Animate != "" {
		t.Fatalf("energy_status must not carry energy_band fields: %#v", status)
	}
	if schema.HeightReference != "" {
		t.Fatalf("energy_schema must not carry energy_band fields: %#v", schema)
	}
}

// TestLayoutKeepsAnExplicitEnergyGraphicOption prueft, dass ein explizit
// gesetzter Wert (hier "abs" statt des Defaults "fill") die Normalisierung
// uebersteht.
func TestLayoutKeepsAnExplicitEnergyGraphicOption(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "band", Type: "energy_band", Span: "2", Visible: true, HeightReference: "abs", Animate: "off"},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	band := loaded.Pages[0].Groups[0].Items[0]
	if band.HeightReference != "abs" {
		t.Fatalf("height_reference = %q, want the explicit value abs to survive normalization", band.HeightReference)
	}
	if band.Animate != "off" {
		t.Fatalf("animate = %q, want the explicit value off to survive normalization", band.Animate)
	}
}

// TestLayoutRejectsUnknownEnergyGraphicOptionValue prueft, dass ein Wert
// ausserhalb des Enums (nicht bloss ein leeres Feld) trotzdem auf den
// Default zurueckfaellt statt durchgereicht zu werden - defaultString()
// vergleicht gegen die erlaubte Menge, nicht nur gegen "".
func TestLayoutRejectsUnknownEnergyGraphicOptionValue(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "P", Order: 0,
		Groups: []Group{{ID: "g", Name: "G", Items: []Item{
			{ID: "band", Type: "energy_band", Span: "2", Visible: true, HeightReference: "does-not-exist"},
		}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	band := loaded.Pages[0].Groups[0].Items[0]
	if band.HeightReference != "fill" {
		t.Fatalf("height_reference = %q, want the default fill for an out-of-enum input", band.HeightReference)
	}
}

// TestSettingsWidePanelsDefault: die Vorgabe gibt genau die Tabs frei, die
// von Breite profitieren, seit der Seitenleiste auch die Einstellungen. Die
// textlastigen Tabs behalten die 1180px-Lesebreite.
func TestSettingsWidePanelsDefault(t *testing.T) {
	value, err := NewStore(t.TempDir()).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"overview", "devices", "history", "layout", "settings"}
	if !reflect.DeepEqual(value.WidePanels, want) {
		t.Fatalf("WidePanels = %v, want %v", value.WidePanels, want)
	}
}

// Eine leere Auswahl ist eine gueltige Auswahl - "alle Tabs gedeckelt" darf
// nicht als "nicht gesetzt" durchgehen und auf die Vorgabe zurueckfallen.
func TestSettingsWidePanelsAcceptsEmptySelection(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	value.WidePanels = []string{}
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.WidePanels) != 0 {
		t.Fatalf("WidePanels = %v, want leer", reloaded.WidePanels)
	}
}

func TestSettingsRejectsUnknownWidePanel(t *testing.T) {
	store := NewStore(t.TempDir())
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	value.WidePanels = []string{"gibt-es-nicht"}
	if err := store.SaveSettings(value); err == nil {
		t.Fatal("unbekannter Tab-Schluessel wurde angenommen")
	}
}

// TestSettingsIgnoresRetiredStatusBarItems: die Einstellung status_bar_items
// ist entfallen. Alte settings.json mit dem Schluessel laden ohne Fehler und
// schreiben ihn beim naechsten Speichern nicht mehr.
func TestSettingsIgnoresRetiredStatusBarItems(t *testing.T) {
	dir := t.TempDir()
	raw, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	document["status_bar_items"] = []string{"mqtt"}
	legacy, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings with retired status_bar_items: %v", err)
	}
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(written), "status_bar_items") {
		t.Fatalf("saved settings still contain status_bar_items: %s", written)
	}
}

func TestSettingsRevisionsCanBeReadAndRestored(t *testing.T) {
	store := NewStore(t.TempDir())
	first := Default()
	first.HealthScoreThreshold = 30
	second := Default()
	second.HealthScoreThreshold = 60
	if err := store.SaveSettings(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveSettings(second); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.SettingsRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d settings revisions, want 1", len(revisions))
	}
	data, err := store.ReadSettingsRevision(revisions[0].Name)
	if err != nil || !json.Valid(data) {
		t.Fatalf("read settings revision: %v, %s", err, data)
	}
	restored, err := store.RestoreSettings(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if restored.HealthScoreThreshold != 30 {
		t.Fatalf("restored threshold %d, want 30", restored.HealthScoreThreshold)
	}
	// Der Restore ist selbst ein Speichervorgang und legt deshalb eine
	// weitere Revision an - genau wie bei Layout.
	if revisions, err = store.SettingsRevisions(); err != nil || len(revisions) != 2 {
		t.Fatalf("got %d revisions after restore, err %v; want 2", len(revisions), err)
	}
	// Der Store muss den wiederhergestellten Wert auch zwischengespeichert
	// haben, nicht nur auf die Platte geschrieben.
	if loaded, err := store.LoadSettings(); err != nil || loaded.HealthScoreThreshold != 30 {
		t.Fatalf("loaded threshold %d, err %v; want 30", loaded.HealthScoreThreshold, err)
	}
}

func TestEnergyRevisionsCanBeReadAndRestored(t *testing.T) {
	store := NewStore(t.TempDir())
	first := EnergyConfig{Assignments: map[string]energy.Assignment{
		"sensor.pv": {Role: "pv", Scale: 1},
	}}
	second := EnergyConfig{Assignments: map[string]energy.Assignment{
		"sensor.grid": {Role: "grid", Scale: 1},
	}}
	if err := store.SaveEnergy(first); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveEnergy(second); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.EnergyRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d energy revisions, want 1", len(revisions))
	}
	data, err := store.ReadEnergyRevision(revisions[0].Name)
	if err != nil || !json.Valid(data) {
		t.Fatalf("read energy revision: %v, %s", err, data)
	}
	restored, err := store.RestoreEnergy(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := restored.Assignments["sensor.pv"]; !ok {
		t.Fatalf("restored assignments %#v, want sensor.pv", restored.Assignments)
	}
	if _, ok := restored.Assignments["sensor.grid"]; ok {
		t.Fatalf("restored assignments %#v, want sensor.grid gone", restored.Assignments)
	}
}

func TestReadSettingsRevisionRejectsPathTraversal(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveSettings(Default()); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../settings.json", "sub/dir.json", "settings", ""} {
		if _, err := store.ReadSettingsRevision(name); err == nil {
			t.Fatalf("read revision %q succeeded, want rejection", name)
		}
	}
}

func TestSettingsRevisionsAreCappedAtLimit(t *testing.T) {
	store := NewStore(t.TempDir())
	// revisionLimit+3 Speichervorgänge erzeugen revisionLimit+2 Revisionen,
	// weil der erste Speichervorgang keine Vorgängerdatei zum Sichern hat.
	for i := 0; i < revisionLimit+3; i++ {
		value := Default()
		value.HealthScoreThreshold = i + 10
		if err := store.SaveSettings(value); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	revisions, err := store.SettingsRevisions()
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != revisionLimit {
		t.Fatalf("got %d revisions, want the limit of %d", len(revisions), revisionLimit)
	}
	// Die verbliebene älteste Revision muss den Wert aus dem dritten
	// Speichervorgang tragen: die beiden davor sind weggeschnitten worden.
	data, err := store.ReadSettingsRevision(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	var oldest Settings
	if err := json.Unmarshal(data, &oldest); err != nil {
		t.Fatal(err)
	}
	if oldest.HealthScoreThreshold != 12 {
		t.Fatalf("oldest kept revision has threshold %d, want 12", oldest.HealthScoreThreshold)
	}
}

func TestSweepIntervalDefaultAppliesWithoutSettingsFile(t *testing.T) {
	store := NewStore(t.TempDir())
	store.SetSweepIntervalDefault(120)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if value.SweepIntervalSeconds != 120 {
		t.Fatalf("SweepIntervalSeconds = %d, erwartet 120", value.SweepIntervalSeconds)
	}
}

func TestSweepIntervalFromSettingsFileWinsOverDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sweep_interval_seconds": 45}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	store.SetSweepIntervalDefault(120)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if value.SweepIntervalSeconds != 45 {
		t.Fatalf("SweepIntervalSeconds = %d, erwartet 45", value.SweepIntervalSeconds)
	}
}

func TestSweepIntervalDefaultAppliesWhenKeyAbsentFromSettingsFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"theme": "mint"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	store.SetSweepIntervalDefault(120)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if value.SweepIntervalSeconds != 120 {
		t.Fatalf("SweepIntervalSeconds = %d, erwartet 120", value.SweepIntervalSeconds)
	}
}

func TestSweepIntervalDefaultIs1800(t *testing.T) {
	if got := Default().SweepIntervalSeconds; got != 1800 {
		t.Fatalf("Default().SweepIntervalSeconds = %d, want 1800", got)
	}
}

func TestSweepIntervalLegacyConfigValueFallsBackToDefault(t *testing.T) {
	store := NewStore(t.TempDir())
	store.SetSweepIntervalDefault(300)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if value.SweepIntervalSeconds != 1800 {
		t.Fatalf("SweepIntervalSeconds = %d, want 1800", value.SweepIntervalSeconds)
	}
}

func TestSweepIntervalExplicit300InSettingsFileStays(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sweep_interval_seconds": 300}`), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	store.SetSweepIntervalDefault(300)
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if value.SweepIntervalSeconds != 300 {
		t.Fatalf("SweepIntervalSeconds = %d, want 300", value.SweepIntervalSeconds)
	}
}

// measured_split gab es bis 2026-10 fuer gemessene Teilverbraucher. Alte
// Layouts duerfen das Feld noch tragen, gespeichert wird es nie mehr.
func TestSaveLayoutDropsLegacyMeasuredSplit(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Pages: []Page{{ID: "p", Name: "P", Order: 0, Groups: []Group{{ID: "g", Name: "G", Items: []Item{
		{ID: "ring", Type: "energy_ring", Span: "2", Visible: true, MeasuredSplit: "entities"},
		{ID: "board", Type: "energy_board", Span: "2", Visible: true, MeasuredSplit: "sum"},
	}}}}}}
	if err := store.SaveLayout(layout); err != nil {
		t.Fatalf("SaveLayout = %v, want nil", err)
	}
	saved, err := store.LoadLayout()
	if err != nil {
		t.Fatalf("LoadLayout = %v, want nil", err)
	}
	for i, item := range saved.Pages[0].Groups[0].Items {
		if item.MeasuredSplit != "" {
			t.Fatalf("items[%d].MeasuredSplit = %q, want empty", i, item.MeasuredSplit)
		}
	}
}

func TestHistorySettingsDefaultsAndNormalisation(t *testing.T) {
	store := NewStore(t.TempDir())
	value, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if value.HistorySampleIntervalSeconds != 10 {
		t.Fatalf("default sample interval = %d, want 10", value.HistorySampleIntervalSeconds)
	}
	if value.HistoryRetentionMode != HistoryRetentionModeTime {
		t.Fatalf("default retention mode = %q, want %q", value.HistoryRetentionMode, HistoryRetentionModeTime)
	}
	// Sechs Stunden ist das Verhalten der bisherigen Browser-Historie und
	// bleibt bewusst der Default, damit ein Update nichts still veraendert.
	if value.HistoryRetentionHours != 6 {
		t.Fatalf("default retention hours = %d, want 6", value.HistoryRetentionHours)
	}
	if value.HistoryBudgetMB != 512 {
		t.Fatalf("default budget = %d, want 512", value.HistoryBudgetMB)
	}
	if value.HistoryRawWindowHours != 24 {
		t.Fatalf("default raw window = %d, want 24", value.HistoryRawWindowHours)
	}
	if value.HistoryMinuteWindowDays != 7 {
		t.Fatalf("default minute window = %d, want 7", value.HistoryMinuteWindowDays)
	}
	if value.HistoryExtraEntities == nil || len(value.HistoryExtraEntities) != 0 {
		t.Fatalf("default extra entities = %#v, want empty slice", value.HistoryExtraEntities)
	}
	if value.HistoryViews == nil || len(value.HistoryViews) != 0 {
		t.Fatalf("default views = %#v, want empty slice", value.HistoryViews)
	}

	// Ein Teil-Save ohne Historie-Felder darf nicht an der Schema-Validierung
	// scheitern - normalizeSettings muss die Nullwerte auffuellen.
	if err := store.SaveSettings(Settings{HealthScoreThreshold: 30, SweepIntervalSeconds: 120}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.HistorySampleIntervalSeconds != 10 || reloaded.HistoryRetentionMode != HistoryRetentionModeTime {
		t.Fatalf("history settings not normalised after partial save: %#v", reloaded)
	}
}

func TestHistorySettingsRejectInvalidValues(t *testing.T) {
	base := Default()

	tooFast := base
	tooFast.HistorySampleIntervalSeconds = 4
	if err := validateSettings(tooFast); err == nil {
		t.Fatal("expected a sample interval below the 5s floor to be rejected")
	}

	badMode := base
	badMode.HistoryRetentionMode = "sowohl-als-auch"
	if err := validateSettings(badMode); err == nil {
		t.Fatal("expected an unknown retention mode to be rejected")
	}

	negativeBudget := base
	negativeBudget.HistoryBudgetMB = -1
	if err := validateSettings(negativeBudget); err == nil {
		t.Fatal("expected a negative storage budget to be rejected")
	}

	valid := base
	valid.HistoryRetentionMode = HistoryRetentionModeSize
	valid.HistoryBudgetMB = 1024
	valid.HistoryExtraEntities = []string{"shelly_em_power"}
	valid.HistoryViews = []HistoryView{{ID: "energie", Name: "Energie", Series: []string{"role:pv"}, RangeHours: 24, Aggregate: "avg"}}
	if err := validateSettings(valid); err != nil {
		t.Fatalf("expected a valid size-mode configuration to pass: %v", err)
	}
}

func TestAustauschIstStandardmaessigAn(t *testing.T) {
	if Default().HistoryExchangeDisabled {
		t.Fatal("der Verlauf-Austausch muss in der Vorgabe an sein")
	}
	// Der Nullwert eines nicht gesetzten Feldes muss dieselbe Bedeutung
	// haben wie die Vorgabe - sonst waere die Einstellung nicht
	// abschaltbar, weil normalizeSettings sie zurueckdrehte.
	normalized := normalizeSettings(Settings{})
	if normalized.HistoryExchangeDisabled {
		t.Fatal("nicht gesetzt muss 'an' bedeuten")
	}
}

func TestAustauschLaesstSichAbschalten(t *testing.T) {
	normalized := normalizeSettings(Settings{HistoryExchangeDisabled: true})
	if !normalized.HistoryExchangeDisabled {
		t.Fatal("ein bewusstes Abschalten darf nicht zurueckgedreht werden")
	}
	disabled := Default()
	disabled.HistoryExchangeDisabled = true
	if err := validateSettings(disabled); err != nil {
		t.Fatalf("abgeschaltete Einstellung ist ungueltig: %v", err)
	}
}

func TestUpdatePruefungIstStandardmaessigAn(t *testing.T) {
	if Default().UpdateCheckDisabled {
		t.Fatal("die Update-Pruefung muss in der Vorgabe an sein")
	}
	normalized := normalizeSettings(Settings{})
	if normalized.UpdateCheckDisabled {
		t.Fatal("nicht gesetzt muss 'an' bedeuten")
	}
}

func TestUpdatePruefungLaesstSichAbschalten(t *testing.T) {
	normalized := normalizeSettings(Settings{UpdateCheckDisabled: true})
	if !normalized.UpdateCheckDisabled {
		t.Fatal("ein bewusstes Abschalten darf nicht zurueckgedreht werden")
	}
	disabled := Default()
	disabled.UpdateCheckDisabled = true
	if err := validateSettings(disabled); err != nil {
		t.Fatalf("abgeschaltete Einstellung ist ungueltig: %v", err)
	}
}

func TestSchemaKenntDenUpdatePruefungSchalter(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	property, ok := schema.Properties["update_check_disabled"]
	if !ok {
		t.Fatal("update_check_disabled fehlt im Schema")
	}
	if property.Type != "boolean" || property.Default != false {
		t.Fatalf("update_check_disabled = %+v, want boolean/false", property)
	}
	found := false
	for _, name := range schema.Required {
		if name == "update_check_disabled" {
			found = true
		}
	}
	if !found {
		t.Fatal("update_check_disabled fehlt in required")
	}
}

func TestSchemaKenntDenAustauschSchalter(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	property, ok := schema.Properties["history_exchange_disabled"]
	if !ok {
		t.Fatal("history_exchange_disabled fehlt im Schema")
	}
	if property.Type != "boolean" || property.Default != false {
		t.Fatalf("history_exchange_disabled = %+v, want boolean/false", property)
	}
	found := false
	for _, name := range schema.Required {
		if name == "history_exchange_disabled" {
			found = true
		}
	}
	if !found {
		t.Fatal("history_exchange_disabled fehlt in required")
	}
}

// Wie FlowScale bei energy_flow: der leere String ist das Sentinel fuer
// "nicht gesetzt", normalizeLayout fuellt den Typ-Default und raeumt das
// Feld bei jedem anderen Typ wieder weg. Ein Item, das den Typ wechselt,
// darf keine Darstellung aus seinem frueheren Leben mitschleppen.
func TestNormalizeLayoutFillsDeviceDisplay(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "Start", Order: 0,
		Groups: []Group{{ID: "g", Name: "Dashboard", Items: []Item{
			{ID: "device:a", Type: "device", Ref: "a", Span: "1", Visible: true},
			{ID: "device:b", Type: "device", Ref: "b", Span: "1", Visible: true, Display: "compact"},
			{ID: "diagnostics", Type: "diagnostics", Span: "1", Visible: true, Display: "compact"},
		}}},
	}}}
	if err := store.SaveLayout(layout); err != nil {
		t.Fatalf("SaveLayout: %v", err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatalf("LoadLayout: %v", err)
	}
	items := loaded.Pages[0].Groups[0].Items
	if items[0].Display != "detail" {
		t.Errorf("device ohne display = %q, want \"detail\"", items[0].Display)
	}
	if items[1].Display != "compact" {
		t.Errorf("device mit display=compact = %q, want \"compact\"", items[1].Display)
	}
	if items[2].Display != "" {
		t.Errorf("diagnostics behaelt display %q, want leer", items[2].Display)
	}
}

// Das Schema ist die Torwache: ein Tippfehler im Wert darf nicht still
// als "irgendwas" durchrutschen, sondern muss das Speichern ablehnen.
func TestSaveLayoutRejectsUnknownDisplay(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "Start", Order: 0,
		Groups: []Group{{ID: "g", Name: "Dashboard", Items: []Item{
			{ID: "device:a", Type: "device", Ref: "a", Span: "1", Visible: true, Display: "kompakt"},
		}}},
	}}}
	if err := store.SaveLayout(layout); err == nil {
		t.Fatal("SaveLayout hat display=\"kompakt\" angenommen")
	}
}

// Die kompakte Geraetekachel darf bis zu drei Entitaeten ihres Geraets fest
// zeigen - dasselbe Feld wie entity_group, nur fuer einen anderen Typ. Ein
// vierter Eintrag ist kein Fehler, er wird beim Speichern abgeschnitten:
// mehr als drei Zeilen passen optisch nicht in die Kachel.
func TestNormalizeLayoutKeepsAndCapsCompactDeviceEntityRefs(t *testing.T) {
	store := NewStore(t.TempDir())
	layout := Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "Start", Order: 0,
		Groups: []Group{{ID: "g", Name: "Dashboard", Items: []Item{
			{ID: "device:a", Type: "device", Ref: "a", Span: "1", Visible: true, Display: "compact",
				EntityRefs: []string{"a_1", "a_2", "a_3", "a_4"}},
			{ID: "device:b", Type: "device", Ref: "b", Span: "1", Visible: true, Display: "detail",
				EntityRefs: []string{"b_1"}},
			{ID: "device:c", Type: "device", Ref: "c", Span: "1", Visible: true, Display: "compact"},
		}}},
	}}}
	if err := store.SaveLayout(layout); err != nil {
		t.Fatalf("SaveLayout: %v", err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatalf("LoadLayout: %v", err)
	}
	items := loaded.Pages[0].Groups[0].Items
	if got := items[0].EntityRefs; len(got) != 3 || got[0] != "a_1" || got[2] != "a_3" {
		t.Errorf("compact device refs = %v, want [a_1 a_2 a_3]", got)
	}
	if items[1].EntityRefs != nil {
		t.Errorf("detail device behaelt entity_refs %v, want nil", items[1].EntityRefs)
	}
	if items[2].EntityRefs != nil {
		t.Errorf("compact device ohne Auswahl = %v, want nil", items[2].EntityRefs)
	}
}

// entity_group darf sich durch die neue device-Verzweigung nicht aendern:
// nach normalizeLayout weiterhin nie nil, sondern die leere Liste. (Der
// Save/Load-Roundtrip nil-t leere Slices ueber cloneLayout - ein
// vorbestehender Nebeneffekt, der nichts mit dieser Verzweigung zu tun hat -
// deshalb hier normalizeLayout direkt, wie die Nachbartests.)
func TestNormalizeLayoutEntityGroupRefsUnchanged(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{
		ID: "p", Name: "Start", Order: 0,
		Groups: []Group{{ID: "g", Name: "Dashboard", Items: []Item{
			{ID: "grp", Type: "entity_group", Span: "1", Visible: true},
		}}},
	}}})
	if refs := layout.Pages[0].Groups[0].Items[0].EntityRefs; refs == nil {
		t.Error("entity_group entity_refs ist nil, want []string{}")
	}
}

func TestNormalizeDevicePrefsCapsTrimsAndSorts(t *testing.T) {
	value := normalizeDevicePrefs(DevicePrefs{Devices: []DevicePrefsEntry{
		{DeviceID: "zeta", Icon: " mdi:battery ", FavoriteRefs: []string{"z_1", "z_2", "z_1", "", "z_3", "z_4"}},
		{DeviceID: " alpha ", PinFavorites: true},
		{DeviceID: "  ", Icon: "mdi:solar-panel"},
		{DeviceID: "leer", Icon: "   "},
	}})

	if value.Version != 1 {
		t.Fatalf("Version = %d, want 1", value.Version)
	}
	if len(value.Devices) != 2 {
		t.Fatalf("Devices = %#v, want alpha and zeta only", value.Devices)
	}
	if value.Devices[0].DeviceID != "alpha" || value.Devices[1].DeviceID != "zeta" {
		t.Fatalf("Devices are not sorted by device_id: %#v", value.Devices)
	}
	zeta := value.Devices[1]
	if zeta.Icon != "mdi:battery" {
		t.Errorf("Icon = %q, want the trimmed name", zeta.Icon)
	}
	if got := zeta.FavoriteRefs; len(got) != 3 || got[0] != "z_1" || got[1] != "z_2" || got[2] != "z_3" {
		t.Errorf("FavoriteRefs = %#v, want three unique refs in order", got)
	}
}

func TestNormalizeDevicePrefsDropsEmptyRecords(t *testing.T) {
	value := normalizeDevicePrefs(DevicePrefs{Version: 1, Devices: []DevicePrefsEntry{
		{DeviceID: "node", Icon: "mdi:chip-outline"},
		{DeviceID: "node"},
	}})

	if len(value.Devices) != 0 {
		t.Fatalf("Devices = %#v, want the reset record to disappear entirely", value.Devices)
	}
}

func TestValidateDevicePrefsRejectsUnsupportedIconName(t *testing.T) {
	err := validateDevicePrefs(DevicePrefs{Version: 1, Devices: []DevicePrefsEntry{
		{DeviceID: "node", Icon: "<script>"},
	}})

	if err == nil {
		t.Fatal("validateDevicePrefs accepted an icon name that is not mdi:*")
	}
}

func TestSaveDevicePrefsEntryMergesAndBumpsGeneration(t *testing.T) {
	store := NewStore(t.TempDir())
	before := store.DevicePrefsGeneration()

	if _, err := store.SaveDevicePrefsEntry(DevicePrefsEntry{DeviceID: "node", Icon: "mdi:raspberry-pi"}); err != nil {
		t.Fatalf("SaveDevicePrefsEntry: %v", err)
	}
	if _, err := store.SaveDevicePrefsEntry(DevicePrefsEntry{DeviceID: "shelly", FavoriteRefs: []string{"shelly_power"}}); err != nil {
		t.Fatalf("SaveDevicePrefsEntry: %v", err)
	}
	if _, err := store.SaveDevicePrefsEntry(DevicePrefsEntry{DeviceID: "node", Icon: "mdi:home-battery", PinFavorites: true}); err != nil {
		t.Fatalf("SaveDevicePrefsEntry: %v", err)
	}

	byID, err := store.DevicePrefsByID()
	if err != nil {
		t.Fatalf("DevicePrefsByID: %v", err)
	}
	if got := byID["node"]; got.Icon != "energy-node:battery-home" || !got.PinFavorites {
		t.Errorf("node = %#v, want the merged icon and the pin flag", got)
	}
	if got := byID["shelly"]; len(got.FavoriteRefs) != 1 || got.FavoriteRefs[0] != "shelly_power" {
		t.Errorf("shelly = %#v, want its own record untouched", got)
	}
	if store.DevicePrefsGeneration() != before+3 {
		t.Errorf("DevicePrefsGeneration = %d, want %d", store.DevicePrefsGeneration(), before+3)
	}
}

func TestLoadDevicePrefsSurvivesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if _, err := store.SaveDevicePrefs(DevicePrefs{Devices: []DevicePrefsEntry{
		{DeviceID: "node", Icon: "mdi:raspberry-pi", FavoriteRefs: []string{"node_cpu"}, PinFavorites: true},
	}}); err != nil {
		t.Fatalf("SaveDevicePrefs: %v", err)
	}

	reloaded, err := NewStore(dir).LoadDevicePrefs()
	if err != nil {
		t.Fatalf("LoadDevicePrefs: %v", err)
	}
	if len(reloaded.Devices) != 1 || reloaded.Devices[0].Icon != "energy-node:raspberry-pi" || !reloaded.Devices[0].PinFavorites {
		t.Fatalf("reloaded = %#v, want the saved record", reloaded.Devices)
	}
}

func TestSprachwaehlerIstStandardmaessigSichtbar(t *testing.T) {
	if Default().LanguageSwitchHidden {
		t.Fatal("der Sprachwaehler muss in der Vorgabe sichtbar sein")
	}
	if normalizeSettings(Settings{}).LanguageSwitchHidden {
		t.Fatal("nicht gesetzt muss 'sichtbar' bedeuten")
	}
	hidden := Default()
	hidden.LanguageSwitchHidden = true
	if !normalizeSettings(hidden).LanguageSwitchHidden {
		t.Fatal("ein bewusstes Ausblenden darf nicht zurueckgedreht werden")
	}
	if err := validateSettings(hidden); err != nil {
		t.Fatalf("ausgeblendeter Waehler ist ungueltig: %v", err)
	}
}

func TestSchemaKenntDenSprachwaehlerSchalter(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	property, ok := schema.Properties["language_switch_hidden"]
	if !ok || property.Type != "boolean" || property.Default != false {
		t.Fatalf("language_switch_hidden = %+v (vorhanden: %v), want boolean/false", property, ok)
	}
	if !slices.Contains(schema.Required, "language_switch_hidden") {
		t.Fatal("language_switch_hidden fehlt in required")
	}
}

func TestStoreDefaultsNumberFormatToAuto(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"health_score_threshold":3,"sweep_interval_seconds":300,"show_runtime_status":true,"device_view_mode":"control","theme":"mint"}`
	if err := os.WriteFile(dir+"/settings.json", []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if value.NumberFormat != "auto" || value.NumberGrouping != "match" {
		t.Fatalf("number format = %q/%q, want auto/match", value.NumberFormat, value.NumberGrouping)
	}
}

func TestStorePersistsNumberFormat(t *testing.T) {
	store := NewStore(t.TempDir())
	value := Default()
	value.NumberFormat = "comma"
	value.NumberGrouping = "thin"
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(store.dir).LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.NumberFormat != "comma" || loaded.NumberGrouping != "thin" {
		t.Fatalf("number format = %q/%q, want comma/thin", loaded.NumberFormat, loaded.NumberGrouping)
	}
}

func TestStoreRejectsUnknownNumberFormat(t *testing.T) {
	for _, mutate := range []func(*Settings){
		func(s *Settings) { s.NumberFormat = "de" },
		func(s *Settings) { s.NumberGrouping = "space" },
	} {
		value := Default()
		mutate(&value)
		if err := NewStore(t.TempDir()).SaveSettings(value); err == nil {
			t.Fatalf("accepted %q/%q", value.NumberFormat, value.NumberGrouping)
		}
	}
}

func TestBridgeAddressWarningKey(t *testing.T) {
	tests := []struct {
		name    string
		address string
		key     string
	}{
		{
			name:    "IPv4 tailnet address",
			address: "100.64.1.2",
			key:     "",
		},
		{
			name:    "IPv4 tailnet address with port",
			address: "100.64.1.2:1883",
			key:     "",
		},
		{
			name:    "private RFC1918 address",
			address: "192.168.1.2",
			key:     "",
		},
		{
			name:    "private RFC1918 address with port",
			address: "192.168.1.2:1883",
			key:     "",
		},
		{
			name:    "public IPv4 address",
			address: "8.8.8.8",
			key:     "bridge.address_warning.outside_tailnet",
		},
		{
			name:    "public IPv4 address with port",
			address: "8.8.8.8:1883",
			key:     "bridge.address_warning.outside_tailnet",
		},
		{
			name:    "non-IPv4 hostname",
			address: "host.local",
			key:     "bridge.address_warning.not_ipv4",
		},
		{
			name:    "non-IPv4 hostname with port",
			address: "host.local:1883",
			key:     "bridge.address_warning.not_ipv4",
		},
	}

	// Load de.json to verify keys exist
	var de map[string]string
	deData, err := os.ReadFile("../webui/catalogs/de.json")
	if err != nil {
		t.Fatalf("failed to read de.json: %v", err)
	}
	if err := json.Unmarshal(deData, &de); err != nil {
		t.Fatalf("failed to parse de.json: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BridgeAddressWarningKey(tt.address)
			if got != tt.key {
				t.Errorf("BridgeAddressWarningKey(%q) = %q, want %q", tt.address, got, tt.key)
			}

			// Verify that the returned key (if non-empty) exists in de.json
			if got != "" {
				if _, ok := de[got]; !ok {
					t.Errorf("BridgeAddressWarningKey(%q) returned %q but key not found in de.json", tt.address, got)
				}

				// Verify that the German text matches what BridgeAddressWarning returns
				warning := BridgeAddressWarning(tt.address)
				if warning == "" {
					t.Errorf("BridgeAddressWarning(%q) returned empty but key was %q", tt.address, got)
				}
				if catalogText := de[got]; catalogText != warning {
					t.Errorf("BridgeAddressWarningKey(%q): de.json text %q != BridgeAddressWarning text %q", tt.address, catalogText, warning)
				}
			}
		})
	}
}

// Bis 2026-10 kannte HistoryView die drei Felder nicht: history.js schickte
// sie mit, der Server warf sie beim Dekodieren weg, und eine Sicht mit
// festem Datumsbereich kam als relativer Zeitraum zurueck.
func TestHistoryViewKeepsAFixedDateRange(t *testing.T) {
	store := NewStore(t.TempDir())
	value := Default()
	value.HistoryViews = []HistoryView{
		{ID: "fest", Name: "Fest", Series: []string{"role:pv"}, RangeHours: 6, RangeMode: HistoryRangeModeCustom, RangeFrom: 1_700_000_000_000, RangeTo: 1_700_086_400_000, Aggregate: "avg"},
		// relativ: from/to sind bedeutungslos und werden geleert
		{ID: "rel", Name: "Relativ", Series: []string{}, RangeHours: 24, RangeMode: HistoryRangeModeRelative, RangeFrom: 5, RangeTo: 9, Aggregate: "max"},
		// custom ohne Ende: kein gueltiger Bereich, faellt auf relativ zurueck
		{ID: "halb", Name: "Halb", Series: []string{}, RangeHours: 24, RangeMode: HistoryRangeModeCustom, RangeFrom: 5, Aggregate: "min"},
		// Altbestand ohne range_mode bleibt ohne
		{ID: "alt", Name: "Alt", Series: []string{}, RangeHours: 168, Aggregate: "avg"},
	}
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	views := loaded.HistoryViews
	if views[0].RangeMode != HistoryRangeModeCustom || views[0].RangeFrom != 1_700_000_000_000 || views[0].RangeTo != 1_700_086_400_000 {
		t.Fatalf("fester Bereich verloren: %#v", views[0])
	}
	if views[1].RangeMode != HistoryRangeModeRelative || views[1].RangeFrom != 0 || views[1].RangeTo != 0 {
		t.Fatalf("relative Sicht traegt Grenzen: %#v", views[1])
	}
	if views[2].RangeMode != HistoryRangeModeRelative || views[2].RangeFrom != 0 || views[2].RangeTo != 0 {
		t.Fatalf("halber custom-Bereich nicht zurueckgesetzt: %#v", views[2])
	}
	if views[3].RangeMode != "" || views[3].RangeHours != 168 {
		t.Fatalf("Altbestand veraendert: %#v", views[3])
	}
}

func TestNormalizeLayoutHistoryView(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			// gebunden: die Sicht liefert alles, die eigenen Felder fallen weg
			{ID: "a", Type: "history_view", Ref: "view-1", Span: "2", Visible: true, Title: "weg", HistorySeries: []string{"role:pv"}, HistoryRangeHours: "6", HistoryAggregate: "max"},
			// eigene Einstellung ohne Werte: Defaults, Titel bleibt
			{ID: "b", Type: "history_view", Span: "2", Visible: true, Title: "PV heute"},
			// eigene Einstellung mit ungueltigen Werten: Defaults
			{ID: "c", Type: "history_view", Span: "2", Visible: true, HistorySeries: []string{"role:pv", "role:grid"}, HistoryRangeHours: "48", HistoryAggregate: "median"},
			// fremder Typ: alle drei Felder weg
			{ID: "d", Type: "energy_day", Span: "2", Visible: true, HistorySeries: []string{"role:pv"}, HistoryRangeHours: "6", HistoryAggregate: "min"},
		},
	}}}}})
	items := layout.Pages[0].Groups[0].Items
	if items[0].Title != "" || items[0].HistorySeries != nil || items[0].HistoryRangeHours != "" || items[0].HistoryAggregate != "" {
		t.Fatalf("gebundene Kachel traegt eigene Felder: %#v", items[0])
	}
	if items[1].Title != "PV heute" || items[1].HistoryRangeHours != "24" || items[1].HistoryAggregate != "avg" {
		t.Fatalf("eigene Einstellung ohne Werte: %#v", items[1])
	}
	if len(items[2].HistorySeries) != 2 || items[2].HistoryRangeHours != "24" || items[2].HistoryAggregate != "avg" {
		t.Fatalf("eigene Einstellung mit ungueltigen Werten: %#v", items[2])
	}
	if items[3].HistorySeries != nil || items[3].HistoryRangeHours != "" || items[3].HistoryAggregate != "" {
		t.Fatalf("energy_day traegt history-Felder: %#v", items[3])
	}
}

// Die Zeitraumvorgaben einer eigenen Verlauf-Kachel: 3 Monate (2160 h) bleibt,
// ein unbekannter Wert faellt auf den Standard 24 h zurueck.
func TestNormalizeLayoutHistoryRangeHoursKeepsQuarterPreset(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			{ID: "a", Type: "history_view", Span: "2", Visible: true, HistoryRangeHours: "2160"},
			{ID: "b", Type: "history_view", Span: "2", Visible: true, HistoryRangeHours: "999"},
		},
	}}}}})
	items := layout.Pages[0].Groups[0].Items
	if items[0].HistoryRangeHours != "2160" {
		t.Fatalf("3-Monats-Vorgabe verloren: %q", items[0].HistoryRangeHours)
	}
	if items[1].HistoryRangeHours != "24" {
		t.Fatalf("unbekannte Vorgabe nicht auf 24 gesetzt: %q", items[1].HistoryRangeHours)
	}
}

func TestSaveLayoutAcceptsAHistoryViewAndRoundTripsIt(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{
			{ID: "own", Type: "history_view", Span: "2", Visible: true, Title: "Netz", HistorySeries: []string{"role:grid"}, HistoryRangeHours: "168", HistoryAggregate: "min"},
			{ID: "bound", Type: "history_view", Ref: "view-gone", Span: "1", Visible: true},
		},
	}}}}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadLayout()
	if err != nil {
		t.Fatal(err)
	}
	own, bound := loaded.Pages[0].Groups[0].Items[0], loaded.Pages[0].Groups[0].Items[1]
	if own.Title != "Netz" || len(own.HistorySeries) != 1 || own.HistorySeries[0] != "role:grid" || own.HistoryRangeHours != "168" || own.HistoryAggregate != "min" {
		t.Fatalf("eigene Kachel nicht erhalten: %#v", own)
	}
	// Ein Ref auf eine nicht (mehr) existierende Sicht bleibt stehen - Layout
	// und Settings sind getrennte Dokumente.
	if bound.Ref != "view-gone" {
		t.Fatalf("Ref verloren: %#v", bound)
	}
}

func TestCloneLayoutCopiesHistorySeries(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{{ID: "own", Type: "history_view", Span: "2", Visible: true, HistorySeries: []string{"role:pv"}}},
	}}}}}); err != nil {
		t.Fatal(err)
	}
	first, _ := store.LoadLayout()
	first.Pages[0].Groups[0].Items[0].HistorySeries[0] = "veraendert"
	second, _ := store.LoadLayout()
	if second.Pages[0].Groups[0].Items[0].HistorySeries[0] != "role:pv" {
		t.Fatal("LoadLayout teilt das Serien-Slice mit dem Cache")
	}
}

func TestHistoryViewRejectsAnUnknownRangeMode(t *testing.T) {
	value := Default()
	value.HistoryViews = []HistoryView{{ID: "x", Name: "X", Series: []string{}, RangeHours: 6, RangeMode: "absolute", Aggregate: "avg"}}
	if err := NewStore(t.TempDir()).SaveSettings(value); err == nil {
		t.Fatal("unbekannter range_mode wurde angenommen")
	}
}

func TestDeviceMapLayersDefaultWhenMissingFromFile(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"nodes":[{"device_id":"a","x":1,"y":2}],"view":{"snap_to_grid":false,"show_grid":false,"grid_size":40,"edge_style":"straight"}}`
	if err := os.WriteFile(filepath.Join(dir, "device-map.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.Layers != DefaultDeviceMapLayers() {
		t.Fatalf("layers = %#v, want defaults %#v for a file written before layers existed", got.View.Layers, DefaultDeviceMapLayers())
	}
	if got.View.WidthByPower {
		t.Fatal("width_by_power must default to false")
	}
}

func TestDeviceMapLayersRoundTrip(t *testing.T) {
	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.View.Layers = DeviceMapLayers{Wiring: false, Energy: true, Balance: false, Data: false}
	value.View.WidthByPower = true
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.Layers != value.View.Layers || !got.View.WidthByPower {
		t.Fatalf("view = %#v, want layers and width_by_power round-tripped", got.View)
	}
}

func TestDeviceMapLossesLayerStaysOutOfOldFiles(t *testing.T) {
	dir := t.TempDir()
	old := `{"version":1,"nodes":[],"view":{"grid_size":40,"edge_style":"straight","layers":{"wiring":true,"energy":true,"balance":false,"data":false}}}`
	if err := os.WriteFile(filepath.Join(dir, "device-map.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.Layers.Losses {
		t.Fatal("losses must default to false for a file with four layers")
	}
	if err := store.SaveDeviceMap(got); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "device-map.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "losses") {
		t.Fatalf("saved file must not contain losses while it is false: %s", saved)
	}
}

func TestDeviceMapLossesLayerSchemaAndRoundTrip(t *testing.T) {
	withLosses := []byte(`{"version":1,"nodes":[],"view":{"grid_size":40,"edge_style":"straight","layers":{"wiring":true,"energy":true,"balance":false,"data":false,"losses":true}}}`)
	if err := config.ValidateDocument(withLosses, deviceMapSchema); err != nil {
		t.Fatalf("schema must accept layers.losses: %v", err)
	}
	old := []byte(`{"version":1,"nodes":[],"view":{"grid_size":40,"edge_style":"straight","layers":{"wiring":true,"energy":true,"balance":false,"data":false}}}`)
	if err := config.ValidateDocument(old, deviceMapSchema); err != nil {
		t.Fatalf("schema must accept a file without layers.losses: %v", err)
	}

	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.View.Layers.Losses = true
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if !got.View.Layers.Losses {
		t.Fatal("losses = false after round trip, want true")
	}
}

func TestDeviceMapHideAutomationLinksRoundTrip(t *testing.T) {
	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.View.HideAutomationLinks = true
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if !got.View.HideAutomationLinks {
		t.Fatalf("view = %#v, want hide_automation_links round-tripped as true", got.View)
	}
}

func TestDeviceMapWithoutHideAutomationLinksShowsThem(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"nodes":[],"view":{"snap_to_grid":false,"show_grid":false,"grid_size":40,"edge_style":"curved"}}`
	if err := os.WriteFile(filepath.Join(dir, "device-map.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.HideAutomationLinks {
		t.Fatal("a file without hide_automation_links must load as false (lines shown)")
	}
}

func TestDeviceMapWithoutWiringTypesShowsAll(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"nodes":[],"view":{"snap_to_grid":false,"show_grid":false,"grid_size":40,"edge_style":"straight"}}`
	if err := os.WriteFile(filepath.Join(dir, "device-map.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.WiringTypes != (DeviceMapWiringTypes{true, true, true}) {
		t.Fatalf("wiring_types = %#v, want all three types shown for a file without wiring_types", got.View.WiringTypes)
	}
}

func TestDeviceMapWiringTypesRoundTrip(t *testing.T) {
	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.View.WiringTypes = DeviceMapWiringTypes{Energy: true, Data: false, Info: false}
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if got.View.WiringTypes != value.View.WiringTypes {
		t.Fatalf("wiring_types = %#v, want %#v round-tripped", got.View.WiringTypes, value.View.WiringTypes)
	}
}

func TestDeviceMapLayersRestoredRevisionWithoutLayersGetsDefaults(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	legacy := DeviceMap{Version: 1, Nodes: []DeviceMapNode{{DeviceID: "a"}}}
	if err := store.SaveDeviceMap(legacy); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveDeviceMap(NewDeviceMap()); err != nil {
		t.Fatal(err)
	}
	revisions, err := store.DeviceMapRevisions()
	if err != nil || len(revisions) == 0 {
		t.Fatalf("revisions %v, err %v", revisions, err)
	}
	// Strip "layers" from the stored revision so it looks like one written by an older dashboard.
	path := revisions[0].Path
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc["view"].(map[string]any), "layers")
	stripped, _ := json.Marshal(doc)
	if err := os.WriteFile(path, stripped, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := store.RestoreDeviceMap(revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if restored.View.Layers != DefaultDeviceMapLayers() {
		t.Fatalf("restored layers = %#v, want defaults", restored.View.Layers)
	}
}

func TestDeviceMapRejectsPartialLayers(t *testing.T) {
	data := []byte(`{"version":1,"nodes":[],"view":{"grid_size":40,"edge_style":"straight","layers":{"wiring":true}}}`)
	if err := config.ValidateDocument(data, deviceMapSchema); err == nil {
		t.Fatal("expected layers without all four keys to be rejected")
	}
}

func TestDeviceMapVersion2AcceptsVirtualNodesAndReadsVersion1(t *testing.T) {
	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.Version = 1
	value.Nodes = []DeviceMapNode{{DeviceID: "netz", X: 1, Y: 2}, {VirtualID: "group:garage", X: 3, Y: 4}}
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	loaded, _ := store.LoadDeviceMap()
	if loaded.Version != 3 || loaded.Nodes[1].VirtualID != "group:garage" {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestDeviceMapRejectsBadNodes(t *testing.T) {
	for name, node := range map[string]DeviceMapNode{
		"both":    {DeviceID: "a", VirtualID: "group:a"},
		"none":    {},
		"pattern": {VirtualID: "garage"},
	} {
		value := NewDeviceMap()
		value.Nodes = []DeviceMapNode{node}
		if err := NewStore(t.TempDir()).SaveDeviceMap(value); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	value := NewDeviceMap()
	value.Nodes = []DeviceMapNode{{VirtualID: "group:a"}, {VirtualID: "group:a"}}
	if err := NewStore(t.TempDir()).SaveDeviceMap(value); err == nil {
		t.Error("duplicate virtual node accepted")
	}
}

func TestDeviceMapSubDevicesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	value := NewDeviceMap()
	value.SubDevices = []DeviceMapSubDevice{{ID: "sub:waschmaschine", Label: "  Waschmaschine ", Icon: "energy-node:plug", DeviceID: "plug_b", EntityID: "plug_b_power"}}
	value.Nodes = []DeviceMapNode{{VirtualID: "sub:waschmaschine", X: 10, Y: 20}}
	if err := NewStore(dir).SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	// A fresh store reads the file, not the in-memory cache of the writer.
	got, err := NewStore(dir).LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.SubDevices) != 1 || got.SubDevices[0].Label != "Waschmaschine" {
		t.Fatalf("sub-devices = %+v, want the trimmed label", got.SubDevices)
	}
	if len(got.Nodes) != 1 || got.Nodes[0].VirtualID != "sub:waschmaschine" || got.Nodes[0].X != 10 || got.Nodes[0].Y != 20 {
		t.Fatalf("nodes = %+v", got.Nodes)
	}
	if labels := got.SubDeviceLabels(); !reflect.DeepEqual(labels, map[string]string{"plug_b_power": "Waschmaschine"}) {
		t.Fatalf("labels = %v", labels)
	}
	if sub, ok := got.SubDevice("sub:waschmaschine"); !ok || sub.DeviceID != "plug_b" {
		t.Fatalf("SubDevice = %+v, %v", sub, ok)
	}
}

func TestDeviceMapSubDeviceRules(t *testing.T) {
	sub := func(id, label, entity string) DeviceMapSubDevice {
		return DeviceMapSubDevice{ID: id, Label: label, Icon: "energy-node:plug", DeviceID: "plug_b", EntityID: entity}
	}
	rejected := map[string]struct {
		value DeviceMap
		key   string
	}{
		"duplicate entity": {
			DeviceMap{SubDevices: []DeviceMapSubDevice{sub("sub:a", "A", "e1"), sub("sub:b", "B", "e1")}},
			"error.sub_device_duplicate",
		},
		"empty label": {
			DeviceMap{SubDevices: []DeviceMapSubDevice{sub("sub:a", "", "e1")}},
			"error.sub_device_label_invalid",
		},
		"65 runes": {
			DeviceMap{SubDevices: []DeviceMapSubDevice{sub("sub:a", strings.Repeat("ä", 65), "e1")}},
			"error.sub_device_label_invalid",
		},
		"edge to sub-device": {
			DeviceMap{
				SubDevices: []DeviceMapSubDevice{sub("sub:x", "X", "e2")},
				Edges:      []RelationOverride{{ID: "edge1", ChildID: "sub:x", ParentID: "plug_b", Kind: "via_device"}},
			},
			"error.sub_device_edge_invalid",
		},
	}
	for name, tc := range rejected {
		err := NewStore(t.TempDir()).SaveDeviceMap(tc.value)
		typed, ok := uierror.From(err)
		if !ok || typed.Key != tc.key {
			t.Errorf("%s: err = %v, want catalog key %s", name, err, tc.key)
		}
	}
	for name, id := range map[string]string{"upper case": "sub:Wasch", "no prefix": "waschmaschine"} {
		value := NewDeviceMap()
		value.SubDevices = []DeviceMapSubDevice{sub(id, "Waschmaschine", "e3")}
		if err := NewStore(t.TempDir()).SaveDeviceMap(value); err == nil {
			t.Errorf("%s: id %q accepted", name, id)
		}
	}
	accepted := NewDeviceMap()
	accepted.SubDevices = []DeviceMapSubDevice{sub("sub:a", strings.Repeat("ä", 64), "e4")}
	if err := NewStore(t.TempDir()).SaveDeviceMap(accepted); err != nil {
		t.Errorf("64 runes rejected: %v", err)
	}

	value := NewDeviceMap()
	value.SubDevices = []DeviceMapSubDevice{sub("sub:x", " X ", "e5")}
	value.EdgeProps = []DeviceMapEdgeProp{
		{ParentID: "plug_b", ChildID: "sub:x", Type: "data", Direction: "reversed", Channel: 2},
		{ParentID: "plug_b", ChildID: "sub:gone", Type: "energy"},
	}
	value.Nodes = []DeviceMapNode{{VirtualID: "sub:gone", X: 1, Y: 1}}
	dir := t.TempDir()
	if err := NewStore(dir).SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	// Normalizing must not write into the caller's slice.
	if value.SubDevices[0].Label != " X " {
		t.Fatalf("caller's sub-device label changed to %q", value.SubDevices[0].Label)
	}
	got, err := NewStore(dir).LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.EdgeProps) != 1 {
		t.Fatalf("edge_props = %+v, want only the pair to the existing sub-device", got.EdgeProps)
	}
	if prop := got.EdgeProps[0]; prop.Type != "energy" || prop.Direction != "" || prop.Channel != 2 {
		t.Fatalf("edge prop = %+v, want energy without direction and channel 2", prop)
	}
	if len(got.Nodes) != 0 {
		t.Fatalf("nodes = %+v, want the orphan sub-device node dropped", got.Nodes)
	}
}

func TestPatchEnergyMergesUnderOneLockAndWritesARevision(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{"a": {Role: energy.RolePV}}}); err != nil {
		t.Fatal(err)
	}
	value, err := store.PatchEnergy(func(current *EnergyConfig) error {
		current.Assignments["b"] = energy.Assignment{Role: energy.RoleLoad}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if value.Assignments["a"].Role != energy.RolePV || value.Assignments["b"].Role != energy.RoleLoad {
		t.Fatalf("merged assignments = %+v", value.Assignments)
	}
	revisions, err := store.EnergyRevisions()
	if err != nil || len(revisions) != 1 {
		t.Fatalf("revisions = %v, %v, want exactly one", revisions, err)
	}
}

func TestPatchEnergyKeepsTheFileWhenMutateOrValidationFails(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{"a": {Role: energy.RolePV}}}); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("stop")
	if _, err := store.PatchEnergy(func(*EnergyConfig) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("err = %v, want sentinel", err)
	}
	if _, err := store.PatchEnergy(func(current *EnergyConfig) error {
		current.Assignments["a"] = energy.Assignment{Role: "nonsense"}
		return nil
	}); err == nil {
		t.Fatal("an invalid role must be rejected")
	}
	value, _ := store.LoadEnergy()
	if value.Assignments["a"].Role != energy.RolePV {
		t.Fatalf("stored role changed to %q", value.Assignments["a"].Role)
	}
}

func validEnergyWithModel() EnergyConfig {
	return EnergyConfig{
		Assignments: map[string]energy.Assignment{"werkstatt_power": {Role: energy.CustomRole("werkstatt")}},
		Categories:  map[string]energy.Category{"werkstatt": {Label: "Werkstatt", Base: energy.CategoryConsumer, Color: "cat_1", Icon: "mdi:home"}},
		Groups: map[string]energy.Group{
			"garage": {Label: "Garage", Members: energy.GroupMembers{Devices: []string{"wallbox"}, Groups: []string{"bank"}}, Role: energy.CustomRole("werkstatt")},
			"bank":   {Label: "Bank", Members: energy.GroupMembers{Devices: []string{"saege"}, Groups: []string{}}},
		},
	}
}

func TestSaveEnergyAcceptsCategoriesAndGroups(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(validEnergyWithModel()); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadEnergy()
	if err != nil || loaded.Groups["garage"].Members.Groups[0] != "bank" || loaded.Model().Categories["werkstatt"].Base != energy.CategoryConsumer {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
}

func invalidEnergyCases() map[string]func(*EnergyConfig) {
	return map[string]func(*EnergyConfig){
		"role_unknown":       func(c *EnergyConfig) { c.Assignments["x"] = energy.Assignment{Role: "nonsense"} },
		"category_unknown":   func(c *EnergyConfig) { c.Assignments["x"] = energy.Assignment{Role: energy.CustomRole("fehlt")} },
		"id_invalid":         func(c *EnergyConfig) { c.Categories["Groß"] = c.Categories["werkstatt"] },
		"group_role_invalid": func(c *EnergyConfig) { g := c.Groups["bank"]; g.Role = energy.RoleWallbox; c.Groups["bank"] = g },
		"group_duplicate_member": func(c *EnergyConfig) {
			g := c.Groups["bank"]
			g.Members.Devices = append(g.Members.Devices, "wallbox")
			c.Groups["bank"] = g
		},
		"group_unknown_member": func(c *EnergyConfig) {
			g := c.Groups["bank"]
			g.Members.Groups = []string{"fehlt"}
			c.Groups["bank"] = g
		},
		"group_cycle": func(c *EnergyConfig) {
			g := c.Groups["bank"]
			g.Members.Groups = []string{"garage"}
			c.Groups["bank"] = g
		},
		"group_nested_role": func(c *EnergyConfig) {
			g := c.Groups["bank"]
			g.Role = energy.CustomRole("werkstatt")
			c.Groups["bank"] = g
		},
	}
}

func TestSaveEnergyRejectsInvalidModels(t *testing.T) {
	for name, mutate := range invalidEnergyCases() {
		value := validEnergyWithModel()
		mutate(&value)
		err := NewStore(t.TempDir()).SaveEnergy(value)
		typed, ok := uierror.From(err)
		if !ok || typed.Key != "error.energy_roles_rejected."+name {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestDevicePrefsMigrateLegacyIconNames(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"version":1,"devices":[{"device_id":"wb","icon":"mdi:ev-station"},{"device_id":"odd","icon":"mdi:does-not-exist"}]}`
	if err := os.WriteFile(filepath.Join(dir, "device-prefs.json"), []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(dir)
	prefs, err := store.LoadDevicePrefs()
	if err != nil {
		t.Fatalf("a legacy device-prefs.json must load, got %v", err)
	}
	byID := map[string]string{}
	for _, entry := range prefs.Devices {
		byID[entry.DeviceID] = entry.Icon
	}
	if byID["wb"] != "energy-node:wallbox" {
		t.Errorf("wb icon = %q, want energy-node:wallbox", byID["wb"])
	}
	if byID["odd"] != "mdi:does-not-exist" {
		t.Errorf("an unknown legacy name must survive untouched, got %q", byID["odd"])
	}
	if _, err := store.SaveDevicePrefsEntry(DevicePrefsEntry{DeviceID: "pi", Icon: "mdi:raspberry-pi"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "device-prefs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "mdi:ev-station") || !strings.Contains(string(data), `"energy-node:raspberry-pi"`) {
		t.Errorf("saved file must hold canonical names, got %s", data)
	}
}

func TestDevicePrefsRejectFreeTextIcon(t *testing.T) {
	store := NewStore(t.TempDir())
	if _, err := store.SaveDevicePrefsEntry(DevicePrefsEntry{DeviceID: "x", Icon: `energy-node:"><b>`}); err == nil {
		t.Error("an icon name with markup must be rejected")
	}
}

func TestEnergyCategoriesMigrateLegacyIconNames(t *testing.T) {
	dir := t.TempDir()
	doc := `{"assignments":{},"categories":{"werkstatt":{"label":"Werkstatt","base":"consumer","color":"cat_1","icon":"mdi:home"}}}`
	if err := os.WriteFile(filepath.Join(dir, "energy.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got := value.Categories["werkstatt"].Icon; got != "energy-node:home" {
		t.Errorf("category icon = %q, want energy-node:home", got)
	}
}

func TestDeviceMapEdgePropChannel(t *testing.T) {
	store := NewStore(t.TempDir())

	energy := NewDeviceMap()
	energy.EdgeProps = []DeviceMapEdgeProp{{ParentID: "plug", ChildID: "pm", Type: "energy", Channel: 2}}
	if err := store.SaveDeviceMap(energy); err != nil {
		t.Fatalf("energy edge with channel 2 must save: %v", err)
	}
	loaded, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.EdgeProps) != 1 || loaded.EdgeProps[0].Channel != 2 {
		t.Fatalf("energy channel did not round-trip: %+v", loaded.EdgeProps)
	}

	data := NewDeviceMap()
	data.EdgeProps = []DeviceMapEdgeProp{{ParentID: "plug", ChildID: "shelly", Type: "data", Channel: 2}}
	if err := store.SaveDeviceMap(data); err != nil {
		t.Fatalf("data edge with a channel must still save: %v", err)
	}
	loaded, err = store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.EdgeProps) != 1 || loaded.EdgeProps[0].Channel != 0 {
		t.Fatalf("data edge must be saved without channel: %+v", loaded.EdgeProps)
	}

	invalid := NewDeviceMap()
	invalid.EdgeProps = []DeviceMapEdgeProp{{ParentID: "plug", ChildID: "pm", Type: "energy", Channel: 17}}
	if err := store.SaveDeviceMap(invalid); err == nil {
		t.Fatal("channel 17 must be rejected by the schema")
	}
}

func TestDeviceMapEdgePropsRoundTrip(t *testing.T) {
	store := NewStore(t.TempDir())
	value := NewDeviceMap()
	value.EdgeProps = []DeviceMapEdgeProp{
		{ParentID: "wr", ChildID: "akku", Type: "energy", Direction: "reversed"},
		{ParentID: "energy_node", ChildID: "shelly", Type: "info"},
	}
	if err := store.SaveDeviceMap(value); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadDeviceMap()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Version != 3 || len(loaded.EdgeProps) != 2 || loaded.EdgeProps[0].Direction != "reversed" {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestDeviceMapEdgePropsValidation(t *testing.T) {
	store := NewStore(t.TempDir())
	cases := map[string][]DeviceMapEdgeProp{
		"unknown type":              {{ParentID: "a", ChildID: "b", Type: "power"}},
		"unknown direction":         {{ParentID: "a", ChildID: "b", Type: "energy", Direction: "sideways"}},
		"direction without energy":  {{ParentID: "a", ChildID: "b", Type: "data", Direction: "reversed"}},
		"self pair":                 {{ParentID: "a", ChildID: "a", Type: "energy"}},
		"duplicate pair either way": {{ParentID: "a", ChildID: "b", Type: "energy"}, {ParentID: "b", ChildID: "a", Type: "data"}},
	}
	for name, props := range cases {
		value := NewDeviceMap()
		value.EdgeProps = props
		if err := store.SaveDeviceMap(value); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}
}

func TestDeviceMapVersion2WithoutEdgePropsStillLoads(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	if err := os.WriteFile(filepath.Join(dir, "device-map.json"), []byte(`{"version":2,"nodes":[{"device_id":"a","x":1,"y":2}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadDeviceMap()
	if err != nil || len(loaded.EdgeProps) != 0 {
		t.Fatalf("loaded = %+v, err = %v", loaded, err)
	}
}

func TestEnergyStatsRecordingDefaultsToAlways(t *testing.T) {
	if Default().EnergyStatsRecording != EnergyStatsRecordingAlways {
		t.Fatalf("Default = %q", Default().EnergyStatsRecording)
	}
	// Alte settings.json ohne den Schluessel: der Nullwert heisst "always".
	if got := normalizeSettings(Settings{}).EnergyStatsRecording; got != EnergyStatsRecordingAlways {
		t.Fatalf("nicht gesetzt = %q, erwartet always", got)
	}
}

func TestEnergyStatsRecordingAcceptsTheThreeModesOnly(t *testing.T) {
	for _, mode := range []string{EnergyStatsRecordingAlways, EnergyStatsRecordingPauseWithCompanion, EnergyStatsRecordingOff} {
		value := Default()
		value.EnergyStatsRecording = mode
		if err := validateSettings(value); err != nil {
			t.Fatalf("%s abgelehnt: %v", mode, err)
		}
		if got := normalizeSettings(value).EnergyStatsRecording; got != mode {
			t.Fatalf("%s wurde zu %q", mode, got)
		}
	}
	bad := Default()
	bad.EnergyStatsRecording = "sometimes"
	if err := validateSettings(bad); err == nil {
		t.Fatal("unbekannter Modus muss abgelehnt werden")
	}
}

func TestEnergyStatsRecordingModeValuesAreStable(t *testing.T) {
	// energystats.Recording* spiegelt diese Werte, ohne das Paket zu
	// importieren. Aendert sich hier etwas, muss recorder.go mitziehen.
	if EnergyStatsRecordingAlways != "always" || EnergyStatsRecordingPauseWithCompanion != "pause_with_companion" || EnergyStatsRecordingOff != "off" {
		t.Fatal("Moduswerte geaendert")
	}
}

func TestChangelogHistoryDefaultsToRecentAndRejectsUnknown(t *testing.T) {
	if Default().ChangelogHistory != ChangelogHistoryRecent {
		t.Fatalf("Default = %q, want recent", Default().ChangelogHistory)
	}
	value := normalizeSettings(Settings{})
	if value.ChangelogHistory != ChangelogHistoryRecent {
		t.Fatalf("empty = %q, want recent", value.ChangelogHistory)
	}
	for _, mode := range []string{ChangelogHistoryRecent, ChangelogHistoryExtended, ChangelogHistoryAll} {
		ok := Default()
		ok.ChangelogHistory = mode
		if err := validateSettings(ok); err != nil {
			t.Fatalf("%s abgelehnt: %v", mode, err)
		}
	}
	bad := Default()
	bad.ChangelogHistory = "forever"
	if err := validateSettings(bad); err == nil {
		t.Fatal("unbekannter changelog_history muss abgelehnt werden")
	}
}

// Bis 2026-10 hiess "load" im Modus combined gemessener Teilverbraucher.
// Beim Laden wird jede solche Zuordnung eine eigene Verbraucher-Kategorie,
// der Modus wird auto. Skalierung und Invertierung bleiben erhalten.
func TestLoadEnergyMigratesCombinedLoadModeToCategories(t *testing.T) {
	dir := t.TempDir()
	doc := `{"assignments":{
		"werkstatt_power":{"role":"load","scale":2,"invert":true},
		"Wasch.Maschine-1":{"role":"load"},
		"pv_power":{"role":"pv"}},
	 "categories":{"gemessen_werkstatt_power":{"label":"Alt","base":"consumer","color":"cat_4","icon":"energy-node:home"}},
	 "interpretation":{"gap_mode":"unknown_consumer","load_mode":"combined"}}`
	if err := os.WriteFile(filepath.Join(dir, "energy.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatalf("LoadEnergy = %v", err)
	}
	if value.Interpretation.LoadMode != energy.LoadModeAuto {
		t.Fatalf("load_mode = %q, want auto", value.Interpretation.LoadMode)
	}
	// Sortiert: "Wasch.Maschine-1" < "werkstatt_power". Die vorhandene
	// Kategorie gemessen_werkstatt_power bleibt unberuehrt.
	wasch := value.Assignments["Wasch.Maschine-1"]
	if wasch.Role != "custom:gemessen_wasch_maschine_1" {
		t.Fatalf("Wasch role = %q", wasch.Role)
	}
	werk := value.Assignments["werkstatt_power"]
	if werk.Role != "custom:gemessen_werkstatt_power_2" || werk.Scale != 2 || !werk.Invert {
		t.Fatalf("werkstatt = %+v", werk)
	}
	if got := value.Categories["gemessen_wasch_maschine_1"]; got != (energy.Category{Label: "Wasch.Maschine-1", Base: energy.CategoryConsumer, Color: "cat_1", Icon: "energy-node:plug-smart"}) {
		t.Fatalf("wasch category = %+v", got)
	}
	if got := value.Categories["gemessen_werkstatt_power_2"]; got.Color != "cat_2" || got.Label != "werkstatt_power" {
		t.Fatalf("werkstatt category = %+v", got)
	}
	if got := value.Categories["gemessen_werkstatt_power"].Label; got != "Alt" {
		t.Fatalf("existing category label = %q, want Alt", got)
	}
	if value.Assignments["pv_power"].Role != energy.RolePV {
		t.Fatal("pv assignment must stay untouched")
	}
}

func TestLoadEnergyMigratesCombinedWithoutLoadAssignments(t *testing.T) {
	dir := t.TempDir()
	doc := `{"assignments":{"pv_power":{"role":"pv"}},"interpretation":{"load_mode":"combined"}}`
	if err := os.WriteFile(filepath.Join(dir, "energy.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	value, err := NewStore(dir).LoadEnergy()
	if err != nil {
		t.Fatalf("LoadEnergy = %v", err)
	}
	if value.Interpretation.LoadMode != energy.LoadModeAuto || value.Categories != nil {
		t.Fatalf("got %+v", value)
	}
}

func TestSaveEnergyMigratesCombinedFromARestoredOrPutDocument(t *testing.T) {
	store := NewStore(t.TempDir())
	value := EnergyConfig{
		Assignments:    map[string]energy.Assignment{"sauna": {Role: energy.RoleLoad}},
		Interpretation: energy.Interpretation{GapMode: energy.GapModeUnknownConsumer, LoadMode: energy.LegacyLoadModeCombined},
	}
	if err := store.SaveEnergy(value); err != nil {
		t.Fatalf("SaveEnergy = %v, want the legacy mode to be migrated", err)
	}
	saved, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Assignments["sauna"].Role != "custom:gemessen_sauna" {
		t.Fatalf("role = %q", saved.Assignments["sauna"].Role)
	}
}

func TestEnergyIDSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Wasch.Maschine-1":      "wasch_maschine_1",
		"__x__":                 "x",
		"äöü":                   "verbraucher",
		strings.Repeat("a", 60): strings.Repeat("a", 40),
	} {
		if got := energyIDSlug(in); got != want {
			t.Errorf("energyIDSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEnergyChannelRules(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{
		"switch.plug_2": {Role: energy.RoleSwitch, Channel: 2},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignments["switch.plug_2"].Channel != 2 {
		t.Fatalf("channel = %d, want 2", got.Assignments["switch.plug_2"].Channel)
	}

	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{
		"switch.plug_default": {Role: energy.RoleSwitch},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignments["switch.plug_default"].Channel != 0 {
		t.Fatalf("channel = %d, want 0 (means 1)", got.Assignments["switch.plug_default"].Channel)
	}

	if err := store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{
		"meter_power": {Role: energy.RolePV, Channel: 3},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignments["meter_power"].Channel != 0 {
		t.Fatalf("a non-switch channel must be dropped, got %d", got.Assignments["meter_power"].Channel)
	}

	err = store.SaveEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{
		"switch.plug_17": {Role: energy.RoleSwitch, Channel: 17},
	}})
	typed, ok := uierror.From(err)
	if !ok || typed.Key != "error.energy_roles_rejected.channel_invalid" {
		t.Fatalf("channel 17: err = %v, want error.energy_roles_rejected.channel_invalid", err)
	}
}

func TestDiffDeviceMap(t *testing.T) {
	base := DeviceMap{
		Version: 1,
		Nodes:   []DeviceMapNode{{DeviceID: "device_a", X: 1, Y: 1}},
		View:    DeviceMapView{SnapToGrid: true, GridSize: 20, EdgeStyle: "curved"},
	}
	cases := []struct {
		name      string
		next      func(DeviceMap) DeviceMap
		structure bool
		view      bool
	}{
		{"same map", func(m DeviceMap) DeviceMap { return m }, false, false},
		{"only show_grid changed", func(m DeviceMap) DeviceMap {
			m.View.ShowGrid = true
			return m
		}, false, true},
		{"only a node moved", func(m DeviceMap) DeviceMap {
			m.Nodes = []DeviceMapNode{{DeviceID: "device_a", X: 5, Y: 1}}
			return m
		}, true, false},
		{"only sub_devices changed", func(m DeviceMap) DeviceMap {
			m.SubDevices = []DeviceMapSubDevice{{ID: "sub:x", Label: "Washer"}}
			return m
		}, false, false},
	}
	for _, tc := range cases {
		structure, view := DiffDeviceMap(base, tc.next(base))
		if structure != tc.structure || view != tc.view {
			t.Errorf("%s: DiffDeviceMap() = (%v, %v), want (%v, %v)", tc.name, structure, view, tc.structure, tc.view)
		}
	}
}

func TestKopfzeileNichtGesetztHeisstVorgabe(t *testing.T) {
	value := normalizeSettings(Settings{})
	if value.DashboardTitle != "" || value.DashboardSubtitle != "" || value.DashboardTitleHidden || value.DashboardSubtitleHidden {
		t.Fatalf("nicht gesetzt = %+v, want leere Texte und sichtbar", value)
	}
	custom := Default()
	custom.DashboardTitle = "  Werkstatt  "
	custom.DashboardSubtitle = "\tHalle 2\n"
	custom.DashboardTitleHidden = true
	custom.DashboardSubtitleHidden = true
	got := normalizeSettings(custom)
	if got.DashboardTitle != "Werkstatt" || got.DashboardSubtitle != "Halle 2" {
		t.Fatalf("Texte = %q / %q, want getrimmt", got.DashboardTitle, got.DashboardSubtitle)
	}
	if !got.DashboardTitleHidden || !got.DashboardSubtitleHidden {
		t.Fatal("ein bewusstes Ausblenden darf nicht zurueckgedreht werden")
	}
	if err := validateSettings(custom); err != nil {
		t.Fatalf("eigene Kopfzeile ist ungueltig: %v", err)
	}
}

func TestSchemaBegrenztDieKopfzeilenTexte(t *testing.T) {
	value := Default()
	value.DashboardTitle = strings.Repeat("x", 81)
	if err := validateSettings(value); err == nil {
		t.Fatal("ein Titel ueber 80 Zeichen muss abgelehnt werden")
	}
	value = Default()
	value.DashboardSubtitle = strings.Repeat("x", 161)
	if err := validateSettings(value); err == nil {
		t.Fatal("ein Untertitel ueber 160 Zeichen muss abgelehnt werden")
	}
}

func TestEnergyChainValidation(t *testing.T) {
	base := func() EnergyConfig {
		return EnergyConfig{Assignments: map[string]energy.Assignment{}, Chains: map[string]energy.Chain{
			"speicher": {Label: "Speicher", Points: []string{"plug", "ac"}, Counting: "plug"},
		}}
	}
	cases := map[string]struct {
		mutate func(*EnergyConfig)
		key    string
	}{
		"valid": {func(*EnergyConfig) {}, ""},
		"id": {func(c *EnergyConfig) {
			c.Chains["A-B"] = energy.Chain{Label: "x", Points: []string{"p", "q"}, Counting: "p"}
		}, "error.energy_roles_rejected.id_invalid"},
		"no label": {func(c *EnergyConfig) { x := c.Chains["speicher"]; x.Label = " "; c.Chains["speicher"] = x }, "error.energy_roles_rejected.chain_label_missing"},
		"one point": {func(c *EnergyConfig) {
			x := c.Chains["speicher"]
			x.Points = []string{"plug"}
			c.Chains["speicher"] = x
		}, "error.energy_roles_rejected.chain_too_few_points"},
		"dup point": {func(c *EnergyConfig) {
			x := c.Chains["speicher"]
			x.Points = []string{"plug", "plug"}
			c.Chains["speicher"] = x
		}, "error.energy_roles_rejected.chain_point_taken"},
		"two chains sharing the end": {func(c *EnergyConfig) {
			c.Chains["b"] = energy.Chain{Label: "b", Points: []string{"ac", "dc"}, Counting: "dc"}
		}, ""},
		"bad counting": {func(c *EnergyConfig) { x := c.Chains["speicher"]; x.Counting = "dc"; c.Chains["speicher"] = x }, "error.energy_roles_rejected.chain_counting_invalid"},
		"bad dir":      {func(c *EnergyConfig) { x := c.Chains["speicher"]; x.Direction = "up"; c.Chains["speicher"] = x }, "error.energy_roles_rejected.chain_direction_invalid"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			value := base()
			tc.mutate(&value)
			err := validateEnergy(value)
			if tc.key == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			typed, ok := uierror.From(err)
			if !ok || typed.Key != tc.key {
				t.Fatalf("err = %v, want key %s", err, tc.key)
			}
		})
	}
}

func TestValidateSharedChainPoint(t *testing.T) {
	chain := func(counting string, points ...string) energy.Chain {
		return energy.Chain{Label: "x", Points: points, Counting: counting}
	}
	config := func(chains map[string]energy.Chain) EnergyConfig {
		return EnergyConfig{Assignments: map[string]energy.Assignment{}, Chains: chains}
	}
	cases := map[string]struct {
		value EnergyConfig
		key   string
	}{
		"shared end of both, first and last": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "r", "q"),
		}), ""},
		"shared first of both": {config(map[string]energy.Chain{
			"a": chain("p", "q", "p"), "b": chain("r", "q", "r"),
		}), ""},
		"shared last of first, first of second": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "q", "r"),
		}), ""},
		"two chains and one unrelated chain": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "r", "q"), "c": chain("s", "s", "t"),
		}), ""},
		"shared point counts in neither": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "q", "r"),
		}), ""},
		"shared point counts in both": {config(map[string]energy.Chain{
			"a": chain("q", "p", "q"), "b": chain("q", "q", "r"),
		}), ""},
		"shared point in the middle of one chain": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q", "r"), "b": chain("s", "s", "q"),
		}), "error.energy_roles_rejected.chain_shared_not_end"},
		"shared point in the middle of the second chain": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("s", "s", "q", "t"),
		}), "error.energy_roles_rejected.chain_shared_not_end"},
		"chain shares two points": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "q", "r"), "c": chain("r", "r", "s"),
		}), "error.energy_roles_rejected.chain_shared_twice"},
		"point in three chains": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q"), "b": chain("r", "q", "r"), "c": chain("s", "q", "s"),
		}), "error.energy_roles_rejected.chain_point_taken"},
		"point twice in one chain": {config(map[string]energy.Chain{
			"a": chain("p", "p", "q", "q"), "b": chain("r", "r", "s"),
		}), "error.energy_roles_rejected.chain_point_taken"},
		"counts in one chain only": {config(map[string]energy.Chain{
			"a": chain("q", "p", "q"), "b": chain("r", "q", "r"),
		}), "error.energy_roles_rejected.chain_shared_counting"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateEnergy(tc.value)
			if tc.key == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			typed, ok := uierror.From(err)
			if !ok || typed.Key != tc.key {
				t.Fatalf("err = %v, want key %s", err, tc.key)
			}
		})
	}
}

func TestEnergyNormalizeClearsReferenceRolesKeepsScale(t *testing.T) {
	value := normalizeEnergy(EnergyConfig{
		Assignments: map[string]energy.Assignment{
			"plug": {Role: energy.RoleBattery},
			"ac":   {Role: energy.RoleBattery, Scale: 2, Invert: true},
		},
		Chains: map[string]energy.Chain{
			"speicher": {Label: "Speicher", Points: []string{"plug", "ac"}, Counting: "plug"},
		},
	})
	if value.Assignments["plug"].Role != energy.RoleBattery {
		t.Fatalf("counting point role = %q, want battery", value.Assignments["plug"].Role)
	}
	ac := value.Assignments["ac"]
	if ac.Role != "" || ac.Scale != 2 || !ac.Invert {
		t.Fatalf("reference point = %#v, want no role, scale 2, invert", ac)
	}
}

func TestEnergyNormalizeAddsOverrideForReferenceWithoutAssignment(t *testing.T) {
	value := normalizeEnergy(EnergyConfig{
		Assignments: map[string]energy.Assignment{},
		Chains: map[string]energy.Chain{
			"speicher": {Label: "Speicher", Points: []string{"plug", "ac"}, Counting: "plug"},
		},
	})
	assignment, ok := value.Assignments["ac"]
	if !ok || assignment.Role != "" {
		t.Fatalf("reference point without assignment: ok=%v assignment=%#v, want an entry without role", ok, assignment)
	}
}

func TestEnergyNormalizeRoleNeeded(t *testing.T) {
	value := normalizeEnergy(EnergyConfig{
		Assignments: map[string]energy.Assignment{"hat_rolle": {Role: energy.RoleBattery}},
		Hidden:      []string{"versteckt"},
		Chains: map[string]energy.Chain{
			"speicher": {Label: "Speicher", Points: []string{"plug", "in_kette"}, Counting: "plug"},
		},
		RoleNeeded: []string{"z", "a", "a", "hat_rolle", "versteckt", "in_kette"},
	})
	if !slices.Equal(value.RoleNeeded, []string{"a", "z"}) {
		t.Fatalf("role_needed = %v, want [a z]", value.RoleNeeded)
	}
}

func TestEnergyWithoutChainsStaysByteIdentical(t *testing.T) {
	data, err := json.Marshal(normalizeEnergy(EnergyConfig{Assignments: map[string]energy.Assignment{}}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "chains") || strings.Contains(string(data), "role_needed") {
		t.Fatalf("energy without chains must not write the new keys: %s", data)
	}
}

func TestValidateChainTolerances(t *testing.T) {
	w := func(v float64) *float64 { return &v }
	base := func(points []string, tolerances ...energy.ChainTolerance) EnergyConfig {
		return EnergyConfig{Assignments: map[string]energy.Assignment{}, Chains: map[string]energy.Chain{
			"speicher": {Label: "Speicher", Points: points, Counting: "plug", Tolerances: tolerances},
		}}
	}
	cases := map[string]struct {
		value EnergyConfig
		key   string
	}{
		"adjacent with W":             {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "plug", B: "ac", W: w(10)}), ""},
		"adjacent with Pct, reversed": {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "ac", B: "plug", Pct: w(5)}), ""},
		"not adjacent":                {base([]string{"plug", "ac", "dc"}, energy.ChainTolerance{A: "plug", B: "dc", W: w(10)}), "error.energy_roles_rejected.chain_tolerance_invalid"},
		"unknown point":               {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "plug", B: "x", W: w(10)}), "error.energy_roles_rejected.chain_tolerance_invalid"},
		"negative W":                  {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "plug", B: "ac", W: w(-1)}), "error.energy_roles_rejected.chain_tolerance_invalid"},
		"negative Pct":                {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "plug", B: "ac", Pct: w(-1)}), "error.energy_roles_rejected.chain_tolerance_invalid"},
		"neither W nor Pct":           {base([]string{"plug", "ac"}, energy.ChainTolerance{A: "plug", B: "ac"}), "error.energy_roles_rejected.chain_tolerance_invalid"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := validateEnergy(tc.value)
			if tc.key == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			typed, ok := uierror.From(err)
			if !ok || typed.Key != tc.key {
				t.Fatalf("err = %v, want key %s", err, tc.key)
			}
		})
	}
}

func TestEnergyFileWithoutTolerancesStaysByteEqual(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	value := EnergyConfig{Assignments: map[string]energy.Assignment{}, Chains: map[string]energy.Chain{
		"speicher": {Label: "Speicher", Points: []string{"plug", "ac"}, Counting: "plug"},
	}}
	if err := store.SaveEnergy(value); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(filepath.Join(dir, "energy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(first), "tolerances") {
		t.Fatalf("energy.json without tolerances mentions the key: %s", first)
	}
	loaded, err := store.LoadEnergy()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveEnergy(loaded); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(filepath.Join(dir, "energy.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("energy.json changed on a round trip:\n%s\n---\n%s", first, second)
	}
}

func TestChainSwitchesDefaultOn(t *testing.T) {
	if Default().ChainSuggestionsDisabled || Default().ChainLearningDisabled {
		t.Fatal("die Messketten-Funktionen muessen in der Vorgabe an sein")
	}
	// Ein nicht gesetzter Nullwert muss "an" bedeuten, sonst liesse sich
	// der Schalter nicht abschalten, weil normalizeSettings ihn zurueckdreht.
	normalized := normalizeSettings(Settings{})
	if normalized.ChainSuggestionsDisabled || normalized.ChainLearningDisabled {
		t.Fatal("nicht gesetzt muss 'an' bedeuten")
	}
}

func TestChainSwitchesPersistAndStayOff(t *testing.T) {
	store := NewStore(t.TempDir())
	value := Default()
	value.ChainSuggestionsDisabled, value.ChainLearningDisabled = true, true
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !got.ChainSuggestionsDisabled || !got.ChainLearningDisabled {
		t.Fatalf("switches after save and load = %+v, want both true", got)
	}
	if normalized := normalizeSettings(Settings{ChainLearningDisabled: true}); !normalized.ChainLearningDisabled {
		t.Fatal("ein bewusstes Abschalten darf nicht zurueckgedreht werden")
	}
}

func TestSchemaKenntDieChainSchalter(t *testing.T) {
	var schema struct {
		Properties map[string]struct {
			Type    string `json:"type"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"chain_suggestions_disabled", "chain_learning_disabled"} {
		property, ok := schema.Properties[key]
		if !ok {
			t.Fatalf("%s fehlt im Schema", key)
		}
		if property.Type != "boolean" || property.Default != false {
			t.Fatalf("%s = %+v, want boolean/false", key, property)
		}
	}
}

func TestLearningProfileDaysZeroNormalizesToDefault(t *testing.T) {
	if got := normalizeSettings(Settings{}).LearningProfileDays; got != 56 {
		t.Fatalf("learning_profile_days after normalize = %d, want 56", got)
	}
}

func TestLearningProfileDaysOutOfRangeIsRejected(t *testing.T) {
	for _, days := range []int{13, 366} {
		value := Default()
		value.LearningProfileDays = days
		if err := validateSettings(value); err == nil {
			t.Fatalf("learning_profile_days %d accepted, want rejection", days)
		}
	}
}

func TestLearningLevelInvalidIsRejected(t *testing.T) {
	value := Default()
	value.LearningLevel = "turbo"
	if err := validateSettings(value); err == nil {
		t.Fatal("learning_level turbo accepted, want rejection")
	}
}

func TestLearningMinutesDefaultsWhenMissing(t *testing.T) {
	got := normalizeSettings(Settings{})
	if got.LearningMinutesMode != "auto" || got.LearningMinutesLocation != "auto" || got.LearningMinutesDays != 60 {
		t.Fatalf("learning minutes = %q, %q, %d, want auto, auto, 60", got.LearningMinutesMode, got.LearningMinutesLocation, got.LearningMinutesDays)
	}
}

func TestLearningMinutesOutOfRangeIsRejected(t *testing.T) {
	value := Default()
	value.LearningMinutesDays = 366
	if err := validateSettings(value); err == nil {
		t.Fatal("learning_minutes_days 366 accepted, want rejection")
	}
	// normalizeSettings maps 0 to the default, so the schema only sees 0 when
	// the raw document is validated.
	raw, err := json.Marshal(Settings{LearningMinutesMode: "auto", LearningMinutesLocation: "auto", LearningMinutesDays: 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateDocument(raw, settingsSchema); err == nil {
		t.Fatal("learning_minutes_days 0 accepted by the schema, want rejection")
	}
}

func TestLearningMinutesInvalidEnumIsRejected(t *testing.T) {
	for _, mutate := range []func(*Settings){
		func(v *Settings) { v.LearningMinutesMode = "sometimes" },
		func(v *Settings) { v.LearningMinutesLocation = "cloud" },
	} {
		value := Default()
		mutate(&value)
		if err := validateSettings(value); err == nil {
			t.Fatalf("invalid learning minutes value accepted: %+v", value)
		}
	}
}

func TestLearningAcknowledgedDropsDuplicatesAndKeepsUnknown(t *testing.T) {
	got := normalizeSettings(Settings{LearningAcknowledged: []string{"auto_patterns", "future_x", "auto_patterns"}}).LearningAcknowledged
	if !reflect.DeepEqual(got, []string{"auto_patterns", "future_x"}) {
		t.Fatalf("learning_acknowledged = %v", got)
	}
}

func TestLearningFeaturesListsKnownKeysInOrder(t *testing.T) {
	want := []string{"chain_suggestions", "chain_learning", "auto_patterns"}
	if got := LearningFeatures(); !reflect.DeepEqual(got, want) {
		t.Fatalf("LearningFeatures() = %v, want %v", got, want)
	}
}

func TestAutomationGroupSwitchesDefaultOn(t *testing.T) {
	if Default().AutomationHabitsDisabled || Default().AutomationReliabilityDisabled {
		t.Fatal("Gewohnheiten und Zuverlaessigkeit muessen in der Vorgabe an sein")
	}
	// Nicht gesetzt bedeutet an, sonst liesse sich der Schalter nicht abschalten.
	normalized := normalizeSettings(Settings{})
	if normalized.AutomationHabitsDisabled || normalized.AutomationReliabilityDisabled {
		t.Fatal("nicht gesetzt muss 'an' bedeuten")
	}
}

func TestAutomationGroupSwitchesPersistAndStayOff(t *testing.T) {
	store := NewStore(t.TempDir())
	value := Default()
	value.AutomationHabitsDisabled = true
	if err := store.SaveSettings(value); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !got.AutomationHabitsDisabled || got.AutomationReliabilityDisabled {
		t.Fatalf("switches after save and load = %+v, want habits true, reliability false", got)
	}
	if normalized := normalizeSettings(Settings{AutomationReliabilityDisabled: true}); !normalized.AutomationReliabilityDisabled {
		t.Fatal("ein bewusstes Abschalten darf nicht zurueckgedreht werden")
	}
}

func TestSchemaKenntDieAutomationGruppenSchalter(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Default any    `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"automation_habits_disabled", "automation_reliability_disabled", "automation_energy_disabled", "learning_season_year_disabled", "learning_ha_reconcile_disabled"} {
		property, ok := schema.Properties[key]
		if !ok {
			t.Fatalf("%s fehlt im Schema", key)
		}
		if property.Type != "boolean" || property.Default != false {
			t.Fatalf("%s = %+v, want boolean/false", key, property)
		}
		found := false
		for _, name := range schema.Required {
			if name == key {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s fehlt in required", key)
		}
	}
}

func TestLearningMinutesPauseModeIsAccepted(t *testing.T) {
	value := Default()
	value.LearningMinutesMode = LearningMinutesPauseWithCompanion
	if err := validateSettings(value); err != nil {
		t.Fatalf("learning_minutes_mode pause_with_companion rejected: %v", err)
	}
	if got := normalizeSettings(Settings{}).LearningHAReconcileDisabled; got {
		t.Fatal("learning_ha_reconcile_disabled defaults to true, want false")
	}
}

// device_map: Vorgaben, unbekannte Werte und Klon der Map-Felder.
func TestNormalizeDeviceMapDefaults(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{{ID: "m", Type: "device_map", Span: "full", Visible: true}},
	}}}}})
	item := layout.Pages[0].Groups[0].Items[0]
	want := [9]string{"off", "on", "on", "off", "off", "off", "", "", "highlight"}
	got := [9]string{item.MapWiring, item.MapEnergy, item.MapBalance, item.MapData, item.MapRoleEdges, item.MapAutomationLinks, item.MapEdgeStyle, item.MapWidth, item.MapTap}
	if got != want {
		t.Fatalf("device_map defaults = %q, want %q", got, want)
	}
}

func TestNormalizeDeviceMapUnknownValues(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{{ID: "m", Type: "device_map", Span: "full", Visible: true,
			MapTap: "zoom", MapEdgeStyle: "wavy", MapWidth: "maybe", MapData: "yes"}},
	}}}}})
	item := layout.Pages[0].Groups[0].Items[0]
	if item.MapTap != "highlight" || item.MapEdgeStyle != "" || item.MapWidth != "" || item.MapData != "off" {
		t.Fatalf("unknown values = tap %q, edge %q, width %q, data %q; want highlight, \"\", \"\", off",
			item.MapTap, item.MapEdgeStyle, item.MapWidth, item.MapData)
	}
}

func TestNormalizeClearsMapFieldsOnOtherTypes(t *testing.T) {
	layout := normalizeLayout(Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{{ID: "s", Type: "energy_stats", Span: "1", Visible: true, MapTap: "modal", MapWiring: "on", MapEdgeStyle: "curved", MapWidth: "on"}},
	}}}}})
	item := layout.Pages[0].Groups[0].Items[0]
	if item.MapWiring != "" || item.MapEnergy != "" || item.MapBalance != "" || item.MapData != "" || item.MapRoleEdges != "" || item.MapAutomationLinks != "" || item.MapEdgeStyle != "" || item.MapWidth != "" || item.MapTap != "" {
		t.Fatalf("fremder Typ traegt Map-Felder: %+v", item)
	}
}

func TestDeviceMapLayoutValidates(t *testing.T) {
	layout := Layout{Version: 3, Pages: []Page{{ID: "p", Name: "P", Groups: []Group{{
		ID: "g", Name: "G", Items: []Item{{ID: "m", Type: "device_map", Span: "full", Visible: true,
			MapWiring: "on", MapEnergy: "off", MapBalance: "off", MapData: "on", MapRoleEdges: "on",
			MapAutomationLinks: "on", MapEdgeStyle: "straight", MapWidth: "off", MapTap: "modal"}},
	}}}}}
	if err := validateLayout(layout); err != nil {
		t.Fatalf("validateLayout: %v", err)
	}
	before := cloneLayout(layout)
	after := cloneLayout(normalizeLayout(layout))
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("Klon veraendert device_map: before %+v, after %+v", before, after)
	}
	if !reflect.DeepEqual(layout, cloneLayout(layout)) {
		t.Fatal("cloneLayout verliert device_map-Felder")
	}
}

func TestLearningRoundSeconds(t *testing.T) {
	for _, seconds := range []int{0, 2, 5, 10, 20, 45} {
		value := Default()
		value.LearningRoundSeconds = seconds
		if err := validateSettings(value); err != nil {
			t.Fatalf("learning_round_seconds %d rejected: %v", seconds, err)
		}
	}
	for _, seconds := range []int{3, 60} {
		value := Default()
		value.LearningRoundSeconds = seconds
		if err := validateSettings(value); err == nil {
			t.Fatalf("learning_round_seconds %d accepted, want rejection", seconds)
		}
	}
}

func TestLearningRoundSecondsMissingLoadsAsZero(t *testing.T) {
	dir := t.TempDir()
	doc := map[string]any{}
	data, err := json.Marshal(Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "learning_round_seconds")
	data, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewStore(dir).LoadSettings()
	if err != nil {
		t.Fatalf("LoadSettings without learning_round_seconds: %v", err)
	}
	if got.LearningRoundSeconds != 0 {
		t.Fatalf("learning_round_seconds = %d, want 0", got.LearningRoundSeconds)
	}
}

func TestSchemaRoundStepsMatchLearnrec(t *testing.T) {
	var schema struct {
		Properties struct {
			Round struct {
				Enum []int `json:"enum"`
			} `json:"learning_round_seconds"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(settingsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	want := append([]int{0}, learnrec.RoundSteps...)
	if !slices.Equal(schema.Properties.Round.Enum, want) {
		t.Fatalf("learning_round_seconds enum = %v, want %v", schema.Properties.Round.Enum, want)
	}
}

// stringEnum decodes the enum of one schema property that holds strings.
func stringEnum(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var prop struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(raw, &prop); err != nil {
		t.Fatal(err)
	}
	return prop.Enum
}
