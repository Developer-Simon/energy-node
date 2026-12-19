// Package writehold keeps the dashboard from changing files while a drive job
// copies them. A job holds the paths it copies, the stores ask before every
// write and keep their data in memory while the answer is ErrHeld.
package writehold

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
)

// ErrHeld reports that the target is held. The write did not happen.
var ErrHeld = errors.New("writehold: writes are held by a drive job")

type entry struct{ paths []string }

var (
	// mu is read-locked for the duration of every write, so Hold returns only
	// after the writes in flight are done.
	mu    sync.RWMutex
	holds = map[*entry]struct{}{}
)

// Hold blocks writes to the paths and to everything below them until release
// is called. release may be called more than once.
func Hold(paths ...string) (release func()) {
	e := &entry{}
	for _, p := range paths {
		e.paths = append(e.paths, filepath.Clean(p))
	}
	mu.Lock()
	defer mu.Unlock()
	holds[e] = struct{}{}
	return func() {
		mu.Lock()
		defer mu.Unlock()
		delete(holds, e)
	}
}

// Do runs write, which changes target, unless target is held.
func Do(target string, write func() error) error {
	mu.RLock()
	defer mu.RUnlock()
	target = filepath.Clean(target)
	for e := range holds {
		for _, p := range e.paths {
			if target == p || strings.HasPrefix(target, p+string(filepath.Separator)) {
				return ErrHeld
			}
		}
	}
	return write()
}
