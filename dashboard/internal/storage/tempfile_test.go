package storage

import (
	"os"
	"path/filepath"
	"testing"
)

// The first copy and verify of a drive job run while atomic writers are still
// busy, so their hidden temp files come and go under the walk.
func TestCopyAndVerifySkipTempFiles(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	write := func(name string) {
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("2026-12.json")
	write(".month-1")
	if err := copyTree(src, dst, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, ".month-1")); !os.IsNotExist(err) {
		t.Errorf("temp file copied: %v", err)
	}
	// A temp file that appears after the copy must not fail the check.
	write(".month-2")
	if err := verifyTree(src, dst, nil); err != nil {
		t.Errorf("verify: %v", err)
	}
	if n, _, err := walkFiles(src); err != nil || n != 1 {
		t.Errorf("walkFiles = %d, %v, want 1", n, err)
	}
}
