// Package diagnostics will hold the DiagnosticRule interface and the
// DiagnosticsEngine that runs all registered rules (DuplicateUniqueID,
// MissingAvailability, WrongUnit, MissingTopic, NoStateUpdate, Offline,
// InvalidPayload, DiscoveryMismatch) against normalized device state,
// discovery data and MQTT metadata, plus the per-device Health-Score
// computed against the settings.json threshold.
package diagnostics

import (
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/config"
	"github.com/Developer-Simon/energy-node-dashboard/internal/devicefilter"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energy"
	"github.com/Developer-Simon/energy-node-dashboard/internal/energydiscovery"
	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
	"github.com/Developer-Simon/energy-node-dashboard/internal/settings"
)

type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

type Warning struct {
	RuleID   string         `json:"rule_id"`
	Key      string         `json:"key,omitempty"`
	Severity Severity       `json:"severity"`
	DeviceID string         `json:"device_id"`
	EntityID string         `json:"entity_id,omitempty"`
	Topic    string         `json:"topic,omitempty"`
	Message  string         `json:"message"`
	Hint     string         `json:"hint"`
	Details  map[string]any `json:"details,omitempty"`
	// Operational marks warnings about the running system (device offline,
	// no state update) rather than about the device's configuration or payloads.
	Operational bool      `json:"operational,omitempty"`
	At          time.Time `json:"at"`
}

// IsOperationalRule reports whether warnings of the given rule describe the
// device's live operation (connectivity and freshness) instead of its setup.
func IsOperationalRule(ruleID string) bool {
	return ruleID == "Offline" || ruleID == "NoStateUpdate" || ruleID == "StorageDriveMissing" || ruleID == "performance_over_budget"
}

type Context struct {
	Now                time.Time
	NoStateUpdateAfter time.Duration
	DuplicateUniqueIDs map[string][]string
	// OwnDevice marks a device published by an Energy Node service: the
	// node itself or a device that hangs off it via via_device.
	OwnDevice bool
}

// isOwnDevice follows the via_device chain from id and reports whether it
// reaches the node device. Every Energy Node service attaches its devices
// to the node this way, foreign MQTT devices do not.
func isOwnDevice(id string, viaOf func(string) (string, bool)) bool {
	seen := map[string]bool{}
	for id != "" && !seen[id] {
		if id == energydiscovery.DeviceID {
			return true
		}
		seen[id] = true
		via, ok := viaOf(id)
		if !ok {
			return false
		}
		id = via
	}
	return false
}

type DeviceHealth struct {
	DeviceID         string    `json:"device_id"`
	Score            int       `json:"score"`
	Status           string    `json:"status"`
	ThresholdSeconds int64     `json:"threshold_seconds"`
	LastSeen         time.Time `json:"last_seen,omitempty"`
	WarningCount     int       `json:"warning_count"`
}

type DiagnosticRule interface {
	RuleID() string
	Evaluate(device registry.DeviceView, ctx Context) []Warning
}

// SnapshotContext carries the cross-cutting state a SnapshotRule needs to
// evaluate the whole registry at once, as opposed to DiagnosticRule/Context
// which evaluate exactly one device.
type SnapshotContext struct {
	Now       time.Time
	Ignored   *devicefilter.Store
	Configs   *config.Manager
	StartedAt time.Time
}

// SnapshotRule evaluates diagnostics that have no single registry.DeviceView
// to run against — e.g. a device that is configured locally but entirely
// absent from the registry has no DeviceView at all.
type SnapshotRule interface {
	RuleID() string
	Evaluate(snapshot registry.DiagnosticsSnapshot, ctx SnapshotContext) []Warning
}

type Engine struct {
	Registry      *registry.Registry
	Settings      *settings.Store
	Rules         []DiagnosticRule
	SnapshotRules []SnapshotRule
	Ignored       *devicefilter.Store
	Configs       *config.Manager
	StartedAt     time.Time

	storageFallback func() string
	performance     PerformanceStatus
	performanceNode string
}

