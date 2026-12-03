package httpapi

import (
	"math"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
	"github.com/Developer-Simon/energy-node-dashboard/internal/runtimecache"
	"github.com/Developer-Simon/energy-node-dashboard/internal/storagehealth"
)

const (
	healthCPUHotC    = 80.0
	healthRAMFullPct = 90.0
)

// healthIssue is one finding about the node state. Key is a catalog key the
// UI translates, Params fill its placeholders.
type healthIssue struct {
	Key    string         `json:"key"`
	Level  string         `json:"level"` // "warn" | "bad"
	Params map[string]any `json:"params,omitempty"`
}

// healthIssueInput is the node state the issue list is derived from.
type healthIssueInput struct {
	MQTT      *mqttclient.Status // nil = no MQTT provider, no issue
	Cache     runtimecache.Status
	Storage   *storagehealth.Report // nil = no storage report
	Telemetry *nodeagent.Telemetry  // nil = no telemetry
	Services  []nodeagent.ServiceLiveness
	Installed func(id string) bool          // nil = every service installed
	Window    func(id string) time.Duration // nil = no grace
	Uptime    time.Duration
}

// collectHealthIssues returns the issues of the node state, bad ones first,
// then the warnings in table order. It never returns nil.
func collectHealthIssues(in healthIssueInput) []healthIssue {
	bad := []healthIssue{}
	warn := []healthIssue{}

	if in.MQTT != nil && !in.MQTT.Connected {
		bad = append(bad, healthIssue{Key: "mqtt_disconnected", Level: "bad"})
	}
	if in.Cache.Degraded() {
		warn = append(warn, healthIssue{Key: "cache_error", Level: "warn"})
	}
	if storageWorn(in.Storage) {
		warn = append(warn, healthIssue{Key: "storage_worn", Level: "warn"})
	}
	if in.Telemetry != nil {
		if in.Telemetry.UndervoltageNow {
			warn = append(warn, healthIssue{Key: "undervoltage", Level: "warn"})
		}
		if t := in.Telemetry.CPUTempC; t != nil && *t >= healthCPUHotC {
			warn = append(warn, healthIssue{
				Key:    "cpu_hot",
				Level:  "warn",
				Params: map[string]any{"value": math.Round(*t*10) / 10},
			})
		}
		if r := in.Telemetry.RAMUsedPct; r != nil && *r >= healthRAMFullPct {
			warn = append(warn, healthIssue{
				Key:    "ram_full",
				Level:  "warn",
				Params: map[string]any{"value": int(math.Round(*r))},
			})
		}
	}
	for _, svc := range in.Services {
		if svc.State == "active" {
			continue
		}
		if in.Installed != nil && !in.Installed(svc.ID) {
			continue
		}
		var window time.Duration
		if in.Window != nil {
			window = in.Window(svc.ID)
		}
		if in.Uptime < window {
			continue
		}
		warn = append(warn, healthIssue{
			Key:    "service_down",
			Level:  "warn",
			Params: map[string]any{"service": svc.ID},
		})
	}
	return append(bad, warn...)
}

// storageWorn reports whether the medium itself says it is at the end of its
// life: pre-EOL warning or critical, or the endurance budget exceeded.
func storageWorn(r *storagehealth.Report) bool {
	if r == nil || !r.Available {
		return false
	}
	if r.PreEOL != nil && r.PreEOL.Code >= 2 {
		return true
	}
	return r.LifeTimeA != nil && r.LifeTimeA.Code >= 11
}

// healthLevelOf returns the worst level of the issues: "bad", "warn" or "ok".
func healthLevelOf(issues []healthIssue) string {
	level := "ok"
	for _, i := range issues {
		if i.Level == "bad" {
			return "bad"
		}
		if i.Level == "warn" {
			level = "warn"
		}
	}
	return level
}
