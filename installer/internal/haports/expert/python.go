// Package expert prepares the PC side of the expert mode for Home Assistant
// ports: it finds a Python that can build a port and keeps a builder venv
// for it in the cache.
package expert

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// minPythonMinor is the oldest Python 3 minor version that runs the builder.
const minPythonMinor = 12

// ErrNoPython means no Python 3.12 or newer runs on this PC.
var ErrNoPython = errors.New("no Python 3.12 or newer found")

// Runner runs a command and returns its combined output. Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs a command on this PC.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// PythonInfo is a Python interpreter found on the PC. Args come before any
// further arguments, for example "-3" for the Windows py launcher.
type PythonInfo struct {
	Path    string
	Args    []string
	Version string
	Minor   int
}

// versionScript prints the interpreter version as major.minor.patch.
const versionScript = "import sys;print('%d.%d.%d'%sys.version_info[:3])"

// FindPython returns the first Python 3.12 or newer that runs on this PC.
func FindPython(ctx context.Context, run Runner) (PythonInfo, error) {
	return findPython(ctx, run, runtime.GOOS)
}

// findPython takes the operating system as a parameter so tests can cover
// the Windows launcher on any host.
func findPython(ctx context.Context, run Runner, goos string) (PythonInfo, error) {
	type candidate struct {
		name string
		args []string
	}
	cands := []candidate{{"python3", nil}, {"python", nil}}
	if goos == "windows" {
		cands = []candidate{{"py", []string{"-3"}}, {"python", nil}}
	}

	tooOld := ""
	for _, c := range cands {
		args := append(append([]string{}, c.args...), "-c", versionScript)
		out, err := run(ctx, c.name, args...)
		if err != nil {
			continue
		}
		ver := strings.TrimSpace(string(out))
		var major, minor, patch int
		if _, err := fmt.Sscanf(ver, "%d.%d.%d", &major, &minor, &patch); err != nil || major != 3 {
			continue
		}
		if minor < minPythonMinor {
			if tooOld == "" {
				tooOld = ver
			}
			continue
		}
		return PythonInfo{Path: c.name, Args: c.args, Version: ver, Minor: minor}, nil
	}
	if tooOld != "" {
		return PythonInfo{}, fmt.Errorf("%w: found Python %s", ErrNoPython, tooOld)
	}
	return PythonInfo{}, fmt.Errorf("%w: no Python command runs", ErrNoPython)
}