func NewEngine(reg *registry.Registry, store *settings.Store) *Engine {
	return &Engine{
		Registry: reg,
		Settings: store,
		Rules: []DiagnosticRule{
			DuplicateUniqueIDRule{},
			DiscoveryMismatchRule{},
			DiscoveryRetainedRule{},
			MissingTopicRule{},
			MissingAvailabilityRule{},
			WrongUnitRule{},
			NoStateUpdateRule{},
			OfflineRule{},
			InvalidPayloadRule{},
		},
		SnapshotRules: []SnapshotRule{
			InvalidDiscoveryErrorRule{},
			IgnoredDeviceDiscoveryStaleRule{},
			ConfiguredDeviceMissingRule{},
		},
	}
}

func (e *Engine) SetIgnoredStore(store *devicefilter.Store) {
	e.Ignored = store
}

// chainRuleKinds ties each chain finding kind to its rule ID and text key.
var chainRuleKinds = []chainRuleKind{
	{Kind: energy.FindingDrift, RuleID: "ChainDrift", Key: "chain_drift"},
	{Kind: energy.FindingFrozen, RuleID: "ChainFrozen", Key: "chain_frozen"},
	{Kind: energy.FindingContradiction, RuleID: "ChainContradiction", Key: "chain_contradiction"},
	{Kind: energy.FindingSign, RuleID: "ChainSign", Key: "chain_sign"},
	{Kind: energy.FindingUnit, RuleID: "ChainUnit", Key: "chain_unit"},
}

// SetChainFindings adds one rule per chain finding kind, fed by fn. Without
// this call the engine has no chain rules. Calling it again replaces the
// source.
func (e *Engine) SetChainFindings(fn func() []energy.ChainFinding) {
	rules := e.SnapshotRules[:0]
	for _, rule := range e.SnapshotRules {
		if _, ok := rule.(ChainRule); !ok {
			rules = append(rules, rule)
		}
	}
	e.SnapshotRules = rules
	for _, entry := range chainRuleKinds {
		e.SnapshotRules = append(e.SnapshotRules, ChainRule{Kind: entry.Kind, Findings: fn})
	}
}

func (e *Engine) SetConfigManager(configs *config.Manager) {
	e.Configs = configs
}

func (e *Engine) SetStartedAt(startedAt time.Time) {
	e.StartedAt = startedAt
}

func (e *Engine) Evaluate(now time.Time) []Warning {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	engineLevel := append(e.storageWarnings(now), e.performanceWarnings(now)...)
	if e.Registry == nil {
		return engineLevel
	}
	snapshot := e.Registry.DiagnosticsSnapshot()
	return append(e.evaluate(now, snapshot, e.settingsThreshold()), engineLevel...)
}

// SetStorageFallback sets the source of the storage state. It returns the
// fallback mode ("fallback_system" or "fallback_ram") while the data drive is
// not in use, and "" otherwise.
func (e *Engine) SetStorageFallback(fn func() string) {
	e.storageFallback = fn
}

// storageWarnings raises storage_drive_missing while the runtime data runs
// on a fallback. The mode is passed as detail.
func (e *Engine) storageWarnings(now time.Time) []Warning {
	out := []Warning{}
	if e.storageFallback == nil {
		return out
	}
	mode := e.storageFallback()
	if mode == "" {
		return out
	}
	w := warning("StorageDriveMissing", "storage_drive_missing", SeverityWarning, "", registry.EntityView{}, now)
	w.Details = map[string]any{"mode": mode}
	return append(out, w)
}

// SetPerformance sets the source of the over-budget finding. The finding is
// reported on nodeID, the node device. Without this call the engine has no
// performance rule.
func (e *Engine) SetPerformance(status PerformanceStatus, nodeID string) {
	e.performance = status
	e.performanceNode = nodeID
}

