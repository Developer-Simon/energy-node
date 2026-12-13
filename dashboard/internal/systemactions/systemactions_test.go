package systemactions

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

type recordingRunner struct {
	name string
	args []string
}

func (runner *recordingRunner) Run(_ context.Context, name string, args ...string) error {
	runner.name = name
	runner.args = append([]string(nil), args...)
	return nil
}

func TestExecutorUsesOnlyTheAllowlistedHelperInvocation(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.Execute(context.Background(), Reboot); err != nil {
		t.Fatal(err)
	}
	if runner.name != "sudo" {
		t.Fatalf("runner command = %q, want sudo", runner.name)
	}
	want := []string{"-n", "/usr/local/sbin/energy-node-dashboard-system-action", "reboot"}
	if len(runner.args) != len(want) {
		t.Fatalf("runner args = %#v, want %#v", runner.args, want)
	}
	for index := range want {
		if runner.args[index] != want[index] {
			t.Fatalf("runner args = %#v, want %#v", runner.args, want)
		}
	}
	if err := executor.Execute(context.Background(), Action("systemctl restart anything")); err == nil {
		t.Fatal("unsupported action was accepted")
	}
}

func TestExecutorSupportsApplyAppConfig(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.Execute(context.Background(), ApplyAppConfig); err != nil {
		t.Fatalf("Execute(ApplyAppConfig) = %v, want nil", err)
	}
	if runner.args[len(runner.args)-1] != "apply-app-config" {
		t.Fatalf("runner args = %#v, want last arg %q", runner.args, "apply-app-config")
	}
}

func TestExecutorSupportsTheNewBridgeActions(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	for _, action := range []Action{ApplyBridgeConfig, RestartMosquitto} {
		if err := executor.Execute(context.Background(), action); err != nil {
			t.Fatalf("Execute(%s) = %v, want nil", action, err)
		}
		if runner.args[len(runner.args)-1] != string(action) {
			t.Fatalf("runner args = %#v, want last arg %q", runner.args, action)
		}
	}
}

// blockingRunner lets a test hold Execute open long enough to prove the
// existing busy lock (systemactions.go:57-68) also blocks a
// restart-mosquitto call that arrives while apply-bridge-config is still
// running, and vice versa - the two new actions share one Executor, so
// nothing extra was needed for this, but it is worth a regression test
// since a per-action lock would have silently allowed both to run at once.
type blockingRunner struct {
	release chan struct{}
	started chan struct{}
}

func (r *blockingRunner) Run(ctx context.Context, name string, args ...string) error {
	close(r.started)
	select {
	case <-r.release:
	case <-ctx.Done():
	}
	return nil
}

func TestExecutorSupportsTheTailscaleActions(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	for _, action := range []Action{TailscaleUp, TailscaleLogout, TailscaleRestart} {
		if err := executor.Execute(context.Background(), action); err != nil {
			t.Fatalf("Execute(%s) = %v, want nil", action, err)
		}
		if runner.args[len(runner.args)-1] != string(action) {
			t.Fatalf("runner args = %#v, want last arg %q", runner.args, action)
		}
	}
}

func TestBusyLockIsSharedBetweenApplyBridgeConfigAndRestartMosquitto(t *testing.T) {
	runner := &blockingRunner{release: make(chan struct{}), started: make(chan struct{})}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = executor.Execute(context.Background(), ApplyBridgeConfig)
	}()
	<-runner.started

	if err := executor.Execute(context.Background(), RestartMosquitto); !errors.Is(err, ErrBusy) {
		t.Fatalf("Execute(RestartMosquitto) while apply-bridge-config runs = %v, want ErrBusy", err)
	}

	close(runner.release)
	wg.Wait()
}

type fakeOutputRunner struct {
	out string
	err error
}

func (r fakeOutputRunner) Output(context.Context, string, ...string) (string, error) {
	return r.out, r.err
}

