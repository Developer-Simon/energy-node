package expert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Developer-Simon/energy-node-installer/internal/haports"
)

// venvMarker is written last, after every install step succeeded, so an
// interrupted build is never reused.
const venvMarker = "installed.ok"

// LocalFile is a file already on disk with the SHA-256 it must have.
type LocalFile struct {
	Path   string
	SHA256 string
}

// EnsureVenv returns the Python of a builder venv that holds the builder
// wheel, the layer wheel, aiohttp and paho-mqtt for the pretest. The venv lives under
// cacheDir and is reused while both wheel hashes stay the same.
func EnsureVenv(ctx context.Context, py PythonInfo, cacheDir string, builder, layer LocalFile, run Runner) (string, error) {
	if len(builder.SHA256) < 12 || len(layer.SHA256) < 12 {
		return "", errors.New("builder or layer has no SHA-256")
	}
	dir := filepath.Join(cacheDir, "ha-expert", "venv-"+builder.SHA256[:12]+"-"+layer.SHA256[:12])
	vpy := venvPython(dir)
	if fileExists(filepath.Join(dir, venvMarker)) && fileExists(vpy) {
		return vpy, nil
	}
	if err := checkSHA256(builder); err != nil {
		return "", err
	}
	if err := checkSHA256(layer); err != nil {
		return "", err
	}

	// A half built venv from an earlier run is removed before the new build.
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(dir)
		}
	}()

	create := append(append([]string{}, py.Args...), "-m", "venv", dir)
	if out, err := run(ctx, py.Path, create...); err != nil {
		return "", commandError("create venv", err, out)
	}
	// --no-deps: energy_node_common requires paho-mqtt, which is not in the
	// venv yet and cannot come from the local wheels, so the dependencies
	// are installed from the network below.
	if out, err := run(ctx, vpy, "-m", "pip", "install", "--no-index", "--no-deps", builder.Path, layer.Path); err != nil {
		return "", commandError("install builder wheels", err, out)
	}
	// energy_node_common imports paho-mqtt (slave.py), so it is needed next
	// to aiohttp for the pretest. The builder runs `pip wheel
	// --no-build-isolation`, which needs setuptools and wheel in this venv.
	if out, err := run(ctx, vpy, "-m", "pip", "install", "setuptools", "wheel", "aiohttp", "paho-mqtt"); err != nil {
		return "", commandError("install setuptools, wheel, aiohttp and paho-mqtt", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, venvMarker), nil, 0o644); err != nil {
		return "", err
	}
	done = true
	return vpy, nil
}

// venvPython is the interpreter inside a venv directory on this system.
func venvPython(dir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, "Scripts", "python.exe")
	}
	return filepath.Join(dir, "bin", "python")
}

// checkSHA256 fails with a hash mismatch when the file does not hold the
// bytes the catalog promised.
func checkSHA256(f LocalFile) error {
	file, err := os.Open(f.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return &haports.Error{Code: haports.CodeHashMismatch, Detail: filepath.Base(f.Path)}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// commandError keeps the last lines of the command output for the log.
func commandError(step string, err error, out []byte) error {
	text := strings.TrimSpace(string(out))
	if len(text) > 800 {
		text = text[len(text)-800:]
	}
	return fmt.Errorf("%s: %w: %s", step, err, text)
}
