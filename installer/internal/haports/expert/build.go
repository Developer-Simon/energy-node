package expert

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Report is the result of one builder run, read from the file that
// `expert --report` writes. Nullable fields are pointers so that null stays
// null when the report goes on to the web UI.
type Report struct {
	Status       string   `json:"status"`
	Domain       string   `json:"domain"`
	Reason       *string  `json:"reason"`
	Detail       string   `json:"detail"`
	Warnings     []string `json:"warnings"`
	MissingNames []string `json:"missing_names"`
	Pretest      string   `json:"pretest"`
	IssueURL     *string  `json:"issue_url"`
	PortDir      *string  `json:"port_dir"`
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
	buildsDir := filepath.Join(cacheDir, "ha-expert", "builds")
	outDir := filepath.Join(buildsDir, domain+"-"+arch)
	reportPath := outDir + ".json"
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

	raw, readErr := os.ReadFile(reportPath)
	if readErr != nil {
		if runErr == nil {
			runErr = readErr
		}
		return nil, commandError("expert build", runErr, out)
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, fmt.Errorf("parsing builder report %s: %w", reportPath, err)
	}
	switch rep.Status {
	case "ok", "failed", "rejected":
	default:
		return nil, fmt.Errorf("builder report has unknown status %q", rep.Status)
	}
	if rep.Status == "ok" && runErr != nil {
		return nil, commandError("expert build reported ok but exited with error", runErr, out)
	}
	return &rep, nil
}
