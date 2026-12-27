package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

var _ hostapi.Backend = (*stagedBackend)(nil)
var _ hostapi.DiagnoseStreamer = (*stagedBackend)(nil)

type countingSink struct{ markers, logs, notes int }

func (c *countingSink) Marker(string, string, string)             { c.markers++ }
func (c *countingSink) Log(string, string)                        { c.logs++ }
func (c *countingSink) Message(string, string, map[string]string) { c.notes++ }

func TestSplitFailSpec(t *testing.T) {
	id, code := splitFailSpec("50:PIP_EXTERNALLY_MANAGED")
	if id != "50" || code != "PIP_EXTERNALLY_MANAGED" {
		t.Fatalf("got %q,%q", id, code)
	}
	if id, code = splitFailSpec("60"); id != "60" || code == "" {
		t.Errorf("a spec without a code must still yield a usable fault code, got %q,%q", id, code)
	}
}

func TestTheDraftScenarioAsksForTheFingerprintOnce(t *testing.T) {
	backend := newScenario("vorlage", options{})
	_, err := backend.Connect(context.Background(), hostapi.ConnectRequest{Host: "energy-node.local", User: "pi"})
	typed, ok := err.(*hostapi.Error)
	if !ok || typed.Code != "HOSTKEY_UNKNOWN" || typed.Detail == "" {
		t.Fatalf("first connect = %v, want HOSTKEY_UNKNOWN with a fingerprint", err)
	}
	result, err := backend.Connect(context.Background(), hostapi.ConnectRequest{Host: "energy-node.local", User: "pi", AcceptFingerprint: typed.Detail})
	if err != nil || !result.Connected {
		t.Fatalf("confirmed connect = %+v, %v", result, err)
	}
}

