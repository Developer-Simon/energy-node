package hasource

import (
	"errors"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

// errDeleteNotSupported is returned when a Home Assistant device is asked to
// be deleted. Its entities belong to Home Assistant, so the user deselects
// them instead.
var errDeleteNotSupported = errors.New("hasource: Home Assistant devices cannot be deleted here, deselect them instead")

// Actions routes device actions from the HTTP API. IDs with the Home
// Assistant prefix go to the selection, every other ID goes to Fallback, which
// is the MQTT client.
type Actions struct {
	Source   *Source
	Fallback interface {
		IgnoreDevice(string) error
		UnignoreDevice(string) error
		DeleteDeviceDiscovery(string) error
	}
}

// IgnoreDevice sets a Home Assistant device to ignored.
func (a *Actions) IgnoreDevice(id string) error {
	key, ok := haDeviceKey(id)
	if !ok {
		return a.Fallback.IgnoreDevice(id)
	}
	return a.Source.Apply(map[string]haselect.Decision{
		key: {State: haselect.StateIgnored},
	})
}

// UnignoreDevice sets a Home Assistant device back to taken. Deselected
// entities stay deselected.
func (a *Actions) UnignoreDevice(id string) error {
	key, ok := haDeviceKey(id)
	if !ok {
		return a.Fallback.UnignoreDevice(id)
	}
	decision, _ := a.Source.opts.Selection.Decision(key)
	return a.Source.Apply(map[string]haselect.Decision{
		key: {State: haselect.StateTaken, Off: decision.Off},
	})
}

// DeleteDeviceDiscovery is not supported for Home Assistant devices.
func (a *Actions) DeleteDeviceDiscovery(id string) error {
	if _, ok := haDeviceKey(id); ok {
		return errDeleteNotSupported
	}
	return a.Fallback.DeleteDeviceDiscovery(id)
}

// haDeviceKey returns the selection key of a Home Assistant device ID.
func haDeviceKey(id string) (string, bool) {
	key, found := strings.CutPrefix(id, Prefix)
	return key, found && key != ""
}
