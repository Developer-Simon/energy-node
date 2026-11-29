//go:build windows

package media

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

// EjectDrive ejects every volume of the drive d. It needs no administrator rights.
func EjectDrive(ctx context.Context, d Drive) error {
	return ejectDrive(ctx, d, ListDrives, func(ctx context.Context, script string) error {
		cmd := exec.CommandContext(ctx, "powershell.exe",
			"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
		hideWindow(cmd)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("media: eject: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
		}
		return nil
	})
}
