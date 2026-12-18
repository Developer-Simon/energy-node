package main

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/autolearn"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/httpapi"
	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
	"github.com/Developer-Simon/energy-node-dashboard/internal/monitoring"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// monitoringRunner sammelt je Minute (Erstsehen auch ohne offene Seite) und
// bei jedem Abruf. Speichern übernimmt der Hub über Save.
type monitoringRunner struct {
	mu      sync.Mutex
	store   *monitoring.Store
	collect func() monitoring.Input
}

func newMonitoringRunner(store *monitoring.Store, collect func() monitoring.Input) *monitoringRunner {
	return &monitoringRunner{store: store, collect: collect}
}

// Notices sammelt die Meldungen und setzt Erstsehen und Quittung.
func (m *monitoringRunner) Notices(now time.Time) []monitoring.Notice {
	m.mu.Lock()
	defer m.mu.Unlock()
	notices := monitoring.Collect(m.collect())
	m.store.Apply(notices, now)
	return notices
}

// ObserveMinute sammelt die Meldungen zum Minutenbeginn des Rahmens.
func (m *monitoringRunner) ObserveMinute(f learnrec.Frame) {
	m.Notices(f.Minute)
}

// Ack quittiert oder nimmt zurück und speichert sofort.
func (m *monitoringRunner) Ack(id string, ack bool, user string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.SetAck(id, ack, user, now); err != nil {
		return err
	}
	return m.store.Save()
}

// Save schreibt den Speicher, wenn sich etwas geändert hat.
func (m *monitoringRunner) Save() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.store.Save()
}

// monitoringOverload turns the paused learning evaluations into the overload
// of the notice: the round budget in seconds and the round that fits them. It
// returns nil when nothing is paused.
func monitoringOverload(blocked []autolearn.Blocked, budget time.Duration) *monitoring.Overload {
	if len(blocked) == 0 {
		return nil
	}
	return &monitoring.Overload{
		Blocked: blocked,
		RoundS:  budget.Seconds(),
		Suggest: autolearn.RecommendRound(blocked, budget),
	}
}

// monitoringEffects keeps the effects of the rules and scenarios that still came
// from a learned suggestion, and returns their names by ID. Without a readable
// rule document every effect stays, without names.
func monitoringEffects(effects []autolearn.Finding, doc autolearn.Doc, ok bool) ([]autolearn.Finding, map[string]string) {
	names := map[string]string{}
	if !ok {
		return effects, names
	}
	for _, r := range doc.Rules {
		if r.LearnedFrom != nil {
			names[r.ID] = r.Name
		}
	}
	for _, sc := range doc.Scenarios {
		if sc.LearnedFrom != nil {
			names[sc.ID] = sc.Name
		}
	}
	var out []autolearn.Finding
	for _, f := range effects {
		if len(f.RuleIDs) == 0 {
			continue
		}
		if _, adopted := names[f.RuleIDs[0]]; adopted {
			out = append(out, f)
		}
	}
	return out, names
}

// monitoringDeviceIcon wählt das Icon eines Lerngeräts aus seiner Energie-Rolle.
func monitoringDeviceIcon(role energy.Role, switchable bool) string {
	switch {
	case role == energy.RoleHeatPump:
		return "ico-heatpump"
	case role == energy.RoleWallbox:
		return "ico-wallbox"
	case role == energy.RoleBattery:
		return "ico-battery"
	case role == energy.RolePV:
		return "ico-sun"
	case role == energy.RoleSwitch:
		return "ico-switch"
	case role == energy.RoleLoad, strings.HasPrefix(string(role), "custom:"):
		return "ico-load"
	case switchable:
		return "ico-switch"
	default:
		return "ico-device"
	}
}

// monitoringLearned ergänzt die Lernwerte um Gerätename (Registry) und Icon
// (Energie-Rolle der ersten Entität des Geräts, Schaltbarkeit aus learnDevices).
func monitoringLearned(learned httpapi.MonitoringLearned, devices []registry.DeviceView, snap energy.Snapshot, resolver *energy.Resolver) httpapi.MonitoringLearned {
	names := make(map[string]string, len(devices))
	for _, device := range devices {
		names[device.ID] = device.Name
	}
	roles := map[string]energy.Role{}
	for _, entity := range snap.Entities {
		if _, ok := roles[entity.DeviceID]; !ok {
			roles[entity.DeviceID] = entity.Role.Role
		}
	}
	infos := learnDevices(devices, resolver)
	for i := range learned.Values {
		id := learned.Values[i].Device
		if id == "" {
			continue
		}
		learned.Values[i].DeviceName = names[id]
		learned.Values[i].DeviceIcon = monitoringDeviceIcon(roles[id], infos[id].Switchable)
	}
	return learned
}

// monitoringForecast collects the forecast check and the season weeks for
// GET /api/v1/monitoring/forecast. The weeks run from the first ISO week two
// years back up to the ISO week of now. Without a readable rule document the
// readers stay empty.
func monitoringForecast(check *autolearn.ForecastCheck, season *autolearn.SeasonStore, doc func() (autolearn.Doc, bool), now time.Time) httpapi.MonitoringForecast {
	year, week := now.ISOWeek()
	from := fmt.Sprintf("%04d-W01", year-2)
	to := fmt.Sprintf("%04d-W%02d", year, week)
	readers := []autolearn.RuleRef{}
	if d, ok := doc(); ok {
		readers = autolearn.LearnedReaders(d, "site/surplus_left_wh")
	}
	var today *httpapi.MonitoringForecastToday
	day := now.Format("2006-01-02")
	if wh, ok := check.PendingForecast(day); ok {
		today = &httpapi.MonitoringForecastToday{Day: day, ForecastWh: wh}
	}
	return httpapi.MonitoringForecast{
		Forecast: httpapi.MonitoringForecastCheck{
			Needed:      autolearn.ForecastWindow,
			MinCompared: autolearn.ForecastMinCompared,
			UseMedian:   check.UseSeasonMedian(),
			Today:       today,
			Days:        check.Days(),
			Readers:     readers,
		},
		Season: httpapi.SeasonView(year, week, season.Weeks(from, to)),
	}
}
