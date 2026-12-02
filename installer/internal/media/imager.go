package media

import (
	"context"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// ImagerKind tells whether the Raspberry Pi Imager runs as a native binary or as a Flatpak.
type ImagerKind string

const (
	ImagerNative  ImagerKind = "native"
	ImagerFlatpak ImagerKind = "flatpak"
	ImagerWindows ImagerKind = "windows"
	ImagerMac     ImagerKind = "macos"
)

// FlatpakID is the Flatpak application ID of the Raspberry Pi Imager.
const FlatpakID = "org.raspberrypi.rpi-imager"

// Imager is a located Raspberry Pi Imager.
type Imager struct {
	Kind    ImagerKind
	Path    string
	Version string
}

// Env wraps the system calls so tests can replace them.
type Env struct {
	LookPath func(string) (string, error) // exec.LookPath
	Output   func(ctx context.Context, name string, args ...string) ([]byte, error)
}

var imagerVersionRe = regexp.MustCompile(`Raspberry Pi Imager v([0-9][0-9.]*)`)

// FindImager looks for "rpi-imager" in PATH first and falls back to the Flatpak.
// The version is read from the "Raspberry Pi Imager vX.Y.Z" line of "--version".
// ok is false if neither is available.
func FindImager(ctx context.Context, env Env) (im Imager, ok bool) {
	if path, err := env.LookPath("rpi-imager"); err == nil {
		return Imager{Kind: ImagerNative, Path: path, Version: imagerVersion(ctx, env, path, "--version")}, true
	}
	if _, err := env.Output(ctx, "flatpak", "info", FlatpakID); err == nil {
		version := imagerVersion(ctx, env, "flatpak", "run", "--command=rpi-imager", FlatpakID, "--version")
		return Imager{Kind: ImagerFlatpak, Path: "flatpak", Version: version}, true
	}
	return Imager{}, false
}

// imagerVersion runs a version command and returns the version from its output, or "".
func imagerVersion(ctx context.Context, env Env, name string, args ...string) string {
	out, err := env.Output(ctx, name, args...)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		if m := imagerVersionRe.FindStringSubmatch(line); m != nil {
			return m[1]
		}
	}
	return ""
}

// TooOld reports whether the imager is too old to use, or its version is unknown.
// Outside macOS that means major version below 2. On macOS 2.0.11.1 hangs when it is
// ejected (issue #1748), so 2.0.12 is the minimum there.
func (im Imager) TooOld() bool {
	if im.Kind == ImagerMac {
		return versionLess(im.Version, "2.0.12")
	}
	major, _, _ := strings.Cut(im.Version, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return true
	}
	return n < 2
}

// WriteArgs describes one imager write run.
type WriteArgs struct {
	Image, Drive                      string
	UserData, NetworkConfig, FirstRun string   // paths, empty = not set
	SystemDrive                       bool     // --enable-writing-system-drives
	ReadDirs                          []string // for Flatpak --filesystem=<dir>:ro
}

// Command returns the program and arguments that write the image with this imager.
// The native binary runs through pkexec, the Flatpak grants read access to ReadDirs
// and gets the device through udisks2.
func (im Imager) Command(a WriteArgs) (name string, args []string) {
	var flags []string
	if a.SystemDrive {
		flags = append(flags, "--enable-writing-system-drives")
	}
	if a.UserData != "" {
		flags = append(flags, "--cloudinit-userdata", a.UserData)
	}
	if a.NetworkConfig != "" {
		flags = append(flags, "--cloudinit-networkconfig", a.NetworkConfig)
	}
	if a.FirstRun != "" {
		flags = append(flags, "--first-run-script", a.FirstRun)
	}

	if im.Kind == ImagerFlatpak {
		args = []string{"run"}
		for _, dir := range a.ReadDirs {
			args = append(args, "--filesystem="+dir+":ro")
		}
		args = append(args, "--command=rpi-imager", FlatpakID, "--cli")
		args = append(args, flags...)
		args = append(args, a.Image, a.Drive)
		return "flatpak", args
	}

	if im.Kind == ImagerWindows || im.Kind == ImagerMac {
		args = []string{"--cli"}
		args = append(args, flags...)
		args = append(args, a.Image, a.Drive)
		return im.Path, args
	}

	args = []string{im.Path, "--cli"}
	args = append(args, flags...)
	args = append(args, a.Image, a.Drive)
	return "pkexec", args
}

// WinEnv wraps the Windows system calls so tests can replace them.
type WinEnv struct {
	Getenv      func(string) string
	Exists      func(string) bool
	FileVersion func(string) (string, error)
}

// FindWindowsImager returns the first installed rpi-imager.exe from the known install
// locations. A location whose environment variable is empty is skipped. Its version comes
// from the file's version resource, trimmed to three parts. ok is false if none exists.
func FindWindowsImager(env WinEnv) (im Imager, ok bool) {
	candidates := []struct{ variable, sub string }{
		{"ProgramFiles", `\Raspberry Pi Ltd\Imager\rpi-imager.exe`},
		{"ProgramFiles", `\Raspberry Pi Imager\rpi-imager.exe`},
		{"ProgramFiles(x86)", `\Raspberry Pi Imager\rpi-imager.exe`},
		{"LOCALAPPDATA", `\Programs\Raspberry Pi Imager\rpi-imager.exe`},
	}
	for _, c := range candidates {
		base := env.Getenv(c.variable)
		if base == "" {
			continue
		}
		path := base + c.sub
		if !env.Exists(path) {
			continue
		}
		version, err := env.FileVersion(path)
		if err != nil {
			version = ""
		}
		return Imager{Kind: ImagerWindows, Path: path, Version: trimVersion(version)}, true
	}
	return Imager{}, false
}

// MacEnv wraps the macOS system calls so tests can replace them.
type MacEnv struct {
	Home         string
	Exists       func(string) bool
	PlistVersion func(plist string) (string, error)
}

// FindMacImager returns the first installed Raspberry Pi Imager app, looking in /Applications
// and then in the user's Applications folder. An empty Home skips the user folder. The version
// comes from the app's Info.plist, without a leading "v". ok is false if no app exists.
func FindMacImager(env MacEnv) (im Imager, ok bool) {
	apps := []string{"/Applications/Raspberry Pi Imager.app"}
	if env.Home != "" {
		apps = append(apps, path.Join(env.Home, "Applications", "Raspberry Pi Imager.app"))
	}
	for _, app := range apps {
		if !env.Exists(app) {
			continue
		}
		version, err := env.PlistVersion(path.Join(app, "Contents", "Info.plist"))
		if err != nil {
			version = ""
		}
		version = strings.TrimPrefix(strings.TrimSpace(version), "v")
		return Imager{Kind: ImagerMac, Path: path.Join(app, "Contents", "MacOS", "rpi-imager"), Version: version}, true
	}
	return Imager{}, false
}

// versionLess reports whether version a is lower than b. Versions compare number by number,
// and missing numbers count as 0. An empty or non-numeric version is lower than any valid one.
func versionLess(a, b string) bool {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return !okA && okB
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// parseVersion splits a dotted version into numbers. ok is false if it is empty or has a non-numeric part.
func parseVersion(v string) (parts []int, ok bool) {
	if v == "" {
		return nil, false
	}
	for _, s := range strings.Split(v, ".") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	return parts, true
}

// trimVersion cuts a four part file version such as "2.0.12.0" to "2.0.12".
func trimVersion(version string) string {
	parts := strings.Split(version, ".")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	return strings.Join(parts, ".")
}
