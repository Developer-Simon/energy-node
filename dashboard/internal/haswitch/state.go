package haswitch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
)

// StateFile is the file in the data directory that keeps the state of the
// switch to Home Assistant.
const StateFile = "ha_switch.json"

// PendingDir is the folder in the data directory that holds the marker of a
// switch in progress and the configuration it replaced.
const PendingDir = "ha-switch-pending"

const (
	markerFile = "marker.json"
	configFile = "config.json"
)

// State is the persistent state of the switch to Home Assistant.
type State struct {
	Version       int       `json:"version"`
	Dismissed     bool      `json:"dismissed"`
	SwitchedAt    time.Time `json:"switched_at,omitzero"`
	Archive       string    `json:"archive,omitempty"`
	Devices       int       `json:"devices,omitempty"`
	DisabledRules []RuleRef `json:"disabled_rules,omitempty"`
	Failed        string    `json:"failed,omitempty"`
}

// Marker records a switch in progress. It is written before the configuration
// changes and removed once the switch is complete.
type Marker struct {
	At            time.Time `json:"at"`
	Target        string    `json:"target"` // "ha" oder "mqtt"
	Archive       string    `json:"archive,omitempty"`
	Devices       int       `json:"devices,omitempty"`
	DisabledRules []RuleRef `json:"disabled_rules,omitempty"`
}

// LoadState reads the state from dataDir. A missing file yields the zero
// state with Version 1. A file that cannot be parsed is an error.
func LoadState(dataDir string) (State, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return State{Version: 1}, nil
	}
	if err != nil {
		return State{}, fmt.Errorf("haswitch: %s nicht lesbar: %w", StateFile, err)
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, fmt.Errorf("haswitch: %s ist kaputt: %w", StateFile, err)
	}
	return s, nil
}

// SaveState writes the state to dataDir atomically.
func SaveState(dataDir string, s State) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWrite(filepath.Join(dataDir, StateFile), data, 0o600)
}

// WriteMarker stores the marker and the configuration it replaces in the
// pending folder. The configuration is written first, so a marker never
// exists without its previous configuration.
func WriteMarker(dataDir string, m Marker, previousConfig []byte) error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(dataDir, PendingDir)
	if err := config.AtomicWrite(filepath.Join(dir, configFile), previousConfig, 0o600); err != nil {
		return err
	}
	return config.AtomicWrite(filepath.Join(dir, markerFile), data, 0o600)
}

// ReadMarker returns the marker and the previous configuration from the
// pending folder. The bool is false when no switch is in progress.
func ReadMarker(dataDir string) (Marker, []byte, bool, error) {
	dir := filepath.Join(dataDir, PendingDir)
	data, err := os.ReadFile(filepath.Join(dir, markerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Marker{}, nil, false, nil
	}
	if err != nil {
		return Marker{}, nil, false, fmt.Errorf("haswitch: %s nicht lesbar: %w", markerFile, err)
	}
	var m Marker
	if err := json.Unmarshal(data, &m); err != nil {
		return Marker{}, nil, false, fmt.Errorf("haswitch: %s ist kaputt: %w", markerFile, err)
	}
	previous, err := os.ReadFile(filepath.Join(dir, configFile))
	if err != nil {
		return Marker{}, nil, false, fmt.Errorf("haswitch: %s nicht lesbar: %w", configFile, err)
	}
	return m, previous, true, nil
}

// RemoveMarker deletes the pending folder with the marker and the previous
// configuration. A missing folder is no error.
func RemoveMarker(dataDir string) error {
	return os.RemoveAll(filepath.Join(dataDir, PendingDir))
}
