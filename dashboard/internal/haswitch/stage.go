package haswitch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/backup"
	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/haselect"
)

// stagedFile is one file the rewrite reads. name is the archive name, path
// the place it is read from and, when it changes, written to.
type stagedFile struct {
	name string
	path string
}

// walkTree lists the config and runtime files under dir, as Create would
// archive them from the tree of root. accept decides for each catalog entry
// whether this tree may supply it. A missing directory is no error.
func walkTree(root backup.Root, dir string, accept func(backup.Entry) bool) ([]stagedFile, error) {
	if dir == "" {
		return nil, nil
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var out []stagedFile
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Hidden files are temp files of atomic writers, as in the archive.
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		e, ok := backup.Lookup(root, rel)
		if !ok || (e.Class != backup.ClassConfig && e.Class != backup.ClassRuntime) {
			return nil
		}
		if accept != nil && !accept(e) {
			return nil
		}
		out = append(out, stagedFile{name: string(root) + "/" + rel, path: p})
		return nil
	})
	return out, err
}

// sortByName fixes the order of the files, so Preview and Transform merge
// their reports in the same sequence.
func sortByName(files []stagedFile) {
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
}

// Transform rewrites the staged backup in place. It walks staging/data and
// staging/devices, writes every changed file atomically and stores the Home
// Assistant selection as staging/data/ha_selection.json.
func Transform(staging string, m Mapping, sel haselect.File) (Report, error) {
	var files []stagedFile
	for _, root := range []backup.Root{backup.RootData, backup.RootDevices} {
		found, err := walkTree(root, filepath.Join(staging, string(root)), nil)
		if err != nil {
			return Report{}, err
		}
		files = append(files, found...)
	}
	sortByName(files)

	rep := newReport()
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", f.name, err)
		}
		out, fileRep, err := RewriteFile(f.name, data, m)
		if err != nil {
			return Report{}, err
		}
		rep.Merge(fileRep)
		if bytes.Equal(out, data) {
			continue
		}
		if err := config.AtomicWrite(f.path, out, 0o600); err != nil {
			return Report{}, fmt.Errorf("%s: %w", f.name, err)
		}
	}

	if sel.Devices == nil {
		sel.Devices = map[string]haselect.Decision{}
	}
	sel.Initialized = true
	selData, err := json.MarshalIndent(sel, "", "  ")
	if err != nil {
		return Report{}, fmt.Errorf("%s: %w", haselect.FileName, err)
	}
	selData = append(selData, '\n')
	if err := config.AtomicWrite(filepath.Join(staging, "data", haselect.FileName), selData, 0o600); err != nil {
		return Report{}, fmt.Errorf("%s: %w", haselect.FileName, err)
	}
	return rep, nil
}

// Preview reads the live files that Create would archive and returns the
// report that Transform gives for the same files. It writes nothing.
func Preview(src backup.Sources, m Mapping) (Report, error) {
	var files []stagedFile
	for _, t := range src.Trees() {
		t := t
		found, err := walkTree(t.Root, t.Dir, func(e backup.Entry) bool { return src.Accepts(t, e) })
		if err != nil {
			return Report{}, err
		}
		files = append(files, found...)
	}
	sortByName(files)

	rep := newReport()
	for _, f := range files {
		data, err := os.ReadFile(f.path)
		if err != nil {
			return Report{}, fmt.Errorf("%s: %w", f.name, err)
		}
		_, fileRep, err := RewriteFile(f.name, data, m)
		if err != nil {
			return Report{}, err
		}
		rep.Merge(fileRep)
	}
	return rep, nil
}