func TestAHeldStepWaitsUntilTheRunIsCancelled(t *testing.T) {
	backend := newScenario("vorlage", options{holdStep: "40", stepDelay: time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	sink := &countingSink{}
	done := make(chan error, 1)
	go func() { done <- backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModeInstall}, sink) }()

	select {
	case err := <-done:
		t.Fatalf("the run ended before the held step was cancelled: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatalf("a cancelled held run must return the context error")
	}
	if sink.logs == 0 {
		t.Errorf("the held step printed nothing - the login URL must be in the log")
	}
}

func TestTheUpdateScenarioCarriesANewOptionalService(t *testing.T) {
	backend := newScenario("vorlage-update", options{})
	selection, _ := backend.Selection(context.Background())
	if _, listed := selection.Steps["89"]; listed || selection.Source != "node" {
		t.Errorf("selection = %+v, want a node selection that does not know step 89", selection)
	}
}

func TestTheUpdaterScenarioLeavesDeselectedStepsOut(t *testing.T) {
	ids := map[string]bool{}
	for _, step := range newScenario("updater", options{}).Steps {
		ids[step.ID] = true
	}
	if ids["35"] || ids["82"] || !ids["30"] || !ids["85"] {
		t.Errorf("updater steps = %v, want 30 and 85 without the deselected 35 and 82", ids)
	}
}

func TestTheDiagnoseShowsTheShellyWebhookOnlyWhenChosen(t *testing.T) {
	backend := newScenario("vorlage", options{})
	webhookChecks := func() []hostapi.Check {
		view, err := backend.Diagnose(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var found []hostapi.Check
		for _, c := range view.Checks {
			if strings.HasPrefix(c.Subject, "shelly-webhook-") {
				found = append(found, c)
			}
		}
		return found
	}
	if got := webhookChecks(); len(got) != 0 {
		t.Fatalf("without the opt-in the diagnose shows no webhook, got %+v", got)
	}

	steps := map[string]bool{"35": true, "83": true}
	if err := backend.SaveSelection(context.Background(), steps, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	got := webhookChecks()
	if len(got) != 2 || !got[0].OK || got[0].RetryStepID != "35" || got[1].OK || got[1].Severity != "warn" {
		t.Fatalf("with the opt-in: rule ok (retry 35) and listener as hint, got %+v", got)
	}

	if err := backend.SaveSelection(context.Background(), map[string]bool{"35": true, "83": false}, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := webhookChecks(); len(got) != 0 {
		t.Fatalf("without the Shelly service the webhook is gone again, got %+v", got)
	}
}

func TestBothScenariosServeAChangelogTheScreenCanSlice(t *testing.T) {
	update, err := newScenario("vorlage-update", options{}).Changelog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if update.Installed["dashboard"] != "v1.4.1" || len(update.Document) == 0 {
		t.Fatalf("update scenario view = %+v", update)
	}
	first, err := newScenario("vorlage", options{}).Changelog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first.Installed == nil || len(first.Installed) != 0 {
		t.Fatalf("a first install has nothing installed: %#v", first.Installed)
	}
}

// --system-updates zeigt ausstehende Systempakete in Vorschau und Diagnose.
// Ohne den Schalter bleiben beide wie ihre Vorlagen.
func TestSystemUpdatesAppearOnlyWithTheirFlag(t *testing.T) {
	plain := newScenario("vorlage-update", options{})
	asked, _ := plain.SystemUpdates(context.Background(), false)
	view, _ := plain.Diagnose(context.Background())
	if asked != nil || view.SystemUpdates != nil {
		t.Fatalf("without the flag no system updates may appear")
	}
	shown := newScenario("vorlage-update", options{systemUpdates: true})
	asked, _ = shown.SystemUpdates(context.Background(), true)
	view, _ = shown.Diagnose(context.Background())
	if asked == nil || asked.Count != 3 || view.SystemUpdates == nil || len(view.SystemUpdates.Packages) != 3 {
		t.Fatalf("asked %+v, diagnose %+v, want three pending packages in both", asked, view.SystemUpdates)
	}
}

func TestAKeyFileLoginNeedsTheSudoPasswordBeforeThePrecheck(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage", options{trusted: true})
	if _, err := backend.Connect(ctx, hostapi.ConnectRequest{Host: "h", User: "pi", Kind: hostapi.AuthKey, KeyPath: "/k", AcceptFingerprint: fingerprint}); err != nil {
		t.Fatalf("connect: %v", err)
	}
	code := func(err error) string {
		typed, _ := err.(*hostapi.Error)
		if typed == nil {
			return ""
		}
		return typed.Code
	}
	if _, err := backend.Precheck(ctx); code(err) != "SUDO_REQUIRED" {
		t.Fatalf("precheck = %v, want SUDO_REQUIRED", err)
	}
	if err := backend.EnableSudo(ctx, wrongSudoPassword); code(err) != "SUDO_PASSWORD_WRONG" {
		t.Fatalf("wrong password = %v, want SUDO_PASSWORD_WRONG", err)
	}
	if err := backend.EnableSudo(ctx, "raspberry"); err != nil {
		t.Fatalf("right password: %v", err)
	}
	if _, err := backend.Precheck(ctx); err != nil {
		t.Fatalf("precheck after unlocking: %v", err)
	}
}

func TestAPasswordLoginNeedsNoSudoDialog(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage", options{trusted: true})
	if _, err := backend.Connect(ctx, hostapi.ConnectRequest{Host: "h", User: "pi", Kind: hostapi.AuthPassword, Secret: "pw", AcceptFingerprint: fingerprint}); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := backend.Precheck(ctx); err != nil {
		t.Fatalf("precheck: %v", err)
	}
}

func TestAnABIMismatchBlocksPrepareUntilOnlineDepsAreAllowed(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage", options{abiMismatch: true})
	err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare}, &countingSink{})
	typed, _ := err.(*hostapi.Error)
	if typed == nil || typed.Code != "PYTHON_ABI_MISMATCH" {
		t.Fatalf("prepare = %v, want PYTHON_ABI_MISMATCH", err)
	}
	if err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare, AllowOnlineDeps: true}, &countingSink{}); err != nil {
		t.Fatalf("prepare with consent: %v", err)
	}
	view, err := backend.Precheck(ctx)
	if err != nil {
		t.Fatalf("precheck: %v", err)
	}
	if view.PythonABIOK || len(view.Blocking) != 0 || view.Warnings[len(view.Warnings)-1] != "PYTHON_ABI_ONLINE" {
		t.Errorf("precheck after consent = ok:%v blocking:%v warnings:%v, want a PYTHON_ABI_ONLINE warning", view.PythonABIOK, view.Blocking, view.Warnings)
	}
}

