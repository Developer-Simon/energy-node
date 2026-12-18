package autolearn

import (
	"context"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
)

const (
	// engineDailyHour and engineDailyMinute are the local time from which the
	// daily detectors run, once per day.
	engineDailyHour   = 3
	engineDailyMinute = 30
	// engineCatchUpAfter is the delay after the start before a catch-up daily
	// round runs. engineDailyMaxAge is the age of the last daily round from
	// which on a catch-up is due.
	engineCatchUpAfter = 5 * time.Minute
	engineDailyMaxAge  = 24 * time.Hour
	// engineStreak is the number of overruns in a row after which a detector is
	// paused, see blockedTask.
	engineStreak = 3
	// engineWindow is the window for the overrun count and the compute share.
	engineWindow = 24 * time.Hour
	// engineHistoryDays is how far back the detectors read the day profiles.
	// The day store prunes itself to its own retention.
	engineHistoryDays = 366
)

// Detector is one learning step. Light detectors run every LightEvery, the
// others once a day at 03:30. PerDevice runs the detector once per device.
// Run must return when its context ends and must not change in.
type Detector struct {
	Name      string
	Group     string
	Light     bool
	PerDevice bool
	Run       func(ctx context.Context, in *Input, device string) []Candidate
}

// pending is a detector run that is still to do, on one device.
type pending struct {
	det    Detector
	device string
}

// spend is the compute time of one round per detector.
type spend struct {
	at   time.Time
	took map[string]time.Duration
}

// Engine runs the registered detectors in rounds from Tick. It keeps the last
// candidates of each detector, the work that did not finish within the budget,
// and the compute load, and it asks for a downgrade when the load is too high.
type Engine struct {
	days      *DayStore
	reactions *Reactions
	readDoc   func() ([]byte, error)
	devices   func() map[string]DeviceInfo
	limits    func() learnrec.Limits
	loc       *time.Location
	season    *SeasonStore
	outdoor   func() OutdoorSource
	pv        func() (PVModel, *Raster, bool)
	learned   func() map[string]LearnedEntry
	minutes   func() learnrec.Reader
	prep      Preparer
	steps     func(scenario string, from, to time.Time) []Step
	shown     func() map[string]bool
	// recentC is the mean outdoor temperature of the last three days as the
	// last round read it, nil when unknown.
	recentC *float64

	// tickMu serialises Tick, so one round runs at a time.
	tickMu sync.Mutex

	mu        sync.Mutex
	detectors []Detector
	queue     []pending
	startAt   time.Time
	catchUp   time.Duration
	lastLight time.Time
	lastDaily time.Time
	dailyDay  string
	// last[detector][device] is the result of the last finished run of that
	// device, "" for a detector without devices.
	last     map[string]map[string][]Candidate
	overruns []time.Time
	spend    []spend
	now      time.Time
	// fails counts the overruns in a row of each detector and device, by key
	// (detector, NUL, device).
	fails map[string]int
	// blocked holds the paused detectors by key, see blockedTask.
	blocked map[string]blockedTask
	// probes holds the last measuring run of each detector and device by key.
	probes map[string]probeResult
	// tripAt is the time of the last alarm. The compute share counts from there.
	tripAt      time.Time
	probeBudget time.Duration
	downgrade   bool
}

// NewEngine builds an engine without detectors. The functions are read on
// every round, so settings changes apply on the next round.
func NewEngine(days *DayStore, reactions *Reactions, readDoc func() ([]byte, error), devices func() map[string]DeviceInfo, limits func() learnrec.Limits, loc *time.Location) *Engine {
	if loc == nil {
		loc = time.Local
	}
	return &Engine{
		days:        days,
		reactions:   reactions,
		readDoc:     readDoc,
		devices:     devices,
		limits:      limits,
		loc:         loc,
		catchUp:     engineCatchUpAfter,
		last:        map[string]map[string][]Candidate{},
		fails:       map[string]int{},
		blocked:     map[string]blockedTask{},
		probes:      map[string]probeResult{},
		probeBudget: engineProbeBudget,
	}
}

