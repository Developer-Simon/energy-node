package expert

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/hacs"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
)

// hacsPrefix marks the builds of HACS repositories in the builds folder, so
// they never mix with the expert-mode builds of a domain.
const hacsPrefix = "hacs-"

// hacsDomainRe is the domain shape the builder reports. It has no dash, so a
// "hacs-" folder name always splits unambiguously.
var hacsDomainRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// HACSUpdateHint is the text key shown when a newer HACS version exists than
// the one a port was built from.
const HACSUpdateHint = "hacs_update_available"

// HACSBuildPaths returns the folder and the report file of the HACS build of
// one domain and architecture.
func HACSBuildPaths(cacheDir, domain, arch string) (outDir, reportPath string) {
	outDir = filepath.Join(cacheDir, "ha-expert", "builds", hacsPrefix+domain+"-"+arch)
	return outDir, outDir + ".json"
}

// BuildHACS probes one HACS repository on this PC. The builder writes into a
// temporary folder; only an ok build with a domain moves to its final folder
// and replaces an older one. Failed and rejected runs leave the older build
// in place. A non-empty domain is passed on to the builder, an empty one lets
// it find the domain. GITHUB_TOKEN reaches the builder through the environment.
func BuildHACS(ctx context.Context, venvPython, repo, ref, domain, arch, cacheDir string, listed bool, run Runner) (*Report, error) {
	buildsDir := filepath.Join(cacheDir, "ha-expert", "builds")
	if err := os.MkdirAll(buildsDir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp(buildsDir, hacsPrefix+"tmp-")
	if err != nil {
		return nil, err
	}
	// The builder creates the folder itself, so the empty one goes.
	if err := os.Remove(tmp); err != nil {
		return nil, err
	}
	tmpReport := tmp + ".json"
	defer func() {
		os.RemoveAll(tmp)
		os.Remove(tmpReport)
	}()

	args := []string{"-m", "ha_ports_builder", "hacs", repo, "--arch", arch, "--out", tmp, "--report", tmpReport}
	if ref != "" {
		args = append(args, "--ref", ref)
	}
	if domain != "" {
		args = append(args, "--domain", domain)
	}
	args = append(args, "--cache", filepath.Join(cacheDir, "ha-expert", "cache"))
	if listed {
		args = append(args, "--listed")
	} else {
		args = append(args, "--not-listed")
	}
	out, runErr := run(ctx, venvPython, args...)

	rep, readErr := LoadReport(tmpReport)
	if readErr != nil {
		if runErr == nil {
			return nil, readErr
		}
		return nil, commandError("HACS build", runErr, out)
	}
	if rep.Status == "ok" && runErr != nil {
		return nil, commandError("HACS build reported ok but exited with error", runErr, out)
	}
	if rep.Status != "ok" || rep.Domain == "" {
		rep.PortDir = nil
		return rep, nil
	}
	if !hacsDomainRe.MatchString(rep.Domain) {
		return nil, fmt.Errorf("HACS build reported invalid domain %q", rep.Domain)
	}

	final, finalReport := HACSBuildPaths(cacheDir, rep.Domain, arch)
	if err := os.RemoveAll(final); err != nil {
		return nil, err
	}
	if err := os.Remove(finalReport); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.Rename(tmp, final); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpReport, finalReport); err != nil {
		return nil, err
	}
	rep.PortDir = &final
	if err := setPortDir(finalReport, final); err != nil {
		return nil, err
	}
	return rep, nil
}

// setPortDir rewrites port_dir in a builder report. All other fields stay as
// the builder wrote them.
func setPortDir(reportPath, dir string) error {
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("parsing builder report %s: %w", reportPath, err)
	}
	value, err := json.Marshal(dir)
	if err != nil {
		return err
	}
	fields["port_dir"] = value
	out, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return os.WriteFile(reportPath, out, 0o644)
}

// LoadHACSReports reads the HACS builds of arch from the cache, keyed by
// domain. Only ok builds whose folder still exists are kept.
func LoadHACSReports(cacheDir, arch string) (map[string]Report, error) {
	out := map[string]Report{}
	suffix := "-" + arch + ".json"
	matches, err := filepath.Glob(filepath.Join(cacheDir, "ha-expert", "builds", hacsPrefix+"*"+suffix))
	if err != nil {
		return nil, err
	}
	for _, file := range matches {
		domain := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), hacsPrefix), suffix)
		rep, err := LoadReport(file)
		if err != nil || rep.Status != "ok" || rep.PortDir == nil || rep.Domain != domain {
			continue
		}
		if info, err := os.Stat(*rep.PortDir); err != nil || !info.IsDir() {
			continue
		}
		out[domain] = *rep
	}
	return out, nil
}

// UpdateHint returns the text key when the repository has a newer version than
// the one the port was built from, otherwise "". A release build compares the
// release tag with the directory's last version, a commit build checks that
// the directory's last commit is a prefix of the built commit.
func UpdateHint(entry hacs.Entry, src selection.ExpertSource, report *Report) string {
	if report == nil || report.Source == nil {
		return ""
	}
	if report.Source.Release {
		if report.Source.Ref == nil || entry.LastVersion == "" {
			return ""
		}
		if versionNewer(entry.LastVersion, *report.Source.Ref) {
			return HACSUpdateHint
		}
		return ""
	}
	if entry.LastCommit == "" || src.Commit == "" {
		return ""
	}
	if !strings.HasPrefix(src.Commit, entry.LastCommit) {
		return HACSUpdateHint
	}
	return ""
}

// versionNewer reports whether a is a newer version than b. Versions compare
// by their dot separated numbers after an optional "v". Anything else only
// counts as newer when it differs.
func versionNewer(a, b string) bool {
	pa, okA := versionParts(a)
	pb, okB := versionParts(b)
	if !okA || !okB {
		return a != b
	}
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func versionParts(v string) ([]int, bool) {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}
