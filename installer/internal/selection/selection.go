// Package selection reads, writes and applies selection.json (Vertrag 3):
// which optional steps of a bundle are active on a given node.
package selection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
)

// Selection mirrors selection.json. A step not mentioned counts as
// selected -- default "on" per E7 -- and Load returns an empty Selection
// for a missing file, which answers true for every step through the same
// rule. Core steps (Optional: false in the manifest) never consult this.
type Selection struct {
	Steps map[string]bool `json:"steps"`
	// HAPorts lists the Home Assistant port domains the operator selected,
	// sorted and without duplicates. A file without the field selects none.
	HAPorts []string `json:"ha_ports,omitempty"`
	// HAPortsExpert lists the expert-mode port domains (unsigned, built on
	// the PC). A domain here must not also be in HAPorts.
	HAPortsExpert []string `json:"ha_ports_expert,omitempty"`
	// ExpertDevices holds the device file each expert-mode port reads, by
	// domain. Every value is a non-empty JSON array of objects.
	ExpertDevices map[string]json.RawMessage `json:"ha_ports_expert_devices,omitempty"`
	// HAPortsExpertSources describes where an expert-mode port comes from,
	// by domain. A source without an entry in HAPortsExpert is dropped on save.
	HAPortsExpertSources map[string]ExpertSource `json:"ha_ports_expert_sources,omitempty"`
	// HAPortsExpertPolling holds the polling block of an expert-mode port, by
	// domain, as ValidatePolling checks it. An entry without a domain in
	// HAPortsExpert or a null entry is dropped on save.
	HAPortsExpertPolling map[string]json.RawMessage `json:"ha_ports_expert_polling,omitempty"`
}

// ExpertSource is the origin of an expert-mode port built from a HACS
// repository. ConfirmedCommit is the commit the operator confirmed, a save
// needs it to equal Commit.
type ExpertSource struct {
	Kind            string `json:"kind"`
	Repo            string `json:"repo"`
	Commit          string `json:"commit"`
	ConfirmedCommit string `json:"confirmed_commit"`
}

// Error is a selection that cannot be saved. Code is the stable error code
// the web UI shows.
type Error struct {
	Code   string
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// NormalizeHAPorts returns the port domains sorted, without duplicates and
// without blanks. It never returns nil, so the JSON view shows [] and not null.
func NormalizeHAPorts(ports []string) []string {
	seen := make(map[string]bool, len(ports))
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Load reads selection.json from path. A missing file is not an error.
func Load(path string) (*Selection, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Selection{Steps: map[string]bool{}}, nil
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var s Selection
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if s.Steps == nil {
		s.Steps = map[string]bool{}
	}
	s.HAPorts = NormalizeHAPorts(s.HAPorts)
	s.HAPortsExpert = NormalizeHAPorts(s.HAPortsExpert)
	return &s, nil
}

// Save writes the selection to path, creating its parent directory if
// needed. It refuses a selection with a conflicting or invalid expert-mode
// entry before anything is written.
func Save(path string, s *Selection) error {
	normalized, err := normalize(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	raw, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding selection: %w", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// Validate checks a selection the way Save does and returns the normalized
// copy. It does not write anything.
func Validate(s *Selection) (*Selection, error) {
	return normalize(s)
}

// normalize returns a copy of s with sorted port lists, after checking the
// expert-mode entries. The caller's selection is not changed.
func normalize(s *Selection) (*Selection, error) {
	out := *s
	out.HAPorts = NormalizeHAPorts(s.HAPorts)
	out.HAPortsExpert = NormalizeHAPorts(s.HAPortsExpert)

	curated := make(map[string]bool, len(out.HAPorts))
	for _, d := range out.HAPorts {
		curated[d] = true
	}
	for _, d := range out.HAPortsExpert {
		if curated[d] {
			return nil, &Error{Code: "HA_PORT_CONFLICT", Detail: d}
		}
	}

	for domain, raw := range s.ExpertDevices {
		if !validDevices(raw) {
			return nil, &Error{Code: "HA_EXPERT_DEVICES_INVALID", Detail: domain}
		}
	}

	expert := make(map[string]bool, len(out.HAPortsExpert))
	for _, d := range out.HAPortsExpert {
		expert[d] = true
	}
	out.HAPortsExpertSources = nil
	for domain, src := range s.HAPortsExpertSources {
		if !expert[domain] {
			continue
		}
		if src.Kind == "hacs" && (src.Commit == "" || src.ConfirmedCommit != src.Commit) {
			return nil, &Error{Code: "HA_HACS_NOT_CONFIRMED", Detail: domain}
		}
		if out.HAPortsExpertSources == nil {
			out.HAPortsExpertSources = map[string]ExpertSource{}
		}
		out.HAPortsExpertSources[domain] = src
	}

	out.HAPortsExpertPolling = nil
	for domain, raw := range s.HAPortsExpertPolling {
		if !expert[domain] || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			continue
		}
		if ValidatePolling(raw) != nil {
			return nil, &Error{Code: "HA_EXPERT_POLLING_INVALID", Detail: domain}
		}
		if out.HAPortsExpertPolling == nil {
			out.HAPortsExpertPolling = map[string]json.RawMessage{}
		}
		out.HAPortsExpertPolling[domain] = raw
	}
	return &out, nil
}

// validDevices reports whether raw is a JSON array of objects with at least
// one entry.
func validDevices(raw json.RawMessage) bool {
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return false
	}
	return len(items) > 0
}

// SameExpertDevices reports whether two device files hold the same JSON,
// whatever their whitespace.
func SameExpertDevices(a, b json.RawMessage) bool {
	var ca, cb bytes.Buffer
	if json.Compact(&ca, a) != nil || json.Compact(&cb, b) != nil {
		return bytes.Equal(a, b)
	}
	return bytes.Equal(ca.Bytes(), cb.Bytes())
}

// Selected reports whether the given step id should run. A step not
// mentioned is selected -- the same rule bootstrap's own step_selected
// applies (scripts/bootstrap/lib/step.sh, Plan A-II Task 6).
func (s *Selection) Selected(stepID string) bool {
	if v, ok := s.Steps[stepID]; ok {
		return v
	}
	return true
}

// DefaultFor builds the initial selection for a fresh install from the
// manifest's own per-step defaults. Plan C's configuration screen starts
// from this and lets the operator change it before the first run.
func DefaultFor(manifest *bundle.Manifest) *Selection {
	s := &Selection{Steps: map[string]bool{}, HAPorts: []string{}}
	for _, step := range manifest.Steps {
		if step.Optional {
			s.Steps[step.ID] = step.Default
		}
	}
	return s
}