func TestAFailingDeltaVerifyNeedsTheFullTransfer(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage", options{deltaVerifyFails: true})
	err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare}, &countingSink{})
	typed, _ := err.(*hostapi.Error)
	if typed == nil || typed.Code != "PACKAGE_VERIFY_FAILED_DELTA" {
		t.Fatalf("prepare = %v, want PACKAGE_VERIFY_FAILED_DELTA", err)
	}
	if err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare, ForceFullTransfer: true}, &countingSink{}); err != nil {
		t.Fatalf("full transfer: %v", err)
	}
}

func TestOfflinePackageAsksUntilChosen(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage", options{packageOffline: []string{"caddy", "tailscale"}})
	err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare}, &countingSink{})
	typed, _ := err.(*hostapi.Error)
	if typed == nil || typed.Code != "PACKAGE_UNAVAILABLE" {
		t.Fatalf("prepare = %v, want PACKAGE_UNAVAILABLE", err)
	}
	if typed.Args["names"] != "caddy, tailscale" || typed.Args["repo_possible"] != "true" {
		t.Fatalf("args = %v, want the names and repo_possible", typed.Args)
	}
	err = backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare, PackageChoices: map[string]string{"caddy": "repo"}}, &countingSink{})
	typed, _ = err.(*hostapi.Error)
	if typed == nil || typed.Args["names"] != "tailscale" {
		t.Fatalf("after caddy = %v, want tailscale still asked", err)
	}
	if err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModePrepare, PackageChoices: map[string]string{"tailscale": "skip"}}, &countingSink{}); err != nil {
		t.Fatalf("after both answers: %v", err)
	}
}

// Das Standardszenario hat den Journal-Schritt 17 (aus), 41 (an, braucht 40)
// und das Beispiel 89 (an, nur Erstinstallation). Die Auswahl passt dazu.
func TestTheDraftScenarioOffersJournalTailscaleLogAndExample(t *testing.T) {
	backend := newScenario("vorlage", options{})
	view, err := backend.Manifest(context.Background())
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	steps := map[string]hostapi.StepView{}
	for _, step := range view.Steps {
		steps[step.ID] = step
	}
	if step := steps["17"]; !step.Optional || step.Default {
		t.Errorf("step 17 = %+v, want optional and off by default", step)
	}
	if step := steps["41"]; !step.Optional || !step.Default || step.Requires != "40" {
		t.Errorf("step 41 = %+v, want optional, on by default, requires 40", step)
	}
	if step := steps["89"]; !step.Optional || !step.Default || !step.FirstInstallOnly || step.Requires != "81,83,88" {
		t.Errorf("step 89 = %+v, want optional, on by default for a first install only, requires 81,83,88", step)
	}
	selection, err := backend.Selection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"17": false, "41": true, "89": true}
	for id, on := range want {
		if got, listed := selection.Steps[id]; !listed || got != on {
			t.Errorf("selection[%s] = %v (listed %v), want %v", id, got, listed, on)
		}
	}
}

