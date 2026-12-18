package systemactions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// containerRunner records every command as name followed by its arguments.
// When failFor is set, a command that mentions that path fails.
type containerRunner struct {
	mu      sync.Mutex
	calls   [][]string
	failFor string
}

func (r *containerRunner) Run(_ context.Context, name string, args ...string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	if r.failFor != "" && slices.Contains(call, r.failFor) {
		return errors.New("exit status 1")
	}
	return nil
}

func (r *containerRunner) got() [][]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func makeServiceDirs(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestContainerRestartsServicesThroughS6(t *testing.T) {
	dir := t.TempDir()
	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})

	for action, name := range map[Action]string{
		RestartDashboard: "dashboard",
		RestartMosquitto: "mosquitto",
		TailscaleRestart: "tailscale",
	} {
		if err := executor.Execute(context.Background(), action); err != nil {
			t.Fatalf("Execute(%s) = %v, want nil", action, err)
		}
		last := runner.got()[len(runner.got())-1]
		want := []string{"s6-svc", "-r", filepath.Join(dir, name)}
		if !slices.Equal(last, want) {
			t.Fatalf("Execute(%s) ran %#v, want %#v", action, last, want)
		}
	}
}

func TestContainerRestartDashboardToleratesBeingSignalled(t *testing.T) {
	killed := killedBySignalError(t)
	executor := NewContainerExecutor(signalledRunner{err: killed}, ContainerOptions{ServiceDir: t.TempDir()})
	if err := executor.Execute(context.Background(), RestartDashboard); err != nil {
		t.Fatalf("Execute(RestartDashboard) signalled = %v, want nil", err)
	}
}

func TestContainerTailscaleUpStartsDetachedAndLogoutRuns(t *testing.T) {
	var started []string
	previous := startDetached
	startDetached = func(name string, args ...string) error {
		started = append([]string{name}, args...)
		return nil
	}
	t.Cleanup(func() { startDetached = previous })

	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: t.TempDir(), TailscaleBin: "/x/tailscale"})
	if err := executor.Execute(context.Background(), TailscaleUp); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/x/tailscale", "up"}; !slices.Equal(started, want) {
		t.Fatalf("startDetached got %#v, want %#v", started, want)
	}
	if err := executor.Execute(context.Background(), TailscaleLogout); err != nil {
		t.Fatal(err)
	}
	if want := []string{"/x/tailscale", "logout"}; !slices.Equal(runner.got()[0], want) {
		t.Fatalf("logout ran %#v, want %#v", runner.got()[0], want)
	}
}

func TestContainerServiceLoopTouchesOnlyEnabledManagedServices(t *testing.T) {
	dir := t.TempDir()
	makeServiceDirs(t, dir, "automation", "shelly", "ha-nina", "ha-Foo", "ha-", "s6rc-oneshot-runner", "tuya")
	if err := os.WriteFile(filepath.Join(dir, "ha-x"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shelly", "down"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		action Action
		verb   string
	}{
		{StopServices, "-d"},
		{StartServices, "-u"},
		{RestartServices, "-r"},
	}
	for _, tc := range cases {
		runner := &containerRunner{}
		executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})
		if err := executor.Execute(context.Background(), tc.action); err != nil {
			t.Fatalf("Execute(%s) = %v, want nil", tc.action, err)
		}
		want := [][]string{
			{"s6-svc", tc.verb, filepath.Join(dir, "automation")},
			{"s6-svc", tc.verb, filepath.Join(dir, "ha-nina")},
			{"s6-svc", tc.verb, filepath.Join(dir, "tuya")},
		}
		if got := runner.got(); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Fatalf("Execute(%s) ran %#v, want %#v", tc.action, got, want)
		}
	}
}

func TestContainerServiceLoopContinuesAfterAFailure(t *testing.T) {
	dir := t.TempDir()
	makeServiceDirs(t, dir, "automation", "ha-nina")
	runner := &containerRunner{failFor: filepath.Join(dir, "automation")}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})

	err := executor.Execute(context.Background(), StartServices)
	if err == nil || !strings.Contains(err.Error(), "automation") {
		t.Fatalf("Execute(StartServices) = %v, want an error naming automation", err)
	}
	if got := runner.got(); len(got) != 2 || got[1][2] != filepath.Join(dir, "ha-nina") {
		t.Fatalf("calls = %#v, want ha-nina started after the failure", got)
	}
}

func TestContainerRestartServiceNeedsAnEnabledService(t *testing.T) {
	dir := t.TempDir()
	makeServiceDirs(t, dir, "shelly", "battery-soc")
	if err := os.WriteFile(filepath.Join(dir, "shelly", "down"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})

	for _, key := range []string{"shelly", "trucki"} {
		if err := executor.RestartService(context.Background(), key); !errors.Is(err, ErrServiceNotEnabled) {
			t.Fatalf("RestartService(%s) = %v, want ErrServiceNotEnabled", key, err)
		}
	}
	if got := runner.got(); len(got) != 0 {
		t.Fatalf("disabled services ran %#v, want no calls", got)
	}

	if err := executor.RestartService(context.Background(), "battery_soc"); err != nil {
		t.Fatal(err)
	}
	want := []string{"s6-svc", "-r", filepath.Join(dir, "battery-soc")}
	if got := runner.got(); len(got) != 1 || !slices.Equal(got[0], want) {
		t.Fatalf("RestartService(battery_soc) ran %#v, want %#v", got, want)
	}
}

