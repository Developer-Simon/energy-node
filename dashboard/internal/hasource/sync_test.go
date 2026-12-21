package hasource

import (
	"encoding/json"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

func TestWantedOnlyTaken(t *testing.T) {
	snap := fixtureSnapshot()
	if ready, waiting := Wanted(snap, newSelection(t, nil)); len(ready) != 0 || len(waiting) != 0 {
		t.Fatalf("without a selection ready=%d waiting=%d, want 0", len(ready), len(waiting))
	}
	sel := newSelection(t, map[string]haselect.Decision{
		"zaehler": {State: haselect.StateTaken, Off: []string{"zaehler_energy"}},
	})
	ready, waiting := Wanted(snap, sel)
	if len(ready) != 1 || len(waiting) != 0 {
		t.Fatalf("ready=%d waiting=%v, want only the power entity", len(ready), waiting)
	}
	if ready[0].Entity.UniqueID != "ha/zaehler_power" || ready[0].Entity.StateTopic != "ha/sensor.zaehler_leistung" {
		t.Fatalf("ready entry = %#v", ready[0].Entity)
	}
}

func TestWantedKeepsEntityWithoutState(t *testing.T) {
	snap := fixtureSnapshot()
	delete(snap.States, "sensor.zaehler_leistung")
	sel := newSelection(t, map[string]haselect.Decision{
		"zaehler": {State: haselect.StateTaken},
	})
	ready, waiting := Wanted(snap, sel)
	for _, d := range ready {
		if d.Entity.UniqueID == "ha/zaehler_power" {
			t.Fatalf("entity without state must not be ready")
		}
	}
	if !waiting["zaehler_power"] {
		t.Fatalf("waiting = %v, want zaehler_power", waiting)
	}
	if len(ready) != 1 || ready[0].Entity.UniqueID != "ha/zaehler_energy" {
		t.Fatalf("ready = %#v, want only the energy entity", ready)
	}
}

func TestWantedSkipsOwnAndDisabled(t *testing.T) {
	snap := fixtureSnapshot()
	sel := newSelection(t, map[string]haselect.Decision{
		"zaehler": {State: haselect.StateTaken},
		"own":     {State: haselect.StateTaken},
	})
	ready, waiting := Wanted(snap, sel)
	for _, d := range ready {
		if d.Entity.UniqueID == "ha/own_power" || d.Entity.UniqueID == "ha/zaehler_disabled" {
			t.Fatalf("%s must be skipped", d.Entity.UniqueID)
		}
	}
	if waiting["own_power"] || waiting["zaehler_disabled"] {
		t.Fatalf("waiting = %v, want no own or disabled entity", waiting)
	}
}

func TestMergeAddChangeRemove(t *testing.T) {
	states := map[string]State{
		"c": {EntityID: "c", State: "1", Attributes: map[string]any{
			"unit_of_measurement": "W", "friendly_name": "C", "device_class": "power"}},
		"r": {EntityID: "r", State: "2"},
	}
	event := json.RawMessage(`{
		"a": {"a": {"s": "5", "a": {"friendly_name": "A"}}},
		"c": {"c": {
			"+": {"s": "7", "a": {"friendly_name": "Cneu"}},
			"-": {"a": ["unit_of_measurement"]}
		}},
		"r": ["r"]
	}`)
	changed, removed, err := Merge(states, event)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !equalStrings(changed, []string{"a", "c"}) || !equalStrings(removed, []string{"r"}) {
		t.Fatalf("changed=%v removed=%v, want [a c] and [r]", changed, removed)
	}
	if states["a"].State != "5" || states["a"].Attributes["friendly_name"] != "A" {
		t.Fatalf("added state = %#v", states["a"])
	}
	c := states["c"]
	if c.State != "7" || c.Attributes["friendly_name"] != "Cneu" || c.Attributes["device_class"] != "power" {
		t.Fatalf("changed state = %#v", c)
	}
	if _, ok := c.Attributes["unit_of_measurement"]; ok {
		t.Fatalf("unit_of_measurement must be removed: %#v", c.Attributes)
	}
	if _, ok := states["r"]; ok {
		t.Fatalf("removed state still present")
	}
}

func TestMergeIgnoresChangeForUnknownEntity(t *testing.T) {
	states := map[string]State{}
	event := json.RawMessage(`{"c": {"ghost": {"+": {"s": "9"}}}}`)
	changed, removed, err := Merge(states, event)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(changed) != 0 || len(removed) != 0 {
		t.Fatalf("changed=%v removed=%v, want none", changed, removed)
	}
	if _, ok := states["ghost"]; ok {
		t.Fatalf("change for unknown entity created a state: %#v", states["ghost"])
	}
}

func TestMergeNilMapIsError(t *testing.T) {
	changed, removed, err := Merge(nil, json.RawMessage(`{"a": {"x": {"s": "1"}}}`))
	if err == nil {
		t.Fatalf("Merge on nil map: no error, changed=%v removed=%v", changed, removed)
	}
}

type mergeCase struct {
	Name   string            `json:"name"`
	States map[string]string `json:"states"`
	Event  json.RawMessage   `json:"event"`
	Want   struct {
		States  map[string]*string `json:"states"` // null means the entity must be gone
		Changed []string           `json:"changed"`
		Removed []string           `json:"removed"`
	} `json:"want"`
}

func TestMergeCases(t *testing.T) {
	for _, c := range loadCases[mergeCase](t, "merge.json") {
		t.Run(c.Name, func(t *testing.T) {
			states := map[string]State{}
			for id, text := range c.States {
				states[id] = State{EntityID: id, State: text}
			}
			changed, removed, err := Merge(states, c.Event)
			if err != nil {
				t.Fatalf("Merge: %v", err)
			}
			for id, want := range c.Want.States {
				st, ok := states[id]
				if want == nil {
					if ok {
						t.Errorf("%s still present with state %q", id, st.State)
					}
					continue
				}
				if !ok || st.State != *want {
					t.Errorf("%s = %q (present %v), want %q", id, st.State, ok, *want)
				}
			}
			if !equalStrings(changed, c.Want.Changed) {
				t.Errorf("changed = %v, want %v", changed, c.Want.Changed)
			}
			if !equalStrings(removed, c.Want.Removed) {
				t.Errorf("removed = %v, want %v", removed, c.Want.Removed)
			}
		})
	}
}