// performanceWarnings raises performance_over_budget while the status reports
// a finding. The details tell the settings page what to show.
func (e *Engine) performanceWarnings(now time.Time) []Warning {
	out := []Warning{}
	if e.performance == nil {
		return out
	}
	budget, ok := e.performance.OverBudget(now)
	if !ok {
		return out
	}
	w := warning("performance_over_budget", "performance_over_budget", SeverityWarning, e.performanceNode, registry.EntityView{}, now)
	w.Details = map[string]any{
		"used_pct":      budget.UsedPct,
		"available_pct": budget.AvailablePct,
		"target_pct":    budget.TargetPct,
		"deduction_pct": budget.DeductionPct,
		"minutes":       budget.Minutes,
		"reason":        budget.Reason,
		"settings_page": "performance",
	}
	return append(out, w)
}

func (e *Engine) evaluate(now time.Time, snapshot registry.DiagnosticsSnapshot, threshold time.Duration) []Warning {
	if e.Registry == nil {
		return []Warning{}
	}
	var warnings []Warning
	viaByID := make(map[string]string, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		viaByID[device.ID] = device.ViaDevice
	}
	viaOf := func(id string) (string, bool) {
		via, ok := viaByID[id]
		return via, ok
	}
	for _, device := range snapshot.Devices {
		ctx := Context{
			Now:                now,
			NoStateUpdateAfter: threshold,
			DuplicateUniqueIDs: snapshot.DuplicateUniqueIDs,
			OwnDevice:          isOwnDevice(device.ID, viaOf),
		}
		for _, rule := range e.Rules {
			if rule == nil {
				continue
			}
			warnings = append(warnings, rule.Evaluate(device, ctx)...)
		}
	}
	snapCtx := SnapshotContext{Now: now, Ignored: e.Ignored, Configs: e.Configs, StartedAt: e.StartedAt}
	for _, rule := range e.SnapshotRules {
		if rule == nil {
			continue
		}
		warnings = append(warnings, rule.Evaluate(snapshot, snapCtx)...)
	}
	return deduplicateAndSort(warnings)
}

func (e *Engine) settingsThreshold() time.Duration {
	threshold := 3 * time.Minute
	if e.Settings != nil {
		if value, err := e.Settings.LoadSettings(); err == nil && value.HealthScoreThreshold > 0 {
			threshold = time.Duration(value.HealthScoreThreshold) * time.Second
		}
	}
	return threshold
}

func (e *Engine) RuleIDs() []string {
	seen := make(map[string]bool)
	for _, rule := range e.Rules {
		if rule != nil {
			seen[rule.RuleID()] = true
		}
	}
	for _, rule := range e.SnapshotRules {
		if rule != nil {
			seen[rule.RuleID()] = true
		}
	}
	result := make([]string, 0, len(seen))
	for ruleID := range seen {
		result = append(result, ruleID)
	}
	sort.Strings(result)
	return result
}

