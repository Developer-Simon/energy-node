// Package hacs loads and searches the HACS integration directory that the
// installer offers as a source for Home Assistant ports.
package hacs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// DirectoryURL is the public HACS directory, one object keyed by repository id.
const DirectoryURL = "https://data-v2.hacs.xyz/integration/data.json"

const (
	maxDirectoryBytes = 32 << 20
	cacheTTL          = 24 * time.Hour
	maxSearchLimit    = 50
)

// ErrOffline means the directory could not be fetched and no cache exists.
var ErrOffline = errors.New("HACS directory offline and no cache")

// ErrTooLarge means the directory response exceeds 32 MiB.
var ErrTooLarge = errors.New("HACS directory response too large")

// Getter fetches a URL and returns at most maxBytes bytes. It returns
// ErrTooLarge when the body is larger.
type Getter func(ctx context.Context, url string, maxBytes int64) ([]byte, error)

// Entry is one integration of the HACS directory.
type Entry struct {
	Repo        string
	Domain      string
	Name        string
	Description string
	Stars       int
	LastVersion string
	LastCommit  string
	Topics      []string
}

// Directory is the loaded HACS directory. Stale is true when the network was
// unreachable and an expired cache was used.
type Directory struct {
	Entries   []Entry
	Stale     bool
	FetchedAt time.Time
}

type rawEntry struct {
	FullName     string   `json:"full_name"`
	Domain       string   `json:"domain"`
	ManifestName string   `json:"manifest_name"`
	Description  string   `json:"description"`
	Stars        int      `json:"stargazers_count"`
	LastVersion  string   `json:"last_version"`
	LastCommit   string   `json:"last_commit"`
	Topics       []string `json:"topics"`
}

// DefaultGetter fetches over HTTP with a timeout. It is not used in tests.
func DefaultGetter(ctx context.Context, url string, maxBytes int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HACS directory: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

// Load returns the directory from the cache in <cacheDir>/ha-hacs/data.json
// while it is younger than 24 hours. Otherwise it fetches DirectoryURL and
// refreshes the cache. If the fetch fails, an expired cache is used with
// Stale set. Without any cache the result is ErrOffline.
func Load(ctx context.Context, cacheDir string, get Getter, now func() time.Time) (*Directory, error) {
	path := filepath.Join(cacheDir, "ha-hacs", "data.json")
	current := now()

	cached, cachedAt, cacheErr := readCache(path)
	if cacheErr == nil && current.Sub(cachedAt) < cacheTTL {
		return parseDirectory(cached, cachedAt, false)
	}

	data, err := get(ctx, DirectoryURL, maxDirectoryBytes)
	if errors.Is(err, ErrTooLarge) {
		return nil, ErrTooLarge
	}
	if err != nil {
		if cacheErr != nil {
			return nil, ErrOffline
		}
		return parseDirectory(cached, cachedAt, true)
	}
	if int64(len(data)) > maxDirectoryBytes {
		return nil, ErrTooLarge
	}

	// A failed cache write must not block the search, so the error is dropped.
	_ = writeCacheAtomic(path, data, current)
	return parseDirectory(data, current, false)
}

// Search returns up to limit entries matching q in name, domain, repo,
// description or topics, ignoring case. An exact domain match comes first,
// then more stars first. limit is capped at 50.
func (d *Directory) Search(q string, limit int) []Entry {
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	if limit <= 0 {
		return nil
	}
	needle := strings.ToLower(strings.TrimSpace(q))

	var hits []Entry
	for _, e := range d.Entries {
		if matches(e, needle) {
			hits = append(hits, e)
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		exactI := strings.EqualFold(hits[i].Domain, needle)
		exactJ := strings.EqualFold(hits[j].Domain, needle)
		if exactI != exactJ {
			return exactI
		}
		if hits[i].Stars != hits[j].Stars {
			return hits[i].Stars > hits[j].Stars
		}
		return hits[i].Repo < hits[j].Repo
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Find returns the entry for the repository "owner/name".
func (d *Directory) Find(repo string) (Entry, bool) {
	for _, e := range d.Entries {
		if strings.EqualFold(e.Repo, repo) {
			return e, true
		}
	}
	return Entry{}, false
}

func matches(e Entry, needle string) bool {
	if needle == "" {
		return true
	}
	fields := []string{e.Name, e.Domain, e.Repo, e.Description}
	fields = append(fields, e.Topics...)
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	return false
}

func parseDirectory(data []byte, fetchedAt time.Time, stale bool) (*Directory, error) {
	var raw map[string]rawEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("HACS directory: %w", err)
	}
	d := &Directory{Stale: stale, FetchedAt: fetchedAt}
	for _, r := range raw {
		if r.Domain == "" {
			continue
		}
		d.Entries = append(d.Entries, Entry{
			Repo:        r.FullName,
			Domain:      r.Domain,
			Name:        r.ManifestName,
			Description: r.Description,
			Stars:       r.Stars,
			LastVersion: r.LastVersion,
			LastCommit:  r.LastCommit,
			Topics:      r.Topics,
		})
	}
	sort.Slice(d.Entries, func(i, j int) bool { return d.Entries[i].Repo < d.Entries[j].Repo })
	return d, nil
}

// readCache returns the cached bytes and the time they were written (the file
// modification time).
func readCache(path string) ([]byte, time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	return data, info.ModTime(), nil
}

// writeCacheAtomic writes to a temp file in the same directory and renames it
// over path, so readers never see a partial file. The file modification time
// is set to stamp, which is the fetch time the cache age is measured from.
func writeCacheAtomic(path string, data []byte, stamp time.Time) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".data-*.json.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if err := os.Chtimes(tmpName, stamp, stamp); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
