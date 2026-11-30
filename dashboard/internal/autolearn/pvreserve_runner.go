package autolearn

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/learnrec"
	"github.com/Developer-Simon/energy-node-dashboard/internal/sun"
)

const (
	// liftMinJumpW is the smallest rise of a device's power in W that counts as
	// a load switched on. Spec 15.10, decided by Claude.
	liftMinJumpW = 100.0
	// liftPVShare is the share of the jump the PV must have risen by. Spec 15.10,
	// decided by Claude.
	liftPVShare = 0.8
	// liftImportShare is the share of the jump the grid import may rise by at
	// most. Spec 15.10, decided by Claude.
	liftImportShare = 0.2
)

// PVReserveRunner turns each minute into the PV reserve and the weather factor
// k. It runs after the PVTracker on the minute hub, so the tracker has already
// observed the same minute. It owns the Weather and saves it to pvweather.json.
// ObserveMinute does no file access. Current is read by the detector.
type PVReserveRunner struct {
	mu       sync.Mutex
	tracker  *PVTracker
	models   *PVModelStore
	location func() (lat, lon float64, ok bool)
	weather  *Weather
	path     string
	saved    []byte
	have     bool
	w        float64
	est      bool
	// Values of the previous minute for the lift check.
	prevHave   bool
	prevMinute time.Time
	prevPV     float64
	prevImport float64
	prevDev    map[string]learnrec.DeviceMinute
}

// NewPVReserveRunner creates the runner. location reports the site coordinates,
// ok false means no reserve. path is the file Save writes to, empty means no
// file.
func NewPVReserveRunner(tracker *PVTracker, models *PVModelStore, location func() (lat, lon float64, ok bool), weather *Weather, path string) *PVReserveRunner {
	return &PVReserveRunner{tracker: tracker, models: models, location: location, weather: weather, path: path}
}

// LoadPVWeather reads the weather state from path. A missing or unreadable file
// starts empty and is logged when it is not missing.
func LoadPVWeather(path string, logf func(string, ...any)) *Weather {
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) && logf != nil {
			logf("autolearn: %s unreadable, starting empty: %v", path, err)
		}
		return LoadWeather(WeatherState{})
	}
	var st WeatherState
	if err := json.Unmarshal(data, &st); err != nil {
		if logf != nil {
			logf("autolearn: %s invalid, starting empty: %v", path, err)
		}
		return LoadWeather(WeatherState{})
	}
	return LoadWeather(st)
}

// ObserveMinute computes the best PV power of the minute from the model and the
// live raster, feeds the weather factor and writes k into the frame balance
// under "k" for the day store. Without model, location or PV power it computes
// nothing and Current reports not ok.
func (r *PVReserveRunner) ObserveMinute(f learnrec.Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.have = false
	pv := f.Balance["pv"]
	imp := f.Balance["grid_import"]
	defer r.remember(f, pv, imp)
	model, ok := r.models.Model()
	if !ok || r.location == nil || pv <= 0 {
		return
	}
	lat, lon, ok := r.location()
	if !ok {
		return
	}
	az, el := sun.Position(f.Minute, lat, lon)
	best := r.tracker.BestAt(model, az, el)
	r.weather.Observe(f.Minute, pv, best, r.tracker.LastUnthrottled())
	if r.prevHave && f.Minute.Sub(r.prevMinute) == time.Minute {
		if jump, ok := liftFrameJump(r.prevDev, f.Devices); ok {
			dPV := pv - r.prevPV
			dImp := imp - r.prevImport
			if dPV >= liftPVShare*jump && dImp < liftImportShare*jump {
				r.weather.LiftForLoad(f.Minute, r.prevPV, dPV, best)
			}
		}
	}
	k, kLow, fresh := r.weather.K(f.Minute)
	r.w, r.est = Reserve(best, pv, kLow, fresh)
	if !model.Safe {
		r.est = true
	}
	r.have = true
	if f.Balance != nil {
		f.Balance["k"] = k
	}
}

// remember keeps the values of the minute for the lift check of the next minute.
// It runs at the end of every ObserveMinute call, also when that returns early,
// and the caller holds r.mu. The device maps are copied.
func (r *PVReserveRunner) remember(f learnrec.Frame, pv, imp float64) {
	r.prevHave = pv > 0
	r.prevMinute = f.Minute
	r.prevPV = pv
	r.prevImport = imp
	r.prevDev = make(map[string]learnrec.DeviceMinute, len(f.Devices))
	for _, d := range f.Devices {
		r.prevDev[d.ID] = learnrec.DeviceMinute{ID: d.ID, Power: maps.Clone(d.Power), Switch: maps.Clone(d.Switch)}
	}
}

