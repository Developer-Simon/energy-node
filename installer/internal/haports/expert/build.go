package expert

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// Report is the result of one builder run, read from the file that
// `expert --report` writes. Nullable fields are pointers so that null stays
// null when the report goes on to the web UI. BuilderSHA and LayerSHA are
// stamped by the installer after an ok build, Stale is set when a build no
// longer matches the current wheels.
type Report struct {
	Status       string       `json:"status"`
	Domain       string       `json:"domain"`
	Reason       *string      `json:"reason"`
	Detail       string       `json:"detail"`
	Warnings     []string     `json:"warnings"`
	MissingNames []string     `json:"missing_names"`
	Pretest      string       `json:"pretest"`
	IssueURL     *string      `json:"issue_url"`
	PortDir      *string      `json:"port_dir"`
	DevicesHint  *DevicesHint `json:"devices_hint"`
	PollingHint  *PollingHint `json:"polling_hint"`
	BuilderSHA   string       `json:"builder_sha,omitempty"`
	LayerSHA     string       `json:"layer_sha,omitempty"`
	Stale        bool         `json:"stale"`
	// Source is set for HACS builds, Domains when the repository holds
	// more than one component (MULTIPLE_DOMAINS).
	Source  *ReportSource `json:"source"`
	Domains []string      `json:"domains"`
}

// ReportSource is where a HACS build came from. Ref and License are null
// when the repository has none.
type ReportSource struct {
	Kind          string  `json:"kind"`
	Repo          string  `json:"repo"`
	Listed        bool    `json:"listed"`
	Ref           *string `json:"ref"`
	Commit        string  `json:"commit"`
	Release       bool    `json:"release"`
	ArchiveSHA256 string  `json:"archive_sha256"`
	License       *string `json:"license"`
}

// DevicesHint and HintKey are the web UI types, the builder report carries them as is.
type (
	DevicesHint = hostapi.DevicesHint
	HintKey     = hostapi.HintKey
	PollingHint = hostapi.PollingHint
)

// DevicesHintView copies a hint for the web UI. Its lists are never nil.
func DevicesHintView(h *DevicesHint) *DevicesHint {
	if h == nil {
		return nil
	}
	view := *h
	if view.Keys == nil {
		view.Keys = []HintKey{}
	}
	if view.Warnings == nil {
		view.Warnings = []string{}
	}
	return &view
}

// PollingHintView copies a polling hint for the web UI. Its lists are never nil.
func PollingHintView(h *PollingHint) *PollingHint {
	if h == nil {
		return nil
	}
	view := *h
	if view.Coordinators == nil {
		view.Coordinators = []hostapi.PollingCoordinator{}
	}
	if view.Keys == nil {
		view.Keys = []hostapi.PollingKey{}
	}
	return &view
}

// Component is one integration the builder knows. Curated ones ship with
// the builder itself and cannot be built as expert-mode ports.
type Component struct {
	Domain  string `json:"domain"`
	Curated bool   `json:"curated"`
}

// Components lists the integrations the builder in venvPython can build.
func Components(ctx context.Context, venvPython string, run Runner) ([]Component, error) {
	out, err := run(ctx, venvPython, "-m", "ha_ports_builder", "components", "--json")
	if err != nil {
		return nil, commandError("list components", err, out)
	}
	var comps []Component
	if err := json.Unmarshal(out, &comps); err != nil {
		return nil, fmt.Errorf("parsing component list: %w", err)
	}
	return comps, nil
}

// Build runs the builder for one domain and architecture. The builder
// writes its output to <cacheDir>/ha-expert/builds/<domain>-<arch> and its
// report next to it. Exit codes 1 (failed) and 2 (rejected) still carry a
// report, so only a missing or broken report is an error.
func Build(ctx context.Context, venvPython, domain, arch, cacheDir string, run Runner) (*Report, error) {
	outDir, reportPath := BuildPaths(cacheDir, domain, arch)
	buildsDir := filepath.Dir(outDir)
	if err := os.MkdirAll(buildsDir, 0o755); err != nil {
		return nil, err
	}
	// Output of an earlier build of the same port must not mix into this one.
	if err := os.RemoveAll(outDir); err != nil {
		return nil, err
	}
	if err := os.Remove(reportPath); err != nil && !os.IsNotExist(err) {
		return nil, err
	}

	cache := filepath.Join(cacheDir, "ha-expert", "cache")
	out, runErr := run(ctx, venvPython, "-m", "ha_ports_builder", "expert", domain,
		"--arch", arch, "--out", outDir, "--report", reportPath, "--cache", cache)

	rep, readErr := LoadReport(reportPath)
	if readErr != nil {
		if runErr == nil {
			return nil, readErr
		}
		return nil, commandError("expert build", runErr, out)
	}
	if rep.Status == "ok" && runErr != nil {
		return nil, commandError("expert build reported ok but exited with error", runErr, out)
	}
	return rep, nil
}