func (e *Engine) Health(now time.Time) []DeviceHealth {
	if e.Registry == nil {
		return []DeviceHealth{}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	fallback := e.settingsThreshold()
	snapshot := e.Registry.DiagnosticsSnapshot()
	warningCounts := make(map[string]int)
	for _, item := range e.evaluate(now, snapshot, fallback) {
		// Infos stehen nur auf der Diagnose-Seite, sie zaehlen nicht als
		// Warnung des Geraets.
		if item.Severity == SeverityInfo {
			continue
		}
		warningCounts[item.DeviceID]++
	}
	result := make([]DeviceHealth, 0)
	for _, device := range snapshot.Devices {
		threshold := fallback
		var lastSeen time.Time
		offline := false
		for _, entity := range device.Entities {
			if entity.LastSeen.After(lastSeen) {
				lastSeen = entity.LastSeen
			}
			if entity.HasAvailability && !entity.Available {
				offline = true
			}
		}
		score := 0
		status := "unknown"
		if !lastSeen.IsZero() {
			age := now.Sub(lastSeen)
			if age < 0 {
				age = 0
			}
			score = int(math.Round(100 - float64(age)/float64(threshold)*100))
			if score < 0 {
				score = 0
			}
			if score > 100 {
				score = 100
			}
			status = healthStatus(score)
		}
		if offline {
			score = 0
			status = "critical"
		}
		result = append(result, DeviceHealth{
			DeviceID:         device.ID,
			Score:            score,
			Status:           status,
			ThresholdSeconds: int64(threshold / time.Second),
			LastSeen:         lastSeen,
			WarningCount:     warningCounts[device.ID],
		})
	}
	return result
}

func healthStatus(score int) string {
	switch {
	case score >= 80:
		return "healthy"
	case score >= 50:
		return "degraded"
	default:
		return "unhealthy"
	}
}

func warning(rule, key string, severity Severity, deviceID string, entity registry.EntityView, at time.Time) Warning {
	text := ruleTexts[key]
	return Warning{RuleID: rule, Key: key, Severity: severity, DeviceID: deviceID, EntityID: entity.UniqueID, Topic: entity.StateTopic, Message: text.Message, Hint: text.Hint, Operational: IsOperationalRule(rule), At: at}
}

func warningWithDetails(rule, key string, severity Severity, deviceID string, entity registry.EntityView, details map[string]any, at time.Time) Warning {
	result := warning(rule, key, severity, deviceID, entity, at)
	result.Details = details
	return result
}

func deduplicateAndSort(warnings []Warning) []Warning {
	seen := make(map[string]bool, len(warnings))
	result := make([]Warning, 0, len(warnings))
	for _, item := range warnings {
		key := strings.Join([]string{item.RuleID, item.DeviceID, item.EntityID, item.Topic}, "\x00")
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Severity != result[j].Severity {
			return result[i].Severity > result[j].Severity
		}
		if result[i].DeviceID != result[j].DeviceID {
			return result[i].DeviceID < result[j].DeviceID
		}
		if result[i].EntityID != result[j].EntityID {
			return result[i].EntityID < result[j].EntityID
		}
		return result[i].RuleID < result[j].RuleID
	})
	return result
}

