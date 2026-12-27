// Command fakeha runs the fake Home Assistant from internal/hasource/hafake as
// a standalone program for the demo and the smoke tests. It serves the
// websocket API on /core/websocket and a small control API on /control:
//
//	POST /control/restart?seconds=N   close all connections, answer 502 for N seconds
//	POST /control/add-later           add the fixture's "later" devices
//	POST /control/state               set a state, body {"entity_id","state","attributes"}
//	GET  /control/calls               list the recorded service calls
//	GET  /control/events              list the events fired with fire_event
//
// With --tick, every sensor with device_class power moves by up to 5 percent
// per tick, so the demo shows changing values.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"math/rand"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8123", "address to listen on")
	fixturePath := flag.String("fixture", "", "fixture JSON file (required)")
	tick := flag.Duration("tick", 0, "change power sensors by up to 5 percent every tick (0 disables)")
	historyDays := flag.Int("history-days", 0, "record this many days of power states, statistics and energy counters (0 disables)")
	flag.Parse()
	if *fixturePath == "" {
		log.Fatal("fakeha: --fixture is required")
	}

	fixture, err := hafake.LoadFixture(*fixturePath)
	if err != nil {
		log.Fatal(err)
	}
	srv := hafake.New(fixture)
	if *historyDays > 0 {
		h := buildHistory(fixture, *historyDays, time.Now())
		h.apply(srv)
		log.Printf("fakeha: recorded %d days of history for %d entities", *historyDays, len(h.states))
	}
	if *tick > 0 {
		go runTicks(srv, fixture, *tick)
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("fakeha: listen %s: %v", *listen, err)
	}
	log.Printf("fakeha listening on %s", ln.Addr())
	log.Fatal(http.Serve(ln, newHandler(srv)))
}

// fakeHistory is the recorded past of the fake Home Assistant: the states of
// every power sensor per minute, statistics per 5 minutes and per hour, and
// the energy preferences that name the counters.
type fakeHistory struct {
	states map[string][]hafake.Sample
	stats  map[string]map[string][]hafake.StatRow // entity -> period -> rows
	prefs  json.RawMessage
}

// counterPowers maps the energy counters of the fixture to the power sensor
// they integrate. sign 0 takes the whole power, 1 only import (positive),
// -1 only export (negative). Counters not listed here are matched by name.
var counterPowers = map[string]struct {
	power string
	sign  int
}{
	"sensor.wechselrichter_energie_gesamt": {"sensor.wechselrichter_leistung", 0},
	"sensor.speicher_energie_geladen":      {"sensor.speicher_lade_und_entladeleistung", 1},
	"sensor.speicher_energie_entladen":     {"sensor.speicher_lade_und_entladeleistung", -1},
	"sensor.stromzaehler_bezug":            {"sensor.stromzaehler_leistung", 1},
	"sensor.stromzaehler_einspeisung":      {"sensor.stromzaehler_leistung", -1},
}

// counterPower finds the power sensor behind an energy counter. Besides the
// table, "_energie" becomes "_leistung" and "_energie_geschaetzt" becomes
// "_leistung_geschaetzt". Both must exist in powers.
func counterPower(id string, powers map[string]bool) (string, int, bool) {
	if c, ok := counterPowers[id]; ok && powers[c.power] {
		return c.power, c.sign, true
	}
	for _, rule := range [][2]string{{"_energie_geschaetzt", "_leistung_geschaetzt"}, {"_energie", "_leistung"}} {
		if !strings.HasSuffix(id, rule[0]) {
			continue
		}
		cand := strings.TrimSuffix(id, rule[0]) + rule[1]
		if powers[cand] {
			return cand, 0, true
		}
	}
	return "", 0, false
}

// hashID gives every entity a stable number, so the daily curves differ.
func hashID(id string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return h.Sum32()
}

