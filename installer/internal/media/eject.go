package media

import (
	"context"
	"fmt"
	"regexp"
)

var driveNameRe = regexp.MustCompile(`^[A-Z]:$`)

// ejectScript returns the PowerShell script that ejects the volume with the
// drive letter name such as "E:", like "Eject" in the Explorer. ok is false for
// every other name.
func ejectScript(name string) (script string, ok bool) {
	if !driveNameRe.MatchString(name) {
		return "", false
	}
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$item = (New-Object -ComObject Shell.Application).Namespace(17).ParseName('%[1]s')
if ($null -eq $item) { exit 0 }
$item.InvokeVerb('Eject')
for ($i = 0; $i -lt 20; $i++) { if (-not (Test-Path '%[1]s\')) { exit 0 }; Start-Sleep -Milliseconds 250 }
[Console]::Error.WriteLine('%[1]s is still mounted')
exit 1`, name), true
}

// ejectDrive lists the drives again, because the written medium has new drive
// letters, and runs the eject script for each letter of the same drive.
func ejectDrive(ctx context.Context, d Drive,
	list func(context.Context) ([]Drive, error),
	run func(ctx context.Context, script string) error) error {
	drives, err := list(ctx)
	if err != nil {
		return err
	}
	for _, x := range drives {
		if x.Path != d.Path || x.Model != d.Model || x.Size != d.Size {
			continue
		}
		for _, p := range x.Partitions {
			script, ok := ejectScript(p.Name)
			if !ok {
				continue
			}
			if err := run(ctx, script); err != nil {
				return err
			}
		}
		return nil
	}
	return ErrDriveGone
}
