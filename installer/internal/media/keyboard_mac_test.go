package media

import "testing"

func TestKeyboardFromMacLayout(t *testing.T) {
	cases := map[string]string{
		"com.apple.keylayout.German":       "de",
		"com.apple.keylayout.Swiss German": "ch",
		"com.apple.keylayout.Colemak":      "",
		"com.apple.inputmethod.Kotoeri":    "",
	}
	for in, want := range cases {
		if got := keyboardFromMacLayout(in); got != want {
			t.Errorf("keyboardFromMacLayout(%q) = %q, want %q", in, got, want)
		}
	}
}
