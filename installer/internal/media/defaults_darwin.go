//go:build darwin

package media

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// HostDefaults reads time zone, keyboard and country from macOS. Missing values
// fall back to UTC, us and an empty country. WLAN fields stay empty.
func HostDefaults() Defaults {
	d := Defaults{Timezone: "UTC", Keyboard: "us"}
	if tz := localTimezone(); tz != "" {
		d.Timezone = tz
	}
	d.Timezones, d.ZoneCountries = embeddedZones()
	if kb := keyboardFromMacLayout(defaultsRead("com.apple.HIToolbox", "AppleCurrentKeyboardLayoutInputSourceID")); kb != "" {
		d.Keyboard = kb
	}
	d.Keyboards = keyboardChoices(d.Keyboard)
	d.WifiCountry = countryFromLocale(defaultsRead("-g", "AppleLocale"))
	return d
}

// defaultsRead runs `defaults read` with the given arguments and returns the
// trimmed output, or "" on error or after two seconds.
func defaultsRead(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "defaults", append([]string{"read"}, args...)...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
