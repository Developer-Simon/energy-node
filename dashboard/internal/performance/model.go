package performance

import "math"

// RowID names one polling row of the performance page.
type RowID string

// The rows of the performance page.
const (
	RowLiveUpdate RowID = "live_update"
	RowTick       RowID = "tick"
	RowRegulator  RowID = "regulator"
	RowNode       RowID = "node"
	RowShelly     RowID = "shelly"
	RowTrucki     RowID = "trucki"
	RowBatterySoc RowID = "battery_soc"
	RowApsystems  RowID = "apsystems"
	RowTuya       RowID = "tuya"
)

// Row is one polling row with its cost at the current rate.
type Row struct {
	ID      RowID
	Current float64   // aktuelle Abfrageperiode in Sekunden
	Steps   []float64 // waehlbare Stufen
	Floor   float64   // unterste Stufe, Geraetegrenze oder Festwert
	RoundS  float64   // uebliche Dauer einer Runde
	CostPct float64   // Kosten bei Current inkl. Nachrichtenanteil
	Right   string    // Schreibrecht: "", "edit_setup", "automations", "system_actions"
	Follows string    // "", "half", "balance"
	Source  bool      // liefert Werte, die Dashboard und Regeln lesen
	Balance bool      // liefert die Netzbilanz
	Present bool      // false: Zeile gibt es nicht (Regler ohne Szenario)
	Max     float64   // obere Grenze der Abfrageperiode: 3600, Ports 21600
	Restart bool      // Änderung braucht einen Neustart des Ports (nur Ports)
}

// RowCost scales the cost of a row from its current period to the period v.
// The round duration is added to the period on both sides.
func RowCost(r Row, v float64) float64 {
	denom := v + r.RoundS
	if denom <= 0 {
		return 0
	}
	return r.CostPct * (r.Current + r.RoundS) / denom
}

// Estimate adds the base load and the cost of every present row. sel gives the
// chosen period per row, a row without an entry keeps its Current period.
func Estimate(basePct float64, rows []Row, sel map[RowID]float64) float64 {
	total := basePct
	for _, r := range rows {
		if !r.Present {
			continue
		}
		v, ok := sel[r.ID]
		if !ok {
			v = r.Current
		}
		total += RowCost(r, v)
	}
	return total
}

// DefaultTarget is the default CPU budget in percent for a device with the
// given number of cores.
func DefaultTarget(cores int) int {
	if cores == 1 {
		return 60
	}
	return 70
}

// Deduction is the reduction of the budget from warning signals. Reasons are
// catalogue keys in a fixed order.
type Deduction struct {
	Pct     float64
	Reasons []string
}

// maxDeduction caps the sum of all deductions.
const maxDeduction = 40

// DeductionFor reads the warning signals of the snapshot. CPU throttling takes
// 15, a temperature of at least 80 C takes 10 and at least 75 C takes 5, free
// RAM below 15 % takes 10 and more than 10 swapped pages per second take 10.
func DeductionFor(s Snapshot) Deduction {
	d := Deduction{Reasons: []string{}}
	add := func(pct float64, reason string) {
		d.Pct += pct
		d.Reasons = append(d.Reasons, reason)
	}
	if s.Throttled {
		add(15, "performance.deduction.throttled")
	}
	if s.TempC != nil {
		switch {
		case *s.TempC >= 80:
			add(10, "performance.deduction.hot")
		case *s.TempC >= 75:
			add(5, "performance.deduction.warm")
		}
	}
	if s.RAMFreeKnown && s.RAMFreePct < 15 {
		add(10, "performance.deduction.ram")
	}
	if s.SwapPagesPerS > 10 {
		add(10, "performance.deduction.swap")
	}
	d.Pct = math.Min(d.Pct, maxDeduction)
	return d
}

// RateConfig holds the current periods in seconds. Services maps the service
// ID to its poll period.
type RateConfig struct {
	LiveUpdateS, TickS, RegulatorS, NodeS float64
	Services                              map[string]float64
	Ports                                 []string // IDs der Ports mit Block und Rate, sortiert
}