// BuildPaths returns the output folder and the report file of one build. The
// report sits next to the folder, so a later run finds the result without
// running the builder again.
func BuildPaths(cacheDir, domain, arch string) (outDir, reportPath string) {
	outDir = filepath.Join(cacheDir, "ha-expert", "builds", domain+"-"+arch)
	return outDir, outDir + ".json"
}

// LoadReport reads and checks a builder report.
func LoadReport(path string) (*Report, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("parsing builder report %s: %w", path, err)
	}
	switch rep.Status {
	case "ok", "failed", "rejected":
	default:
		return nil, fmt.Errorf("builder report %s has unknown status %q", path, rep.Status)
	}
	return &rep, nil
}

// StampReport writes the builder and layer hashes a build was made with into
// its report file. All other fields stay as the builder wrote them.
func StampReport(cacheDir, domain, arch, builderSHA, layerSHA string) error {
	_, reportPath := BuildPaths(cacheDir, domain, arch)
	return stampFile(reportPath, builderSHA, layerSHA)
}

// StampHACSReport is StampReport for the build of a HACS repository.
func StampHACSReport(cacheDir, domain, arch, builderSHA, layerSHA string) error {
	_, reportPath := HACSBuildPaths(cacheDir, domain, arch)
	return stampFile(reportPath, builderSHA, layerSHA)
}

// Outdated reports whether a build was made with another builder or layer than
// the given ones. An empty hash is unknown and not compared. A build without
// stamps is outdated as soon as one hash is known.
func Outdated(rep *Report, builderSHA, layerSHA string) bool {
	return builderSHA != "" && rep.BuilderSHA != builderSHA || layerSHA != "" && rep.LayerSHA != layerSHA
}

func stampFile(reportPath, builderSHA, layerSHA string) error {
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("parsing builder report %s: %w", reportPath, err)
	}
	builder, err := json.Marshal(builderSHA)
	if err != nil {
		return err
	}
	layer, err := json.Marshal(layerSHA)
	if err != nil {
		return err
	}
	fields["builder_sha"] = builder
	fields["layer_sha"] = layer
	out, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return os.WriteFile(reportPath, out, 0o644)
}

// LoadReports reads the expert-mode builds of arch from the cache, keyed by
// domain. HACS builds are left out, see LoadHACSReports. Only
// builds that are ok and whose port folder still exists are kept. A file that
// does not parse is skipped. A missing builds folder gives an empty map.
func LoadReports(cacheDir, arch string) (map[string]Report, error) {
	out := map[string]Report{}
	suffix := "-" + arch + ".json"
	matches, err := filepath.Glob(filepath.Join(cacheDir, "ha-expert", "builds", "*"+suffix))
	if err != nil {
		return nil, err
	}
	for _, file := range matches {
		if strings.HasPrefix(filepath.Base(file), hacsPrefix) {
			continue
		}
		rep, err := LoadReport(file)
		if err != nil || rep.Status != "ok" || rep.PortDir == nil {
			continue
		}
		if info, err := os.Stat(*rep.PortDir); err != nil || !info.IsDir() {
			continue
		}
		out[strings.TrimSuffix(filepath.Base(file), suffix)] = *rep
	}
	return out, nil
}

// ViewBuilds merges the cached builds with the builds of this session, the
// session wins for the same domain. A cached build is stale when its hashes
// differ from the current ones or are missing. While the current hashes are
// unknown, nothing is stale.
func ViewBuilds(cached, session map[string]Report, builderSHA, layerSHA string) map[string]Report {
	out := make(map[string]Report, len(cached)+len(session))
	for domain, rep := range cached {
		rep.Stale = false
		if builderSHA != "" && layerSHA != "" {
			rep.Stale = rep.BuilderSHA != builderSHA || rep.LayerSHA != layerSHA || rep.BuilderSHA == "" || rep.LayerSHA == ""
		}
		out[domain] = rep
	}
	for domain, rep := range session {
		rep.Stale = false
		out[domain] = rep
	}
	return out
}
