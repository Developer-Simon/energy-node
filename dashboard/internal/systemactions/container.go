package systemactions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
)

// ErrNotAvailable is returned for an action the container form does not have.
var ErrNotAvailable = errors.New("system action is not available in this form")

// DefaultS6Dir is where s6-overlay keeps the live service directories.
const DefaultS6Dir = "/run/service"

// S6DirEnv overrides DefaultS6Dir.
const S6DirEnv = "ENERGY_NODE_S6_DIR"

// ContainerOptions configures the container backend.
type ContainerOptions struct {
	ServiceDir   string // "" = DefaultS6Dir
	ConfigPath   string // config.json, written by the dashboard itself
	DataDir      string // where StageAndApplyAppConfig staged the file
	TailscaleBin string // "" = "tailscale"
}

// NewContainerExecutor returns an Executor that runs the actions through
// s6-svc inside the container forms. A nil runner means ExecRunner{}.
func NewContainerExecutor(runner Runner, opts ContainerOptions) *Executor {
	if runner == nil {
		runner = ExecRunner{}
	}
	if opts.ServiceDir == "" {
		opts.ServiceDir = DefaultS6Dir
	}
	if opts.TailscaleBin == "" {
		opts.TailscaleBin = "tailscale"
	}
	return &Executor{b: &containerBackend{runner: runner, opts: opts}}
}

// startDetached starts a command without waiting for it. Tests replace it.
var startDetached = func(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// managedFixedServices are the service directories that are always managed,
// besides the ha- services found in the service directory.
var managedFixedServices = []string{"automation", "battery-soc", "shelly", "trucki", "tuya", "apsystems"}

var haServiceDirPattern = regexp.MustCompile(`^ha-[a-z0-9_]{1,40}$`)

const (
	stagedAppConfigMinBytes = 2
	stagedAppConfigMaxBytes = 65536
)

var errInvalidStagedConfig = errors.New("staged app config is not a JSON object")

// containerBackend runs the calls of an Executor through s6-svc.
type containerBackend struct {
	runner Runner
	opts   ContainerOptions
}

// ready is always nil: the container form has no helper to configure.
func (b *containerBackend) ready() error {
	return nil
}

func (b *containerBackend) run(ctx context.Context, action Action) error {
	switch action {
	case RestartDashboard:
		err := b.s6(ctx, "-r", "dashboard")
		if err != nil && stopsTheDashboard(action) && killedBySignal(err) {
			// The restart worked: s6 stopped this very service under the caller.
			return nil
		}
		return err
	case RestartMosquitto:
		return b.s6(ctx, "-r", "mosquitto")
	case TailscaleRestart:
		return b.s6(ctx, "-r", "tailscale")
	case TailscaleUp:
		return startDetached(b.opts.TailscaleBin, "up")
	case TailscaleLogout:
		return b.runner.Run(ctx, b.opts.TailscaleBin, "logout")
	case StopServices:
		return b.eachService(ctx, "-d")
	case StartServices:
		return b.eachService(ctx, "-u")
	case RestartServices:
		return b.eachService(ctx, "-r")
	case ApplyAppConfig:
		return b.applyAppConfig()
	default:
		return ErrNotAvailable
	}
}

func (b *containerBackend) restartService(ctx context.Context, unit string) error {
	if !b.serviceEnabled(unit) {
		return ErrServiceNotEnabled
	}
	return b.s6(ctx, "-r", unit)
}

func (b *containerBackend) storage(context.Context, string, string) (string, error) {
	return "", ErrNotAvailable
}

func (b *containerBackend) setTimezone(context.Context, string) error {
	return ErrNotAvailable
}

// s6 runs s6-svc with verb on the service directory name.
func (b *containerBackend) s6(ctx context.Context, verb, name string) error {
	return b.runner.Run(ctx, "s6-svc", verb, filepath.Join(b.opts.ServiceDir, name))
}

// eachService runs s6-svc with verb for every enabled managed service in name
// order. A failure does not stop the loop, the names of the failed services
// are reported at the end.
func (b *containerBackend) eachService(ctx context.Context, verb string) error {
	names, err := b.enabledServices()
	if err != nil {
		return err
	}
	var failed []string
	for _, name := range names {
		if err := b.s6(ctx, verb, name); err != nil {
			failed = append(failed, name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("s6-svc %s failed for %s", verb, strings.Join(failed, ", "))
	}
	return nil
}

// enabledServices lists the managed services that are enabled, sorted by name.
// A missing service directory leaves out the ha- services. Any other read
// error is returned.
func (b *containerBackend) enabledServices() ([]string, error) {
	candidates := append([]string(nil), managedFixedServices...)
	entries, err := os.ReadDir(b.opts.ServiceDir)
	switch {
	case err == nil:
		for _, entry := range entries {
			if haServiceDirPattern.MatchString(entry.Name()) {
				candidates = append(candidates, entry.Name())
			}
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("read service directory: %w", err)
	}
	var enabled []string
	for _, name := range candidates {
		if b.serviceEnabled(name) {
			enabled = append(enabled, name)
		}
	}
	sort.Strings(enabled)
	return enabled, nil
}

// serviceEnabled reports whether the service directory exists and has no down
// file.
func (b *containerBackend) serviceEnabled(name string) bool {
	dir := filepath.Join(b.opts.ServiceDir, name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "down"))
	return os.IsNotExist(err)
}

// applyAppConfig installs the staged config.json over ConfigPath. The old file
// is kept as .config.json.bak next to it. A staged file that is not a JSON
// object leaves the target untouched.
func (b *containerBackend) applyAppConfig() error {
	staged := filepath.Join(b.opts.DataDir, StagedAppConfigName)
	info, err := os.Stat(staged)
	if err != nil {
		return fmt.Errorf("staged app config: %w", err)
	}
	if info.Size() < stagedAppConfigMinBytes || info.Size() > stagedAppConfigMaxBytes {
		return errInvalidStagedConfig
	}
	body, err := os.ReadFile(staged)
	if err != nil {
		return fmt.Errorf("staged app config: %w", err)
	}
	if !json.Valid(body) || !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return errInvalidStagedConfig
	}

	old, err := os.ReadFile(b.opts.ConfigPath)
	switch {
	case err == nil:
		backup := filepath.Join(filepath.Dir(b.opts.ConfigPath), ".config.json.bak")
		if err := config.AtomicWrite(backup, old, 0o600); err != nil {
			return fmt.Errorf("backup of config.json: %w", err)
		}
	case !os.IsNotExist(err):
		return fmt.Errorf("read config.json: %w", err)
	}
	return config.AtomicWrite(b.opts.ConfigPath, body, 0o640)
}
