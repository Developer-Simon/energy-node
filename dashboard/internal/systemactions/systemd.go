package systemactions

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

// systemdBackend runs the calls of an Executor through the system action helper
// with sudo, the way the Pi installation has always done it.
type systemdBackend struct {
	runner Runner
	helper string
}

func (b *systemdBackend) ready() error {
	if b.helper == "" {
		return errors.New("system action helper is not configured")
	}
	return nil
}

func (b *systemdBackend) run(ctx context.Context, action Action) error {
	err := b.runner.Run(ctx, "sudo", "-n", b.helper, string(action))
	if err != nil && stopsTheDashboard(action) && killedBySignal(err) {
		// The shutdown or restart worked: systemd stopped this very service
		// and terminated sudo with it before it could report success.
		return nil
	}
	return err
}

func (b *systemdBackend) restartService(ctx context.Context, unit string) error {
	err := b.runner.Run(ctx, "sudo", "-n", b.helper, "restart-service", unit)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 66 {
		return ErrServiceNotEnabled
	}
	return err
}

func (b *systemdBackend) storage(ctx context.Context, verb, arg string) (string, error) {
	runner, ok := b.runner.(OutputRunner)
	if !ok {
		return "", errors.New("system action runner cannot return output")
	}
	args := []string{"-n", b.helper, "storage", verb}
	if arg != "" {
		args = append(args, arg)
	}
	out, err := runner.Output(ctx, "sudo", args...)
	out = strings.TrimSpace(out)
	if err != nil {
		return out, fmt.Errorf("storage %s: %w", verb, err)
	}
	return out, nil
}

func (b *systemdBackend) setTimezone(ctx context.Context, name string) error {
	err := b.runner.Run(ctx, "sudo", "-n", b.helper, setTimezoneVerb, name)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 65 {
		return ErrInvalidTimezone
	}
	return err
}

// stopsTheDashboard reports whether the action takes the dashboard service down
// itself, so the helper may die from a signal while it did its job.
func stopsTheDashboard(action Action) bool {
	return action == Reboot || action == Poweroff || action == RestartDashboard
}

// killedBySignal reports whether a process ended by a signal, as opposed to
// exiting with a status or failing to start.
func killedBySignal(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}
