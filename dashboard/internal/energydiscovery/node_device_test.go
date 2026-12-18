package energydiscovery

import "testing"

func TestIsNodeDevice(t *testing.T) {
	for id, want := range map[string]bool{
		"energy_node":       true,
		"mqtt/energy_node":  true,
		"mqtt/shelly_x":     false,
		"energy_node_other": false,
		"":                  false,
	} {
		if got := IsNodeDevice(id); got != want {
			t.Errorf("IsNodeDevice(%q) = %v, want %v", id, got, want)
		}
	}
}