// Device evaluates diagnostics for a single device without paying for a full
// DiagnosticsSnapshot and rule pass over every other device (see Evaluate).
// Discovery-parse-error warnings carry no DeviceID (see evaluate above) and
// therefore never matched a specific device's filter here anyway, so this
// path omits them entirely instead of computing and then discarding them.
func (e *Engine) Device(deviceID string, now time.Time) []Warning {
	if e.Registry == nil {
		return []Warning{}
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var warnings []Warning
	for _, item := range e.performanceWarnings(now) {
		if item.DeviceID == deviceID {
			warnings = append(warnings, item)
		}
	}
	var chainRules []ChainRule
	for _, rule := range e.SnapshotRules {
		if chain, ok := rule.(ChainRule); ok {
			chainRules = append(chainRules, chain)
		}
	}
	if len(chainRules) > 0 {
		snapshot := e.Registry.DiagnosticsSnapshot()
		for _, chain := range chainRules {
			for _, item := range chain.Evaluate(snapshot, SnapshotContext{Now: now}) {
				if item.DeviceID == deviceID {
					warnings = append(warnings, item)
				}
			}
		}
	}
	if dev, ok := e.Registry.Get(deviceID); ok {
		ctx := Context{
			Now:                now,
			NoStateUpdateAfter: e.settingsThreshold(),
			DuplicateUniqueIDs: e.Registry.DuplicateUniqueIDs(),
			OwnDevice: isOwnDevice(dev.ID, func(id string) (string, bool) {
				parent, ok := e.Registry.Get(id)
				return parent.ViaDevice, ok
			}),
		}
		for _, rule := range e.Rules {
			if rule == nil {
				continue
			}
			for _, item := range rule.Evaluate(dev, ctx) {
				// Infos gehoeren nur auf die Diagnose-Seite, nicht ins Geraete-Modal.
				if item.Severity != SeverityInfo {
					warnings = append(warnings, item)
				}
			}
		}
	}
	if e.Ignored != nil {
		if record, ok := e.Ignored.Get(deviceID); ok {
			if missing, stale := e.Ignored.Missing(deviceID); stale {
				topic := ""
				if len(missing) > 0 {
					topic = missing[0]
				}
				text := ruleTexts["ignored_device_discovery_stale"]
				warnings = append(warnings, Warning{
					RuleID: "IgnoredDeviceDiscoveryStale", Key: "ignored_device_discovery_stale", Severity: SeverityWarning,
					DeviceID: deviceID, Topic: topic,
					Message:     text.Message,
					Hint:        text.Hint,
					Operational: IsOperationalRule("IgnoredDeviceDiscoveryStale"),
					Details: map[string]any{
						"ignored":                  true,
						"missing_discovery_topics": missing,
						"ignored_at":               record.IgnoredAt,
					},
					At: now,
				})
			}
		}
	}
	return deduplicateAndSort(warnings)
}

type MissingTopicRule struct{}

type DuplicateUniqueIDRule struct{}

func (DuplicateUniqueIDRule) RuleID() string { return "DuplicateUniqueID" }

func (rule DuplicateUniqueIDRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		deviceIDs := ctx.DuplicateUniqueIDs[entity.UniqueID]
		if len(deviceIDs) < 2 {
			continue
		}
		result = append(result, warningWithDetails(rule.RuleID(), "duplicate_unique_id", SeverityCritical, device.ID, entity, map[string]any{
			"unique_id":  entity.UniqueID,
			"device_ids": deviceIDs,
		}, ctx.Now))
	}
	return result
}

type DiscoveryMismatchRule struct{}

func (DiscoveryMismatchRule) RuleID() string { return "DiscoveryMismatch" }

func (rule DiscoveryMismatchRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		if strings.TrimSpace(entity.DiscoveryJSON) == "" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(entity.DiscoveryJSON), &payload); err != nil {
			result = append(result, warningWithDetails(rule.RuleID(), "discovery_invalid_json", SeverityCritical, device.ID, entity, map[string]any{"error": err.Error()}, ctx.Now))
			continue
		}
		if mismatch := compareDiscovery(payload, device, entity); mismatch != nil {
			result = append(result, warningWithDetails(rule.RuleID(), "discovery_mismatch", SeverityWarning, device.ID, entity, mismatch, ctx.Now))
		}
	}
	return result
}

func compareDiscovery(payload map[string]any, device registry.DeviceView, entity registry.EntityView) map[string]any {
	fields := []struct {
		name     string
		expected string
	}{
		{"unique_id", entity.UniqueID},
		{"name", entity.Name},
		{"state_topic", entity.StateTopic},
		{"availability_topic", entity.AvailabilityTopic},
		{"command_topic", entity.CommandTopic},
	}
	for _, field := range fields {
		actual, present := payload[field.name]
		actualString, isString := actual.(string)
		if !present {
			if field.expected != "" && field.name != "command_topic" {
				return map[string]any{"field": field.name, "expected": field.expected, "actual": nil}
			}
			continue
		}
		if !isString || actualString != field.expected {
			return map[string]any{"field": field.name, "expected": field.expected, "actual": actual}
		}
	}
	devicePayload, ok := payload["device"].(map[string]any)
	if !ok {
		return map[string]any{"field": "device", "expected": "object", "actual": payload["device"]}
	}
	deviceFields := []struct {
		name     string
		expected string
	}{
		{"name", device.Name},
		{"manufacturer", device.Manufacturer},
		{"model", device.Model},
	}
	for _, field := range deviceFields {
		if field.expected == "" {
			continue
		}
		actual, present := devicePayload[field.name]
		actualString, isString := actual.(string)
		if !present || !isString || actualString != field.expected {
			return map[string]any{"field": "device." + field.name, "expected": field.expected, "actual": actual}
		}
	}
	if entity.DiscoveryTopic != "" {
		parts := strings.Split(entity.DiscoveryTopic, "/")
		if len(parts) != 5 || parts[0] != "homeassistant" || parts[1] != entity.Component || parts[3] != entity.ObjectID || parts[4] != "config" {
			return map[string]any{"field": "discovery_topic", "expected": "homeassistant/{component}/{device_id}/{object_id}/config", "actual": entity.DiscoveryTopic}
		}
	}
	return nil
}