// SetCatchUpAfter changes the delay after the start before the catch-up daily
// round. The demo sets 0, so suggestions appear on the first minute tick.
// A negative delay counts as 0.
func (e *Engine) SetCatchUpAfter(d time.Duration) {
	if d < 0 {
		d = 0
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.catchUp = d
}

// Register adds a detector. A detector without Run is ignored.
func (e *Engine) Register(d Detector) {
	if d.Run == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.detectors = append(e.detectors, d)
}

// Tick runs one round if a detector is due at now. Light detectors are due
// every LightEvery, the others once a day from 03:30 local time. Only the
// detectors of the enabled groups run. Work that did not finish last time
// runs first. Tick blocks for at most the budget, so it belongs in its own
// goroutine.
func (e *Engine) Tick(now time.Time, groups map[string]bool) {
	e.tickMu.Lock()
	defer e.tickMu.Unlock()

	limits := e.limits()
	local := now.In(e.loc)
	devices := e.devices()
	dayKey := local.Format("2006-01-02")
	dailyAt := time.Date(local.Year(), local.Month(), local.Day(), engineDailyHour, engineDailyMinute, 0, 0, e.loc)

	e.mu.Lock()
	e.now = now
	if e.startAt.IsZero() {
		e.startAt = now
		// A start after the 03:30 slot leaves today's slot to the catch-up.
		if !local.Before(dailyAt) {
			e.dailyDay = dayKey
		}
	}
	detectors := append([]Detector(nil), e.detectors...)
	prep := e.prep
	e.dropBlockedLocked(groups, devices)
	e.requeueChangedLocked(limits)
	queue := e.queue
	e.queue = nil
	lightDue := e.lastLight.IsZero() || now.Sub(e.lastLight) >= limits.LightEvery
	dailyDue := !local.Before(dailyAt) && e.dailyDay != dayKey
	// Catch-up: a daily round runs once, five minutes after the start (or after
	// SetCatchUpAfter), when the last one is more than a day old or there was none.
	if !dailyDue && now.Sub(e.startAt) >= e.catchUp &&
		(e.lastDaily.IsZero() || now.Sub(e.lastDaily) > engineDailyMaxAge) {
		dailyDue = true
	}
	// A round only counts when one of its detectors is in an enabled group.
	// Otherwise the timer stays, and the round runs at once when the group is
	// switched on.
	if lightDue && !anyEnabled(detectors, groups, true) {
		lightDue = false
	}
	if dailyDue && !anyEnabled(detectors, groups, false) {
		dailyDue = false
	}
	if lightDue {
		e.lastLight = now
	}
	if dailyDue {
		e.dailyDay = dayKey
		e.lastDaily = now
	}
	// Unfinished work only goes into a round that is due. Otherwise it waits
	// for the next due round.
	if !lightDue && !dailyDue {
		e.queue = queue
		queue = nil
	}
	// A paused detector is skipped, but a daily round retries it at the end.
	blocked := e.blockedSetLocked()
	var retry []pending
	if dailyDue {
		retry = e.blockedPendingLocked()
	}
	e.mu.Unlock()
	// A daily round is the heavy run. The preparer wraps it, before and after.
	if dailyDue && prep != nil {
		prep.Prepare(now)
		defer prep.Release()
	}

	seen := map[string]bool{}
	var work []pending
	add := func(p pending) {
		key := p.det.Name + "\x00" + p.device
		if seen[key] || !groups[p.det.Group] {
			return
		}
		seen[key] = true
		work = append(work, p)
	}
	for _, p := range queue {
		add(p)
	}
	addDue := func(p pending) {
		if !blocked[p.det.Name+"\x00"+p.device] {
			add(p)
		}
	}
	for _, d := range detectors {
		if !(d.Light && lightDue || !d.Light && dailyDue) {
			continue
		}
		if !d.PerDevice {
			addDue(pending{det: d})
			continue
		}
		for _, id := range sortedDeviceIDs(devices) {
			addDue(pending{det: d, device: id})
		}
	}
	for _, p := range retry {
		add(p)
	}
	if len(work) == 0 {
		return
	}

	in := e.input(now, limits, devices)
	// outs[i] is written by the task i only. It is read after the pool returns
	// for the finished tasks, a late task writes its own slot and is ignored.
	outs := make([][]Candidate, len(work))
	tasks := make([]Task, len(work))
	var lightIdx, dailyIdx []int
	for i, p := range work {
		i, p := i, p
		tasks[i] = Task{Detector: p.det.Name, Device: p.device, Run: func(ctx context.Context) []Candidate {
			out := p.det.Run(ctx, in, p.device)
			for j := range out {
				out[j].Detector = p.det.Name
			}
			outs[i] = out
			return out
		}}
		if p.det.Light {
			lightIdx = append(lightIdx, i)
		} else {
			dailyIdx = append(dailyIdx, i)
		}
	}
	// The light work runs in its own pool before the daily work, each with the
	// full budget, so a slow daily detector cannot starve the light ones.
	var unfinished []Task
	took := map[string]time.Duration{}
	for _, idx := range [][]int{lightIdx, dailyIdx} {
		pool := make([]Task, len(idx))
		for j, i := range idx {
			pool[j] = tasks[i]
		}
		_, unf, tookPart := RunPool(context.Background(), limits.Workers, limits.Budget, pool)
		unfinished = append(unfinished, unf...)
		for name, d := range tookPart {
			took[name] += d
		}
	}
	lost := map[string]bool{}
	for _, t := range unfinished {
		lost[t.Detector+"\x00"+t.Device] = true
	}
	results := map[string][]Candidate{}
	for i, p := range work {
		if key := p.det.Name + "\x00" + p.device; !lost[key] {
			results[key] = outs[i]
		}
	}
	e.record(now, limits, devices, work, unfinished, results, took)
	e.probeOne(now, in, limits)
}

// record stores the results of a round, the unfinished work, the overruns and
// the compute time, and sets the downgrade signal when a limit is hit. results
// holds the candidates of every finished run by detector and device key. A
// device that did not finish keeps its last result, and a device that no longer
// exists is dropped. A run that misses the budget counts as a failure of its
// detector and device. After engineStreak failures in a row the detector is
// paused, see blockedTask.
func (e *Engine) record(now time.Time, limits learnrec.Limits, devices map[string]DeviceInfo, work []pending, unfinished []Task, results map[string][]Candidate, took map[string]time.Duration) {
	byKey := map[string]pending{}
	for _, p := range work {
		byKey[p.det.Name+"\x00"+p.device] = p
	}
	late := map[string]bool{}
	// Work that never started goes first, the cancelled work behind it, so a
	// detector that ran out the budget does not block the others.
	var carry, cancelled []pending

	e.mu.Lock()
	defer e.mu.Unlock()
	tripped := false
	for _, t := range unfinished {
		key := t.Detector + "\x00" + t.Device
		p := byKey[key]
		if _, paused := e.blocked[key]; paused {
			// A failed daily retry stays paused and does not count again.
			continue
		}
		late[t.Detector] = true
		if t.Ran >= 9*limits.Budget/10 {
			e.fails[key]++
		}
		if e.fails[key] >= engineStreak {
			e.blocked[key] = blockedTask{p: p, limits: limits, need: e.probes[key].need, since: now}
			tripped = true
			continue
		}
		if t.Ran == 0 {
			carry = append(carry, p)
		} else {
			cancelled = append(cancelled, p)
		}
	}
	e.queue = append(carry, cancelled...)
	for range late {
		e.overruns = append(e.overruns, now)
	}
	for _, p := range work {
		key := p.det.Name + "\x00" + p.device
		cands, finished := results[key]
		if !finished {
			continue
		}
		delete(e.fails, key)
		delete(e.blocked, key)
		e.storeLocked(p.det.Name, p.device, cands)
	}
	for _, devs := range e.last {
		for dev := range devs {
			if _, ok := devices[dev]; !ok && dev != "" {
				delete(devs, dev)
			}
		}
	}
	e.spend = append(e.spend, spend{at: now, took: took})
	e.pruneLocked(now)

	if e.shareLocked(now) > shareLimit(limits) {
		tripped = true
	}
	if tripped {
		// The overruns and the spend stay. The share counts from here on, so the
		// same compute time does not trip a second time.
		e.downgrade = true
		e.tripAt = now
	}
}

// Candidates returns the findings of the last run of every detector, in the
// order of the detector names. Learned values are left out, see Values.
func (e *Engine) Candidates() []Candidate {
	var out []Candidate
	for _, c := range e.lastInOrder() {
		if c.Value == nil {
			out = append(out, c)
		}
	}
	return out
}

// Values returns the learned values of the last run of every detector, in the
// order of the detector names.
func (e *Engine) Values() []Value {
	var out []Value
	for _, c := range e.lastInOrder() {
		if c.Value != nil {
			out = append(out, *c.Value)
		}
	}
	return out
}

// lastInOrder returns the candidates of the last run of every detector, in the
// order of the detector names.
func (e *Engine) lastInOrder() []Candidate {
	e.mu.Lock()
	defer e.mu.Unlock()
	names := make([]string, 0, len(e.last))
	for name := range e.last {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []Candidate
	for _, name := range names {
		devs := make([]string, 0, len(e.last[name]))
		for dev := range e.last[name] {
			devs = append(devs, dev)
		}
		sort.Strings(devs)
		for _, dev := range devs {
			out = append(out, e.last[name][dev]...)
		}
	}
	return out
}

// Stats is the compute load of the engine over the last 24 hours.
type Stats struct {
	// Rounds is the number of rounds that ran in the window.
	Rounds int
	// Overruns is the number of detector runs that missed the budget.
	Overruns int
	// Share is the compute share of one core over the window.
	Share float64
	// Took is the compute time per detector over the window.
	Took map[string]time.Duration
	// Groups is the group of each registered detector, by its name.
	Groups map[string]string
}

// Stats reports the load of the last 24 hours, see Stats.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := Stats{Took: map[string]time.Duration{}, Groups: map[string]string{}}
	for _, d := range e.detectors {
		st.Groups[d.Name] = d.Group
	}
	cutoff := e.now.Add(-engineWindow)
	for _, o := range e.overruns {
		if !o.Before(cutoff) {
			st.Overruns++
		}
	}
	var total time.Duration
	for _, s := range e.spend {
		if s.at.Before(cutoff) {
			continue
		}
		st.Rounds++
		for name, d := range s.took {
			st.Took[name] += d
			total += d
		}
	}
	st.Share = total.Seconds() / engineWindow.Seconds()
	return st
}

// Load reports the overruns in the last 24 hours, the compute share of one
// core over the same window and the compute time per detector. See Stats.
func (e *Engine) Load() (overruns int, share float64, took map[string]time.Duration) {
	st := e.Stats()
	return st.Overruns, st.Share, st.Took
}

// DailyRound reports the start of the last daily round and whether its results
// are complete: a round ran and no work of a daily detector is left over. The
// season drift waits for a complete round.
func (e *Engine) DailyRound() (at time.Time, complete bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	at = e.lastDaily
	if at.IsZero() {
		return at, false
	}
	for _, p := range e.queue {
		if !p.det.Light {
			return at, false
		}
	}
	return at, true
}

// RequestDaily makes the next due tick run a daily round, even when one already
// ran today. The catch-up rule does it, so the round needs no slot.
func (e *Engine) RequestDaily() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastDaily = time.Time{}
}