// Upper limits of the poll period in seconds.
const (
	maxServicePollS = 3600
	maxPortPollS    = 21600
)

// portSteps are the selectable periods of a port row.
var portSteps = []float64{60, 300, 900, 1800, 3600, 7200, 10800}

// serviceAliases maps the directory names of two services to their service
// IDs from manifest.json. Callers that still pass the directory name get the
// same row.
var serviceAliases = map[string]string{
	"apsystems_ez1": "apsystems",
	"tuya_mqtt":     "tuya",
}

// canonicalService returns the service ID for id, an alias maps to its ID.
func canonicalService(id string) string {
	if canon, ok := serviceAliases[id]; ok {
		return canon
	}
	return id
}

// serviceValue reads the value of a service ID. An alias key is used when the
// ID itself is not in the map.
func serviceValue(m map[string]float64, id string) float64 {
	if v, ok := m[id]; ok {
		return v
	}
	for alias, canon := range serviceAliases {
		if canon == id {
			if v, ok := m[alias]; ok {
				return v
			}
		}
	}
	return 0
}

// rowSpec is the static part of a row.
type rowSpec struct {
	id         RowID
	service    string // Dienst-ID, leer bei Zeilen ohne Dienst
	steps      []float64
	fixedFloor float64
	right      string
	follows    string
	source     bool
	balance    bool
}

// rowSpecs lists the rows in page order.
var rowSpecs = []rowSpec{
	{id: RowLiveUpdate, steps: []float64{1, 2, 3, 5, 10, 15, 30}, right: "edit_setup", follows: "half"},
	{id: RowNode, steps: []float64{5, 10, 15, 30, 60, 120}, fixedFloor: 5, right: "system_actions", source: true},
	{id: RowTick, steps: []float64{5, 10, 15, 20, 30, 60}, fixedFloor: 5, right: "automations", follows: "half"},
	{id: RowRegulator, steps: []float64{5, 10, 15, 20, 30, 60}, fixedFloor: 5, right: "automations", follows: "balance"},
	{id: RowShelly, service: "shelly", steps: []float64{2, 3, 5, 10, 15, 20, 30, 60}, right: "system_actions", source: true, balance: true},
	{id: RowTrucki, service: "trucki", steps: []float64{2, 3, 5, 10, 15, 20, 30, 60}, right: "system_actions", source: true},
	{id: RowBatterySoc, service: "battery_soc", steps: []float64{1, 2, 5, 10, 20, 30}, right: "system_actions", source: true},
	{id: RowApsystems, service: "apsystems", steps: []float64{12, 15, 20, 30, 60, 120}, right: "system_actions", source: true},
	{id: RowTuya, service: "tuya", steps: []float64{10, 15, 20, 30, 60}, right: "system_actions", source: true},
}

// Units that carry the cost split.
const (
	mosquittoUnit  = "mosquitto.service"
	automationUnit = "automation.service"
)

