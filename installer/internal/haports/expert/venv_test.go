package expert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/haports"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// writeLocal writes data to dir and returns it as a LocalFile whose SHA-256
// is the given hash, which may differ from the data on purpose.
func writeLocal(t *testing.T, dir, name string, data []byte, sum string) LocalFile {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return LocalFile{Path: path, SHA256: sum}
}

func TestEnsureVenvReuses(t *testing.T) {
	cache := t.TempDir()
	srcDir := t.TempDir()
	builderData := []byte("builder wheel")
	layerData := []byte("layer wheel")
	builder := writeLocal(t, srcDir, "builder.whl", builderData, sha256Hex(builderData))
	layer := writeLocal(t, srcDir, "energy_node_common.whl", layerData, sha256Hex(layerData))

	dir := filepath.Join(cache, "ha-expert", "venv-"+builder.SHA256[:12]+"-"+layer.SHA256[:12])
	want := venvPython(dir)
	if err := os.MkdirAll(filepath.Dir(want), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(want, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, venvMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	calls := 0
	run := func(context.Context, string, ...string) ([]byte, error) {
		calls++
		return nil, nil
	}
	got, err := EnsureVenv(context.Background(), PythonInfo{Path: "python3", Minor: 13}, cache, builder, layer, run)
	if err != nil {
		t.Fatalf("EnsureVenv: %v", err)
	}
	if got != want {
		t.Fatalf("venv python = %s, want %s", got, want)
	}
	if calls != 0 {
		t.Fatalf("existing venv was rebuilt with %d commands", calls)
	}
}

func TestEnsureVenvBuilderHashMismatch(t *testing.T) {
	cache := t.TempDir()
	srcDir := t.TempDir()
	layerData := []byte("layer wheel")
	layer := writeLocal(t, srcDir, "energy_node_common.whl", layerData, sha256Hex(layerData))
	// The file holds other bytes than the catalog hash promises.
	builder := writeLocal(t, srcDir, "builder.whl", []byte("tampered"), sha256Hex([]byte("original")))

	calls := 0
	run := func(context.Context, string, ...string) ([]byte, error) {
		calls++
		return nil, nil
	}
	_, err := EnsureVenv(context.Background(), PythonInfo{Path: "python3", Minor: 13}, cache, builder, layer, run)
	var hErr *haports.Error
	if !errors.As(err, &hErr) || hErr.Code != haports.CodeHashMismatch {
		t.Fatalf("err = %v, want %s", err, haports.CodeHashMismatch)
	}
	if calls != 0 {
		t.Fatalf("a venv was built from a tampered builder (%d commands)", calls)
	}
	entries, _ := os.ReadDir(filepath.Join(cache, "ha-expert"))
	if len(entries) != 0 {
		t.Fatalf("venv directory left behind after hash mismatch: %v", entries)
	}
}

func TestEnsureVenvInstallsNetworkPackages(t *testing.T) {
	cache := t.TempDir()
	srcDir := t.TempDir()
	builderData := []byte("builder wheel")
	layerData := []byte("layer wheel")
	builder := writeLocal(t, srcDir, "builder.whl", builderData, sha256Hex(builderData))
	layer := writeLocal(t, srcDir, "energy_node_common.whl", layerData, sha256Hex(layerData))

	var pipNetwork []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		// Creating the venv leaves its directory behind, as the real command does.
		if len(args) >= 3 && args[0] == "-m" && args[1] == "venv" {
			return nil, os.MkdirAll(args[2], 0o755)
		}
		// The network install is the pip call that names no local wheel.
		if len(args) >= 4 && args[1] == "pip" && args[2] == "install" && args[3] != "--no-index" {
			pipNetwork = args
		}
		return nil, nil
	}
	if _, err := EnsureVenv(context.Background(), PythonInfo{Path: "python3", Minor: 13}, cache, builder, layer, run); err != nil {
		t.Fatalf("EnsureVenv: %v", err)
	}
	want := []string{"setuptools", "wheel", "aiohttp", "paho-mqtt"}
	if len(pipNetwork) < len(want) || !slices.Equal(pipNetwork[len(pipNetwork)-len(want):], want) {
		t.Fatalf("network pip install = %v, want it to end with %v", pipNetwork, want)
	}
}

func TestEnsureVenvLocalWheelsWithoutDeps(t *testing.T) {
	cache := t.TempDir()
	srcDir := t.TempDir()
	builderData := []byte("builder wheel")
	layerData := []byte("layer wheel")
	builder := writeLocal(t, srcDir, "builder.whl", builderData, sha256Hex(builderData))
	layer := writeLocal(t, srcDir, "energy_node_common.whl", layerData, sha256Hex(layerData))

	var localInstall []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if len(args) >= 3 && args[0] == "-m" && args[1] == "venv" {
			return nil, os.MkdirAll(args[2], 0o755)
		}
		if len(args) >= 4 && args[1] == "pip" && args[2] == "install" && args[3] == "--no-index" {
			localInstall = args
		}
		return nil, nil
	}
	if _, err := EnsureVenv(context.Background(), PythonInfo{Path: "python3", Minor: 13}, cache, builder, layer, run); err != nil {
		t.Fatalf("EnsureVenv: %v", err)
	}
	want := []string{"-m", "pip", "install", "--no-index", "--no-deps", builder.Path, layer.Path}
	if !slices.Equal(localInstall, want) {
		t.Fatalf("local install = %v, want %v", localInstall, want)
	}
}