func TestServiceIsActiveReturnsTheStateWordEvenOnNonZeroExit(t *testing.T) {
	// systemctl is-active exits non-zero for every state except "active",
	// but still prints the state word - callers need "failed"/"inactive",
	// not just "there was an error".
	got := ServiceIsActive(context.Background(), fakeOutputRunner{out: "failed", err: errors.New("exit status 3")}, "mosquitto")
	if got != "failed" {
		t.Fatalf("ServiceIsActive = %q, want %q", got, "failed")
	}
	got = ServiceIsActive(context.Background(), fakeOutputRunner{out: "active", err: nil}, "mosquitto")
	if got != "active" {
		t.Fatalf("ServiceIsActive = %q, want %q", got, "active")
	}
	got = ServiceIsActive(context.Background(), fakeOutputRunner{out: "", err: errors.New("not found")}, "mosquitto")
	if got != "unknown" {
		t.Fatalf("ServiceIsActive = %q, want %q", got, "unknown")
	}
}

func TestServiceIsEnabledReturnsTheStateWordEvenOnNonZeroExit(t *testing.T) {
	got := ServiceIsEnabled(context.Background(), fakeOutputRunner{out: "disabled", err: errors.New("exit status 1")}, "tailscaled")
	if got != "disabled" {
		t.Fatalf("ServiceIsEnabled = %q, want %q", got, "disabled")
	}
	got = ServiceIsEnabled(context.Background(), fakeOutputRunner{out: "enabled", err: nil}, "tailscaled")
	if got != "enabled" {
		t.Fatalf("ServiceIsEnabled = %q, want %q", got, "enabled")
	}
	got = ServiceIsEnabled(context.Background(), fakeOutputRunner{out: "", err: errors.New("not found")}, "tailscaled")
	if got != "unknown" {
		t.Fatalf("ServiceIsEnabled = %q, want %q", got, "unknown")
	}
}

func TestStopStartServicesAreSupportedActions(t *testing.T) {
	for _, action := range []Action{StopServices, StartServices} {
		if !IsSupported(action) {
			t.Fatalf("IsSupported(%s) = false, want true", action)
		}
	}
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.StopServices(); err != nil {
		t.Fatalf("StopServices() = %v, want nil", err)
	}
	if runner.args[len(runner.args)-1] != "stop-services" {
		t.Fatalf("runner args = %#v, want last arg %q", runner.args, "stop-services")
	}
	if err := executor.StartServices(); err != nil {
		t.Fatalf("StartServices() = %v, want nil", err)
	}
	if runner.args[len(runner.args)-1] != "start-services" {
		t.Fatalf("runner args = %#v, want last arg %q", runner.args, "start-services")
	}
}

const testStorageHelper = "/usr/local/sbin/energy-node-dashboard-system-action"

// recordingOutputRunner records the last call and returns canned stdout.
type recordingOutputRunner struct {
	recordingRunner
	out   string
	err   error
	calls int
}

func (runner *recordingOutputRunner) Output(_ context.Context, name string, args ...string) (string, error) {
	runner.calls++
	runner.name = name
	runner.args = append([]string(nil), args...)
	return runner.out, runner.err
}

func assertCommand(t *testing.T, runner *recordingOutputRunner, name string, args ...string) {
	t.Helper()
	if runner.name != name {
		t.Fatalf("command = %q, want %q", runner.name, name)
	}
	if len(runner.args) != len(args) {
		t.Fatalf("args = %#v, want %#v", runner.args, args)
	}
	for index := range args {
		if runner.args[index] != args[index] {
			t.Fatalf("args = %#v, want %#v", runner.args, args)
		}
	}
}