// BuildRows lists the rows with their floors, rounds and costs at the current
// periods.
//
// Floors come from floors, keyed by service ID, or by row ID for rows without a
// service. The fixed floors of node, tick and regulator (5 s) apply on top.
// present reports whether the regulator row exists.
//
// Cost split: a service carries its own P95 plus the CPU per message of
// mosquitto times its messages in the window. The automation unit's P95 is
// split between tick and regulator by their runs per second. Everything else
// stays in the base load.
//
// Dashboard: without a split, the dashboard's P95 is the live_update row and
// node costs 0. With a split (snap.Dashboard), live_update takes the push part
// and node the node part of the dashboard P95, and the mqtt part is added to
// the CPU per message. The garbage collector is spread over the parts by their
// shares. http and background stay in the base load.
func BuildRows(snap Snapshot, cur RateConfig, floors map[string]float64, present map[RowID]bool) []Row {
	units := map[string]UnitStats{}
	for _, u := range snap.Units {
		units[canonicalService(u.ID)] = u
	}

	minutes := snap.MeasuredFor.Minutes()
	msgs := map[string]float64{}
	var totalMsgs float64
	for _, u := range snap.Units {
		if u.Fixed {
			continue
		}
		id := canonicalService(u.ID)
		msgs[id] = u.MsgPerMin * minutes
		totalMsgs += msgs[id]
	}
	dashboardP95 := unitCPU(units, DashboardUnit)
	perMsg := 0.0
	if totalMsgs > 0 {
		mqtt := 0.0
		if snap.Dashboard != nil {
			mqtt = dashboardFold(dashboardP95, snap.Dashboard, PartMQTT)
		}
		perMsg = (unitCPU(units, mosquittoUnit) + mqtt) / totalMsgs
	}

	tickRuns := runsPerS(cur.TickS)
	regRuns := 0.0
	if present[RowRegulator] {
		regRuns = runsPerS(cur.RegulatorS)
	}
	automationCPU := unitCPU(units, automationUnit)

	rows := make([]Row, 0, len(rowSpecs))
	for _, spec := range rowSpecs {
		r := Row{
			ID:      spec.id,
			Steps:   spec.steps,
			Right:   spec.right,
			Follows: spec.follows,
			Source:  spec.source,
			Balance: spec.balance,
			Present: true,
			Max:     maxServicePollS,
		}

		floorKey := spec.service
		if floorKey == "" {
			floorKey = string(spec.id)
		}
		r.Floor = math.Max(serviceValue(floors, floorKey), spec.fixedFloor)

		switch spec.id {
		case RowLiveUpdate:
			r.Current = cur.LiveUpdateS
			r.CostPct = dashboardP95
			if snap.Dashboard != nil {
				r.CostPct = dashboardFold(dashboardP95, snap.Dashboard, PartPush)
			}
		case RowTick:
			r.Current = cur.TickS
			r.CostPct = shareOf(automationCPU, tickRuns, tickRuns+regRuns)
		case RowRegulator:
			r.Current = cur.RegulatorS
			r.Present = present[RowRegulator]
			r.CostPct = shareOf(automationCPU, regRuns, tickRuns+regRuns)
		case RowNode:
			r.Current = cur.NodeS
			if snap.Dashboard != nil {
				r.CostPct = dashboardFold(dashboardP95, snap.Dashboard, PartNode)
			}
		default:
			r.Current = serviceValue(cur.Services, spec.service)
			u := units[spec.service]
			if u.RoundS != nil {
				r.RoundS = *u.RoundS
			}
			r.CostPct = u.CPUP95 + perMsg*msgs[spec.service]
		}
		rows = append(rows, r)
	}
	for _, id := range cur.Ports {
		rows = append(rows, portRow(id, cur, floors, units, perMsg, msgs))
	}
	return rows
}

// portRow builds the row of one Home Assistant port. Costs follow the rules of
// the services, the port takes its floor from floors and its period from
// cur.Services.
func portRow(id string, cur RateConfig, floors map[string]float64, units map[string]UnitStats, perMsg float64, msgs map[string]float64) Row {
	u := units[id]
	r := Row{
		ID:      RowID(id),
		Current: serviceValue(cur.Services, id),
		Steps:   portSteps,
		Floor:   serviceValue(floors, id),
		Right:   "system_actions",
		Present: true,
		Max:     maxPortPollS,
		Restart: true,
		CostPct: u.CPUP95 + perMsg*msgs[id],
	}
	if u.RoundS != nil {
		r.RoundS = *u.RoundS
	}
	return r
}

// dashboardFold is the share of one part in the dashboard P95. The garbage
// collector is spread over the parts by their shares, so the folded parts sum
// to the P95.
func dashboardFold(dashboardP95 float64, split *DashboardSplit, p Part) float64 {
	return dashboardP95 * split.Shares[p]
}

// unitCPU returns the P95 of a unit, 0 when the unit is not in the snapshot.
func unitCPU(units map[string]UnitStats, id string) float64 {
	return units[id].CPUP95
}

// runsPerS returns the runs per second of a period, 0 for an unset period.
func runsPerS(period float64) float64 {
	if period <= 0 {
		return 0
	}
	return 1 / period
}

// shareOf returns part of total, 0 when there is nothing to share.
func shareOf(total, part, sum float64) float64 {
	if sum <= 0 {
		return 0
	}
	return total * part / sum
}
