// Package haselect speichert die Auswahl der Home-Assistant-Geräte: welche
// Geräte übernommen wurden, welche Entitäten davon abgewählt sind und welche
// ignoriert werden. Die Datei ha_selection.json liegt im Datenverzeichnis und
// wird atomar geschrieben.
package haselect

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// FileName ist der Name der Auswahldatei im Datenverzeichnis.
const FileName = "ha_selection.json"

// Zustände einer Geräte-Entscheidung.
const (
	StateTaken   = "taken"
	StateIgnored = "ignored"
)

const (
	maxKeyLen     = 200
	maxOffEntries = 5000
)

// ErrInvalid meldet eine Entscheidung, die nicht gespeichert werden darf.
var ErrInvalid = errors.New("haselect: invalid decision")

// Decision ist die Entscheidung für ein Gerät. Off listet die abgewählten
// Registry-IDs und ist nur bei StateTaken erlaubt.
type Decision struct {
	State string    `json:"state"`
	Off   []string  `json:"off,omitempty"`
	At    time.Time `json:"at"`
}

// File ist der Inhalt von ha_selection.json. Initialized wird nach der ersten
// erfolgreichen Übernahme gesetzt.
type File struct {
	Version     int                 `json:"version"`
	Initialized bool                `json:"initialized"`
	Devices     map[string]Decision `json:"devices"`
}

// Store hält die Auswahl im Speicher und schreibt sie bei jeder Änderung.
// mu schützt Lesen und Schreiben, damit parallele Apply-Aufrufe einander nicht
// überschreiben.
type Store struct {
	mu      sync.Mutex
	path    string
	cur     File
	version uint64
	// write ist die Schreib-Naht. Tests ersetzen sie, um Schreibvorgänge zu zählen.
	write func(path string, data []byte) error
}

// NewStore legt einen Store für das Datenverzeichnis an. Es wird nichts gelesen
// oder geschrieben, dafür sorgt Load.
func NewStore(dataDir string) *Store {
	return &Store{
		path:  filepath.Join(filepath.Clean(dataDir), FileName),
		cur:   emptyFile(),
		write: atomicWrite,
	}
}

// Load liest die Auswahl. Eine fehlende Datei ergibt eine leere, nicht
// initialisierte Auswahl. Kaputtes JSON oder ein Lesefehler wird zurückgegeben
// und lässt den bisherigen Stand unverändert.
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		s.cur = emptyFile()
		return nil
	}
	if err != nil {
		return fmt.Errorf("haselect: %s nicht lesbar: %w", FileName, err)
	}
	var loaded File
	if err := json.Unmarshal(data, &loaded); err != nil {
		// Die kaputte Datei bleibt als Kopie erhalten, damit das nächste Apply
		// die Auswahl nicht unwiederbringlich überschreibt.
		if cerr := s.write(s.path+".corrupt", data); cerr != nil {
			return fmt.Errorf("haselect: %s kaputtes JSON, Kopie fehlgeschlagen: %w", FileName, cerr)
		}
		return fmt.Errorf("haselect: %s kaputtes JSON, Kopie als %s.corrupt: %w", FileName, FileName, err)
	}
	if loaded.Devices == nil {
		loaded.Devices = map[string]Decision{}
	}
	s.cur = loaded
	return nil
}

// Initialized meldet, ob bereits eine Auswahl übernommen wurde.
func (s *Store) Initialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur.Initialized
}

// Decision liefert die Entscheidung für ein Gerät und ob es eine gibt.
func (s *Store) Decision(key string) (Decision, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.cur.Devices[key]
	if !ok {
		return Decision{}, false
	}
	return copyDecision(d), true
}

// Taken meldet, ob die Entität entityRegistryID zu einem übernommenen Gerät
// gehört und nicht abgewählt ist.
func (s *Store) Taken(key, entityRegistryID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.cur.Devices[key]
	if !ok || d.State != StateTaken {
		return false
	}
	for _, off := range d.Off {
		if off == entityRegistryID {
			return false
		}
	}
	return true
}

// Snapshot liefert eine tiefe Kopie des gesamten Inhalts.
func (s *Store) Snapshot() File {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := File{
		Version:     s.cur.Version,
		Initialized: s.cur.Initialized,
		Devices:     make(map[string]Decision, len(s.cur.Devices)),
	}
	for key, d := range s.cur.Devices {
		out.Devices[key] = copyDecision(d)
	}
	return out
}

// Version zählt jede erfolgreiche Apply hoch.
func (s *Store) Version() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Apply übernimmt die Entscheidungen in changes und schreibt die Datei genau
// einmal. Die Prüfung läuft vor dem Schreiben, bei einem Fehler bleibt alles
// unverändert. Geräte, die nicht in changes stehen, bleiben erhalten.
func (s *Store) Apply(changes map[string]Decision, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	next := File{
		Version:     1,
		Initialized: true,
		Devices:     make(map[string]Decision, len(s.cur.Devices)+len(changes)),
	}
	for key, d := range s.cur.Devices {
		next.Devices[key] = copyDecision(d)
	}
	for key, d := range changes {
		if err := validate(key, d); err != nil {
			return err
		}
		d = copyDecision(d)
		d.At = now.UTC()
		d.Off = normalize(d.Off)
		next.Devices[key] = d
	}
	total := 0
	for _, d := range next.Devices {
		total += len(d.Off)
	}
	if total > maxOffEntries {
		return fmt.Errorf("%w: mehr als %d abgewählte Einträge", ErrInvalid, maxOffEntries)
	}

	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("haselect: %w", err)
	}
	data = append(data, '\n')
	if err := s.write(s.path, data); err != nil {
		return fmt.Errorf("haselect: %s nicht geschrieben: %w", FileName, err)
	}
	s.cur = next
	s.version++
	return nil
}

func validate(key string, d Decision) error {
	if key == "" {
		return fmt.Errorf("%w: leerer Schlüssel", ErrInvalid)
	}
	if len(key) > maxKeyLen {
		return fmt.Errorf("%w: Schlüssel länger als %d Zeichen", ErrInvalid, maxKeyLen)
	}
	switch d.State {
	case StateTaken:
	case StateIgnored:
		if len(d.Off) > 0 {
			return fmt.Errorf("%w: ignoriertes Gerät %q hat abgewählte Einträge", ErrInvalid, key)
		}
	default:
		return fmt.Errorf("%w: unbekannter Zustand %q", ErrInvalid, d.State)
	}
	return nil
}

// normalize sortiert die Liste und entfernt Doppelte.
func normalize(off []string) []string {
	if len(off) == 0 {
		return nil
	}
	out := append([]string(nil), off...)
	sort.Strings(out)
	uniq := out[:1]
	for _, v := range out[1:] {
		if v != uniq[len(uniq)-1] {
			uniq = append(uniq, v)
		}
	}
	return uniq
}

func copyDecision(d Decision) Decision {
	if d.Off != nil {
		d.Off = append([]string(nil), d.Off...)
	}
	return d
}

func emptyFile() File {
	return File{Version: 1, Devices: map[string]Decision{}}
}

// atomicWrite schreibt über eine Temp-Datei und benennt sie danach um, damit
// ein Absturz nie eine halb geschriebene Datei hinterlässt.
func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ha_selection-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(name, 0600)
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
