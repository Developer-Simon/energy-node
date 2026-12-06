package expert

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeRunner answers version probes from a map keyed by command name. A
// missing key behaves like a command that is not installed.
type fakeRunner struct {
	out   map[string]string
	calls []string
}

func (f *fakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	out, ok := f.out[name]
	if !ok {
		return nil, errors.New("not found")
	}
	return []byte(out + "\n"), nil
}

func TestFindPythonPrefersPython3(t *testing.T) {
	f := &fakeRunner{out: map[string]string{"python3": "3.13.1", "python": "3.12.8"}}
	py, err := findPython(context.Background(), f.run, "linux")
	if err != nil {
		t.Fatalf("findPython: %v", err)
	}
	if py.Path != "python3" || py.Version != "3.13.1" || py.Minor != 13 {
		t.Fatalf("got %+v, want python3 3.13.1", py)
	}
	if len(py.Args) != 0 {
		t.Fatalf("python3 needs no extra args, got %v", py.Args)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "python ") {
			t.Fatalf("python was probed although python3 works: %v", f.calls)
		}
	}
}

func TestFindPythonWindowsPyLauncher(t *testing.T) {
	f := &fakeRunner{out: map[string]string{"py": "3.12.8"}}
	py, err := findPython(context.Background(), f.run, "windows")
	if err != nil {
		t.Fatalf("findPython: %v", err)
	}
	if py.Path != "py" || len(py.Args) != 1 || py.Args[0] != "-3" || py.Minor != 12 {
		t.Fatalf("got %+v, want py -3 at 3.12", py)
	}
}

func TestFindPythonTooOld(t *testing.T) {
	f := &fakeRunner{out: map[string]string{"python3": "3.11.4", "python": "3.10.2"}}
	_, err := findPython(context.Background(), f.run, "linux")
	if !errors.Is(err, ErrNoPython) {
		t.Fatalf("err = %v, want ErrNoPython", err)
	}
	if !strings.Contains(err.Error(), "3.11.4") {
		t.Fatalf("error %q does not name the found version 3.11.4", err)
	}
}

func TestFindPythonNoneInstalled(t *testing.T) {
	f := &fakeRunner{out: map[string]string{}}
	_, err := findPython(context.Background(), f.run, "linux")
	if !errors.Is(err, ErrNoPython) {
		t.Fatalf("err = %v, want ErrNoPython", err)
	}
}
