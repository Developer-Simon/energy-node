package systemactions

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// OutputRunner is the read-only counterpart to Runner: it is used for
// unprivileged status queries (systemctl is-active) that need the command's
// stdout, not just success/failure, and therefore never go through the
// sudo/helper/allowlist path Executor.Execute uses.
type OutputRunner interface {
	Output(ctx context.Context, name string, args ...string) (string, error)
}

type ExecOutputRunner struct{}

func (ExecOutputRunner) Output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out)), err
}

// ServiceIsActive runs `systemctl is-active <service>` and returns the
// state word systemd prints (active, inactive, failed, activating, ...)
// even when systemctl's exit code is non-zero, which it is for every state
// except "active". A nil runner defaults to ExecOutputRunner{}.
func ServiceIsActive(ctx context.Context, runner OutputRunner, service string) string {
	if runner == nil {
		runner = ExecOutputRunner{}
	}
	out, err := runner.Output(ctx, "systemctl", "is-active", service)
	if out != "" {
		return out
	}
	if err != nil {
		return "unknown"
	}
	return "unknown"
}

// ServiceIsEnabled runs `systemctl is-enabled <service>` and returns the
// word systemd prints (enabled, disabled, static, masked, ...), same
// non-zero-exit-code handling as ServiceIsActive. A nil runner defaults to
// ExecOutputRunner{}.
func ServiceIsEnabled(ctx context.Context, runner OutputRunner, service string) string {
	if runner == nil {
		runner = ExecOutputRunner{}
	}
	out, err := runner.Output(ctx, "systemctl", "is-enabled", service)
	if out != "" {
		return out
	}
	if err != nil {
		return "unknown"
	}
	return "unknown"
}

// ServiceStatus reports the state of a service by its systemd unit name
// (mosquitto, tailscaled). Active returns active, inactive, failed, ... or
// unknown, Enabled returns enabled, disabled, ... or unknown.
type ServiceStatus interface {
	Active(ctx context.Context, unit string) string
	Enabled(ctx context.Context, unit string) string
}

// SystemdStatus reads the state through systemctl.
type SystemdStatus struct{ Runner OutputRunner }

func (s SystemdStatus) Active(ctx context.Context, unit string) string {
	return ServiceIsActive(ctx, s.Runner, unit)
}

func (s SystemdStatus) Enabled(ctx context.Context, unit string) string {
	return ServiceIsEnabled(ctx, s.Runner, unit)
}

// S6Status reads the state of an s6 service directory. Dir "" means
// DefaultS6Dir, a nil Runner means ExecOutputRunner{}.
type S6Status struct {
	Dir    string
	Runner OutputRunner
}

// s6Name maps a systemd unit name to the s6 service directory name.
func s6Name(unit string) string {
	name := strings.TrimSuffix(unit, ".service")
	switch name {
	case "tailscaled":
		return "tailscale"
	case "energy-node-dashboard":
		return "dashboard"
	}
	return name
}

func (s S6Status) serviceDir(unit string) (string, bool) {
	dir := s.Dir
	if dir == "" {
		dir = DefaultS6Dir
	}
	path := filepath.Join(dir, s6Name(unit))
	if _, err := os.Stat(path); err != nil {
		return "", false
	}
	return path, true
}

// Active asks s6-svstat whether the service is up. A missing service
// directory is unknown and nothing is run.
func (s S6Status) Active(ctx context.Context, unit string) string {
	path, ok := s.serviceDir(unit)
	if !ok {
		return "unknown"
	}
	runner := s.Runner
	if runner == nil {
		runner = ExecOutputRunner{}
	}
	out, _ := runner.Output(ctx, "s6-svstat", "-o", "up", path)
	switch out {
	case "true":
		return "active"
	case "false":
		return "inactive"
	}
	return "unknown"
}

// Enabled is disabled when the service directory has a down file, which
// s6 uses for services that are not started at boot.
func (s S6Status) Enabled(_ context.Context, unit string) string {
	path, ok := s.serviceDir(unit)
	if !ok {
		return "unknown"
	}
	if _, err := os.Stat(filepath.Join(path, "down")); err == nil {
		return "disabled"
	}
	return "enabled"
}
