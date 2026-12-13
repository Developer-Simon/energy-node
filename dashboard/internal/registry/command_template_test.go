package registry

import (
	"encoding/json"
	"testing"
)

func TestCommandTemplateSupported(t *testing.T) {
	supported := []string{
		"",
		`{"display": "{{ value }}"}`,
		"{{value}}",
		"SET {{ value }} NOW",
	}
	for _, tpl := range supported {
		if !commandTemplateSupported(tpl) {
			t.Errorf("commandTemplateSupported(%q) = false, want true", tpl)
		}
	}

	unsupported := []string{
		"{{ value | int }}",
		"{{ value_json.x }}",
		"{{ value }}{{ value }}",
		"{% if %}",
	}
	for _, tpl := range unsupported {
		if commandTemplateSupported(tpl) {
			t.Errorf("commandTemplateSupported(%q) = true, want false", tpl)
		}
	}
}

func TestRenderCommandPayload(t *testing.T) {
	if got, ok := RenderCommandPayload("", "42"); got != "42" || !ok {
		t.Errorf(`RenderCommandPayload("", "42") = (%q, %v), want ("42", true)`, got, ok)
	}

	got, ok := RenderCommandPayload(`{"display": "{{ value }}"}`, `Sag "Hallo"`)
	want := `{"display": "Sag \"Hallo\""}`
	if got != want || !ok {
		t.Errorf("RenderCommandPayload(display) = (%q, %v), want (%q, true)", got, ok, want)
	}
	if !json.Valid([]byte(got)) {
		t.Errorf("RenderCommandPayload(display) result %q is not valid JSON", got)
	}

	if got, ok := RenderCommandPayload("SET {{ value }}", "7"); got != "SET 7" || !ok {
		t.Errorf(`RenderCommandPayload("SET {{ value }}", "7") = (%q, %v), want ("SET 7", true)`, got, ok)
	}

	if got, ok := RenderCommandPayload("{{ value | int }}", "7"); got != "" || ok {
		t.Errorf(`RenderCommandPayload("{{ value | int }}", "7") = (%q, %v), want ("", false)`, got, ok)
	}
}
