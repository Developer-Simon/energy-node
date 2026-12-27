package nodeagent

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
)

func livenessAgent(t *testing.T, now time.Time) *Agent {
	a := New(Options{NodeID: "energy_node"})
	a.SetServiceCatalog([]string{"apsystems", "shelly"}, map[string]appconfig.ServicePoll{
		"apsystems": {PollIntervalS: 60, DiagnosticPollMultiplier: 10}, // Fenster 600 + 60
		"shelly":    {PollIntervalS: 20, DiagnosticPollMultiplier: 15}, // Fenster 300 + 60
	})
	return a
}

func TestLivenessConfiguredWithoutOnline(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	got := a.ServiceLiveness(now)
	for _, s := range got {
		if s.State != "configured" {
			t.Fatalf("%s = %s, want configured", s.ID, s.State)
		}
	}
}

func TestLivenessActiveWithinWindow(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	a.ObserveLiveness("outstation/apsystems/status/online", []byte("1"))
	a.ObserveLiveness("outstation/apsystems/settings/status", []byte(`{"last_update":9700}`)) // 300s alt, Fenster 660
	got := a.ServiceLiveness(now)
	if got[0].ID != "apsystems" || got[0].State != "active" {
		t.Fatalf("apsystems = %+v, want active", got[0])
	}
}

func TestLivenessStaleLastUpdateIsConfigured(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	a.ObserveLiveness("outstation/shelly/status/online", []byte("1"))
	a.ObserveLiveness("outstation/shelly/settings/status", []byte(`{"last_update":9000}`)) // 1000s alt, Fenster 360
	got := a.ServiceLiveness(now)
	for _, s := range got {
		if s.ID == "shelly" && s.State != "configured" {
			t.Fatalf("shelly = %s, want configured (stale)", s.State)
		}
	}
}

func TestLoadServiceIDsMissingDirIsEmpty(t *testing.T) {
	ids, err := LoadServiceIDs(t.TempDir() + "/nope")
	if err != nil || ids != nil {
		t.Fatalf("got %v, %v; want nil, nil", ids, err)
	}
}

func TestLoadServiceIDsHappyPathSortsAndSkipsNonManifests(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Three real manifests, deliberately out of alphabetical order.
	write("shelly.json", `{"service_id":"shelly"}`)
	write("apsystems.json", `{"service_id":"apsystems"}`)
	write("mqtt-bridge.json", `{"service_id":"mqtt_bridge","other":"ignored"}`)
	// A .json with no service_id must be skipped, not error.
	write("placeholder.json", `{"name":"placeholder"}`)
	write("empty-id.json", `{"service_id":""}`)
	// A non-.json file must be skipped.
	write("README.txt", `not a manifest`)
	// A subdirectory (even one ending in .json) must be skipped.
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join("nested.json", "deep.json"), `{"service_id":"should_not_be_seen"}`)

	ids, err := LoadServiceIDs(dir)
	if err != nil {
		t.Fatalf("LoadServiceIDs: %v", err)
	}
	want := []string{"apsystems", "mqtt_bridge", "shelly"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("LoadServiceIDs = %v, want %v", ids, want)
	}
}

func TestServiceStatusKeepsTheFullStatus(t *testing.T) {
	a := livenessAgent(t, time.Unix(10_000, 0))
	if got := a.ServiceStatus("apsystems"); got.Received || got.ServiceID != "apsystems" {
		t.Fatalf("before any message: %+v", got)
	}
	a.ObserveLiveness("outstation/apsystems/status/online", []byte("1"))
	a.ObserveLiveness("outstation/apsystems/settings/status", []byte(`{"last_update":9700,"runtime_status":"rejected","error":"kaputt","error_code":"charge_source_required","config_revision":"abc","applied_revision":"def"}`))
	got := a.ServiceStatus("apsystems")
	want := ServiceRuntimeStatus{ServiceID: "apsystems", Received: true, Online: true, RuntimeStatus: "rejected",
		Error: "kaputt", ErrorCode: "charge_source_required", ConfigRevision: "abc", AppliedRevision: "def"}
	if got.ReceivedAt.IsZero() {
		t.Fatal("ReceivedAt nach settings/status ist leer")
	}
	want.ReceivedAt = got.ReceivedAt
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if states := a.ServiceLiveness(time.Unix(10_000, 0)); states[0].State != "active" {
		t.Fatalf("liveness unchanged: %+v", states)
	}
}

