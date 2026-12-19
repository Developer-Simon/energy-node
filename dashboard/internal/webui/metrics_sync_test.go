package webui

import (
	"os"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
)

// TestMetricKeysMatchNodeagent keeps the METRIC_KEYS array in ha-model.js
// word-for-word in sync with nodeagent.Metrics - the Home Assistant page renders one
// per-metric publish toggle per entry, and a drifted list would silently
// drop or invent switches.
func TestMetricKeysMatchNodeagent(t *testing.T) {
	js, err := os.ReadFile("static/js/settings/ha-model.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range nodeagent.Metrics {
		if !strings.Contains(string(js), "'"+m+"'") {
			t.Errorf("ha-model.js METRIC_KEYS is missing %q", m)
		}
	}
}