// fromHomeAssistant reports whether the entity comes from the Home Assistant
// device source, which has no MQTT topics to judge.
func fromHomeAssistant(entity registry.EntityView) bool {
	return entity.DiscoverySource == "ha"
}

type DiscoveryRetainedRule struct{}

func (DiscoveryRetainedRule) RuleID() string { return "DiscoveryRetained" }

func (rule DiscoveryRetainedRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		// The Home Assistant source has no MQTT discovery message to retain.
		if fromHomeAssistant(entity) {
			continue
		}
		if entity.DiscoveryTopic != "" && !entity.DiscoveryRetained {
			result = append(result, warningWithDetails(rule.RuleID(), "discovery_not_retained", SeverityWarning, device.ID, entity, map[string]any{
				"discovery_topic": entity.DiscoveryTopic,
				"retained":        entity.DiscoveryRetained,
			}, ctx.Now))
		}
	}
	return result
}

func (MissingTopicRule) RuleID() string { return "MissingTopic" }

func (rule MissingTopicRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		if entity.StateTopic == "" {
			result = append(result, warning(rule.RuleID(), "missing_topic", SeverityCritical, device.ID, entity, ctx.Now))
		}
	}
	return result
}

type MissingAvailabilityRule struct{}

func (MissingAvailabilityRule) RuleID() string { return "MissingAvailability" }

func (rule MissingAvailabilityRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		if entity.AvailabilityTopic != "" {
			continue
		}
		// Die Erreichbarkeits-Entity selbst (binary_sensor mit device_class
		// connectivity) traegt bewusst kein Availability-Topic: sie *ist* das
		// Verfuegbarkeitssignal des Geraets und kann sich nicht auf sich
		// selbst beziehen.
		if entity.Component == "binary_sensor" && entity.DeviceClass == "connectivity" {
			continue
		}
		result = append(result, warning(rule.RuleID(), "missing_availability", SeverityWarning, device.ID, entity, ctx.Now))
	}
	return result
}

type WrongUnitRule struct{}

func (WrongUnitRule) RuleID() string { return "WrongUnit" }

// unitDeviceClasses are the HA sensor device classes whose values carry a
// unit. enum, timestamp, date, aqi, ph and power_factor are left out: HA
// accepts them without one.
var unitDeviceClasses = map[string]bool{
	"apparent_power": true, "atmospheric_pressure": true, "battery": true,
	"blood_glucose_concentration": true, "carbon_dioxide": true, "carbon_monoxide": true,
	"conductivity": true, "current": true, "data_rate": true, "data_size": true,
	"distance": true, "duration": true, "energy": true, "energy_distance": true,
	"energy_storage": true, "frequency": true, "gas": true, "humidity": true,
	"illuminance": true, "irradiance": true, "moisture": true, "monetary": true,
	"nitrogen_dioxide": true, "nitrogen_monoxide": true, "nitrous_oxide": true,
	"ozone": true, "pm1": true, "pm10": true, "pm25": true, "power": true,
	"precipitation": true, "precipitation_intensity": true, "pressure": true,
	"reactive_energy": true, "reactive_power": true, "signal_strength": true,
	"sound_pressure": true, "speed": true, "sulphur_dioxide": true, "temperature": true,
	"volatile_organic_compounds": true, "volatile_organic_compounds_parts": true,
	"voltage": true, "volume": true, "volume_flow_rate": true, "volume_storage": true,
	"water": true, "weight": true, "wind_direction": true, "wind_speed": true,
}