func TestTheMqttDeniedScenarioFlipsOnlyOnARepairWithThePassword(t *testing.T) {
	backend := newScenario("mqtt-denied", options{})
	ctx := context.Background()
	mqttCheck := func() hostapi.Check {
		view, err := backend.Diagnose(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range view.Checks {
			if c.Subject == "mqtt-login" {
				return c
			}
		}
		t.Fatalf("the diagnose has no mqtt login check")
		return hostapi.Check{}
	}
	want := hostapi.Check{Name: "mqtt login", OK: false, Detail: "denied", RetryStepID: "20", Group: "system", Subject: "mqtt-login", Needs: "mqtt_password"}
	if got := mqttCheck(); got != want {
		t.Fatalf("denied at start: got %+v, want %+v", got, want)
	}

	// Ohne Passwort bleibt der Login abgelehnt.
	if err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModeRepair, Only: "20"}, &countingSink{}); err != nil {
		t.Fatal(err)
	}
	if got := mqttCheck(); got.OK {
		t.Fatalf("a repair without the password must keep the login denied, got %+v", got)
	}

	// Mit dem Passwort, nur Schritt 20, ist der Login beim naechsten Abruf ok.
	if err := backend.Run(ctx, hostapi.RunRequest{Mode: hostapi.ModeRepair, Only: "20", MQTTPassword: "neu-geheim"}, &countingSink{}); err != nil {
		t.Fatal(err)
	}
	if got := mqttCheck(); !got.OK || got.Detail != "ok" || got.Needs != "" {
		t.Fatalf("after the repair with the password: got %+v", got)
	}
}

func TestTheDiagnoseStreamsSectionBySection(t *testing.T) {
	backend := newScenario("vorlage", options{diagnoseDelay: time.Millisecond})
	var events []hostapi.DiagnoseProgress
	if err := backend.DiagnoseStream(context.Background(), func(p hostapi.DiagnoseProgress) { events = append(events, p) }); err != nil {
		t.Fatal(err)
	}
	if len(events) != len(hostapi.DiagnoseSections) {
		t.Fatalf("got %d events, want one per section (%d)", len(events), len(hostapi.DiagnoseSections))
	}
	for i, event := range events {
		want := hostapi.DiagnoseSections[i+1:]
		if len(event.Pending) != len(want) || (len(want) > 0 && !reflect.DeepEqual(event.Pending, want)) {
			t.Errorf("event %d pending = %v, want %v", i, event.Pending, want)
		}
	}
	last := events[len(events)-1]
	full, err := backend.Diagnose(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Pending) != 0 || !reflect.DeepEqual(last.View, full) {
		t.Errorf("the last event must be empty and equal Diagnose(), got pending %v", last.Pending)
	}
}

func TestTheDiagnoseWithoutDelayIsOneEvent(t *testing.T) {
	backend := newScenario("vorlage", options{})
	var events []hostapi.DiagnoseProgress
	if err := backend.DiagnoseStream(context.Background(), func(p hostapi.DiagnoseProgress) { events = append(events, p) }); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Pending == nil || len(events[0].Pending) != 0 {
		t.Fatalf("without a delay the diagnose is one event with nothing pending, got %+v", events)
	}
}

// Mit --node-package steht das Paket des Nodes im Vorschau-Kopf, und die
// Vorschau zeigt den Knopf "Dienste aendern" nur, wenn die gemerkte Auswahl
// von der des Nodes abweicht. Dann nennt sie die geaenderten Schritte und 65.
func TestTheNodePackageScenarioOffersApplySelection(t *testing.T) {
	ctx := context.Background()
	backend := newScenario("vorlage-update", options{nodePackage: true})
	if resolved := backend.Describe().Package.Resolved; resolved == nil || resolved.Kind != "node" || !resolved.Installed {
		t.Fatalf("package resolved = %+v, want the node package, installed", resolved)
	}

	unchanged, err := backend.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.ApplySteps != nil {
		t.Fatalf("without a change the plan offers no apply steps, got %v", unchanged.ApplySteps)
	}

	selection, err := backend.Selection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]bool{}
	for id, on := range selection.Steps {
		steps[id] = on
	}
	steps["81"] = false
	if err := backend.SaveSelection(ctx, steps, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	changed, err := backend.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed.ApplySteps, []string{"65", "81"}) {
		t.Fatalf("apply steps = %v, want the changed 81 and 65 in manifest order", changed.ApplySteps)
	}
}