// liftFrameJump returns the largest liftJump over the devices of the minute.
// A device without a value in prev does not count.
func liftFrameJump(prev map[string]learnrec.DeviceMinute, cur []learnrec.DeviceMinute) (jump float64, ok bool) {
	for _, d := range cur {
		p, found := prev[d.ID]
		if !found {
			continue
		}
		if j, lifted := liftJump(p, d); lifted && (!ok || j > jump) {
			jump, ok = j, true
		}
	}
	return jump, ok
}

// liftJump reports the rise of a device's summed power from prev to cur when one
// of its switches went from off to on and the rise is at least liftMinJumpW.
// A switch missing in prev is not a known off state, so it does not count as
// an edge.
func liftJump(prev, cur learnrec.DeviceMinute) (jump float64, ok bool) {
	edge := false
	for key, on := range cur.Switch {
		if was, known := prev.Switch[key]; on && known && !was {
			edge = true
			break
		}
	}
	if !edge {
		return 0, false
	}
	rise := sumPowerW(cur.Power) - sumPowerW(prev.Power)
	if rise < liftMinJumpW {
		return 0, false
	}
	return rise, true
}

// sumPowerW adds the power values of one device in W.
func sumPowerW(power map[string]float64) float64 {
	var sum float64
	for _, w := range power {
		sum += w
	}
	return sum
}

// Current returns the reserve of the last minute, whether it is an estimate, and
// whether there is one. ok is false without model, location or before the first
// minute.
func (r *PVReserveRunner) Current() (w float64, est bool, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.w, r.est, r.have
}

// DayCount returns the number of days the PV raster has samples for. It works
// on a snapshot, so it is safe while the minute hub runs.
func (r *PVReserveRunner) DayCount() int {
	return r.tracker.Snapshot().DayCount()
}

// Save writes the weather state atomically, but only when it changed since the
// last save.
func (r *PVReserveRunner) Save() error {
	r.mu.Lock()
	data, err := json.Marshal(r.weather.State())
	same := bytes.Equal(data, r.saved)
	path := r.path
	r.mu.Unlock()
	if err != nil {
		return fmt.Errorf("autolearn: pv weather could not be encoded: %w", err)
	}
	if same || path == "" {
		return nil
	}
	if err := writePVWeatherFile(path, data); err != nil {
		return err
	}
	r.mu.Lock()
	r.saved = data
	r.mu.Unlock()
	return nil
}

// writePVWeatherFile writes data to a temporary file in the directory of path,
// then renames it over path.
func writePVWeatherFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pvweather-*.tmp")
	if err != nil {
		return fmt.Errorf("autolearn: save pv weather: %w", err)
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmpName, path)
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("autolearn: save pv weather: %w", err)
	}
	return nil
}

// PVReserveDetector publishes the PV reserve as the learned value
// site/pv_reserve_w in W, rounded to 50 W. current is the runner's Current. The
// detector returns one learned value and no finding.
func PVReserveDetector(current func() (float64, bool, bool)) Detector {
	return pvReserveDetector(current, nil)
}

// PVReserveDetectorWithDays is PVReserveDetector with the gate on the days of
// the PV raster: days returns how many days have samples, and the candidate
// needs pvReserveMinDays of them.
func PVReserveDetectorWithDays(current func() (float64, bool, bool), days func() int) Detector {
	return pvReserveDetector(current, days)
}

// pvReserveDetector builds the detector. A nil days function gives one day and
// no gate.
func pvReserveDetector(current func() (float64, bool, bool), days func() int) Detector {
	return Detector{
		Name:      "learn_pv_reserve",
		Group:     "energy",
		Light:     true,
		PerDevice: false,
		Run: func(ctx context.Context, _ *Input, _ string) []Candidate {
			if ctx.Err() != nil {
				return nil
			}
			w, est, ok := current()
			if !ok {
				return nil
			}
			neff, minNEff := 1.0, 1.0
			if days != nil {
				neff, minNEff = float64(days()), pvReserveMinDays
			}
			return []Candidate{{
				Detector: "learn_pv_reserve",
				NEff:     neff,
				MinNEff:  minNEff,
				Value: &Value{Key: "site/pv_reserve_w", Kind: ValueNumber, Unit: "W", Group: "energy",
					Num: math.Round(w/pvReserveStepW) * pvReserveStepW, N: 1, Estimate: est},
			}}
		},
	}
}

// pvReserveStepW is the rounding step of the published PV reserve in W.
const pvReserveStepW = 50.0

// pvReserveMinDays is the number of days with PV samples the reserve needs.
const pvReserveMinDays = 14.0

// Reset setzt den Wetterfaktor und die Reserve zurueck und loescht pvweather.json.
// Ein erneutes Save schreibt den leeren Stand.
func (r *PVReserveRunner) Reset() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.weather = LoadWeather(WeatherState{})
	r.saved = nil
	r.have = false
	r.w = 0
	r.est = false
	r.prevHave = false
	r.prevDev = nil
	return removeIfExists(r.path)
}
