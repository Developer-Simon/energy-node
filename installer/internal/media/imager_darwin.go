//go:build darwin

package media

import (
	"context"
	"os"
	"os/exec"
	"time"
)

// LocateMacImager finds the installed Raspberry Pi Imager on macOS. It reads the version from
// Info.plist and never starts the imager.
func LocateMacImager() (Imager, bool) {
	home, _ := os.UserHomeDir()
	return FindMacImager(MacEnv{
		Home:         home,
		Exists:       fileExists,
		PlistVersion: plistVersion,
	})
}

// plistVersion returns the CFBundleShortVersionString of an Info.plist.
func plistVersion(plist string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", plist).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
