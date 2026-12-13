package host

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/hacs"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// hacsRepoRe is the owner/name form of a GitHub repository.
var hacsRepoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// Seams for the HACS directory and the HACS build on this PC; tests replace them.
var (
	fetchHACSDirectory hacs.Getter = hacs.DefaultGetter
	buildHACS                      = expert.BuildHACS
)

// loadHACSDirectory returns the HACS directory, from the cache while it is fresh.
func loadHACSDirectory(ctx context.Context, cacheDir string) (*hacs.Directory, error) {
	return hacs.Load(ctx, cacheDir, fetchHACSDirectory, time.Now)
}

// HACS is the HACS offer: the search in the directory, the HACS builds of the
// node and their update hints. Without a directory and a cache the status is
// "offline", the builds are still listed.
func (h *Host) HACS(ctx context.Context, query string) (*hostapi.HACSView, error) {
	manifest, _, err := h.loaded()
	if err != nil {
		return nil, err
	}
	if !expertArch(manifest.Arch) {
		view := expert.HACSOffer("arch_unsupported", nil, query, nil)
		return &view, nil
	}
	if _, err := findExpertPython(ctx, expert.ExecRunner); err != nil {
		view := expert.HACSOffer("no_python", nil, query, nil)
		return &view, nil
	}
	cacheDir, err := h.expertCacheRoot()
	if err != nil {
		return nil, err
	}
	builds, err := h.hacsBuilds(ctx, cacheDir, manifest)
	if err != nil {
		return nil, err
	}
	dir, err := loadHACSDirectory(ctx, cacheDir)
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

// BuildHACS runs the probe build of a HACS repository and returns its report.
// It shares the build slot with BuildExpertPort, a second build answers BUSY.
// The build is marked listed when the HACS directory has the repository.
func (h *Host) BuildHACS(ctx context.Context, req hostapi.HACSBuildRequest) (*hostapi.ExpertReport, error) {
	if !hacsRepoRe.MatchString(req.Repo) {
		return nil, &hostapi.Error{Code: "BAD_REQUEST", Detail: "repo", Status: http.StatusBadRequest}
	}
	if req.Domain != "" && !expertDomainRe.MatchString(req.Domain) {
		return nil, &hostapi.Error{Code: "BAD_REQUEST", Detail: "domain", Status: http.StatusBadRequest}
	}
	manifest, bundleDir, err := h.loaded()
	if err != nil {
		return nil, err
	}
	if !expertArch(manifest.Arch) {
		return nil, &hostapi.Error{Code: "ARCH_UNSUPPORTED", Detail: manifest.Arch, Status: http.StatusConflict}
	}
	cacheDir, err := h.expertCacheRoot()
	if err != nil {
		return nil, err
	}
	release, err := h.beginExpertBuild()
	if err != nil {
		return nil, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(ctx, expertBuildTimeout)
	defer cancel()
	py, err := findExpertPython(ctx, expert.ExecRunner)
	if err != nil {
		return nil, &hostapi.Error{Code: "NO_PYTHON", Detail: err.Error(), Status: http.StatusConflict}
	}
	cat, err := h.haPortsCatalogOnce(ctx)
	if err != nil {
		return nil, haPortsFailure(err)
	}
	if cat.cat.Builder == nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILDER_MISSING", Status: http.StatusConflict}
	}
	vpy, err := h.expertBuilderPython(ctx, py, cat, manifest, bundleDir, cacheDir)
	if err != nil {
		return nil, err
	}
	rep, err := buildHACS(ctx, vpy, req.Repo, req.Ref, req.Domain, manifest.Arch, cacheDir, hacsListed(ctx, cacheDir, req.Repo), expert.ExecRunner)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILD_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	h.rememberHACSBuild(rep, cacheDir, cat, manifest)
	view := expertReportView(rep)
	return &view, nil
}

// hacsListed reports whether the repository is in the HACS directory. Without
// a directory it is not listed, the builder then warns NOT_LISTED.
func hacsListed(ctx context.Context, cacheDir, repo string) bool {
	dir, err := loadHACSDirectory(ctx, cacheDir)
	if err != nil {
		return false
	}
	_, ok := dir.Find(repo)
	return ok
}

// hacsBuilds merges the HACS builds of the node arch in the cache with those of
// this session. The session wins for the same domain. A cached build of another
// builder or layer is stale.
func (h *Host) hacsBuilds(ctx context.Context, cacheDir string, manifest *bundle.Manifest) (map[string]expert.Report, error) {
	cached, err := expert.LoadHACSReports(cacheDir, manifest.Arch)
	if err != nil {
		return nil, err
	}
	var builderSHA, layerSHA string
	if len(cached) > 0 {
		builderSHA, layerSHA = h.buildHashes(ctx, manifest)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return expert.ViewBuilds(cached, h.hacsSession, builderSHA, layerSHA), nil
}

// rememberHACSBuild keeps an ok HACS build of this session for the offer and
// stamps it with the hashes it was made from, like rememberExpertBuild.
func (h *Host) rememberHACSBuild(rep *expert.Report, cacheDir string, cat *haPortsCatalog, manifest *bundle.Manifest) {
	if rep.Status != "ok" || rep.Domain == "" {
		return
	}
	if _, layerSHA, err := layerWheel(manifest); err == nil {
		builderSHA := cat.cat.Builder.SHA256
		if expert.StampHACSReport(cacheDir, rep.Domain, manifest.Arch, builderSHA, layerSHA) == nil {
			rep.BuilderSHA, rep.LayerSHA = builderSHA, layerSHA
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hacsSession == nil {
		h.hacsSession = map[string]expert.Report{}
	}
	h.hacsSession[rep.Domain] = *rep
}