func TestStorageRunsTheStorageVerbThroughSudoAndReturnsStdout(t *testing.T) {
	runner := &recordingOutputRunner{out: "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d\n"}
	executor := NewExecutor(runner, testStorageHelper)
	out, err := executor.Storage(context.Background(), "format", "sda")
	if err != nil {
		t.Fatalf("Storage(format, sda) = %v, want nil", err)
	}
	if out != "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d" {
		t.Fatalf("Storage stdout = %q, want the trimmed UUID", out)
	}
	assertCommand(t, runner, "sudo", "-n", testStorageHelper, "storage", "format", "sda")

	uuid := "3f9c2e1a-8b7d-4c6e-9f10-2a3b4c5d6e7f"
	if _, err := executor.Storage(context.Background(), "mount", uuid); err != nil {
		t.Fatalf("Storage(mount) = %v, want nil", err)
	}
	assertCommand(t, runner, "sudo", "-n", testStorageHelper, "storage", "mount", uuid)

	if _, err := executor.Storage(context.Background(), "unmount", ""); err != nil {
		t.Fatalf("Storage(unmount) = %v, want nil", err)
	}
	assertCommand(t, runner, "sudo", "-n", testStorageHelper, "storage", "unmount")
}

func TestStorageRejectsInvalidRequestsBeforeAnyCommand(t *testing.T) {
	cases := []struct{ verb, arg string }{
		{"format", "../sda"},
		{"format", "sda;reboot"},
		{"format", ""},
		{"format", "SDA"},
		{"mount", "not-a-uuid"},
		{"mount", ""},
		{"unmount", "sda"},
		{"rm", "sda"},
		{"", ""},
	}
	for _, tc := range cases {
		runner := &recordingOutputRunner{}
		executor := NewExecutor(runner, testStorageHelper)
		if _, err := executor.Storage(context.Background(), tc.verb, tc.arg); err == nil {
			t.Fatalf("Storage(%q, %q) was accepted", tc.verb, tc.arg)
		}
		if runner.calls != 0 {
			t.Fatalf("Storage(%q, %q) ran a command", tc.verb, tc.arg)
		}
	}
}

func TestStorageReturnsStdoutAndErrorOfAFailedHelperRun(t *testing.T) {
	runner := &recordingOutputRunner{out: "DEVICE_MOUNTED\n", err: errors.New("exit status 65")}
	executor := NewExecutor(runner, testStorageHelper)
	out, err := executor.Storage(context.Background(), "format", "sda")
	if err == nil {
		t.Fatal("Storage with failed helper run = nil error, want error")
	}
	if out != "DEVICE_MOUNTED" {
		t.Fatalf("Storage stdout = %q, want the helper's error code", out)
	}
}

// blockingOutputRunner holds Output open until release is closed.
type blockingOutputRunner struct {
	release chan struct{}
	started chan struct{}
}

func (r *blockingOutputRunner) Run(context.Context, string, ...string) error { return nil }

func (r *blockingOutputRunner) Output(context.Context, string, ...string) (string, error) {
	close(r.started)
	<-r.release
	return "", nil
}

func TestStorageSharesTheBusyLockWithExecute(t *testing.T) {
	runner := &blockingOutputRunner{release: make(chan struct{}), started: make(chan struct{})}
	executor := NewExecutor(runner, testStorageHelper)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = executor.Storage(context.Background(), "format", "sda")
	}()
	<-runner.started

	if err := executor.Execute(context.Background(), Reboot); !errors.Is(err, ErrBusy) {
		t.Fatalf("Execute(Reboot) while storage runs = %v, want ErrBusy", err)
	}
	if _, err := executor.Storage(context.Background(), "unmount", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("Storage(unmount) while storage runs = %v, want ErrBusy", err)
	}

	close(runner.release)
	wg.Wait()
}

// signalledRunner fails like sudo does when the shutdown it started stops the
// dashboard service and systemd terminates the whole cgroup.
type signalledRunner struct{ err error }

func (r signalledRunner) Run(ctx context.Context, _ string, _ ...string) error { return r.err }

func killedBySignalError(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "kill -TERM $$").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected an ExitError, got %v", err)
	}
	return err
}

