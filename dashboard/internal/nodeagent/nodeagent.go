package nodeagent

import (
	"context"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/systemactions"
)

// Standardwerte, wenn Poll-Intervall oder Multiplikator fehlen oder <= 0 sind.
const (
	defaultPollS      = 60
	defaultMultiplier = 10
)

type Options struct {
	NodeID                   string
	NodeName                 string
	DiscoveryPrefix          string
	PollIntervalS            float64
	DiagnosticPollMultiplier float64
	TailscaleBin             string
	// ServiceStatus liefert den Dienststatus für Mosquitto. nil heißt systemd.
	ServiceStatus systemactions.ServiceStatus
}

type Agent struct {
	opts   Options
	reader *reader

	mu         sync.RWMutex
	pollS      float64
	multiplier float64
	fast       FastState
	slow       SlowDiagnostics
	seen       bool

	// rates meldet SetRates an cmd/dashboard, damit die Ticker neu gesetzt werden.
	rates chan struct{}

	live liveness
}

func New(opts Options) *Agent {
	if opts.NodeID == "" {
		opts.NodeID = "energy_node"
	}
	if opts.DiscoveryPrefix == "" {
		opts.DiscoveryPrefix = "homeassistant"
	}
	if opts.PollIntervalS <= 0 {
		opts.PollIntervalS = defaultPollS
	}
	if opts.DiagnosticPollMultiplier <= 0 {
		opts.DiagnosticPollMultiplier = defaultMultiplier
	}
	rd := newReader()
	rd.status = opts.ServiceStatus
	if rd.status == nil {
		rd.status = systemactions.SystemdStatus{Runner: systemactions.ExecOutputRunner{}}
	}
	return &Agent{
		opts:       opts,
		reader:     rd,
		pollS:      opts.PollIntervalS,
		multiplier: opts.DiagnosticPollMultiplier,
		rates:      make(chan struct{}, 1),
	}
}

func (a *Agent) baseTopic() string  { return "outstation/" + a.opts.NodeID }
func (a *Agent) stateTopic() string { return a.baseTopic() + "/state" }
func (a *Agent) diagTopic() string  { return a.baseTopic() + "/diagnostics" }

// availabilityTopic ist die gemeinsame Node-Erreichbarkeit; alleiniger
// Publisher ist die LWT des Dashboard-MQTT-Clients (Entscheidung 2).
func (a *Agent) availabilityTopic() string { return a.baseTopic() + "/status/online" }

// PollInterval / DiagnosticInterval steuern die Ticker in cmd/dashboard.
func (a *Agent) PollInterval() time.Duration {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return time.Duration(a.pollS * float64(time.Second))
}
func (a *Agent) DiagnosticInterval() time.Duration {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return time.Duration(a.pollS * a.multiplier * float64(time.Second))
}

// SetRates uebernimmt Poll-Intervall und Diagnose-Multiplikator live. Werte
// <= 0 (z. B. ein gespeicherter Stand ohne Feld) fallen auf die Standardwerte
// zurueck, sonst wuerde time.Ticker.Reset(0) panikieren. Das Signal auf
// RatesChanged ist gepuffert; ohne Leser bleibt es einfach liegen.
func (a *Agent) SetRates(pollS, multiplier float64) {
	if pollS <= 0 {
		pollS = defaultPollS
	}
	if multiplier <= 0 {
		multiplier = defaultMultiplier
	}
	a.mu.Lock()
	a.pollS = pollS
	a.multiplier = multiplier
	a.mu.Unlock()
	select {
	case a.rates <- struct{}{}:
	default:
	}
}

// RatesChanged liefert ein Signal nach jedem SetRates.
func (a *Agent) RatesChanged() <-chan struct{} {
	return a.rates
}

// Refresh liest die Fast-Metriken neu ein und merkt sie. full == true liest
// zusaetzlich die teuren Slow-Diagnostics.
func (a *Agent) Refresh(ctx context.Context, full bool) {
	fast := a.reader.FastState(ctx)
	a.mu.Lock()
	a.fast = fast
	a.seen = true
	if full {
		a.mu.Unlock()
		slow := a.reader.SlowDiagnostics(ctx, a.opts.TailscaleBin)
		a.mu.Lock()
		a.slow = slow
	}
	a.mu.Unlock()
}

// Telemetry ist der Ausschnitt fuer /api/v1/health und die Statusleiste.
type Telemetry struct {
	CPUTempC        *float64 `json:"cpu_temp_c"`
	CPULoadPct      *float64 `json:"cpu_load_pct"`
	RAMUsedPct      *float64 `json:"ram_used_pct"`
	UndervoltageNow bool     `json:"undervoltage_now"`
}

func (a *Agent) Telemetry() (Telemetry, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.seen {
		return Telemetry{}, false
	}
	return Telemetry{
		CPUTempC:        a.fast.CPUTempC,
		CPULoadPct:      a.fast.CPULoadPct,
		RAMUsedPct:      a.fast.RAMUsedPct,
		UndervoltageNow: a.fast.UndervoltageNow,
	}, true
}
