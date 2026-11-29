package media

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestEjectRunsOneScriptPerDriveLetterOfTheSameDrive(t *testing.T) {
	written := Drive{Path: `\\.\PhysicalDrive4`, Model: "Reader", Size: 4000, Removable: true}
	listed := written
	listed.Partitions = []Partition{{Name: "E:"}, {Name: "Partition 2"}, {Name: "F:"}}
	var scripts []string
	err := ejectDrive(context.Background(), written,
		func(context.Context) ([]Drive, error) { return []Drive{listed}, nil },
		func(_ context.Context, script string) error { scripts = append(scripts, script); return nil })
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) != 2 || !strings.Contains(scripts[0], "ParseName('E:')") || !strings.Contains(scripts[1], "ParseName('F:')") {
		t.Fatalf("scripts = %v", scripts)
	}
}

func TestEjectDoesNothingWhenTheDriveChanged(t *testing.T) {
	written := Drive{Path: `\\.\PhysicalDrive4`, Model: "Reader", Size: 4000, Removable: true}
	other := Drive{Path: written.Path, Model: "Other disk", Size: 9000, Partitions: []Partition{{Name: "D:"}}}
	ran := false
	err := ejectDrive(context.Background(), written,
		func(context.Context) ([]Drive, error) { return []Drive{other}, nil },
		func(context.Context, string) error { ran = true; return nil })
	if !errors.Is(err, ErrDriveGone) || ran {
		t.Fatalf("err = %v, ran = %v", err, ran)
	}
}

func TestEjectScriptRefusesAnythingButADriveLetter(t *testing.T) {
	for _, name := range []string{"Partition 1", "E", "e:", "E:'; Remove-Item x; '", ""} {
		if _, ok := ejectScript(name); ok {
			t.Errorf("%q accepted", name)
		}
	}
}
