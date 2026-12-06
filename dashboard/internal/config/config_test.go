package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManagerValidatesAndRevisionizesSave(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(`{"type":"object","required":["name"],"additionalProperties":false,"properties":{"name":{"type":"string","minLength":1}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "devices.json")
	if err := os.WriteFile(path, []byte(`{"name":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(dir)
	if _, err := manager.Save("devices", []byte(`{"name":""}`)); err == nil {
		t.Fatal("expected invalid value to be rejected")
	}
	content, _ := os.ReadFile(path)
	if string(content) != `{"name":"old"}` {
		t.Fatalf("invalid save changed file: %s", content)
	}
	if _, err := manager.Save("devices", []byte(`{"name":"new"}`)); err != nil {
		t.Fatal(err)
	}
	revisions, err := manager.Revisions("devices")
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != 1 {
		t.Fatalf("got %d revisions, want 1", len(revisions))
	}
}

func TestManagerExcludeNameHidesDocumentFromScanAndAPI(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shelly_presets.schema.json"), []byte(`{"type":"array"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shelly_presets.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}

	manager := NewManager(dir)
	manager.ExcludeName("shelly_presets")

	documents, err := manager.Scan()
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 || documents[0].Name != "devices" {
		t.Fatalf("got %#v, want only the devices document", documents)
	}
	if _, err := manager.Read("shelly_presets"); err == nil {
		t.Fatal("expected excluded document to be unreadable through the generic API")
	}
}

func TestScanAppliesDisplayNamesWithFallbackToFileName(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"shelly_devices", "unmapped_devices"} {
		if err := os.WriteFile(filepath.Join(dir, name+".schema.json"), []byte(`{"type":"object"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(`{}`), 0600); err != nil {
			t.Fatal(err)
		}
	}

	manager := NewManager(dir)
	documents, err := manager.Scan()
	if err != nil {
		t.Fatal(err)
	}

	docsByName := make(map[string]Document, len(documents))
	for _, document := range documents {
		docsByName[document.Name] = document
	}
	shellyDoc := docsByName["shelly_devices"]
	unmappedDoc := docsByName["unmapped_devices"]

	if shellyDoc.Label != "Shelly Geräte" {
		t.Fatalf("got label %q for shelly_devices, want the mapped display name", shellyDoc.Label)
	}
	if shellyDoc.LabelKey != "config.file.shelly_devices" {
		t.Fatalf("got LabelKey %q for shelly_devices, want config.file.shelly_devices", shellyDoc.LabelKey)
	}
	if unmappedDoc.Label != "unmapped_devices" {
		t.Fatalf("got label %q for unmapped_devices, want fallback to the file name", unmappedDoc.Label)
	}
	if unmappedDoc.LabelKey != "" {
		t.Fatalf("got LabelKey %q for unmapped_devices, want empty string", unmappedDoc.LabelKey)
	}
}

func TestManagerReportsReloadFailureAfterAtomicSave(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "devices.schema.json"), []byte(`{"type":"object"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.json"), []byte(`{"name":"old"}`), 0600); err != nil {
		t.Fatal(err)
	}

	manager := NewManager(dir)
	manager.SetReloadFunc(func(string, []byte) error { return os.ErrInvalid })
	document, err := manager.Save("devices", []byte(`{"name":"new"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !document.ReloadFailed || document.ReloadError == "" {
		t.Fatalf("got reload status %#v, want a reported failure", document)
	}
	content, err := os.ReadFile(filepath.Join(dir, "devices.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != `{"name":"new"}` {
		t.Fatalf("saved content is %s", content)
	}
}

// The dashboard's own validator is the only feedback the user gets on a bad
// value: a config the service later rejects is still reported as "reloaded"
// through the fire-and-forget MQTT reload.
func TestValidateDocumentEnforcesNumericAndArrayBounds(t *testing.T) {
	cases := []struct {
		name    string
		schema  string
		data    string
		wantErr bool
	}{
		{"exclusiveMinimum rejects the bound", `{"type":"number","exclusiveMinimum":0}`, `0`, true},
		{"exclusiveMinimum rejects below", `{"type":"number","exclusiveMinimum":0}`, `-1`, true},
		{"exclusiveMinimum accepts above", `{"type":"number","exclusiveMinimum":0}`, `0.5`, false},
		{"exclusiveMaximum rejects the bound", `{"type":"number","exclusiveMaximum":1}`, `1`, true},
		{"exclusiveMaximum accepts below", `{"type":"number","exclusiveMaximum":1}`, `0.98`, false},
		{"multipleOf rejects off-grid", `{"type":"number","multipleOf":0.5}`, `0.75`, true},
		{"multipleOf accepts on-grid", `{"type":"number","multipleOf":0.5}`, `1.5`, false},
		{"minItems rejects empty array", `{"type":"array","minItems":1}`, `[]`, true},
		{"minItems accepts one entry", `{"type":"array","minItems":1}`, `[1]`, false},
		{"maxItems rejects overflow", `{"type":"array","maxItems":1}`, `[1,2]`, true},
		{"maxLength rejects overflow", `{"type":"string","maxLength":3}`, `"abcd"`, true},
		{"maxLength counts characters, not bytes", `{"type":"string","maxLength":3}`, `"äöü"`, false},
		// numberValue() returns 0 for non-numbers, so a naive port of the
		// minimum check would fail a string against exclusiveMinimum: 0.
		{"exclusiveMinimum ignores strings", `{"exclusiveMinimum":0}`, `"text"`, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateDocument([]byte(testCase.data), []byte(testCase.schema))
			if testCase.wantErr && err == nil {
				t.Fatalf("expected %s against %s to be rejected", testCase.data, testCase.schema)
			}
			if !testCase.wantErr && err != nil {
				t.Fatalf("expected %s against %s to be accepted: %v", testCase.data, testCase.schema, err)
			}
		})
	}
}

func TestValidateDocumentReportsNestedPath(t *testing.T) {
	schema := []byte(`{"type":"array","minItems":1,"items":{"type":"object","properties":{"charge_efficiency":{"type":"number","exclusiveMinimum":0,"maximum":1}}}}`)
	err := ValidateDocument([]byte(`[{"charge_efficiency":0}]`), schema)
	if err == nil {
		t.Fatal("expected charge_efficiency 0 to be rejected")
	}
	if !strings.Contains(err.Error(), "$[0].charge_efficiency") {
		t.Fatalf("error does not name the offending path: %v", err)
	}
	if err := ValidateDocument([]byte(`[]`), schema); err == nil {
		t.Fatal("expected the empty array to be rejected by minItems")
	}
}

func TestScanReportsPersistedReloadFailure(t *testing.T) {
	dir := t.TempDir()
	schema := []byte(`{"type":"object","properties":{"value":{"type":"integer"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "demo.schema.json"), schema, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.json"), []byte(`{"value":0}`), 0640); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(dir)
	manager.SetReloadFunc(func(string, []byte) error { return errors.New("bridge antwortet nicht") })

	if _, err := manager.Save("demo", []byte(`{"value":1}`)); err != nil {
		t.Fatalf("save should persist the file even when the reload fails: %v", err)
	}

	// Der Kern der Aufgabe: der Zustand ueberlebt den naechsten Listenaufruf.
	documents, err := manager.Scan()
	if err != nil {
		t.Fatal(err)
	}
	var demo Document
	for _, document := range documents {
		if document.Name == "demo" {
			demo = document
		}
	}
	if !demo.ReloadFailed {
		t.Fatalf("scan lost the reload failure: %#v", demo)
	}
	if !strings.Contains(demo.ReloadError, "bridge antwortet nicht") {
		t.Fatalf("reload error %q does not carry the cause", demo.ReloadError)
	}

	// Ein geglueckter Reload muss den Zustand wieder aufheben.
	manager.SetReloadFunc(func(string, []byte) error { return nil })
	if _, err := manager.Save("demo", []byte(`{"value":2}`)); err != nil {
		t.Fatal(err)
	}
	documents, err = manager.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, document := range documents {
		if document.Name == "demo" && document.ReloadFailed {
			t.Fatalf("a successful reload did not clear the failure: %#v", document)
		}
	}
}

func TestConfigurationRevisionsAreCappedAtLimit(t *testing.T) {
	dir := t.TempDir()
	schema := []byte(`{"type":"object","properties":{"value":{"type":"integer"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "demo.schema.json"), schema, 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.json"), []byte(`{"value":0}`), 0640); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(dir)
	manager.SetReloadFunc(func(string, []byte) error { return nil })

	for i := 1; i <= revisionLimit+3; i++ {
		if _, err := manager.Save("demo", []byte(fmt.Sprintf(`{"value":%d}`, i))); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	revisions, err := manager.Revisions("demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(revisions) != revisionLimit {
		t.Fatalf("got %d revisions, want the limit of %d", len(revisions), revisionLimit)
	}
	// Die aeltesten drei sind weggeschnitten: die verbliebene aelteste
	// Revision haelt den Stand vor dem vierten Speichervorgang, also value:3.
	data, err := manager.ReadRevision("demo", revisions[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"value":3`) {
		t.Fatalf("oldest kept revision is %s, want value:3", data)
	}
}

const conditionalSchema = `{
  "type": "object",
  "unevaluatedProperties": false,
  "properties": {
    "kind": {"type": "string", "enum": ["a", "b"], "default": "a"},
    "shared": {"type": "string"},
    "extra": {"type": "boolean", "default": true}
  },
  "allOf": [
    {"if": {"properties": {"kind": {"const": "a"}}},
     "then": {"properties": {"only_a": {"type": "integer"}}},
     "else": {"properties": {"only_b": {"type": "integer"}}}},
    {"if": {"properties": {"extra": {"const": true}}},
     "then": {
       "properties": {"mode": {"type": "string", "enum": ["x", "y"]}},
       "allOf": [
         {"if": {"required": ["mode"], "properties": {"mode": {"const": "y"}}},
          "then": {"properties": {"only_y": {"type": "number", "minimum": 1}}}}
       ]}}
  ]
}`

func TestConditionalSchemaAcceptsFieldsOfActiveBranches(t *testing.T) {
	for _, doc := range []string{
		`{"only_a": 1}`,
		`{"kind": "a", "only_a": 1, "shared": "s"}`,
		`{"kind": "b", "only_b": 2}`,
		`{"mode": "y", "only_y": 3}`,
		`{"extra": true, "mode": "x"}`,
	} {
		if err := ValidateDocument([]byte(doc), []byte(conditionalSchema)); err != nil {
			t.Errorf("%s: unexpected error %v", doc, err)
		}
	}
}

// A field of an inactive branch is tolerated but still type-checked: files
// written before the schema had conditions carry such fields (the Pi's
// battery file has bank_b_voltage_scale on a parallel pack), and restoring
// an old revision must keep working. The form drops them on the next save.
func TestConditionalSchemaToleratesFieldsOfInactiveBranches(t *testing.T) {
	for _, doc := range []string{
		`{"kind": "b", "only_a": 1}`,
		`{"only_b": 1}`,
		`{"extra": false, "mode": "x"}`,
		`{"only_y": 3}`,
		`{"mode": "x", "only_y": 3}`,
	} {
		if err := ValidateDocument([]byte(doc), []byte(conditionalSchema)); err != nil {
			t.Errorf("%s: unexpected error %v", doc, err)
		}
	}
}

func TestConditionalSchemaRejectsUnknownAndInvalidFields(t *testing.T) {
	for doc, want := range map[string]string{
		`{"unknown": 1}`:               "$.unknown is not allowed",
		`{"mode": "y", "only_y": 0}`:   "$.only_y is below minimum",
		`{"only_y": 0}`:                "$.only_y is below minimum",
		`{"kind": "b", "only_a": "x"}`: "$.only_a must be integer",
	} {
		err := ValidateDocument([]byte(doc), []byte(conditionalSchema))
		if err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", doc, err, want)
		}
	}
}

func TestConstIsValidated(t *testing.T) {
	schema := `{"type": "object", "properties": {"v": {"const": 2}}}`
	if err := ValidateDocument([]byte(`{"v": 2}`), []byte(schema)); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDocument([]byte(`{"v": 3}`), []byte(schema)); err == nil {
		t.Fatal("const 2 accepted 3")
	}
}

func TestUnsupportedSchemaKeywordsAreRejected(t *testing.T) {
	for _, schema := range []string{
		`{"oneOf": []}`,
		`{"anyOf": []}`,
		`{"not": {}}`,
		`{"dependentSchemas": {}}`,
		`{"properties": {"a": {"$ref": "#/x"}}}`,
		`{"allOf": [{"then": {"anyOf": []}}]}`,
		`{"additionalProperties": false, "unevaluatedProperties": false}`,
	} {
		err := ValidateDocument([]byte(`{}`), []byte(schema))
		if err == nil || !strings.HasPrefix(err.Error(), "invalid schema: ") {
			t.Errorf("%s: got %v, want an invalid schema error", schema, err)
		}
	}
}

func TestAdditionalPropertiesStillWorksWithoutConditions(t *testing.T) {
	schema := `{"type": "object", "additionalProperties": false, "properties": {"a": {"type": "string"}}}`
	if err := ValidateDocument([]byte(`{"a": "x"}`), []byte(schema)); err != nil {
		t.Fatal(err)
	}
	if err := ValidateDocument([]byte(`{"b": 1}`), []byte(schema)); err == nil || err.Error() != "$.b is not allowed" {
		t.Fatalf("got %v", err)
	}
}

func TestSaveAndScanReportTheFileChecksum(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "x_devices.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x_devices.schema.json"), []byte(`{"type":"array"}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager := NewManager(dir)
	doc, err := manager.Save("x_devices", []byte(`[{"id":"a"}]`))
	if err != nil {
		t.Fatal(err)
	}
	want := checksum([]byte(`[{"id":"a"}]`))
	if doc.Checksum != want {
		t.Fatalf("save checksum %q, want %q", doc.Checksum, want)
	}
	docs, err := manager.Scan()
	if err != nil || len(docs) != 1 || docs[0].Checksum != want {
		t.Fatalf("scan = %+v, %v", docs, err)
	}
}

func TestServiceIDForConfig(t *testing.T) {
	for name, want := range map[string]string{"battery_soc_devices": "battery_soc", "automation_rules": "automation", "shelly_devices": "shelly"} {
		if got, ok := ServiceIDForConfig(name); !ok || got != want {
			t.Errorf("%s = (%q, %v), want %q", name, got, ok, want)
		}
	}
	if _, ok := ServiceIDForConfig("shelly_presets"); ok {
		t.Error("shelly_presets is no service configuration")
	}
}

func TestDisplayNamesCatalogKeysExistInDeCatalog(t *testing.T) {
	catalogPath := filepath.Join("..", "webui", "catalogs", "de.json")
	catalogData, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatalf("failed to read de.json: %v", err)
	}

	var catalog map[string]string
	if err := json.Unmarshal(catalogData, &catalog); err != nil {
		t.Fatalf("failed to parse de.json: %v", err)
	}

	for fileName, info := range displayNames {
		catalogValue, exists := catalog[info.key]
		if !exists {
			t.Errorf("catalog key %q for %q does not exist in de.json", info.key, fileName)
			continue
		}
		if catalogValue != info.label {
			t.Errorf("catalog key %q has value %q, want %q", info.key, catalogValue, info.label)
		}
	}
}

func TestActivePropertiesFollowsBranches(t *testing.T) {
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"mode": map[string]any{"type": "string"},
			"a":    map[string]any{"type": "string"},
		},
		"allOf": []any{map[string]any{
			"if":   map[string]any{"properties": map[string]any{"mode": map[string]any{"const": "two"}}},
			"then": map[string]any{"properties": map[string]any{"b": map[string]any{"type": "string"}}},
		}},
	}
	one, err := ActiveProperties(map[string]any{"mode": "one", "a": "x", "b": "y"}, schema)
	if err != nil {
		t.Fatal(err)
	}
	if one["b"] {
		t.Error("b belongs to an inactive branch")
	}
	two, err := ActiveProperties(map[string]any{"mode": "two", "a": "x", "b": "y"}, schema)
	if err != nil {
		t.Fatal(err)
	}
	if !two["a"] || !two["b"] {
		t.Errorf("active properties = %v, want a and b", two)
	}
}

func TestPatternKeywordValidatesStrings(t *testing.T) {
	schema := `{"type":"string","pattern":"^[a-z]+$"}`
	if err := ValidateDocument([]byte(`"abc"`), []byte(schema)); err != nil {
		t.Fatalf("matching string rejected: %v", err)
	}
	if err := ValidateDocument([]byte(`"Abc"`), []byte(schema)); err == nil || err.Error() != "$ does not match the expected format" {
		t.Fatalf("non-matching string: got %v", err)
	}
	if err := ValidateDocument([]byte(`5`), []byte(`{"pattern":"^[a-z]+$"}`)); err != nil {
		t.Fatalf("non-string value must be ignored by pattern: %v", err)
	}
	if err := ValidateDocument([]byte(`"abc"`), []byte(`{"pattern":"("}`)); err == nil || err.Error() != "$ has an invalid pattern" {
		t.Fatalf("invalid pattern: got %v", err)
	}
}

func TestAutomationRulesSchemaPatternAcceptsCustomCategories(t *testing.T) {
	schema, err := os.ReadFile(filepath.Join("..", "..", "..", "services", "automation", "automation_rules.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	rules := func(field string) []byte {
		return []byte(`{"version":1,"settings":{},"rules":[{"id":"r1","name":"Sauna on","enabled":true,` +
			`"conditions":[{"type":"balance_threshold","field":"` + field + `","comparison":"above","threshold":1}],` +
			`"actions":[{"type":"publish","topic":"outstation/x","payload_source":"balance"}]}]}`)
	}
	if err := ValidateDocument(rules("custom:sauna"), schema); err != nil {
		t.Fatalf("custom:sauna rejected: %v", err)
	}
	if err := ValidateDocument(rules("custom:Sauna"), schema); err == nil {
		t.Fatal("custom:Sauna accepted")
	}
}

const patternPropertiesSchema = `{"type":"object","additionalProperties":false,"properties":{"services":{"type":"object","additionalProperties":false,"properties":{},"patternProperties":{"^ha_[a-z0-9_]+$":{"type":"object","additionalProperties":false,"required":["service_id"],"properties":{"service_id":{"type":"string","pattern":"^ha_[a-z0-9_]+$"}}}}}}}`

func TestPatternPropertiesAcceptsMatchingKey(t *testing.T) {
	data := []byte(`{"services":{"ha_nordpool":{"service_id":"ha_nordpool"}}}`)
	if err := ValidateDocument(data, []byte(patternPropertiesSchema)); err != nil {
		t.Fatalf("matching key rejected: %v", err)
	}
}

func TestPatternPropertiesRejectsExtraFieldOnMatchingKey(t *testing.T) {
	data := []byte(`{"services":{"ha_nordpool":{"service_id":"ha_nordpool","poll_interval_s":60}}}`)
	if err := ValidateDocument(data, []byte(patternPropertiesSchema)); err == nil {
		t.Fatal("extra field on a matching key was accepted")
	}
}

func TestPatternPropertiesRejectsNonMatchingKey(t *testing.T) {
	data := []byte(`{"services":{"foo":{"service_id":"foo"}}}`)
	if err := ValidateDocument(data, []byte(patternPropertiesSchema)); err == nil {
		t.Fatal("non-matching key was accepted under additionalProperties false")
	}
}

func TestDisplayNameHAPort(t *testing.T) {
	key, label := displayName("ha_nordpool_devices")
	if key != "" || label != "HA: nordpool" {
		t.Fatalf("displayName(ha_nordpool_devices) = (%q, %q), want (\"\", \"HA: nordpool\")", key, label)
	}
}
