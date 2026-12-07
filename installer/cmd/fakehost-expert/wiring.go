package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/hacs"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// devArch is the node arch the dev fakehost builds for.
const devArch = "arm64"

// buildTimeout bounds one probe build, as the host does.
const buildTimeout = 10 * time.Minute

var domainRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// hacsRepoRe is the owner/name form of a GitHub repository, as the host takes it.
var hacsRepoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// wiring connects the expert-mode hooks of the fake backend to the real
// functions of internal/haports/expert, with the builder and layer wheels of
// this PC as the local files.
type wiring struct {
	builder  expert.LocalFile
	layer    expert.LocalFile
	cacheDir string
	run      expert.Runner
	building sync.Mutex
	// session holds the reports of the builds of this run, keyed by domain.
	sessMu  sync.Mutex
	session map[string]expert.Report
	// getter downloads the HACS directory, the real one unless a test replaces it.
	getter hacs.Getter
	// hacsSession holds the ok HACS builds of this run, keyed by domain.
	hacsSession map[string]expert.Report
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
		builder:     expert.LocalFile{Path: builderPath, SHA256: builderSHA},
		layer:       expert.LocalFile{Path: layerPath, SHA256: layerSHA},
		cacheDir:    cacheDir,
		run:         run,
		session:     map[string]expert.Report{},
		getter:      hacs.DefaultGetter,
		hacsSession: map[string]expert.Report{},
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
	w.remember(domain, rep)
	view := reportView(rep)
	return &view, nil
}

// remember keeps the report of a build of this run. An ok build is stamped
// with the hashes of the wheels it was made from, a failed stamp is ignored.
func (w *wiring) remember(domain string, rep *expert.Report) {
	if rep.Status == "ok" && expert.StampReport(w.cacheDir, domain, devArch, w.builder.SHA256, w.layer.SHA256) == nil {
		rep.BuilderSHA, rep.LayerSHA = w.builder.SHA256, w.layer.SHA256
	}
	w.sessMu.Lock()
	defer w.sessMu.Unlock()
	w.session[domain] = *rep
}

// builds lists the builds of devArch from the cache and this run. The hashes
// of the wheels are known here, so stale builds are marked.
func (w *wiring) builds() map[string]hostapi.ExpertReport {
	cached, err := expert.LoadReports(w.cacheDir, devArch)
	if err != nil {
		cached = map[string]expert.Report{}
	}
	w.sessMu.Lock()
	defer w.sessMu.Unlock()
	reports := expert.ViewBuilds(cached, w.session, w.builder.SHA256, w.layer.SHA256)
	out := make(map[string]hostapi.ExpertReport, len(reports))
	for domain, rep := range reports {
		out[domain] = reportView(&rep)
	}
	return out
}

// HACS is the hook of GET /api/ha-ports/hacs. The directory comes from the
// real download, or from the cache while it is fresh.
func (w *wiring) HACS(ctx context.Context, query string) (*hostapi.HACSView, error) {
	if _, err := expert.FindPython(ctx, w.run); err != nil {
		view := expert.HACSOffer("no_python", nil, query, nil)
		return &view, nil
	}
	builds := w.hacsBuilds()
	dir, err := hacs.Load(ctx, w.cacheDir, w.getter, time.Now)
	if errors.Is(err, hacs.ErrOffline) {
		view := expert.HACSOffer("offline", nil, query, builds)
		return &view, nil
	}
	if err != nil {
		return nil, &hostapi.Error{Code: "HACS_DIRECTORY_FAILED", Detail: err.Error(), Status: http.StatusBadGateway}
	}
	view := expert.HACSOffer("ok", dir, query, builds)
	return &view, nil
}

// BuildHACS is the hook of POST /api/ha-ports/hacs/build. It shares the build
// slot with BuildExpertPort, a second build while one runs answers BUSY.
func (w *wiring) BuildHACS(ctx context.Context, req hostapi.HACSBuildRequest) (*hostapi.ExpertReport, error) {
	if !hacsRepoRe.MatchString(req.Repo) {
		return nil, &hostapi.Error{Code: "BAD_REQUEST", Detail: "repo", Status: http.StatusBadRequest}
	}
	if req.Domain != "" && !domainRe.MatchString(req.Domain) {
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
	listed := false
	if dir, err := hacs.Load(ctx, w.cacheDir, w.getter, time.Now); err == nil {
		_, listed = dir.Find(req.Repo)
	}
	rep, err := expert.BuildHACS(ctx, vpy, req.Repo, req.Ref, req.Domain, devArch, w.cacheDir, listed, w.run)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILD_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	w.rememberHACS(rep)
	view := reportView(rep)
	return &view, nil
}

// rememberHACS keeps an ok HACS build of this run for the offer.
func (w *wiring) rememberHACS(rep *expert.Report) {
	if rep.Status != "ok" || rep.Domain == "" {
		return
	}
	w.sessMu.Lock()
	defer w.sessMu.Unlock()
	w.hacsSession[rep.Domain] = *rep
}

// hacsBuilds lists the HACS builds of devArch from the cache and this run, the run wins.
func (w *wiring) hacsBuilds() map[string]expert.Report {
	cached, err := expert.LoadHACSReports(w.cacheDir, devArch)
	if err != nil {
		cached = map[string]expert.Report{}
	}
	w.sessMu.Lock()
	defer w.sessMu.Unlock()
	for domain, rep := range w.hacsSession {
		cached[domain] = rep
	}
	return cached
}

// reportView copies a builder report into the view. Its lists are never nil.
func reportView(rep *expert.Report) hostapi.ExpertReport {
	return expert.ReportView(rep)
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
