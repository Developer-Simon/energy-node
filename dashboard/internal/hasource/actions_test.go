package hasource

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

// recordingFallback records the IDs routed to the MQTT client.
type recordingFallback struct {
	calls []string
}

func (f *recordingFallback) IgnoreDevice(id string) error {
	f.calls = append(f.calls, "ignore "+id)
	return nil
}

func (f *recordingFallback) UnignoreDevice(id string) error {
	f.calls = append(f.calls, "unignore "+id)
	return nil
}

func (f *recordingFallback) DeleteDeviceDiscovery(id string) error {
	f.calls = append(f.calls, "delete "+id)
	return nil
}

// newTestActions returns Actions around a Source that is not started. Apply
// only stores the decision and schedules a resync, so no connection is needed.
func newTestActions(t *testing.T) (*Actions, *haselect.Store, *recordingFallback) {
	t.Helper()
	sel := haselect.NewStore(t.TempDir())
	src := New(Options{Registry: registry.New(), Selection: sel})
	fb := &recordingFallback{}
	return &Actions{Source: src, Fallback: fb}, sel, fb
}

func TestActionsIgnoreHADevice(t *testing.T) {
	act, sel, fb := newTestActions(t)
	if err := act.IgnoreDevice("ha/dev1"); err != nil {
		t.Fatalf("IgnoreDevice: %v", err)
	}
	d, ok := sel.Decision("dev1")
	if !ok || d.State != haselect.StateIgnored {
		t.Fatalf("decision = %#v, %v, want ignored", d, ok)
	}
	if len(fb.calls) != 0 {
		t.Fatalf("fallback got %v, want no calls", fb.calls)
	}
}

func TestActionsUnignoreHADevice(t *testing.T) {
	act, sel, _ := newTestActions(t)
	if err := act.IgnoreDevice("ha/dev1"); err != nil {
		t.Fatalf("IgnoreDevice: %v", err)
	}
	if err := act.UnignoreDevice("ha/dev1"); err != nil {
		t.Fatalf("UnignoreDevice: %v", err)
	}
	if d, _ := sel.Decision("dev1"); d.State != haselect.StateTaken {
		t.Fatalf("state after unignore = %q, want taken", d.State)
	}
}

func TestActionsFallbackForOtherDevices(t *testing.T) {
	act, sel, fb := newTestActions(t)
	if err := act.IgnoreDevice("shelly1"); err != nil {
		t.Fatalf("IgnoreDevice: %v", err)
	}
	if len(fb.calls) != 1 || fb.calls[0] != "ignore shelly1" {
		t.Fatalf("fallback calls = %v, want [ignore shelly1]", fb.calls)
	}
	if _, ok := sel.Decision("shelly1"); ok {
		t.Fatalf("selection changed for a non Home Assistant device")
	}
}

func TestActionsDeleteHADeviceFails(t *testing.T) {
	act, _, fb := newTestActions(t)
	if err := act.DeleteDeviceDiscovery("ha/dev1"); err == nil {
		t.Fatalf("DeleteDeviceDiscovery on a Home Assistant device returned nil")
	}
	if len(fb.calls) != 0 {
		t.Fatalf("fallback got %v, want no calls", fb.calls)
	}
	if err := act.DeleteDeviceDiscovery("shelly1"); err != nil {
		t.Fatalf("DeleteDeviceDiscovery on MQTT device: %v", err)
	}
	if len(fb.calls) != 1 || fb.calls[0] != "delete shelly1" {
		t.Fatalf("fallback calls = %v, want [delete shelly1]", fb.calls)
	}
}
