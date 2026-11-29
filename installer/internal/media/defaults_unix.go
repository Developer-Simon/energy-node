//go:build linux || darwin

package media

import (
	"os"
	"strings"
)

// localTimezone returns the zone named by the /etc/localtime symlink, or "".
func localTimezone() string {
	target, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	const marker = "zoneinfo/"
	i := strings.Index(target, marker)
	if i < 0 {
		return ""
	}
	return target[i+len(marker):]
}