func TestObserveLivenessReadsPollRound(t *testing.T) {
	a := livenessAgent(t, time.Unix(10_000, 0))
	a.ObserveLiveness("outstation/trucki/settings/status", []byte(`{"runtime_status":"ok","poll_round_s":1.2}`))
	if d, ok := a.ServiceRoundS("trucki"); d != 1.2 || !ok {
		t.Fatalf("ServiceRoundS = %v, %v; want 1.2, true", d, ok)
	}
	a.ObserveLiveness("outstation/shelly/settings/status", []byte(`{"runtime_status":"ok"}`))
	if d, ok := a.ServiceRoundS("shelly"); ok {
		t.Fatalf("ServiceRoundS without field = %v, %v; want false", d, ok)
	}
}

func TestServiceWindowUsesPollSettings(t *testing.T) {
	a := livenessAgent(t, time.Unix(10_000, 0))
	if got := a.ServiceWindow("apsystems"); got != 660*time.Second {
		t.Fatalf("apsystems window = %v, want 660s", got)
	}
	if got := a.ServiceWindow("unknown"); got != 120*time.Second {
		t.Fatalf("unknown window = %v, want 120s", got)
	}
}

func TestSetServicePollsKeepsTheState(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	a.ObserveLiveness("outstation/shelly/status/online", []byte("1"))
	a.ObserveLiveness("outstation/shelly/settings/status", []byte(`{"runtime_status":"ok","last_update":10000}`))
	a.SetServicePolls(map[string]appconfig.ServicePoll{
		"shelly": {PollIntervalS: 10, DiagnosticPollMultiplier: 3}, // Fenster 30 + 60
	})
	if !a.ServiceStatus("shelly").Received {
		t.Fatal("Received nach SetServicePolls verloren")
	}
	if got := a.ServiceWindow("shelly"); got != 90*time.Second {
		t.Fatalf("shelly window = %v, want 90s", got)
	}
}

func TestServicePollsReturnsTheNewValues(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	a.SetServicePolls(map[string]appconfig.ServicePoll{
		"shelly": {PollIntervalS: 10, DiagnosticPollMultiplier: 3},
	})
	got := a.ServicePolls()
	if want := (appconfig.ServicePoll{PollIntervalS: 10, DiagnosticPollMultiplier: 3}); got["shelly"] != want {
		t.Fatalf("ServicePolls()[shelly] = %+v, want %+v", got["shelly"], want)
	}
	if _, ok := got["apsystems"]; ok {
		t.Fatal("ServicePolls() still holds the replaced map entries")
	}
}

func TestServiceStatusReceivedAtIsSetOnSettingsStatus(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := livenessAgent(t, now)
	if got := a.ServiceStatus("shelly").ReceivedAt; !got.IsZero() {
		t.Fatalf("ReceivedAt ohne Nachricht = %v, erwartet Null-Zeit", got)
	}
	before := time.Now()
	a.ObserveLiveness("outstation/shelly/settings/status", []byte(`{"last_update":9900,"runtime_status":"ok"}`))
	after := time.Now()
	got := a.ServiceStatus("shelly").ReceivedAt
	if got.Before(before.Truncate(time.Second)) || got.After(after) {
		t.Fatalf("ReceivedAt = %v, erwartet zwischen %v und %v", got, before, after)
	}
}

func TestServiceWindowHAPortIsTwoMinutes(t *testing.T) {
	now := time.Unix(10_000, 0)
	a := New(Options{NodeID: "energy_node"})
	a.SetServiceCatalog([]string{"ha_nina"}, map[string]appconfig.ServicePoll{
		"ha_nina": {PollIntervalS: 3600, DiagnosticPollMultiplier: 12}, // Fenster haette 43200 + 60 sein sollen
	})
	if got := a.ServiceWindow("ha_nina"); got != 120*time.Second {
		t.Fatalf("ha_nina window = %v, want 120s", got)
	}
	a.ObserveLiveness("outstation/ha_nina/status/online", []byte("1"))
	a.ObserveLiveness("outstation/ha_nina/settings/status", []byte(`{"last_update":9879}`)) // 121s alt
	if got := a.ServiceLiveness(now)[0]; got.State != "configured" {
		t.Fatalf("ha_nina 121s alt = %s, want configured", got.State)
	}
	a.ObserveLiveness("outstation/ha_nina/settings/status", []byte(`{"last_update":9881}`)) // 119s alt
	if got := a.ServiceLiveness(now)[0]; got.State != "active" {
		t.Fatalf("ha_nina 119s alt = %s, want active", got.State)
	}
}
