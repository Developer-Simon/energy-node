package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// devArch is the node arch the dev fakehost builds for.
const devArch = "arm64"

// buildTimeout bounds one probe build, as the host does.
const buildTimeout = 10 * time.Minute

var domainRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// wiring connects the expert-mode hooks of the fake backend to the real
// functions of internal/haports/expert, with the builder and layer wheels of
// this PC as the local files.
type wiring struct {
	builder  expert.LocalFile
	layer    expert.LocalFile
	cacheDir string
	run      expert.Runner
	building sync.Mutex
}

// newWiring hashes both wheels and returns the wiring. Missing files are an error.
func newWiring(builderPath, layerPath, cacheDir string, run expert.Runner) (*wiring, error) {
	builderSHA, err := fileSHA256(builderPath)
	if err != nil {
		return nil, fmt.Errorf("-expert-builder: %w", err)
	}
	layerSHA, err := fileSHA256(layerPath)
	if err != nil {
		return nil, fmt.Errorf("-expert-layer: %w", err)
	}
	return &wiring{
		builder:  expert.LocalFile{Path: builderPath, SHA256: builderSHA},
		layer:    expert.LocalFile{Path: layerPath, SHA256: layerSHA},
		cacheDir: cacheDir,
		run:      run,
	}, nil
}

// ExpertPorts is the hook of GET /api/ha-ports/expert.
func (w *wiring) ExpertPorts(ctx context.Context) (*hostapi.ExpertPortsView, error) {
	view := &hostapi.ExpertPortsView{Status: "ok", Components: []hostapi.ExpertComponent{}, Builds: w.builds()}
	py, err := expert.FindPython(ctx, w.run)
	if err != nil {
		view.Status = "no_python"
		return view, nil
	}
	view.Python = py.Version
	view.Pretest = py.Minor >= 13
	vpy, err := expert.EnsureVenv(ctx, py, w.cacheDir, w.builder, w.layer, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILDER_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	comps, err := expert.Components(ctx, vpy, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILDER_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	for _, c := range comps {
		view.Components = append(view.Components, hostapi.ExpertComponent{Domain: c.Domain, Curated: c.Curated})
	}
	return view, nil
}

// BuildExpertPort is the hook of POST /api/ha-ports/expert/build. A second
// build while one runs answers BUSY, as on the host.
func (w *wiring) BuildExpertPort(ctx context.Context, domain string) (*hostapi.ExpertReport, error) {
	if !domainRe.MatchString(domain) {
		return nil, &hostapi.Error{Code: "BAD_REQUEST", Detail: "domain", Status: http.StatusBadRequest}
	}
	if !w.building.TryLock() {
		return nil, &hostapi.Error{Code: "BUSY", Status: http.StatusConflict}
	}
	defer w.building.Unlock()

	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()
	py, err := expert.FindPython(ctx, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "NO_PYTHON", Detail: err.Error(), Status: http.StatusConflict}
	}
	vpy, err := expert.EnsureVenv(ctx, py, w.cacheDir, w.builder, w.layer, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILDER_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	rep, err := expert.Build(ctx, vpy, domain, devArch, w.cacheDir, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILD_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	view := reportView(rep)
	return &view, nil
}

// builds reads the reports of earlier builds for devArch from the cache.
// A file that does not parse is left out.
func (w *wiring) builds() map[string]hostapi.ExpertReport {
	out := map[string]hostapi.ExpertReport{}
	suffix := "-" + devArch + ".json"
	matches, _ := filepath.Glob(filepath.Join(w.cacheDir, "ha-expert", "builds", "*"+suffix))
	for _, file := range matches {
		rep, err := expert.LoadReport(file)
		if err != nil {
			continue
		}
		out[strings.TrimSuffix(filepath.Base(file), suffix)] = reportView(rep)
	}
	return out
}

// reportView copies a builder report into the view. Its lists are never nil.
func reportView(rep *expert.Report) hostapi.ExpertReport {
	view := hostapi.ExpertReport{
		Status: rep.Status, Domain: rep.Domain, Reason: rep.Reason, Detail: rep.Detail,
		Warnings: rep.Warnings, MissingNames: rep.MissingNames, Pretest: rep.Pretest,
		IssueURL: rep.IssueURL, PortDir: rep.PortDir, DevicesHint: expert.DevicesHintView(rep.DevicesHint),
	}
	if view.Warnings == nil {
		view.Warnings = []string{}
	}
	if view.MissingNames == nil {
		view.MissingNames = []string{}
	}
	return view
}

// fileSHA256 returns the hex SHA-256 of a file.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
