package selection_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/selection"
)

func pollingBlock(interval string, diagnostic string) json.RawMessage {
	if diagnostic == "" {
		return json.RawMessage(`{"interval":{"default_s":300,"targets":[` + interval + `]}}`)
	}
	return json.RawMessage(`{"interval":{"default_s":300,"targets":[` + interval + `]},"diagnostic":{"default_multiplier":12,"targets":[` + diagnostic + `]}}`)
}

func TestValidatePollingAcceptsValidBlocks(t *testing.T) {
	valid := map[string]json.RawMessage{
		"wildcard":       pollingBlock(`"coordinator:*"`, ""),
		"coordinator":    pollingBlock(`"coordinator:Live"`, ""),
		"both parts":     pollingBlock(`"coordinator:Live"`, `"options:firmware_interval:min"`),
		"data target":    pollingBlock(`"data:poll:h"`, ""),
		"options target": pollingBlock(`"options:scan_interval:s"`, ""),
		"hyphen option":  pollingBlock(`"options:poll-interval:s"`, ""),
	}
	for name, raw := range valid {
		if err := selection.ValidatePolling(raw); err != nil {
			t.Errorf("%s: ValidatePolling(%s) = %v, want nil", name, raw, err)
		}
	}
}

func TestParseTargetKindsViaValidation(t *testing.T) {
	for _, target := range []string{"coordinator:*", "coordinator:Live", "options:scan_interval:min", "data:poll:h"} {
		if err := selection.ValidatePolling(pollingBlock(`"`+target+`"`, "")); err != nil {
			t.Errorf("target %q: %v, want nil", target, err)
		}
	}
}

func TestValidatePollingRejectsBadTargets(t *testing.T) {
	for _, target := range []string{
		`""`, `"coordinator"`, `"coordinator:"`, `"coordinator:a b"`, `"coordinator:Live:s"`,
		`"options:scan_interval"`, `"options:scan_interval:ms"`, `"options::s"`, `"entity:Live"`, `5`, `null`,
	} {
		err := selection.ValidatePolling(pollingBlock(target, ""))
		if err == nil {
			t.Errorf("target %s accepted, want unknown polling target", target)
			continue
		}
		if !bytes.Contains([]byte(err.Error()), []byte("unknown polling target")) {
			t.Errorf("target %s: error %q, want unknown polling target", target, err)
		}
	}
}

func TestValidatePollingRejectsInvalidBlocks(t *testing.T) {
	cases := map[string]struct {
		raw     string
		message string
	}{
		"not an object":        {`[]`, "needs the field interval"},
		"no interval":          {`{"diagnostic":{"default_multiplier":12,"targets":["coordinator:Slow"]}}`, "needs the field interval"},
		"unknown top field":    {`{"interval":{"default_s":300,"targets":["coordinator:*"]},"other":1}`, "unknown fields: other"},
		"below floor":          {`{"interval":{"default_s":59,"targets":["coordinator:*"]}}`, "default_s must be a number of at least 60"},
		"bool default":         {`{"interval":{"default_s":true,"targets":["coordinator:*"]}}`, "default_s must be a number"},
		"string default":       {`{"interval":{"default_s":"300","targets":["coordinator:*"]}}`, "default_s must be a number"},
		"empty targets":        {`{"interval":{"default_s":300,"targets":[]}}`, "at least one target"},
		"targets not a list":   {`{"interval":{"default_s":300,"targets":"coordinator:*"}}`, "at least one target"},
		"missing targets":      {`{"interval":{"default_s":300}}`, "exactly the fields default_s and targets"},
		"missing default":      {`{"interval":{"targets":["coordinator:*"]}}`, "exactly the fields default_s and targets"},
		"extra interval field": {`{"interval":{"default_s":300,"targets":["coordinator:*"],"x":1}}`, "exactly the fields default_s and targets"},
		"target twice":         {`{"interval":{"default_s":300,"targets":["coordinator:Live","coordinator:Live"]}}`, "lists coordinator:Live twice"},
		"option name twice":    {`{"interval":{"default_s":300,"targets":["options:x:s","options:x:min"]}}`, "lists options:x twice"},
		"wildcard and name":    {`{"interval":{"default_s":300,"targets":["coordinator:*","coordinator:Live"]}}`, "already covers every coordinator"},
		"multiplier below one": {`{"interval":{"default_s":300,"targets":["coordinator:Live"]},"diagnostic":{"default_multiplier":0.5,"targets":["coordinator:Slow"]}}`, "default_multiplier must be"},
		"same coordinator":     {`{"interval":{"default_s":300,"targets":["coordinator:Live"]},"diagnostic":{"default_multiplier":12,"targets":["coordinator:Live"]}}`, "both polling parts: coordinator:Live"},
		"same option":          {`{"interval":{"default_s":300,"targets":["options:x:s"]},"diagnostic":{"default_multiplier":12,"targets":["options:x:min"]}}`, "both polling parts: options:x"},
		"wildcard with class":  {`{"interval":{"default_s":300,"targets":["coordinator:*"]},"diagnostic":{"default_multiplier":12,"targets":["options:x:min"]}}`, "cannot be combined"},
		"wildcard in class":    {`{"interval":{"default_s":300,"targets":["coordinator:Live"]},"diagnostic":{"default_multiplier":12,"targets":["coordinator:*"]}}`, "cannot be combined"},
	}
	for name, tc := range cases {
		err := selection.ValidatePolling(json.RawMessage(tc.raw))
		if err == nil {
			t.Errorf("%s: accepted %s, want error containing %q", name, tc.raw, tc.message)
			continue
		}
		if !bytes.Contains([]byte(err.Error()), []byte(tc.message)) {
			t.Errorf("%s: error %q, want it to contain %q", name, err, tc.message)
		}
	}
}

func TestLoadWithoutPollingFieldIsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := os.WriteFile(path, []byte(`{"steps":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(loaded.HAPortsExpertPolling) != 0 {
		t.Fatalf("HAPortsExpertPolling = %v, want empty", loaded.HAPortsExpertPolling)
	}
}

func TestSaveAndLoadKeepsPolling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.json")
	block := pollingBlock(`"coordinator:*"`, "")
	in := &selection.Selection{
		Steps:                map[string]bool{},
		HAPortsExpert:        []string{"xyz"},
		ExpertDevices:        map[string]json.RawMessage{"xyz": json.RawMessage(`[{"name":"Inverter"}]`)},
		HAPortsExpertPolling: map[string]json.RawMessage{"xyz": block},
	}
	if err := selection.Save(path, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got, ok := loaded.HAPortsExpertPolling["xyz"]
	if !ok {
		t.Fatalf("polling for xyz lost: %v", loaded.HAPortsExpertPolling)
	}
	var wantC, gotC bytes.Buffer
	if err := json.Compact(&wantC, block); err != nil {
		t.Fatal(err)
	}
	if err := json.Compact(&gotC, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(wantC.Bytes(), gotC.Bytes()) {
		t.Fatalf("polling = %s, want %s", gotC.String(), wantC.String())
	}
}

func TestSaveDropsPollingWithoutExpertPort(t *testing.T) {
	s := &selection.Selection{
		Steps:         map[string]bool{},
		HAPortsExpert: []string{"xyz"},
		ExpertDevices: map[string]json.RawMessage{"xyz": json.RawMessage(`[{"name":"Inverter"}]`)},
		HAPortsExpertPolling: map[string]json.RawMessage{
			"xyz": pollingBlock(`"coordinator:*"`, ""),
			"abc": pollingBlock(`"coordinator:*"`, ""),
			"nul": json.RawMessage(`null`),
		},
	}
	path := filepath.Join(t.TempDir(), "selection.json")
	if err := selection.Save(path, s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.HAPortsExpertPolling) != 1 || loaded.HAPortsExpertPolling["xyz"] == nil {
		t.Fatalf("HAPortsExpertPolling = %v, want only xyz", loaded.HAPortsExpertPolling)
	}
}

func TestSaveRejectsInvalidPolling(t *testing.T) {
	s := &selection.Selection{
		Steps:                map[string]bool{},
		HAPortsExpert:        []string{"xyz"},
		ExpertDevices:        map[string]json.RawMessage{"xyz": json.RawMessage(`[{"name":"Inverter"}]`)},
		HAPortsExpertPolling: map[string]json.RawMessage{"xyz": json.RawMessage(`{"interval":{"default_s":59,"targets":["coordinator:*"]}}`)},
	}
	err := selection.Save(filepath.Join(t.TempDir(), "selection.json"), s)
	var selErr *selection.Error
	if !errors.As(err, &selErr) {
		t.Fatalf("Save err = %v, want *selection.Error", err)
	}
	if selErr.Code != "HA_EXPERT_POLLING_INVALID" || selErr.Detail != "xyz" {
		t.Fatalf("error = %+v, want HA_EXPERT_POLLING_INVALID for xyz", selErr)
	}
}
