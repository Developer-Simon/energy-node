// Command fakeha runs the fake Home Assistant from internal/hasource/hafake as
// a standalone program for the demo and the smoke tests. It serves the
// websocket API on /core/websocket and a small control API on /control:
//
//	POST /control/restart?seconds=N   close all connections, answer 502 for N seconds
//	POST /control/add-later           add the fixture's "later" devices
//	POST /control/state               set a state, body {"entity_id","state","attributes"}
//	GET  /control/calls               list the recorded service calls
//
// With --tick, every sensor with device_class power moves by up to 5 percent
// per tick, so the demo shows changing values.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8123", "address to listen on")
	fixturePath := flag.String("fixture", "", "fixture JSON file (required)")
	tick := flag.Duration("tick", 0, "change power sensors by up to 5 percent every tick (0 disables)")
	flag.Parse()
	if *fixturePath == "" {
		log.Fatal("fakeha: --fixture is required")
	}

	fixture, err := hafake.LoadFixture(*fixturePath)
	if err != nil {
		log.Fatal(err)
	}
	srv := hafake.New(fixture)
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