// powerAt returns the power of a sensor in W at t (UTC), rounded to 0.1 W as
// the state text carries it. The curve is a pure function of the entity, its
// base value from the fixture and the clock, so two runs agree.
func powerAt(id string, base float64, t time.Time) float64 {
	h := float64(t.Hour()) + float64(t.Minute())/60
	seed := hashID(id)
	noise := 1 + 0.03*math.Sin(float64(t.Unix()/60)*0.7+float64(seed%100))
	var v float64
	switch {
	case strings.Contains(id, "wechselrichter_leistung"), strings.Contains(id, "solar_production_forecast"):
		if h < 6 || h > 20 {
			return 0
		}
		v = math.Abs(base) * math.Pow(math.Sin(math.Pi*(h-6)/14), 1.5) * noise
	case id == "sensor.speicher_lade_und_entladeleistung":
		v = math.Abs(base) * math.Sin(2*math.Pi*(h-9)/24) * noise
	case id == "sensor.stromzaehler_leistung":
		v = math.Max(math.Abs(base), 300) * math.Sin(2*math.Pi*(h-18)/24) * noise
	default:
		phase := float64(seed % 24)
		v = math.Abs(base) * (0.6 + 0.4*math.Cos(2*math.Pi*(h-phase)/24)) * noise
	}
	return math.Round(v*10) / 10
}

// buildHistory records the window that ends at the current minute and reaches
// back the given number of days from the last full hour. Power sensors get one state per
// minute, statistics per 5 minutes and per hour. Counters get the hourly change
// in Wh, computed from the same minute values as the power sensor, so both
// agree. Pure in its arguments: the same fixture, days and now give the same
// result.
func buildHistory(f hafake.Fixture, days int, now time.Time) fakeHistory {
	bases := map[string]float64{}
	states := map[string]bool{}
	for _, st := range f.States {
		if st.Attributes["device_class"] != "power" {
			continue
		}
		v, err := strconv.ParseFloat(st.State, 64)
		if err != nil {
			continue
		}
		bases[st.EntityID] = v
		states[st.EntityID] = true
	}
	ids := make([]string, 0, len(bases))
	for id := range bases {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	end := now.UTC().Truncate(time.Hour)
	start := end.Add(-time.Duration(days) * 24 * time.Hour)
	// Up to now, so the demo has no gap before its own recording. Hour rows
	// only cover complete hours.
	minutes := int(now.UTC().Sub(start) / time.Minute)

	h := fakeHistory{
		states: map[string][]hafake.Sample{},
		stats:  map[string]map[string][]hafake.StatRow{},
	}
	values := map[string][]float64{}
	for _, id := range ids {
		vals := make([]float64, minutes)
		samples := make([]hafake.Sample, minutes)
		for k := range vals {
			at := start.Add(time.Duration(k) * time.Minute)
			vals[k] = powerAt(id, bases[id], at)
			samples[k] = hafake.Sample{At: at, State: strconv.FormatFloat(vals[k], 'f', 1, 64)}
		}
		values[id] = vals
		h.states[id] = samples
		h.stats[id] = map[string][]hafake.StatRow{
			"5minute": powerRows(vals, start, 5),
			"hour":    powerRows(vals, start, 60),
		}
	}

	counters := map[string]bool{}
	for _, st := range f.States {
		if st.Attributes["device_class"] != "energy" || st.Attributes["unit_of_measurement"] != "kWh" {
			continue
		}
		power, sign, ok := counterPower(st.EntityID, states)
		if !ok {
			continue
		}
		counters[st.EntityID] = true
		h.stats[st.EntityID] = map[string][]hafake.StatRow{
			"hour": counterRows(values[power], start, sign),
		}
	}
	h.prefs = energyPrefs(counters)
	return h
}

// powerRows aggregates the minute values into periods of the given length in
// minutes, with mean, min and max in W.
func powerRows(vals []float64, start time.Time, width int) []hafake.StatRow {
	var rows []hafake.StatRow
	for i := 0; i+width <= len(vals); i += width {
		block := vals[i : i+width]
		lo, hi, sum := block[0], block[0], 0.0
		for _, v := range block {
			sum += v
			lo = math.Min(lo, v)
			hi = math.Max(hi, v)
		}
		mean := math.Round(sum/float64(width)*10) / 10
		rows = append(rows, hafake.StatRow{
			Start: start.Add(time.Duration(i) * time.Minute),
			Mean:  &mean,
			Min:   &lo,
			Max:   &hi,
		})
	}
	return rows
}

// counterRows gives the hourly change in Wh: each minute value in W adds
// W/60 Wh. sign selects the part of the power that counts.
func counterRows(vals []float64, start time.Time, sign int) []hafake.StatRow {
	var rows []hafake.StatRow
	for i := 0; i+60 <= len(vals); i += 60 {
		sum := 0.0
		for _, v := range vals[i : i+60] {
			switch {
			case sign == 0:
				sum += v
			case sign > 0 && v > 0:
				sum += v
			case sign < 0 && v < 0:
				sum -= v
			}
		}
		change := math.Round(sum/60*10) / 10
		rows = append(rows, hafake.StatRow{
			Start:  start.Add(time.Duration(i) * time.Minute),
			Change: &change,
		})
	}
	return rows
}

// energyPrefs answers energy/get_prefs with the counters that exist: solar,
// grid import and export, and the battery. Nil when there are none.
func energyPrefs(counters map[string]bool) json.RawMessage {
	var sources []map[string]any
	if counters["sensor.wechselrichter_energie_gesamt"] {
		sources = append(sources, map[string]any{"type": "solar", "stat_energy_from": "sensor.wechselrichter_energie_gesamt"})
	}
	if counters["sensor.stromzaehler_bezug"] && counters["sensor.stromzaehler_einspeisung"] {
		sources = append(sources, map[string]any{
			"type":      "grid",
			"flow_from": []map[string]any{{"stat_energy_from": "sensor.stromzaehler_bezug"}},
			"flow_to":   []map[string]any{{"stat_energy_to": "sensor.stromzaehler_einspeisung"}},
		})
	}
	if counters["sensor.speicher_energie_geladen"] && counters["sensor.speicher_energie_entladen"] {
		sources = append(sources, map[string]any{
			"type":             "battery",
			"stat_energy_from": "sensor.speicher_energie_entladen",
			"stat_energy_to":   "sensor.speicher_energie_geladen",
		})
	}
	if len(sources) == 0 {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"energy_sources": sources})
	return raw
}

