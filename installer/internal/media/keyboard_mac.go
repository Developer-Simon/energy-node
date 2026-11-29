package media

import "strings"

// macLayoutPrefix steht vor jeder macOS-Tastaturbelegung, z.B. com.apple.keylayout.German.
const macLayoutPrefix = "com.apple.keylayout."

// macLayouts ordnet die Namen der macOS-Tastaturbelegungen dem Layout der Form zu.
var macLayouts = map[string]string{
	"German": "de", "US": "us", "ABC": "us", "British": "gb", "British-PC": "gb",
	"French": "fr", "French-PC": "fr", "Swiss German": "ch", "Swiss French": "ch",
	"Italian": "it", "Italian-Pro": "it", "Spanish": "es", "Spanish-ISO": "es",
	"Dutch": "nl", "Swedish": "se", "Swedish-Pro": "se", "Danish": "dk",
	"Norwegian": "no", "Finnish": "fi", "Polish": "pl", "Polish Pro": "pl",
	"Czech": "cz", "Czech-QWERTY": "cz",
}

// keyboardFromMacLayout returns the layout of a macOS input source ID such as
// "com.apple.keylayout.German", or "" for unknown and non-layout sources.
func keyboardFromMacLayout(id string) string {
	name, ok := strings.CutPrefix(strings.TrimSpace(id), macLayoutPrefix)
	if !ok {
		return ""
	}
	return macLayouts[name]
}