// The standard scenario offers two Home Assistant ports: one installable and
// one that needs a newer Python.
func TestTheStandardScenarioOffersTwoHAPorts(t *testing.T) {
	view, err := newScenario("vorlage", options{}).HAPorts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != "ok" || len(view.Ports) != 2 {
		t.Fatalf("view = %+v, want status ok with two ports", view)
	}
	nordpool, solar := view.Ports[0], view.Ports[1]
	if nordpool.Domain != "nordpool" || !nordpool.Available || nordpool.Version != "2026.12.0.post1" || nordpool.Installed != "" {
		t.Errorf("nordpool = %+v", nordpool)
	}
	if nordpool.Title["de"] != "Nord Pool" || nordpool.Description["en"] != "Power prices for Germany and other zones" {
		t.Errorf("nordpool texts = %+v / %+v", nordpool.Title, nordpool.Description)
	}
	if solar.Domain != "forecast_solar" || solar.Available || solar.Reason != "PYTHON_TOO_OLD" {
		t.Errorf("forecast_solar = %+v", solar)
	}
	if solar.Title["en"] != "Forecast.Solar" || solar.Description["de"] != "Solarprognose für Ihre Anlage" {
		t.Errorf("forecast_solar texts = %+v / %+v", solar.Title, solar.Description)
	}
}