// Downgrade reports whether the load asked for a lower level since the last
// call. The signal is read once: the caller lowers the level. The overruns and
// the spend stay, the share counts from the trip on.
func (e *Engine) Downgrade() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.downgrade
	e.downgrade = false
	return v
}

// input builds what one round reads. A missing or broken day store or rule
// document is logged and replaced by an empty one, so the round still runs.
func (e *Engine) input(now time.Time, limits learnrec.Limits, devices map[string]DeviceInfo) *Input {
	in := &Input{Now: now, Loc: e.loc, Devices: devices, Reactions: e.reactions, Limits: limits, Season: e.seasonStore()}
	if st := e.seasonStore(); st != nil {
		in.PriorEmptyShare = st.PriorEmptyShare
	}
	if e.days != nil {
		days, err := e.days.Days(now.AddDate(0, 0, -engineHistoryDays), now)
		if err != nil {
			log.Printf("autolearn: day profiles incomplete: %v", err)
		}
		in.Days = days
	}
	if e.readDoc != nil {
		raw, err := e.readDoc()
		if err != nil {
			log.Printf("autolearn: rule document unreadable: %v", err)
		} else if doc, err := ParseDoc(raw); err != nil {
			log.Printf("autolearn: rule document invalid: %v", err)
		} else {
			in.Doc = doc
		}
	}
	in.Base = BuildBaseAt(in.Days, e.loc, now)
	e.mu.Lock()
	e.recentC = in.Base.RecentOutdoorC
	outdoor := e.outdoor
	in.PV = e.pv
	learned := e.learned
	minutes := e.minutes
	steps := e.steps
	shown := e.shown
	e.mu.Unlock()
	if minutes != nil {
		in.Minutes = minutes()
	}
	if steps != nil {
		in.Steps = steps
	}
	if shown != nil {
		in.ShownIDs = shown()
	}
	if learned != nil {
		in.Learned = learned()
	}
	if outdoor != nil {
		in.Outdoor = outdoor()
	}
	return in
}

