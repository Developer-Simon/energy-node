package systemactions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSystemdStatusUsesSystemctl(t *testing.T) {
	runner := &recordingOutputRunner{out: "active"}
	status := SystemdStatus{Runner: runner}
	if got := status.Active(context.Background(), "mosquitto"); got != "active" {
		t.Fatalf("Active = %q, want active", got)
	}
	assertCommand(t, runner, "systemctl", "is-active", "mosquitto")
}

func TestS6StatusMapsUpToActive(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tailscale"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{"true": "active", "false": "inactive", "x": "unknown"}
	for out, want := range cases {
		runner := &recordingOutputRunner{out: out}
		status := S6Status{Dir: dir, Runner: runner}
		if got := status.Active(context.Background(), "tailscaled"); got != want {
			t.Fatalf("Active with output %q = %q, want %q", out, got, want)
		}
		assertCommand(t, runner, "s6-svstat", "-o", "up", filepath.Join(dir, "tailscale"))
	}
}

func TestS6StatusEnabledFollowsTheDownFile(t *testing.T) {
	dir := t.TempDir()
	mosquitto := filepath.Join(dir, "mosquitto")
	if err := os.Mkdir(mosquitto, 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &recordingOutputRunner{}
	status := S6Status{Dir: dir, Runner: runner}
	if got := status.Enabled(context.Background(), "mosquitto.service"); got != "enabled" {
		t.Fatalf("Enabled without down file = %q, want enabled", got)
	}
	if err := os.WriteFile(filepath.Join(mosquitto, "down"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := status.Enabled(context.Background(), "mosquitto.service"); got != "disabled" {
		t.Fatalf("Enabled with down file = %q, want disabled", got)
	}
	if runner.calls != 0 {
		t.Fatalf("Enabled ran %d commands, want none", runner.calls)
	}
}

func TestS6StatusOfAMissingServiceIsUnknown(t *testing.T) {
	runner := &recordingOutputRunner{out: "true"}
	status := S6Status{Dir: t.TempDir(), Runner: runner}
	if got := status.Active(context.Background(), "tailscaled"); got != "unknown" {
		t.Fatalf("Active of a missing service = %q, want unknown", got)
	}
	if got := status.Enabled(context.Background(), "tailscaled"); got != "unknown" {
		t.Fatalf("Enabled of a missing service = %q, want unknown", got)
	}
	if runner.calls != 0 {
		t.Fatalf("missing service ran %d commands, want none", runner.calls)
	}
}