func TestTheHAPortsScenariosOfferNoPorts(t *testing.T) {
	cases := map[string]string{"ha-ports-offline": "offline", "ha-ports-armv6": "arch_unsupported"}
	for scenario, status := range cases {
		view, err := newScenario(scenario, options{}).HAPorts(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if view.Status != status || view.Ports == nil || len(view.Ports) != 0 {
			t.Errorf("%s: view = %+v, want status %s with no ports", scenario, view, status)
		}
	}
}

func TestTheExpertScenariosOfferTheExpertPorts(t *testing.T) {
	ctx := context.Background()
	ok, err := newScenario("ha-expert-ok", options{}).ExpertPorts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok.Status != "ok" || !ok.Pretest || ok.Python != "3.13.1" || len(ok.Components) != 2 {
		t.Errorf("ha-expert-ok view = %+v", ok)
	}
	report, err := newScenario("ha-expert-ok", options{}).BuildExpertPort(ctx, "sample_sensor")
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "ok" || report.Domain != "sample_sensor" || report.Pretest != "ok" {
		t.Errorf("ha-expert-ok report = %+v", report)
	}
	if report.DevicesHint == nil || len(report.DevicesHint.Keys) != 3 || !report.DevicesHint.Keys[1].Secret || report.DevicesHint.Keys[2].Key != "scan_interval" || report.DevicesHint.Keys[2].Required {
		t.Errorf("ha-expert-ok devices hint = %+v, want host, a secret api_key and an optional scan_interval", report.DevicesHint)
	}
	hint := report.PollingHint
	if hint == nil || len(hint.Coordinators) != 2 || hint.Coordinators[0].Name != "LiveCoordinator" || hint.Coordinators[0].IntervalS == nil || *hint.Coordinators[0].IntervalS != 300 ||
		hint.Coordinators[1].Name != "FirmwareCoordinator" || hint.Coordinators[1].IntervalS == nil || *hint.Coordinators[1].IntervalS != 3600 {
		t.Errorf("ha-expert-ok coordinators = %+v, want Live 300 and Firmware 3600", hint)
	}
	if hint != nil && (len(hint.Keys) != 1 || hint.Keys[0].Key != "scan_interval" || hint.Keys[0].Where != "options" || hint.Keys[0].Default == nil || *hint.Keys[0].Default != 5) {
		t.Errorf("ha-expert-ok polling keys = %+v, want options.scan_interval with default 5", hint.Keys)
	}
	if hint != nil && (hint.Suggestion.Interval == nil || hint.Suggestion.Interval.Target != "coordinator:LiveCoordinator" || hint.Suggestion.Interval.DefaultS == nil || *hint.Suggestion.Interval.DefaultS != 300 ||
		hint.Suggestion.Diagnostic == nil || hint.Suggestion.Diagnostic.Target != "coordinator:FirmwareCoordinator" || hint.Suggestion.Diagnostic.DefaultMultiplier == nil || *hint.Suggestion.Diagnostic.DefaultMultiplier != 12) {
		t.Errorf("ha-expert-ok suggestion = %+v", hint.Suggestion)
	}

	none, err := newScenario("ha-expert-no-python", options{}).ExpertPorts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if none.Status != "no_python" || none.Components == nil || none.Builds == nil {
		t.Errorf("ha-expert-no-python view = %+v", none)
	}

	missing, err := newScenario("ha-expert-missing-names", options{}).BuildExpertPort(ctx, "sample_sensor")
	if err != nil {
		t.Fatal(err)
	}
	if missing.Status != "rejected" || missing.IssueURL == nil || len(missing.MissingNames) != 2 {
		t.Errorf("ha-expert-missing-names report = %+v", missing)
	}
}

func TestTheHACSScenariosOfferTheDirectoryAndBuilds(t *testing.T) {
	ctx := context.Background()

	ok, err := newScenario("ha-hacs-ok", options{}).HACS(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if ok.Status != "ok" || len(ok.Results) != 1 || ok.Results[0].Repo == "" || ok.FetchedAt == "" {
		t.Errorf("ha-hacs-ok view = %+v", ok)
	}
	report, err := newScenario("ha-hacs-ok", options{}).BuildHACS(ctx, hostapi.HACSBuildRequest{Repo: "o/nina"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "ok" || report.Source == nil || !report.Source.Release || report.Source.Ref == nil || report.Source.License == nil {
		t.Errorf("ha-hacs-ok report = %+v, want a release with ref and license", report)
	}

	noRelease, err := newScenario("ha-hacs-no-release", options{}).BuildHACS(ctx, hostapi.HACSBuildRequest{Repo: "o/nina"})
	if err != nil {
		t.Fatal(err)
	}
	if noRelease.Source == nil || noRelease.Source.Release || noRelease.Source.Ref != nil || noRelease.Source.License != nil {
		t.Errorf("ha-hacs-no-release source = %+v", noRelease.Source)
	}
	joined := strings.Join(noRelease.Warnings, "\n")
	if !strings.Contains(joined, "NO_RELEASE: ") || !strings.Contains(joined, "NO_LICENSE: ") {
		t.Errorf("ha-hacs-no-release warnings = %v", noRelease.Warnings)
	}

	limited, err := newScenario("ha-hacs-rate-limit", options{}).BuildHACS(ctx, hostapi.HACSBuildRequest{Repo: "o/nina"})
	if err != nil {
		t.Fatal(err)
	}
	if limited.Status != "failed" || limited.Reason == nil || *limited.Reason != "GITHUB_RATE_LIMIT" {
		t.Errorf("ha-hacs-rate-limit report = %+v", limited)
	}

	offline, err := newScenario("ha-hacs-offline", options{}).HACS(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if offline.Status != "offline" || len(offline.Results) != 0 {
		t.Errorf("ha-hacs-offline view = %+v", offline)
	}

	update, err := newScenario("ha-hacs-update", options{}).HACS(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if update.Updates["nina"] != "hacs_update_available" || update.Builds["nina"].Source == nil {
		t.Errorf("ha-hacs-update view = %+v, want an update hint for the built nina", update)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
