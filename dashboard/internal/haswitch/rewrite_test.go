package haswitch

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
)

func rewriteJSON(t *testing.T, name, in string, m Mapping) (string, Report) {
	t.Helper()
	out, rep, err := RewriteFile(name, []byte(in), m)
	if err != nil {
		t.Fatalf("RewriteFile(%s): %v", name, err)
	}
	return string(out), rep
}

func TestRewriteReplacesValuesAndKeys(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{
  "version": 1,
  "pages": [
    {
      "id": "p1",
      "name": "Start",
      "order": 0,
      "groups": [
        {
          "id": "g1",
          "name": "Gruppe",
          "items": [
            {"id": "a", "type": "device", "ref": "mqtt/shelly_wp", "span": "1", "visible": true},
            {"id": "b", "type": "entity_group", "entity_refs": ["mqtt/shelly_wp_power", "mqtt/gone"], "span": "2", "visible": true},
            {"id": "c", "type": "history_view", "ref": "view-pv", "span": "1", "visible": true}
          ]
        }
      ]
    }
  ]
}`
	out, rep := rewriteJSON(t, "data/layout.json", in, m)
	if !strings.Contains(out, `"ref": "ha/dev1"`) {
		t.Errorf("device ref not rewritten:\n%s", out)
	}
	if !strings.Contains(out, `"ha/reg1"`) {
		t.Errorf("entity ref not rewritten:\n%s", out)
	}
	for _, keep := range []string{`"mqtt/gone"`, `"view-pv"`} {
		if !strings.Contains(out, keep) {
			t.Errorf("%s should stay:\n%s", keep, out)
		}
	}
	if strings.Contains(out, `"mqtt/shelly_wp"`) || strings.Contains(out, `"mqtt/shelly_wp_power"`) {
		t.Errorf("old references left behind:\n%s", out)
	}
	got := rep.Areas["map_layout"]
	if got == nil || got.OK != 2 || got.Total != 3 {
		t.Fatalf("map_layout = %+v, want {OK:2 Total:3}", got)
	}
}

func TestRewriteKeepsNumbers(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{"mqtt/shelly_wp_power": {"t": 1234567890123, "v": 0.1}}`
	out, rep := rewriteJSON(t, "data/energystats/2026-12.json", in, m)
	if !strings.Contains(out, `"ha/reg1"`) {
		t.Errorf("key not rewritten:\n%s", out)
	}
	if !strings.Contains(out, `"t": 1234567890123`) || !strings.Contains(out, `"v": 0.1`) {
		t.Errorf("numbers changed:\n%s", out)
	}
	got := rep.Areas["history"]
	if got == nil || got.OK != 1 || got.Total != 1 {
		t.Fatalf("history = %+v, want {OK:1 Total:1}", got)
	}
	if len(rep.Lines) != 0 {
		t.Errorf("history must not produce lines, got %d", len(rep.Lines))
	}
}

func TestRewriteEnergyFreesUnmappedRole(t *testing.T) {
	old := []OldEntity{{UniqueID: "mqtt/a", Name: "A", StateTopic: "mqtt/tele/a"}}
	snap := hasource.Snapshot{Entities: []hasource.Entity{
		{ID: "regA", EntityID: "sensor.a", Platform: "mqtt", UniqueID: "a"},
	}}
	m, _ := Build(old, snap)
	in := `{"assignments": {"mqtt/a": {"role": "grid"}, "mqtt/gone": {"role": "custom:waschmaschine"}}}`
	out, rep := rewriteJSON(t, "data/energy.json", in, m)
	if !strings.Contains(out, `"ha/regA"`) {
		t.Errorf("mapped role not rewritten:\n%s", out)
	}
	if strings.Contains(out, "mqtt/gone") {
		t.Errorf("unmapped role should be freed:\n%s", out)
	}
	var roles []Line
	for _, l := range rep.Lines {
		if l.Area == "roles" {
			roles = append(roles, l)
		}
	}
	if len(roles) != 2 {
		t.Fatalf("roles lines = %d, want 2: %+v", len(roles), roles)
	}
	var gone *Line
	for i := range roles {
		if roles[i].OK == false {
			gone = &roles[i]
		}
	}
	if gone == nil || gone.Reason != ReasonNotInHA {
		t.Fatalf("unmapped role line = %+v, want reason %s", gone, ReasonNotInHA)
	}
}

