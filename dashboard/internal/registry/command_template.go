package registry

import (
	"encoding/json"
	"regexp"
	"strings"
)

// commandPlaceholder matches the single supported placeholder, with any
// whitespace inside the braces.
var commandPlaceholder = regexp.MustCompile(`\{\{\s*value\s*\}\}`)

// commandTemplateSupported reports whether tpl is a command template this
// package can render: empty, or text with exactly one {{ value }} placeholder
// and no other template syntax ({{, {% or }}).
func commandTemplateSupported(tpl string) bool {
	if tpl == "" {
		return true
	}
	if len(commandPlaceholder.FindAllStringIndex(tpl, -1)) != 1 {
		return false
	}
	rest := commandPlaceholder.ReplaceAllString(tpl, "")
	return !strings.Contains(rest, "{{") &&
		!strings.Contains(rest, "{%") &&
		!strings.Contains(rest, "}}")
}

// RenderCommandPayload fills the {{ value }} placeholder of tpl with value.
// An empty tpl passes value through unchanged. When the placeholder sits
// directly between two double quotes, value is JSON-escaped so the result
// stays valid JSON; otherwise it is inserted raw. It returns false when tpl
// is not a supported command template.
func RenderCommandPayload(tpl, value string) (string, bool) {
	if tpl == "" {
		return value, true
	}
	if !commandTemplateSupported(tpl) {
		return "", false
	}
	loc := commandPlaceholder.FindStringIndex(tpl)
	start, end := loc[0], loc[1]

	insert := value
	if start > 0 && tpl[start-1] == '"' && end < len(tpl) && tpl[end] == '"' {
		escaped, err := json.Marshal(value)
		if err != nil {
			return "", false
		}
		insert = string(escaped[1 : len(escaped)-1])
	}
	return tpl[:start] + insert + tpl[end:], true
}