// ReplayInput builds the input of a round at now for the checks that replay a
// rule. It reads the same days, learned values and minutes as a round does.
func (e *Engine) ReplayInput(now time.Time) *Input {
	return e.input(now, e.limits(), e.devices())
}

// SetPV gives the engine the roof model and the sky raster. A round reads them
// through Input.PV. The function is called by the detectors that need the
// model, so it should return a copy of the raster. Without it no model exists.
func (e *Engine) SetPV(f func() (PVModel, *Raster, bool)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pv = f
}

// SetLearned gives the engine the learned values by key. A round reads them
// into Input.Learned. Without it the round has no learned values.
func (e *Engine) SetLearned(f func() map[string]LearnedEntry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.learned = f
}

// SetShown gives the engine the IDs the band shows now. A round reads them into
// Input.ShownIDs, so a switch time keeps its ID. Without it no ID is kept.
func (e *Engine) SetShown(f func() map[string]bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shown = f
}

// SetMinutes gives the engine the minute record. A round reads it into
// Input.Minutes. Without it the replay works from the quarter hours.
func (e *Engine) SetMinutes(f func() learnrec.Reader) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.minutes = f
}

// Preparer wraps the heavy run of a daily round. Prepare runs before the round,
// Release after it, also when the round ends early.
type Preparer interface {
	Prepare(now time.Time)
	Release()
}

