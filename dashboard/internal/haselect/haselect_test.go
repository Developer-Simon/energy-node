package haselect

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoadMissingFileIsEmpty(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Initialized() {
		t.Fatal("Initialized = true, want false")
	}
	if s.Taken("d1", "e1") {
		t.Fatal("Taken = true for empty store")
	}
}

func TestApplyTakesAndMarksInitialized(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if err := s.Apply(map[string]Decision{"d1": {State: StateTaken, Off: []string{"e2"}}}, now); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if !s.Initialized() {
		t.Fatal("Initialized = false after Apply")
	}
	if !s.Taken("d1", "e1") {
		t.Error("Taken(d1, e1) = false, want true")
	}
	if s.Taken("d1", "e2") {
		t.Error("Taken(d1, e2) = true, want false (abgewählt)")
	}
	info, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("mode = %o, want 600", mode)
	}
	reloaded := NewStore(dir)
	if err := reloaded.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reloaded.Initialized() || !reloaded.Taken("d1", "e1") || reloaded.Taken("d1", "e2") {
		t.Error("reloaded store does not match the applied selection")
	}
}

func TestApplyRejectsInvalid(t *testing.T) {
	cases := map[string]map[string]Decision{
		"unknown state":  {"d1": {State: "maybe"}},
		"empty key":      {"": {State: StateTaken}},
		"long key":       {strings.Repeat("k", 201): {State: StateTaken}},
		"off on ignored": {"d1": {State: StateIgnored, Off: []string{"e1"}}},
		"too many off": func() map[string]Decision {
			off := make([]string, 0, maxOffEntries+1)
			for i := 0; i <= maxOffEntries; i++ {
				off = append(off, fmt.Sprintf("e%d", i))
			}
			return map[string]Decision{"d1": {State: StateTaken, Off: off}}
		}(),
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s := NewStore(dir)
			err := s.Apply(changes, time.Now())
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Apply err = %v, want ErrInvalid", err)
			}
			if s.Initialized() || s.Version() != 0 {
				t.Error("rejected Apply changed the store")
			}
			if _, statErr := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(statErr) {
				t.Errorf("rejected Apply wrote a file, stat err = %v", statErr)
			}
		})
	}
}

func TestApplyWritesOnce(t *testing.T) {
	s := NewStore(t.TempDir())
	writes := 0
	s.write = func(path string, data []byte) error {
		writes++
		return atomicWrite(path, data)
	}
	changes := map[string]Decision{}
	for i := 0; i < 300; i++ {
		changes[fmt.Sprintf("d%d", i)] = Decision{State: StateTaken}
	}
	if err := s.Apply(changes, time.Now()); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if writes != 1 {
		t.Errorf("writes = %d, want 1", writes)
	}
}

func TestConcurrentApplyKeepsBoth(t *testing.T) {
	s := NewStore(t.TempDir())
	now := time.Now()
	var wg sync.WaitGroup
	for _, key := range []string{"d1", "d2"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			if err := s.Apply(map[string]Decision{key: {State: StateTaken}}, now); err != nil {
				t.Errorf("Apply(%s): %v", key, err)
			}
		}(key)
	}
	wg.Wait()
	for _, key := range []string{"d1", "d2"} {
		if _, ok := s.Decision(key); !ok {
			t.Errorf("decision for %s lost", key)
		}
	}
}

func TestApplyNormalizesOff(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Apply(map[string]Decision{"d1": {State: StateTaken, Off: []string{"b", "a", "a"}}}, time.Now()); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	d, ok := s.Decision("d1")
	if !ok {
		t.Fatal("Decision(d1) missing")
	}
	if len(d.Off) != 2 || d.Off[0] != "a" || d.Off[1] != "b" {
		t.Errorf("Off = %v, want [a b]", d.Off)
	}
}

func TestSnapshotIsDeepCopy(t *testing.T) {
	s := NewStore(t.TempDir())
	if err := s.Apply(map[string]Decision{"d1": {State: StateTaken, Off: []string{"a"}}}, time.Now()); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	snap := s.Snapshot()
	snap.Devices["d1"].Off[0] = "changed"
	snap.Devices["d2"] = Decision{State: StateIgnored}
	if !s.Taken("d1", "b") || s.Taken("d1", "a") {
		t.Error("changing the snapshot changed the store")
	}
	if _, ok := s.Decision("d2"); ok {
		t.Error("adding to the snapshot changed the store")
	}
	if data, err := json.Marshal(snap); err != nil || len(data) == 0 {
		t.Errorf("snapshot does not marshal: %v", err)
	}
}

func TestCorruptFileIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	original := []byte("{kaputt")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	s := NewStore(dir)
	if err := s.Load(); err == nil {
		t.Fatal("Load err = nil for corrupt file, want error")
	}
	if s.Initialized() {
		t.Error("Initialized = true after failed Load")
	}
	kept, err := os.ReadFile(path + ".corrupt")
	if err != nil {
		t.Fatalf("ReadFile .corrupt: %v", err)
	}
	if string(kept) != string(original) {
		t.Errorf(".corrupt = %q, want %q", kept, original)
	}
	info, err := os.Stat(path + ".corrupt")
	if err != nil {
		t.Fatalf("Stat .corrupt: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf(".corrupt mode = %o, want 600", mode)
	}
	if err := s.Apply(map[string]Decision{"d1": {State: StateTaken}}, time.Now()); err != nil {
		t.Fatalf("Apply after corrupt Load: %v", err)
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Errorf(".corrupt gone after Apply: %v", err)
	}
}
