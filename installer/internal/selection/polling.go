package selection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// pollFloorS is the shortest polling interval a port may ask for, in seconds.
const pollFloorS = 60

// pollMinMultiplier is the smallest multiplier of the diagnostic part.
const pollMinMultiplier = 1

// coordinatorAny is the target that covers every coordinator of an integration.
const coordinatorAny = "coordinator:*"

var (
	pollName  = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	pollUnits = map[string]bool{"s": true, "min": true, "h": true}
)

// pollTarget is one parsed polling target such as "coordinator:Live",
// "options:scan_interval:min" or "data:poll:h".
type pollTarget struct {
	kind string
	name string
	unit string
}

// key identifies the target without its unit, so a value cannot be set twice.
func (t pollTarget) key() string {
	return t.kind + ":" + t.name
}

// parsePollTarget reads one target string. Coordinators take no unit, options
// and data take one of s, min or h.
func parsePollTarget(text string) (pollTarget, error) {
	if text == coordinatorAny {
		return pollTarget{kind: "coordinator", name: "*"}, nil
	}
	parts := strings.Split(text, ":")
	bad := fmt.Errorf("unknown polling target %q", text)
	switch {
	case len(parts) == 2 && parts[0] == "coordinator" && pollName.MatchString(parts[1]):
		return pollTarget{kind: "coordinator", name: parts[1]}, nil
	case len(parts) == 3 && (parts[0] == "options" || parts[0] == "data") &&
		parts[1] != "" && pollUnits[parts[2]]:
		return pollTarget{kind: parts[0], name: parts[1], unit: parts[2]}, nil
	}
	return pollTarget{}, bad
}

// rawTargetText returns the string of one JSON target, or an error when it
// is not a JSON string.
func rawTargetText(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	var text string
	if len(trimmed) == 0 || trimmed[0] != '"' || json.Unmarshal(trimmed, &text) != nil {
		return "", fmt.Errorf("unknown polling target %s", raw)
	}
	return text, nil
}

// parsePollPart checks one part of a polling block (interval or diagnostic):
// exactly its value field and a non-empty target list. It returns the value
// and returns the parsed targets.
func parsePollPart(part string, raw json.RawMessage, valueKey string, minValue float64) ([]pollTarget, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("%s must be an object", part)
	}
	if len(fields) != 2 || fields[valueKey] == nil || fields["targets"] == nil {
		return nil, fmt.Errorf("%s needs exactly the fields %s and targets", part, valueKey)
	}
	var value float64
	if err := json.Unmarshal(fields[valueKey], &value); err != nil {
		return nil, fmt.Errorf("%s must be a number", valueKey)
	}
	if value < minValue {
		return nil, fmt.Errorf("%s must be a number of at least %v", valueKey, minValue)
	}
	var rawTargets []json.RawMessage
	if err := json.Unmarshal(fields["targets"], &rawTargets); err != nil || len(rawTargets) == 0 {
		return nil, fmt.Errorf("%s needs at least one target", part)
	}
	targets := make([]pollTarget, 0, len(rawTargets))
	seen := map[string]bool{}
	hasAny := false
	for _, r := range rawTargets {
		text, err := rawTargetText(r)
		if err != nil {
			return nil, err
		}
		target, err := parsePollTarget(text)
		if err != nil {
			return nil, err
		}
		if seen[target.key()] {
			return nil, fmt.Errorf("%s lists %s twice", part, target.key())
		}
		seen[target.key()] = true
		if target.key() == coordinatorAny {
			hasAny = true
		}
		targets = append(targets, target)
	}
	if hasAny && len(targets) > 1 {
		return nil, fmt.Errorf("%s: %s already covers every coordinator", part, coordinatorAny)
	}
	return targets, nil
}

// ValidatePolling checks a polling block of an expert-mode port against the
// rules of the ports repository: an interval part is required, an optional
// diagnostic part follows, each names its targets, values stay at or above
// their minimum, no target appears twice or in both parts, and the wildcard
// coordinator never combines with the diagnostic part.
func ValidatePolling(raw json.RawMessage) error {
	var block map[string]json.RawMessage
	if err := json.Unmarshal(raw, &block); err != nil || block == nil || block["interval"] == nil {
		return fmt.Errorf("polling needs the field interval")
	}
	var unknown []string
	for key := range block {
		if key != "interval" && key != "diagnostic" {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("polling has unknown fields: %s", strings.Join(sortedCopy(unknown), ", "))
	}
	intervalTargets, err := parsePollPart("interval", block["interval"], "default_s", pollFloorS)
	if err != nil {
		return err
	}
	if block["diagnostic"] == nil {
		return nil
	}
	diagnosticTargets, err := parsePollPart("diagnostic", block["diagnostic"], "default_multiplier", pollMinMultiplier)
	if err != nil {
		return err
	}
	keys := map[string]bool{}
	for _, t := range intervalTargets {
		keys[t.key()] = true
	}
	for _, t := range diagnosticTargets {
		if keys[t.key()] {
			return fmt.Errorf("both polling parts: %s", t.key())
		}
		if t.key() == coordinatorAny {
			return fmt.Errorf("%s cannot be combined with the diagnostic part", coordinatorAny)
		}
	}
	for _, t := range intervalTargets {
		if t.key() == coordinatorAny {
			return fmt.Errorf("%s cannot be combined with the diagnostic part", coordinatorAny)
		}
	}
	return nil
}

// sortedCopy returns a sorted copy of values, so error texts stay stable.
func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}