// SetPreparer gives the engine the preparer of the daily round.
func (e *Engine) SetPreparer(p Preparer) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prep = p
}

// SetSteps gives the engine the regulator steps. A round passes the reader
// into Input.Steps. Without it the detectors that need the steps find nothing.
func (e *Engine) SetSteps(f func(scenario string, from, to time.Time) []Step) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.steps = f
}

// SetOutdoor gives the engine the outdoor temperature entity. It is read on
// every round into Input.Outdoor. Without it the round has no entity.
func (e *Engine) SetOutdoor(f func() OutdoorSource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.outdoor = f
}

// HeatingKnee returns the heating knee of a device as the season store holds
// it from the last round, false when there is none.
func (e *Engine) HeatingKnee(device string) (float64, bool) {
	s := e.seasonStore()
	if s == nil {
		return 0, false
	}
	return s.HeatingKnee(device)
}

// RecentOutdoorC returns the mean outdoor temperature of the last three days
// as the last round read it, nil when unknown. The suggestions use it to rest
// the findings of a heating season.
func (e *Engine) RecentOutdoorC() *float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.recentC
}

// SetSeason gives the engine the weekly figures. A round reads them through
// Input.Season. Set it before the first round.
func (e *Engine) SetSeason(s *SeasonStore) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.season = s
}

func (e *Engine) seasonStore() *SeasonStore {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.season
}

// pruneLocked drops the records older than the window.
func (e *Engine) pruneLocked(now time.Time) {
	cutoff := now.Add(-engineWindow)
	kept := e.spend[:0]
	for _, s := range e.spend {
		if !s.at.Before(cutoff) {
			kept = append(kept, s)
		}
	}
	e.spend = kept
	keptOver := e.overruns[:0]
	for _, o := range e.overruns {
		if !o.Before(cutoff) {
			keptOver = append(keptOver, o)
		}
	}
	e.overruns = keptOver
}

// shareLocked is the compute share of one core over the window, counted from
// the last alarm when that is later.
func (e *Engine) shareLocked(now time.Time) float64 {
	cutoff := now.Add(-engineWindow)
	if e.tripAt.After(cutoff) {
		cutoff = e.tripAt
	}
	var total time.Duration
	for _, s := range e.spend {
		if !s.at.After(cutoff) {
			continue
		}
		for _, d := range s.took {
			total += d
		}
	}
	return total.Seconds() / engineWindow.Seconds()
}

// shareLimit is the compute share that asks for a downgrade, by level (Spec 5.7).
func shareLimit(limits learnrec.Limits) float64 {
	return learnrec.TargetShare(limits.Level)
}

// anyEnabled reports whether a detector of the given kind (light or daily) is
// in an enabled group.
func anyEnabled(detectors []Detector, groups map[string]bool, light bool) bool {
	for _, d := range detectors {
		if d.Light == light && groups[d.Group] {
			return true
		}
	}
	return false
}

func sortedDeviceIDs(devices map[string]DeviceInfo) []string {
	ids := make([]string, 0, len(devices))
	for id := range devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Reset verwirft die letzte Runde, die Warteschlange und die Serien. Die Stufe
// bleibt, wie der Nutzer sie gewaehlt hat.
func (e *Engine) Reset() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.last = map[string]map[string][]Candidate{}
	e.queue = nil
	e.fails = map[string]int{}
	e.blocked = map[string]blockedTask{}
	e.probes = map[string]probeResult{}
	return nil
}
