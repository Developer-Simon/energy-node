package autolearn

import (
	"context"
	"sort"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
)

const (
	// engineProbeBudget is the budget of the measuring run of a paused detector.
	engineProbeBudget = 45 * time.Second
	// engineProbeEvery is the age of a measuring run after which the detector
	// is measured again.
	engineProbeEvery = 7 * 24 * time.Hour
)

// blockedTask is a detector that paused because it overran engineStreak rounds
// in a row. It is not queued, it runs again only in the daily round, or when
// the limits change, and it is measured once, see probeOne.
type blockedTask struct {
	p      pending
	limits learnrec.Limits
	// need is the measured run time, 0 when unknown or longer than the probe.
	need  time.Duration
	since time.Time
}

// probeResult is the last measuring run of a detector. It survives unblocking.
type probeResult struct {
	at   time.Time
	need time.Duration
}

// Blocked is a detector that is paused because it never fit the round budget.
type Blocked struct {
	Detector   string
	Device     string
	DeviceName string
	// Need is the measured run time, 0 when unknown or longer than the probe.
	Need  time.Duration
	Since time.Time
}

// Overload returns the paused detectors, sorted by detector and device. The
// list is never nil.
func (e *Engine) Overload() []Blocked {
	var devices map[string]DeviceInfo
	if e.devices != nil {
		devices = e.devices()
	}
	e.mu.Lock()
	out := make([]Blocked, 0, len(e.blocked))
	for _, b := range e.blocked {
		name := b.p.device
		if d, ok := devices[b.p.device]; ok && d.Name != "" {
			name = d.Name
		}
		out = append(out, Blocked{Detector: b.p.det.Name, Device: b.p.device, DeviceName: name, Need: b.need, Since: b.since})
	}
	e.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Detector != out[j].Detector {
			return out[i].Detector < out[j].Detector
		}
		return out[i].Device < out[j].Device
	})
	return out
}

// RecommendRound is the round budget in seconds that the blocked detectors
// need: the smallest step of learnrec.RoundSteps above the budget that is at
// least 1.5 times the longest known run, capped at the longest step. It returns
// 0 when no run time is known or the budget already is the longest step.
func RecommendRound(blocked []Blocked, budget time.Duration) int {
	longest := learnrec.RoundSteps[len(learnrec.RoundSteps)-1]
	if budget >= time.Duration(longest)*time.Second {
		return 0
	}
	var need time.Duration
	for _, b := range blocked {
		need = max(need, b.Need)
	}
	if need == 0 {
		return 0
	}
	want := need + need/2
	for _, s := range learnrec.RoundSteps {
		d := time.Duration(s) * time.Second
		if d > budget && d >= want {
			return s
		}
	}
	return longest
}

// probeOne measures one paused detector after a due round. It runs at most one
// measuring run per call, with one worker and the probe budget, and only when
// the round budget is below the probe budget. A detector is measured again
// after engineProbeEvery. The measuring run is not part of the round, its time
// counts in the compute load. A run that finishes stores its candidates, and
// the detector stays paused.
func (e *Engine) probeOne(now time.Time, in *Input, limits learnrec.Limits) {
	e.mu.Lock()
	if limits.Budget >= e.probeBudget {
		e.mu.Unlock()
		return
	}
	key := ""
	for _, k := range sortedKeys(e.blocked) {
		if pr, ok := e.probes[k]; !ok || now.Sub(pr.at) >= engineProbeEvery {
			key = k
			break
		}
	}
	if key == "" {
		e.mu.Unlock()
		return
	}
	p := e.blocked[key].p
	budget := e.probeBudget
	e.mu.Unlock()

	task := Task{Detector: p.det.Name, Device: p.device, Run: func(ctx context.Context) []Candidate {
		out := p.det.Run(ctx, in, p.device)
		for j := range out {
			out[j].Detector = p.det.Name
		}
		return out
	}}
	done, unfinished, took := RunPool(context.Background(), 1, budget, []Task{task})
	finished := len(unfinished) == 0
	var need time.Duration
	if finished {
		need = took[p.det.Name]
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.probes[key] = probeResult{at: now, need: need}
	if b, ok := e.blocked[key]; ok {
		b.need = need
		e.blocked[key] = b
	}
	if finished {
		e.storeLocked(p.det.Name, p.device, done)
	}
	// The time joins the round of this tick, so it is not counted as a round.
	if n := len(e.spend); n > 0 && e.spend[n-1].at.Equal(now) {
		if e.spend[n-1].took == nil {
			e.spend[n-1].took = map[string]time.Duration{}
		}
		for name, d := range took {
			e.spend[n-1].took[name] += d
		}
	} else {
		e.spend = append(e.spend, spend{at: now, took: took})
	}
}

// dropBlockedLocked forgets the paused detectors whose group is off or whose
// device is gone, with their failure count.
func (e *Engine) dropBlockedLocked(groups map[string]bool, devices map[string]DeviceInfo) {
	for key, b := range e.blocked {
		_, known := devices[b.p.device]
		if groups[b.p.det.Group] && (!b.p.det.PerDevice || known) {
			continue
		}
		delete(e.blocked, key)
		delete(e.fails, key)
	}
}

// requeueChangedLocked puts the paused detectors whose limits changed into the
// queue, so the next due round runs them with the new limits.
func (e *Engine) requeueChangedLocked(limits learnrec.Limits) {
	for _, key := range sortedKeys(e.blocked) {
		b := e.blocked[key]
		if b.limits == limits {
			continue
		}
		delete(e.blocked, key)
		delete(e.fails, key)
		e.queue = append(e.queue, b.p)
	}
}

// blockedSetLocked returns the keys of the paused detectors.
func (e *Engine) blockedSetLocked() map[string]bool {
	set := make(map[string]bool, len(e.blocked))
	for key := range e.blocked {
		set[key] = true
	}
	return set
}

// blockedPendingLocked returns the paused detectors in key order.
func (e *Engine) blockedPendingLocked() []pending {
	keys := sortedKeys(e.blocked)
	out := make([]pending, 0, len(keys))
	for _, key := range keys {
		out = append(out, e.blocked[key].p)
	}
	return out
}

// storeLocked keeps the candidates of a finished run. No candidates drop the
// entry of the device.
func (e *Engine) storeLocked(name, device string, cands []Candidate) {
	devs := e.last[name]
	if devs == nil {
		devs = map[string][]Candidate{}
		e.last[name] = devs
	}
	if len(cands) == 0 {
		delete(devs, device)
	} else {
		devs[device] = cands
	}
}

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
