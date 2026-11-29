package media

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func parseFile(t *testing.T, path string) []Progress {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []Progress
	if err := ParseImagerOutput(f, func(p Progress) { got = append(got, p) }); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestParseImagerOutputOk(t *testing.T) {
	got := parseFile(t, "testdata/imager-ok.txt")
	want := []Progress{
		{Phase: PhasePrepare, Message: "Opening drive..."},
		{Phase: PhasePrepare, Message: "Zero'ing out first and last MB of drive..."},
		{Phase: PhasePrepare, Message: "Opening image file..."},
		{Phase: PhasePrepare, Message: "Starting extraction..."},
		{Phase: PhaseWrite, Percent: 16},
		{Phase: PhaseWrite, Percent: 100},
		{Phase: PhaseVerify, Percent: 21},
		{Phase: PhaseDone},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestParseImagerOutputError(t *testing.T) {
	got := parseFile(t, "testdata/imager-error.txt")
	if len(got) == 0 {
		t.Fatal("no progress events")
	}
	last := got[len(got)-1]
	if last.Phase != PhaseError || last.Message != "Error writing to storage device" {
		t.Errorf("last = %+v", last)
	}
	if got[0].Phase != PhaseWrite || got[0].Percent != 45 {
		t.Errorf("first = %+v, want write 45", got[0])
	}
}

func TestParseImagerOutputWindowsRecording(t *testing.T) {
	counts := map[Phase]int{}
	for _, p := range parseFile(t, "testdata/imager-win-ok.txt") {
		counts[p.Phase]++
	}
	if counts[PhaseWrite] == 0 || counts[PhaseVerify] == 0 || counts[PhaseDone] != 1 || counts[PhaseError] != 0 {
		t.Fatalf("phase counts = %v, want write, verify, exactly one done and no error", counts)
	}
}

func TestParseImagerOutputCollectsAMultiLineError(t *testing.T) {
	out := "  Writing: [--->  ] 45 %\r\n" +
		"Error: Error writing to storage device.Some writes failed to complete. This could be caused by:\r\n" +
		"  • Bad sectors\r\n" +
		"\r\n" +
		"• A hardware failurePlease try again.\r\n" +
		"job process pid=1 C:\\x.exe\r\n"
	var got []Progress
	if err := ParseImagerOutput(strings.NewReader(out), func(p Progress) { got = append(got, p) }); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	want := "Error writing to storage device. Some writes failed to complete. This could be caused by: • Bad sectors • A hardware failure Please try again."
	if last.Phase != PhaseError || last.Message != want {
		t.Errorf("last = %+v\nwant message %q", last, want)
	}
	for _, p := range got[1:] {
		if p.Phase != PhaseError {
			t.Errorf("unexpected phase after the error: %+v", p)
		}
	}
}

func TestParseImagerOutputCutsALongError(t *testing.T) {
	out := "Error: x\n" + strings.Repeat("more text\n", 200)
	var last Progress
	if err := ParseImagerOutput(strings.NewReader(out), func(p Progress) { last = p }); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(last.Message)); n != maxErrorMessage {
		t.Errorf("length = %d, want %d", n, maxErrorMessage)
	}
}

func TestParseImagerOutputMacRecording(t *testing.T) {
	counts := map[Phase]int{}
	for _, p := range parseFile(t, "testdata/imager-mac-ok.txt") {
		counts[p.Phase]++
	}
	if counts[PhaseAuthorizing] != 1 || counts[PhaseAuthorized] != 1 || counts[PhaseWrite] == 0 || counts[PhaseVerify] == 0 || counts[PhaseDone] != 1 || counts[PhaseError] != 0 {
		t.Fatalf("phase counts = %v, want one authorizing, one authorized, write, verify, exactly one done and no error", counts)
	}
}

func TestParseImagerOutputMacDenied(t *testing.T) {
	// Nicht aufgezeichnet: die Zeilen sind aus dem Quellcode (macfile.cpp) gebaut.
	out := "Device path detected, using macOS authorization...\nAuthorization cancelled by user\n"
	var got []Progress
	if err := ParseImagerOutput(strings.NewReader(out), func(p Progress) { got = append(got, p) }); err != nil {
		t.Fatal(err)
	}
	counts := map[Phase]int{}
	for _, p := range got {
		counts[p.Phase]++
	}
	if counts[PhaseDenied] != 1 || counts[PhaseError] != 0 {
		t.Fatalf("got %+v, want exactly one denied and no error", got)
	}
}
