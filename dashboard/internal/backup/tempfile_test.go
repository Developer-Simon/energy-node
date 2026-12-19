package backup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Atomic writers create hidden temp files and rename them away. A walk that
// picks one up fails with "no such file" as soon as the writer finishes.
func tempFileNode(t *testing.T) Sources {
	t.Helper()
	data := t.TempDir()
	for rel, content := range map[string]string{
		"settings.json":              "{}",
		"energystats/2026-12.json":   "{}",
		"energystats/.month-1260405": "half",
	} {
		p := filepath.Join(data, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Sources{DataDir: data, DevicesDir: t.TempDir()}
}

func TestCreateSkipsTempFiles(t *testing.T) {
	var buf bytes.Buffer
	m, err := Create(context.Background(), tempFileNode(t), CreateOptions{Areas: map[Area]bool{AreaStats: true}}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Files["data/energystats/.month-1260405"]; ok {
		t.Errorf("temp file archived: %v", m.Files)
	}
	if _, ok := m.Files["data/energystats/2026-12.json"]; !ok {
		t.Errorf("month file missing: %v", m.Files)
	}
}

func TestLiveFilesSkipsTempFiles(t *testing.T) {
	files, err := liveFiles(tempFileNode(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := files["data/energystats/.month-1260405"]; ok {
		t.Errorf("temp file listed: %v", files)
	}
	if _, ok := files["data/energystats/2026-12.json"]; !ok {
		t.Errorf("month file missing: %v", files)
	}
}

func TestCopyTreeSkipsTempFiles(t *testing.T) {
	to := t.TempDir()
	if err := copyTree(filepath.Join(tempFileNode(t).DataDir, "energystats"), to); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(to, ".month-1260405")); !os.IsNotExist(err) {
		t.Errorf("temp file copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(to, "2026-12.json")); err != nil {
		t.Errorf("month file missing: %v", err)
	}
}