// apply hands the recorded history to the fake server.
func (h fakeHistory) apply(srv *hafake.Server) {
	for id, samples := range h.states {
		srv.SetHistory(id, samples)
	}
	for id, periods := range h.stats {
		for period, rows := range periods {
			srv.SetStatistics(id, period, rows)
		}
	}
	if h.prefs != nil {
		srv.SetEnergyPrefs(h.prefs)
	}
}

// newHandler routes the websocket endpoint and the control endpoints.
func newHandler(srv *hafake.Server) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/core/websocket", srv)
	mux.HandleFunc("/control/restart", func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		seconds, err := strconv.Atoi(r.URL.Query().Get("seconds"))
		if err != nil || seconds <= 0 {
			http.Error(w, "seconds must be a positive integer", http.StatusBadRequest)
			return
		}
		srv.Restart(time.Duration(seconds) * time.Second)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/control/add-later", func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		srv.AddLater()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/control/state", func(w http.ResponseWriter, r *http.Request) {
		if !requirePOST(w, r) {
			return
		}
		var body struct {
			EntityID   string         `json:"entity_id"`
			State      string         `json:"state"`
			Attributes map[string]any `json:"attributes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.EntityID == "" {
			http.Error(w, "body must be {\"entity_id\",\"state\",\"attributes\"}", http.StatusBadRequest)
			return
		}
		srv.SetState(body.EntityID, body.State, body.Attributes)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/control/calls", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		type call struct {
			Domain   string         `json:"domain"`
			Service  string         `json:"service"`
			EntityID string         `json:"entity_id"`
			Data     map[string]any `json:"data"`
		}
		calls := []call{}
		for _, c := range srv.Calls() {
			calls = append(calls, call{Domain: c.Domain, Service: c.Service, EntityID: c.EntityID, Data: c.Data})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(calls)
	})
	mux.HandleFunc("/control/events", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		type event struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		events := []event{}
		for _, e := range srv.Events() {
			events = append(events, event{Type: e.Type, Data: e.Data})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(events)
	})
	return mux
}

func requirePOST(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

// runTicks sets the numeric power sensors of the fixture to their starting
// value plus or minus up to 5 percent on every tick, so the values do not
// drift away over a long demo.
func runTicks(srv *hafake.Server, fixture hafake.Fixture, every time.Duration) {
	type sensor struct {
		id    string
		base  float64
		attrs map[string]any
	}
	var sensors []sensor
	for _, st := range fixture.States {
		if st.Attributes["device_class"] != "power" {
			continue
		}
		v, err := strconv.ParseFloat(st.State, 64)
		if err != nil {
			continue
		}
		sensors = append(sensors, sensor{id: st.EntityID, base: v, attrs: st.Attributes})
	}
	rnd := rand.New(rand.NewSource(time.Now().UnixNano()))
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for range ticker.C {
		for i := range sensors {
			s := &sensors[i]
			value := s.base * (1 + (rnd.Float64()*0.1 - 0.05))
			srv.SetState(s.id, fmt.Sprintf("%.1f", value), s.attrs)
		}
	}
}