// Evaluate skips devices of Energy Node services, whose discovery we write
// ourselves. A foreign sensor without unit is a warning when it says it is a
// measurement (state_class or a unit-bearing device_class). Without either it
// may just as well be a text sensor (IP address, SSID), so it only becomes an
// info that the diagnostics page hides by default.
func (rule WrongUnitRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	if ctx.OwnDevice {
		return nil
	}
	var result []Warning
	for _, entity := range device.Entities {
		if entity.Component != "sensor" || strings.TrimSpace(entity.UnitOfMeasurement) != "" {
			continue
		}
		if entity.StateClass != "" || unitDeviceClasses[entity.DeviceClass] {
			result = append(result, warning(rule.RuleID(), "missing_unit", SeverityWarning, device.ID, entity, ctx.Now))
		} else {
			result = append(result, warning(rule.RuleID(), "unit_unclassified", SeverityInfo, device.ID, entity, ctx.Now))
		}
	}
	return result
}

type NoStateUpdateRule struct{}

func (NoStateUpdateRule) RuleID() string { return "NoStateUpdate" }

func (rule NoStateUpdateRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		// Home Assistant only reports a state when it changes, so silence is
		// normal. A lost connection shows up as offline instead.
		if fromHomeAssistant(entity) {
			continue
		}
		if !entity.HasValue || entity.LastSeen.IsZero() || ctx.Now.Sub(entity.LastSeen) > ctx.NoStateUpdateAfter {
			result = append(result, warning(rule.RuleID(), "no_state_update", SeverityWarning, device.ID, entity, ctx.Now))
		}
	}
	return result
}

type OfflineRule struct{}

func (OfflineRule) RuleID() string { return "Offline" }

func (rule OfflineRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		if entity.HasAvailability && !entity.Available {
			result = append(result, warning(rule.RuleID(), "offline", SeverityCritical, device.ID, entity, ctx.Now))
		}
	}
	return result
}

type InvalidPayloadRule struct{}

func (InvalidPayloadRule) RuleID() string { return "InvalidPayload" }

func (rule InvalidPayloadRule) Evaluate(device registry.DeviceView, ctx Context) []Warning {
	var result []Warning
	for _, entity := range device.Entities {
		if entity.HasValue && (!entity.PayloadValid || strings.TrimSpace(entity.Value) == "") {
			result = append(result, warningWithDetails(rule.RuleID(), "empty_state_payload", SeverityWarning, device.ID, entity, map[string]any{
				"value":  entity.Value,
				"source": entity.Source,
				"error":  entity.PayloadError,
			}, ctx.Now))
		}
	}
	return result
}

type InvalidDiscoveryErrorRule struct{}

func (InvalidDiscoveryErrorRule) RuleID() string { return "InvalidPayload" }

func (InvalidDiscoveryErrorRule) Evaluate(snapshot registry.DiagnosticsSnapshot, ctx SnapshotContext) []Warning {
	var result []Warning
	for _, issue := range snapshot.DiscoveryErrors {
		text := ruleTexts["invalid_discovery_payload"]
		result = append(result, Warning{
			RuleID:      "InvalidPayload",
			Key:         "invalid_discovery_payload",
			Severity:    SeverityCritical,
			Topic:       issue.Topic,
			Message:     text.Message,
			Hint:        text.Hint,
			Operational: IsOperationalRule("InvalidPayload"),
			Details: map[string]any{
				"kind":     "discovery",
				"error":    issue.Error,
				"payload":  issue.Payload,
				"retained": issue.Retained,
				"qos":      issue.QoS,
				"source":   issue.Source,
			},
			At: issue.At,
		})
	}
	return result
}

