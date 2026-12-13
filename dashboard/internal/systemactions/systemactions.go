package systemactions

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
)

type Action string

const (
	RestartDashboard  Action = "restart-dashboard"
	Reboot            Action = "reboot"
	Poweroff          Action = "poweroff"
	ApplyBridgeConfig Action = "apply-bridge-config"
	ApplyAppConfig    Action = "apply-app-config"
	RestartMosquitto  Action = "restart-mosquitto"
	TailscaleUp       Action = "tailscale-up"
	TailscaleLogout   Action = "tailscale-logout"
	TailscaleRestart  Action = "tailscale-restart"
	StopServices      Action = "stop-services"
	StartServices     Action = "start-services"
	RestartServices   Action = "restart-services"
)

var ErrBusy = errors.New("a system action is already running")

// ErrInvalidService is returned for a service key that RestartService does not
// accept. It is checked before the helper runs.
var ErrInvalidService = errors.New("invalid service")

// ErrServiceNotEnabled is returned when the helper refuses a restart because
// the unit is not enabled (exit status 66).
var ErrServiceNotEnabled = errors.New("service is not enabled")

var actions = map[Action]struct{}{
	RestartDashboard:  {},
	Reboot:            {},
	Poweroff:          {},
	ApplyBridgeConfig: {},
	ApplyAppConfig:    {},
	ApplyMQTTPassword: {},
	RestartMosquitto:  {},
	TailscaleUp:       {},
	TailscaleLogout:   {},
	TailscaleRestart:  {},
	StopServices:      {},
	StartServices:     {},
	RestartServices:   {},
}