func TestRewriteEnergyChainsAndGroups(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{
  "groups": {"g1": {"label": "Gruppe", "members": {"devices": ["mqtt/shelly_wp"], "groups": []}}},
  "chains": {
    "c1": {"label": "Speicher", "points": ["mqtt/shelly_wp_power", "mqtt/zaehler_power"], "counting": "sum"},
    "c2": {"label": "Kaputt", "points": ["mqtt/shelly_wp_power", "mqtt/unknown"], "counting": "sum"}
  }
}`
	out, rep := rewriteJSON(t, "data/energy.json", in, m)
	if !strings.Contains(out, `"ha/dev1"`) {
		t.Errorf("group member not rewritten:\n%s", out)
	}
	if !strings.Contains(out, `"ha/reg1"`) || !strings.Contains(out, `"ha/reg3"`) {
		t.Errorf("chain points not rewritten:\n%s", out)
	}
	chains := rep.Areas["chains"]
	if chains == nil || chains.OK != 1 || chains.Total != 2 {
		t.Fatalf("chains = %+v, want {OK:1 Total:2}", chains)
	}
	var lines []Line
	for _, l := range rep.Lines {
		if l.Area == "chains" {
			lines = append(lines, l)
		}
	}
	if len(lines) != 2 {
		t.Fatalf("chain lines = %d, want 2", len(lines))
	}
	for _, l := range lines {
		if l.Old == "Kaputt" && (l.OK || l.Reason != ReasonNotInHA) {
			t.Errorf("chain Kaputt line = %+v, want OK false with %s", l, ReasonNotInHA)
		}
		if l.Old == "Speicher" && !l.OK {
			t.Errorf("chain Speicher line = %+v, want OK", l)
		}
	}
}

func TestRewriteUnknownFileUntouched(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{"mqtt/shelly_wp": "keep"}`
	out, rep := rewriteJSON(t, "data/backup.json", in, m)
	if out != in {
		t.Errorf("unlisted file changed: %s", out)
	}
	if len(rep.Lines) != 0 || len(rep.Areas) != 0 {
		t.Errorf("report not empty: %+v", rep)
	}
}

func TestRewriteChainTolerancesWithoutLines(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{"chains": {"c1": {"label": "Speicher", "points": ["mqtt/shelly_wp_power"], "counting": "sum", "tolerances": [{"a": "mqtt/shelly_wp_power", "b": "mqtt/zaehler_power", "loss_w": 1}]}}}`
	out, rep := rewriteJSON(t, "data/energy.json", in, m)
	if !strings.Contains(out, `"a": "ha/reg1"`) || !strings.Contains(out, `"b": "ha/reg3"`) {
		t.Errorf("tolerances not rewritten:\n%s", out)
	}
	chains := rep.Areas["chains"]
	if chains == nil || chains.Total != 1 || chains.OK != 1 {
		t.Fatalf("chains = %+v, want {OK:1 Total:1}", chains)
	}
	if len(rep.Lines) != 1 {
		t.Errorf("lines = %d, want 1 (one per chain)", len(rep.Lines))
	}
}

func TestRewriteLearnedDeviceReferences(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{"device/mqtt/shelly_wp/usual_off": 3, "x": "device/mqtt/gone/usual_on"}`
	out, rep := rewriteJSON(t, "data/energystats/learned.json", in, m)
	if !strings.Contains(out, `"device/ha/dev1/usual_off": 3`) {
		t.Errorf("learned key not rewritten:\n%s", out)
	}
	if !strings.Contains(out, `"device/mqtt/gone/usual_on"`) {
		t.Errorf("unmapped learned value should stay:\n%s", out)
	}
	got := rep.Areas["history"]
	if got == nil || got.Total != 2 || got.OK != 1 {
		t.Fatalf("history = %+v, want {OK:1 Total:2}", got)
	}
	if len(rep.Lines) != 0 {
		t.Errorf("learned references must not produce lines, got %d", len(rep.Lines))
	}
}

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func gunzipString(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gzip read: %v", err)
	}
	return string(out)
}

func TestRewriteCompressedDayProfile(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := `{"v": 1, "day": "2026-11-30", "devices": {"mqtt/shelly_wp": {"seen": []}}}`
	out, rep, err := RewriteFile("data/autolearn/days/2026-11-30.json.gz", gzipBytes(t, in), m)
	if err != nil {
		t.Fatalf("RewriteFile: %v", err)
	}
	plain := gunzipString(t, out)
	if !strings.Contains(plain, `"ha/dev1"`) || strings.Contains(plain, `"mqtt/shelly_wp"`) {
		t.Errorf("device key not rewritten in gzipped day profile:\n%s", plain)
	}
	if rep.Areas["history"] == nil || rep.Areas["history"].OK != 1 {
		t.Errorf("history = %+v, want OK 1", rep.Areas["history"])
	}
}

func TestRewriteUntouchedCompressedDayProfileByteIdentical(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := gzipBytes(t, `{"v": 1, "day": "2026-11-29", "devices": {"ha/dev1": {"seen": []}}}`)
	out, _, err := RewriteFile("data/autolearn/days/2026-11-29.json.gz", in, m)
	if err != nil {
		t.Fatalf("RewriteFile: %v", err)
	}
	if !bytes.Equal(out, in) {
		t.Errorf("untouched gzipped profile changed")
	}
}

func TestRewriteListedFileWithOtherSuffixUntouched(t *testing.T) {
	snap, old := fixture()
	m, _ := Build(old, snap)
	in := []byte("not json at all")
	out, rep, err := RewriteFile("data/autolearn/days/2026-11-29.bak", in, m)
	if err != nil {
		t.Fatalf("RewriteFile: %v", err)
	}
	if !bytes.Equal(out, in) || len(rep.Lines) != 0 {
		t.Errorf("file with other suffix should come back unchanged, got %q", out)
	}
}