func TestActionsThatStopTheDashboardIgnoreBeingSignalled(t *testing.T) {
	killed := killedBySignalError(t)
	for _, action := range []Action{Reboot, Poweroff, RestartDashboard} {
		executor := NewExecutor(signalledRunner{err: killed}, "/helper")
		if err := executor.Execute(context.Background(), action); err != nil {
			t.Errorf("%s: signalled helper reported %v, want nil", action, err)
		}
	}
}

func TestOtherActionsStillReportBeingSignalled(t *testing.T) {
	executor := NewExecutor(signalledRunner{err: killedBySignalError(t)}, "/helper")
	if err := executor.Execute(context.Background(), RestartMosquitto); err == nil {
		t.Fatal("restart-mosquitto swallowed a signalled helper")
	}
}

func TestShutdownActionsStillReportARealFailure(t *testing.T) {
	failed := exec.Command("sh", "-c", "exit 1").Run()
	executor := NewExecutor(signalledRunner{err: failed}, "/helper")
	if err := executor.Execute(context.Background(), Reboot); err == nil {
		t.Fatal("exit status 1 was swallowed")
	}
}

// exitRunner ends every call with the given exit status, the way the helper
// reports a refusal (66 for a service that is not enabled).
type exitRunner struct {
	code int
}

func (r *exitRunner) Run(context.Context, string, ...string) error {
	return exec.Command("sh", "-c", fmt.Sprintf("exit %d", r.code)).Run()
}

func TestExecutorSupportsRestartServices(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.Execute(context.Background(), RestartServices); err != nil {
		t.Fatalf("Execute(RestartServices) = %v, want nil", err)
	}
	if runner.args[len(runner.args)-1] != "restart-services" {
		t.Fatalf("runner args = %#v, want last arg %q", runner.args, "restart-services")
	}
}

func TestRestartServiceUsesTheHelperWithDashedUnitKeys(t *testing.T) {
	cases := map[string]string{
		"battery_soc":       "battery-soc",
		"ha_nina":           "ha-nina",
		"ha_forecast_solar": "ha-forecast_solar",
		"shelly":            "shelly",
		"automation":        "automation",
		"trucki":            "trucki",
		"tuya":              "tuya",
		"apsystems":         "apsystems",
	}
	for service, unit := range cases {
		runner := &recordingRunner{}
		executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
		if err := executor.RestartService(context.Background(), service); err != nil {
			t.Fatalf("RestartService(%s) = %v, want nil", service, err)
		}
		want := []string{"-n", "/usr/local/sbin/energy-node-dashboard-system-action", "restart-service", unit}
		if runner.name != "sudo" || !slices.Equal(runner.args, want) {
			t.Fatalf("RestartService(%s) ran %s %#v, want sudo %#v", service, runner.name, runner.args, want)
		}
	}
}

func TestRestartServiceRejectsUnknownServicesBeforeAnyCall(t *testing.T) {
	for _, service := range []string{"", "dashboard", "mosquitto", "caddy", "tailscale", "ha_../x", "ha_", "ha_" + strings.Repeat("a", 41), "HA_nina", "battery-soc", "shelly; reboot"} {
		runner := &recordingRunner{}
		executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
		if err := executor.RestartService(context.Background(), service); !errors.Is(err, ErrInvalidService) {
			t.Fatalf("RestartService(%q) = %v, want ErrInvalidService", service, err)
		}
		if runner.name != "" {
			t.Fatalf("RestartService(%q) called %s, want no call", service, runner.name)
		}
	}
}