func TestContainerApplyAppConfigReplacesTheConfigWithBackup(t *testing.T) {
	dataDir := t.TempDir()
	cfgDir := t.TempDir()
	configPath := filepath.Join(cfgDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"a":1}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, StagedAppConfigName), []byte(`{"a":2}`), 0o640); err != nil {
		t.Fatal(err)
	}
	executor := NewContainerExecutor(&containerRunner{}, ContainerOptions{
		ServiceDir: t.TempDir(),
		ConfigPath: configPath,
		DataDir:    dataDir,
	})
	if err := executor.Execute(context.Background(), ApplyAppConfig); err != nil {
		t.Fatalf("Execute(ApplyAppConfig) = %v, want nil", err)
	}

	got, _ := os.ReadFile(configPath)
	if string(got) != `{"a":2}` {
		t.Fatalf("config = %q, want the staged content", got)
	}
	bak, err := os.ReadFile(filepath.Join(cfgDir, ".config.json.bak"))
	if err != nil || string(bak) != `{"a":1}` {
		t.Fatalf("backup = %q, %v, want the old content", bak, err)
	}
	info, err := os.Stat(filepath.Join(cfgDir, ".config.json.bak"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, %v, want 0600", info, err)
	}
}

func TestContainerApplyAppConfigRejectsBadStagedFiles(t *testing.T) {
	bad := map[string]func(t *testing.T) []byte{
		"missing": nil,
		"empty":   func(*testing.T) []byte { return []byte("") },
		"too big": func(*testing.T) []byte { return []byte("{" + strings.Repeat(" ", 65536)) },
		"array":   func(*testing.T) []byte { return []byte("[1]") },
		"broken":  func(*testing.T) []byte { return []byte("{kaputt") },
	}
	for name, gen := range bad {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			cfgDir := t.TempDir()
			configPath := filepath.Join(cfgDir, "config.json")
			if err := os.WriteFile(configPath, []byte(`{"a":1}`), 0o640); err != nil {
				t.Fatal(err)
			}
			if gen != nil {
				body := gen(t)
				if name == "too big" {
					body = append(body, []byte("}")...)
				}
				if err := os.WriteFile(filepath.Join(dataDir, StagedAppConfigName), body, 0o640); err != nil {
					t.Fatal(err)
				}
			}
			executor := NewContainerExecutor(&containerRunner{}, ContainerOptions{
				ServiceDir: t.TempDir(),
				ConfigPath: configPath,
				DataDir:    dataDir,
			})
			if err := executor.Execute(context.Background(), ApplyAppConfig); err == nil {
				t.Fatal("Execute(ApplyAppConfig) = nil, want an error")
			}
			got, _ := os.ReadFile(configPath)
			if string(got) != `{"a":1}` {
				t.Fatalf("config changed to %q", got)
			}
			if _, err := os.Stat(filepath.Join(cfgDir, ".config.json.bak")); !os.IsNotExist(err) {
				t.Fatalf("backup exists after a rejected file: %v", err)
			}
		})
	}
}

func TestContainerRefusesHostActions(t *testing.T) {
	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: t.TempDir()})
	for _, action := range []Action{Reboot, Poweroff, ApplyBridgeConfig, ApplyMQTTPassword} {
		if err := executor.Execute(context.Background(), action); !errors.Is(err, ErrNotAvailable) {
			t.Fatalf("Execute(%s) = %v, want ErrNotAvailable", action, err)
		}
	}
	if _, err := executor.Storage(context.Background(), "unmount", ""); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("Storage(unmount) = %v, want ErrNotAvailable", err)
	}
	if err := executor.SetTimezone(context.Background(), "Europe/Berlin"); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("SetTimezone = %v, want ErrNotAvailable", err)
	}
	if got := runner.got(); len(got) != 0 {
		t.Fatalf("host actions ran %#v, want no calls", got)
	}
}

func TestContainerSharesTheBusyLock(t *testing.T) {
	dir := t.TempDir()
	makeServiceDirs(t, dir, "automation")
	runner := &blockingRunner{release: make(chan struct{}), started: make(chan struct{})}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = executor.Execute(context.Background(), RestartMosquitto)
	}()
	<-runner.started

	if err := executor.RestartService(context.Background(), "automation"); !errors.Is(err, ErrBusy) {
		t.Fatalf("RestartService(automation) while restart-mosquitto runs = %v, want ErrBusy", err)
	}

	close(runner.release)
	wg.Wait()
}

func TestContainerServiceLoopReturnsAnUnreadableDirectoryError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: file})
	if err := executor.Execute(context.Background(), StopServices); err == nil {
		t.Fatal("Execute(StopServices) on an unreadable directory = nil, want an error")
	}
	if got := runner.got(); len(got) != 0 {
		t.Fatalf("unreadable directory ran %#v, want no calls", got)
	}
}

func TestContainerServiceLoopWithoutDirectoryChecksOnlyFixedNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing")
	runner := &containerRunner{}
	executor := NewContainerExecutor(runner, ContainerOptions{ServiceDir: dir})
	if err := executor.Execute(context.Background(), StopServices); err != nil {
		t.Fatalf("Execute(StopServices) without directory = %v, want nil", err)
	}
	if got := runner.got(); len(got) != 0 {
		t.Fatalf("missing directory ran %#v, want no calls", got)
	}
}