type Runner interface {
	Run(context.Context, string, ...string) error
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

// Output runs the command and returns its stdout, which Storage needs for the
// UUID that format prints and for the error codes the helper prints.
func (ExecRunner) Output(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

type Executor struct {
	runner Runner
	helper string
	mu     sync.Mutex
	busy   bool
}

func NewExecutor(runner Runner, helper string) *Executor {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Executor{runner: runner, helper: helper}
}

func (e *Executor) Execute(ctx context.Context, action Action) error {
	if _, ok := actions[action]; !ok {
		return errors.New("unsupported system action")
	}
	if e.helper == "" {
		return errors.New("system action helper is not configured")
	}
	if err := e.acquire(); err != nil {
		return err
	}
	defer e.release()
	err := e.runner.Run(ctx, "sudo", "-n", e.helper, string(action))
	if err != nil && stopsTheDashboard(action) && killedBySignal(err) {
		// The shutdown or restart worked: systemd stopped this very service
		// and terminated sudo with it before it could report success.
		return nil
	}
	return err
}

// fixedServiceKeys are the config.json keys that RestartService accepts besides
// the ha_ keys. They match the restart-service keys of the helper.
var fixedServiceKeys = map[string]struct{}{
	"automation":  {},
	"battery_soc": {},
	"shelly":      {},
	"trucki":      {},
	"tuya":        {},
	"apsystems":   {},
}

var haServiceKeyPattern = regexp.MustCompile(`^ha_[a-z0-9_]{1,40}$`)

// RestartService restarts the one service of key service, the key of
// config.json, through the helper's restart-service verb. battery_soc becomes
// battery-soc, ha_nina becomes ha-nina and ha_forecast_solar ha-forecast_solar. Any other key returns
// ErrInvalidService without running anything. It shares the busy lock with
// Execute.
func (e *Executor) RestartService(ctx context.Context, service string) error {
	_, fixed := fixedServiceKeys[service]
	if !fixed && !haServiceKeyPattern.MatchString(service) {
		return ErrInvalidService
	}
	if e.helper == "" {
		return errors.New("system action helper is not configured")
	}
	if err := e.acquire(); err != nil {
		return err
	}
	defer e.release()
	// Only the first underscore becomes a dash, the domain of an ha_ key keeps its underscores.
	unit := strings.Replace(service, "_", "-", 1)
	err := e.runner.Run(ctx, "sudo", "-n", e.helper, "restart-service", unit)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 66 {
		return ErrServiceNotEnabled
	}
	return err
}

// ServiceRestarter is the single-service part of Executor. The services
// endpoint takes it from the SystemActions value by a type check.
type ServiceRestarter interface {
	RestartService(context.Context, string) error
}

// acquire takes the busy lock shared by every helper call of this Executor.
func (e *Executor) acquire() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.busy {
		return ErrBusy
	}
	e.busy = true
	return nil
}

func (e *Executor) release() {
	e.mu.Lock()
	e.busy = false
	e.mu.Unlock()
}

// ErrInvalidStorageRequest is returned for a verb or argument the storage
// verb does not accept. The helper validates the same inputs again.
var ErrInvalidStorageRequest = errors.New("invalid storage request")

var (
	storageDiskPattern = regexp.MustCompile(`^[a-z0-9]+$`)
	storageUUIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Storage runs the storage verb of the system action helper, which runs the
// drive helper, with verb format, mount or unmount. Unmount takes no argument,
// format takes a disk name, mount a filesystem UUID. Inputs are checked here
// before anything runs. It returns the helper's stdout, trimmed: the UUID for
// format, the error code for a refusal. It shares the busy lock with Execute.
func (e *Executor) Storage(ctx context.Context, verb, arg string) (string, error) {
	switch verb {
	case "format":
		if !storageDiskPattern.MatchString(arg) {
			return "", ErrInvalidStorageRequest
		}
	case "mount":
		if !storageUUIDPattern.MatchString(arg) {
			return "", ErrInvalidStorageRequest
		}
	case "unmount":
		if arg != "" {
			return "", ErrInvalidStorageRequest
		}
	default:
		return "", ErrInvalidStorageRequest
	}
	if e.helper == "" {
		return "", errors.New("system action helper is not configured")
	}
	runner, ok := e.runner.(OutputRunner)
	if !ok {
		return "", errors.New("system action runner cannot return output")
	}
	if err := e.acquire(); err != nil {
		return "", err
	}
	defer e.release()

	args := []string{"-n", e.helper, "storage", verb}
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

// StopServices stops the enabled services that the backup restore touches,
// through the helper's stop-services verb.
func (e *Executor) StopServices() error {
	return e.Execute(context.Background(), StopServices)
}

// StartServices starts the enabled services again after a restore, through
// the helper's start-services verb.
func (e *Executor) StartServices() error {
	return e.Execute(context.Background(), StartServices)
}

func IsSupported(action Action) bool {
	_, ok := actions[action]
	return ok
}

// ErrInvalidTimezone is returned for a time zone name that the helper would
// refuse. The name is checked here before the helper runs, and an exit status
// 65 from the helper maps to the same error.
var ErrInvalidTimezone = errors.New("invalid time zone")

const setTimezoneVerb = "set-timezone"

var timezonePattern = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)

// ValidTimezoneName reports whether name has the form the helper accepts. The
// file below zoneinfo is not checked here, the helper does that.
func ValidTimezoneName(name string) bool {
	return len(name) <= 64 && timezonePattern.MatchString(name)
}

// SetTimezone sets the system time zone to name, such as Europe/Berlin, through
// the helper's set-timezone verb. The name follows the rules of the helper:
// segments of letters, digits, _, + and -, joined by single slashes, at most 64
// characters. It shares the busy lock with Execute.
func (e *Executor) SetTimezone(ctx context.Context, name string) error {
	if !ValidTimezoneName(name) {
		return ErrInvalidTimezone
	}
	if e.helper == "" {
		return errors.New("system action helper is not configured")
	}
	if err := e.acquire(); err != nil {
		return err
	}
	defer e.release()
	err := e.runner.Run(ctx, "sudo", "-n", e.helper, setTimezoneVerb, name)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 65 {
		return ErrInvalidTimezone
	}
	return err
}