type IgnoredDeviceDiscoveryStaleRule struct{}

func (IgnoredDeviceDiscoveryStaleRule) RuleID() string { return "IgnoredDeviceDiscoveryStale" }

func (rule IgnoredDeviceDiscoveryStaleRule) Evaluate(snapshot registry.DiagnosticsSnapshot, ctx SnapshotContext) []Warning {
	if ctx.Ignored == nil {
		return nil
	}
	var result []Warning
	for _, record := range ctx.Ignored.List() {
		missing, stale := ctx.Ignored.Missing(record.DeviceID)
		if !stale {
			continue
		}
		topic := ""
		if len(missing) > 0 {
			topic = missing[0]
		}
		text := ruleTexts["ignored_device_discovery_stale"]
		result = append(result, Warning{
			RuleID: rule.RuleID(), Key: "ignored_device_discovery_stale", Severity: SeverityWarning,
			DeviceID: record.DeviceID, Topic: topic,
			Message:     text.Message,
			Hint:        text.Hint,
			Operational: IsOperationalRule(rule.RuleID()),
			Details: map[string]any{
				"ignored":                  true,
				"missing_discovery_topics": missing,
				"ignored_at":               record.IgnoredAt,
			},
			At: ctx.Now,
		})
	}
	return result
}

// configuredDeviceMissingStartupGrace withholds ConfiguredDeviceMissing
// warnings for this long after Engine.StartedAt, so retained discovery that
// simply hasn't arrived yet at process start doesn't look like a genuine
// configuration/discovery mismatch. 30s comfortably covers the discovery
// wildcard subscription plus the broker replaying every retained topic.
const configuredDeviceMissingStartupGrace = 30 * time.Second

type ConfiguredDeviceMissingRule struct{}

func (ConfiguredDeviceMissingRule) RuleID() string { return "ConfiguredDeviceMissing" }

func (rule ConfiguredDeviceMissingRule) Evaluate(snapshot registry.DiagnosticsSnapshot, ctx SnapshotContext) []Warning {
	if ctx.Configs == nil {
		return nil
	}
	if !ctx.StartedAt.IsZero() && ctx.Now.Sub(ctx.StartedAt) < configuredDeviceMissingStartupGrace {
		return nil
	}
	known := make(map[string]bool, len(snapshot.Devices))
	for _, device := range snapshot.Devices {
		known[device.ID] = true
	}
	documents, err := ctx.Configs.Scan()
	if err != nil {
		return nil
	}
	var result []Warning
	for _, document := range documents {
		raw, err := ctx.Configs.Read(document.Name)
		if err != nil {
			continue
		}
		var entries []map[string]any
		if err := json.Unmarshal(raw, &entries); err != nil {
			// Not a top-level array of device objects (e.g. automation_rules.json
			// is a single object) - this rule only understands the device-list
			// config shape, so anything else is silently out of scope.
			continue
		}
		for _, entry := range entries {
			id, ok := entry["id"].(string)
			if !ok || id == "" || known[id] {
				continue
			}
			if ctx.Ignored != nil && ctx.Ignored.IsIgnored(id) {
				continue
			}
			name, _ := entry["name"].(string)
			text := ruleTexts["configured_device_missing"]
			result = append(result, Warning{
				RuleID:      rule.RuleID(),
				Key:         "configured_device_missing",
				Severity:    SeverityWarning,
				DeviceID:    id,
				Message:     text.Message,
				Hint:        text.Hint,
				Operational: IsOperationalRule(rule.RuleID()),
				Details: map[string]any{
					"config_file":     document.Name + ".json",
					"configured_id":   id,
					"configured_name": name,
				},
				At: ctx.Now,
			})
		}
	}
	return result
}
