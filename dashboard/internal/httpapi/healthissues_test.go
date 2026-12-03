package httpapi

import (
	"errors"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/runtimecache"
)

func f64(v float64) *float64 { return &v }

func healthBase() healthIssueInput {
	return healthIssueInput{
		MQTT:      &mqttclient.Status{Connected: true},
		Telemetry: &nodeagent.Telemetry{CPUTempC: f64(50), RAMUsedPct: f64(40)},
		Services:  []nodeagent.ServiceLiveness{{ID: "apsystems", State: "active"}},
		Uptime:    time.Hour,
	}
}

func issueKeys(issues []healthIssue) []string {
	keys := make([]string, 0, len(issues))
	for _, i := range issues {
		keys = append(keys, i.Key)
	}
	return keys
}

func TestHealthIssuesEmptyWhenAllFine(t *testing.T) {
	issues := collectHealthIssues(healthBase())
	if issues == nil || len(issues) != 0 {
		t.Fatalf("issues = %#v, want empty non-nil slice", issues)
	}
	if got := healthLevelOf(issues); got != "ok" {
		t.Fatalf("level = %q, want ok", got)
	}
}

func TestHealthIssuesMQTTDisconnectedIsBad(t *testing.T) {
	in := healthBase()
	in.MQTT = &mqttclient.Status{Connected: false}
	issues := collectHealthIssues(in)
	if len(issues) != 1 || issues[0].Key != "mqtt_disconnected" || issues[0].Level != "bad" {
		t.Fatalf("issues = %+v, want [mqtt_disconnected bad]", issues)
	}
	if got := healthLevelOf(issues); got != "bad" {
		t.Fatalf("level = %q, want bad", got)
	}
}

func TestHealthIssuesOrderBadFirst(t *testing.T) {
	in := healthBase()
	in.MQTT = &mqttclient.Status{Connected: false}
	in.Cache = runtimecache.Status{WriteError: "x"}
	got := issueKeys(collectHealthIssues(in))
	want := []string{"mqtt_disconnected", "cache_error"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("keys = %v, want %v", got, want)
	}
}

func TestHealthIssuesThresholds(t *testing.T) {
	in := healthBase()
	in.Telemetry = &nodeagent.Telemetry{CPUTempC: f64(79.9), RAMUsedPct: f64(89.9)}
	if issues := collectHealthIssues(in); len(issues) != 0 {
		t.Fatalf("below threshold: issues = %+v, want none", issues)
	}

	in.Telemetry = &nodeagent.Telemetry{CPUTempC: f64(80.0), RAMUsedPct: f64(90.0)}
	issues := collectHealthIssues(in)
	if len(issues) != 2 {
		t.Fatalf("at threshold: issues = %+v, want 2", issues)
	}
	if issues[0].Key != "cpu_hot" || issues[0].Level != "warn" || issues[0].Params["value"] != 80.0 {
		t.Fatalf("cpu issue = %+v, want cpu_hot warn value 80", issues[0])
	}
	if issues[1].Key != "ram_full" || issues[1].Level != "warn" || issues[1].Params["value"] != 90 {
		t.Fatalf("ram issue = %+v, want ram_full warn value 90", issues[1])
	}
}

func TestHealthIssuesUndervoltage(t *testing.T) {
	in := healthBase()
	in.Telemetry = &nodeagent.Telemetry{CPUTempC: f64(50), RAMUsedPct: f64(40), UndervoltageNow: true}
	issues := collectHealthIssues(in)
	if len(issues) != 1 || issues[0].Key != "undervoltage" || issues[0].Level != "warn" {
		t.Fatalf("issues = %+v, want [undervoltage warn]", issues)
	}
}

func TestHealthIssuesStorageError(t *testing.T) {
	in := healthBase()
	in.StorageErr = errors.New("lsblk failed")
	issues := collectHealthIssues(in)
	if len(issues) != 1 || issues[0].Key != "storage_error" || issues[0].Params["reason"] != "lsblk failed" {
		t.Fatalf("issues = %+v, want storage_error with reason", issues)
	}
}

func TestHealthIssuesSkipsUninstalledService(t *testing.T) {
	in := healthBase()
	in.Services = []nodeagent.ServiceLiveness{{ID: "tuya", State: "configured"}}
	in.Installed = func(id string) bool { return false }
	if issues := collectHealthIssues(in); len(issues) != 0 {
		t.Fatalf("issues = %+v, want none", issues)
	}
}

func TestHealthIssuesServiceGrace(t *testing.T) {
	in := healthBase()
	in.Services = []nodeagent.ServiceLiveness{{ID: "tuya", State: "configured"}}
	in.Installed = func(id string) bool { return true }
	in.Window = func(id string) time.Duration { return 120 * time.Second }

	in.Uptime = 60 * time.Second
	if issues := collectHealthIssues(in); len(issues) != 0 {
		t.Fatalf("within grace: issues = %+v, want none", issues)
	}

	in.Uptime = 200 * time.Second
	issues := collectHealthIssues(in)
	if len(issues) != 1 || issues[0].Key != "service_down" || issues[0].Params["service"] != "tuya" {
		t.Fatalf("after grace: issues = %+v, want service_down tuya", issues)
	}
}

func TestHealthIssuesActiveServiceIsFine(t *testing.T) {
	in := healthBase()
	in.Services = []nodeagent.ServiceLiveness{{ID: "tuya", State: "active"}}
	in.Window = func(id string) time.Duration { return 120 * time.Second }
	if issues := collectHealthIssues(in); len(issues) != 0 {
		t.Fatalf("issues = %+v, want none", issues)
	}
}
