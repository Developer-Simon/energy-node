package systemactions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mqttPasswordMarker steht in keiner Fehlermeldung und in keiner Ausgabe.
const mqttPasswordMarker = "marker-mqtt-7f3a9c"

// mqttPasswordProbe merkt sich die Helper-Aufrufe und was zu dem Zeitpunkt in
// der Staging-Datei stand.
type mqttPasswordProbe struct {
	stagedPath string
	staged     []byte
	stagedMode os.FileMode
	calls      []Action
	err        error
}

func (p *mqttPasswordProbe) Execute(_ context.Context, action Action) error {
	p.calls = append(p.calls, action)
	info, err := os.Stat(p.stagedPath)
	if err == nil {
		p.stagedMode = info.Mode().Perm()
	}
	p.staged, _ = os.ReadFile(p.stagedPath)
	return p.err
}

// lockedDir legt ein Verzeichnis an, in das der Dienst nicht schreiben darf.
// Auf root greift die Sperre nicht, dann wird der Test uebersprungen.
func lockedDir(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("Rechtesperre wirkt fuer root nicht")
	}
	dir := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	return dir
}

// useMQTTPasswordTarget setzt den Helferpfad fuer den Test auf target.
func useMQTTPasswordTarget(t *testing.T, target string) {
	t.Helper()
	saved := mqttPasswordTarget
	mqttPasswordTarget = target
	t.Cleanup(func() { mqttPasswordTarget = saved })
}

func TestWriteMQTTPasswordWritesTheTargetDirectly(t *testing.T) {
	dataDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "mqtt.pw")
	probe := &mqttPasswordProbe{}

	if err := WriteMQTTPassword(context.Background(), probe, dataDir, target, "secret-pw"); err != nil {
		t.Fatal(err)
	}
	if len(probe.calls) != 0 {
		t.Fatalf("Helper lief bei direktem Schreibweg, calls = %v", probe.calls)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "secret-pw" {
		t.Fatalf("Ziel-Inhalt falsch")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("Modus = %v, want 0640", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dataDir, StagedMQTTPasswordName)); !os.IsNotExist(err) {
		t.Fatalf("Ablage nach direktem Schreiben vorhanden (%v)", err)
	}
}

func TestWriteMQTTPasswordUsesTheHelperOnPermissionError(t *testing.T) {
	dataDir := t.TempDir()
	useMQTTPasswordTarget(t, filepath.Join(lockedDir(t), "mqtt.pw"))
	stagedPath := filepath.Join(dataDir, StagedMQTTPasswordName)
	probe := &mqttPasswordProbe{stagedPath: stagedPath}

	if err := WriteMQTTPassword(context.Background(), probe, dataDir, mqttPasswordTarget, "secret-pw"); err != nil {
		t.Fatal(err)
	}
	if len(probe.calls) != 1 || probe.calls[0] != ApplyMQTTPassword {
		t.Fatalf("calls = %v, want [%s]", probe.calls, ApplyMQTTPassword)
	}
	if string(probe.staged) != "secret-pw" {
		t.Fatalf("Ablage beim Helper-Aufruf falsch")
	}
	if probe.stagedMode != 0o600 {
		t.Fatalf("Ablage-Modus = %v, want 0600", probe.stagedMode)
	}
	if _, err := os.Stat(stagedPath); !os.IsNotExist(err) {
		t.Fatalf("Ablage nicht entfernt (%v)", err)
	}
}

func TestWriteMQTTPasswordRemovesTheStagingFileWhenTheHelperFails(t *testing.T) {
	dataDir := t.TempDir()
	useMQTTPasswordTarget(t, filepath.Join(lockedDir(t), "mqtt.pw"))
	stagedPath := filepath.Join(dataDir, StagedMQTTPasswordName)
	want := errors.New("exit status 65")
	probe := &mqttPasswordProbe{stagedPath: stagedPath, err: want}

	err := WriteMQTTPassword(context.Background(), probe, dataDir, mqttPasswordTarget, "secret-pw")
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	if _, statErr := os.Stat(stagedPath); !os.IsNotExist(statErr) {
		t.Fatalf("Ablage nach Helper-Fehler nicht entfernt (%v)", statErr)
	}
}

func TestWriteMQTTPasswordRefusesAForeignTargetWithoutTheHelper(t *testing.T) {
	dataDir := t.TempDir()
	target := filepath.Join(lockedDir(t), "mqtt.pw")
	probe := &mqttPasswordProbe{stagedPath: filepath.Join(dataDir, StagedMQTTPasswordName)}

	err := WriteMQTTPassword(context.Background(), probe, dataDir, target, "secret-pw")
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v, want Rechtefehler", err)
	}
	if len(probe.calls) != 0 {
		t.Fatalf("Helper lief fuer einen fremden Zielpfad, calls = %v", probe.calls)
	}
	if strings.Contains(err.Error(), mqttPasswordMarker) || strings.Contains(err.Error(), "secret-pw") {
		t.Fatalf("Fehlertext enthaelt das Passwort: %v", err)
	}
}

func TestWriteMQTTPasswordRejectsAnEmptyPassword(t *testing.T) {
	dataDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "mqtt.pw")
	probe := &mqttPasswordProbe{}

	if err := WriteMQTTPassword(context.Background(), probe, dataDir, target, ""); err == nil {
		t.Fatal("erwartet Fehler bei leerem Passwort")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("Ziel bei leerem Passwort angelegt (%v)", err)
	}
	if len(probe.calls) != 0 {
		t.Fatalf("Helper lief bei leerem Passwort, calls = %v", probe.calls)
	}
}

func TestWriteMQTTPasswordRejectsAnEmptyDataDirOnTheHelperPath(t *testing.T) {
	useMQTTPasswordTarget(t, filepath.Join(lockedDir(t), "mqtt.pw"))
	probe := &mqttPasswordProbe{}

	if err := WriteMQTTPassword(context.Background(), probe, "", mqttPasswordTarget, "secret-pw"); err == nil {
		t.Fatal("erwartet Fehler bei leerem data_dir")
	}
	if len(probe.calls) != 0 {
		t.Fatalf("Helper lief ohne Ablage, calls = %v", probe.calls)
	}
}

func TestExecutorSupportsApplyMQTTPassword(t *testing.T) {
	runner := &recordingRunner{}
	executor := NewExecutor(runner, "/usr/local/sbin/energy-node-dashboard-system-action")
	if err := executor.Execute(context.Background(), ApplyMQTTPassword); err != nil {
		t.Fatalf("Execute(ApplyMQTTPassword) = %v, want nil", err)
	}
	if len(runner.args) != 3 || runner.args[2] != "apply-mqtt-password" {
		t.Fatalf("runner args = %#v, want the apply-mqtt-password verb", runner.args)
	}
}