func TestRestartServiceMapsExitCode66ToNotEnabled(t *testing.T) {
	runner := &exitRunner{code: 66}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.RestartService(context.Background(), "tuya"); !errors.Is(err, ErrServiceNotEnabled) {
		t.Fatalf("RestartService with exit 66 = %v, want ErrServiceNotEnabled", err)
	}
	failing := &exitRunner{code: 1}
	executor = NewExecutor(failing, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.RestartService(context.Background(), "tuya"); err == nil || errors.Is(err, ErrServiceNotEnabled) {
		t.Fatalf("RestartService with exit 1 = %v, want a plain failure", err)
	}
}

func TestBusyLockIsSharedBetweenExecuteAndRestartService(t *testing.T) {
	runner := &blockingRunner{release: make(chan struct{}), started: make(chan struct{})}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = executor.Execute(context.Background(), RestartServices)
	}()
	<-runner.started

	if err := executor.RestartService(context.Background(), "shelly"); !errors.Is(err, ErrBusy) {
		t.Fatalf("RestartService while restart-services runs = %v, want ErrBusy", err)
	}

	close(runner.release)
	wg.Wait()
}

type timezoneRunner struct {
	calls [][]string
	code  int
}

func (r *timezoneRunner) Run(_ context.Context, name string, args ...string) error {
	r.calls = append(r.calls, append([]string{name}, args...))
	if r.code == 0 {
		return nil
	}
	return exec.Command("sh", "-c", fmt.Sprintf("exit %d", r.code)).Run()
}

func TestSetTimezoneCallsTheHelperWithExactArguments(t *testing.T) {
	runner := &timezoneRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.SetTimezone(context.Background(), "Europe/Berlin"); err != nil {
		t.Fatalf("SetTimezone = %v, want nil", err)
	}
	want := []string{"sudo", "-n", "/usr/local/sbin/energy-node-dashboard-system-action", "set-timezone", "Europe/Berlin"}
	if len(runner.calls) != 1 || !slices.Equal(runner.calls[0], want) {
		t.Fatalf("helper calls %v, want [%v]", runner.calls, want)
	}
}

func TestSetTimezoneAcceptsTheLongestAllowedName(t *testing.T) {
	runner := &timezoneRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	name := strings.Repeat("a", 64)
	if err := executor.SetTimezone(context.Background(), name); err != nil {
		t.Fatalf("SetTimezone(64 characters) = %v, want nil", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("helper calls %v, want one", runner.calls)
	}
}

func TestSetTimezoneRejectsBadNamesBeforeTheHelper(t *testing.T) {
	bad := []string{
		"",
		"/Europe/Berlin",
		"Europe/",
		"Europe//Berlin",
		"Europe/../Berlin",
		"Europe.Berlin",
		"Europe Berlin",
		"Europe/Berlin;reboot",
		"Europe/Berlin\n",
		"Europe/Käsekuchen",
		strings.Repeat("a", 65),
	}
	for _, name := range bad {
		runner := &timezoneRunner{}
		executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
		if err := executor.SetTimezone(context.Background(), name); !errors.Is(err, ErrInvalidTimezone) {
			t.Fatalf("SetTimezone(%q) = %v, want ErrInvalidTimezone", name, err)
		}
		if len(runner.calls) != 0 {
			t.Fatalf("SetTimezone(%q) reached the helper: %v", name, runner.calls)
		}
	}
}

func TestSetTimezoneMapsTheHelpersRefusalToErrInvalidTimezone(t *testing.T) {
	runner := &timezoneRunner{code: 65}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.SetTimezone(context.Background(), "Europe/Atlantis"); !errors.Is(err, ErrInvalidTimezone) {
		t.Fatalf("SetTimezone with helper exit 65 = %v, want ErrInvalidTimezone", err)
	}
}

func TestSetTimezoneSharesTheBusyLock(t *testing.T) {
	runner := &blockingRunner{release: make(chan struct{}), started: make(chan struct{})}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = executor.Execute(context.Background(), RestartMosquitto)
	}()
	<-runner.started

	if err := executor.SetTimezone(context.Background(), "Europe/Berlin"); !errors.Is(err, ErrBusy) {
		t.Fatalf("SetTimezone while another action runs = %v, want ErrBusy", err)
	}

	close(runner.release)
	wg.Wait()
}
