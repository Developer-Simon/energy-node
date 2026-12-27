package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/haports"
	"github.com/Developer-Simon/energy-node-installer/internal/haports/expert"
	"github.com/Developer-Simon/energy-node-installer/internal/selection"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// haPortsTimeout bounds the catalog download, which has no other deadline.
const haPortsTimeout = 2 * time.Minute

// Seams for the ports download; tests replace them.
var (
	fetchCatalog  = haports.Fetch
	downloadPorts = haports.Download
	// haPortsClient fetches the catalog and the wheels.
	haPortsClient = http.DefaultClient
)

var pythonABIRe = regexp.MustCompile(`^cp(\d)(\d+)$`)

// haPortsCatalog is the catalog one session has loaded.
type haPortsCatalog struct {
	cat      *haports.Catalog
	raw, sig []byte
}

// haPortsCatalogOnce returns the catalog of this session, fetching it on the
// first call. A failed fetch is not remembered, so the next call tries again.
func (h *Host) haPortsCatalogOnce(ctx context.Context) (*haPortsCatalog, error) {
	h.mu.Lock()
	cached := h.haCatalog
	h.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	ctx, cancel := context.WithTimeout(ctx, haPortsTimeout)
	defer cancel()
	cat, raw, sig, err := fetchCatalog(ctx, haPortsClient, haports.CatalogURL)
	if err != nil {
		return nil, err
	}
	loaded := &haPortsCatalog{cat: cat, raw: raw, sig: sig}
	h.mu.Lock()
	h.haCatalog = loaded
	h.mu.Unlock()
	return loaded, nil
}

// haPortsStatus maps a catalog fetch failure to the status the view shows.
// Other failures are not a status.
func haPortsStatus(err error) (string, bool) {
	var portErr *haports.Error
	if !errors.As(err, &portErr) {
		return "", false
	}
	switch portErr.Code {
	case haports.CodeOffline:
		return "offline", true
	case haports.CodeCatalogInvalid:
		return "invalid", true
	}
	return "", false
}

// haPortsFailure turns a ports download failure into HA_PORTS_DOWNLOAD_FAILED.
// The original text stays as the detail. Other errors pass unchanged.
func haPortsFailure(err error) error {
	var portErr *haports.Error
	if errors.As(err, &portErr) {
		return &hostapi.Error{Code: "HA_PORTS_DOWNLOAD_FAILED", Detail: err.Error(), Status: http.StatusBadGateway}
	}
	return err
}

// pythonMinor turns a Python ABI such as "cp313" into "3.13". Anything else
// gives "", which no port accepts.
func pythonMinor(abi string) string {
	m := pythonABIRe.FindStringSubmatch(abi)
	if m == nil {
		return ""
	}
	return m[1] + "." + m[2]
}

// haPortsInstalled reads the installed ports from the node. Without a
// connection, or when the file is missing or unreadable, nothing counts as
// installed and the result is nil.
func (h *Host) haPortsInstalled() map[string]string {
	h.mu.Lock()
	client := h.client
	h.mu.Unlock()
	if client == nil {
		return nil
	}
	tmp, err := os.CreateTemp("", "energy-node-ha-ports-installed-*.json")
	if err != nil {
		return nil
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	if err := downloadRemote(client, path.Join(h.cfg.RemoteStateDir, "ha-ports-installed.json"), tmp.Name()); err != nil {
		return nil
	}
	raw, err := os.ReadFile(tmp.Name())
	if err != nil {
		return nil
	}
	var parsed struct {
		Ports map[string]struct {
			Version string `json:"version"`
		} `json:"ports"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	installed := make(map[string]string, len(parsed.Ports))
	for domain, port := range parsed.Ports {
		installed[domain] = port.Version
	}
	return installed
}

// HAPorts lists the Home Assistant ports the bundle's catalog offers for this
// node. An armv6 node gets no list and no fetch.
func (h *Host) HAPorts(ctx context.Context) (*hostapi.HAPortsView, error) {
	manifest, _, err := h.loaded()
	if err != nil {
		return nil, err
	}
	view := &hostapi.HAPortsView{Status: "ok", Ports: []hostapi.HAPortView{}}
	if manifest.Arch == "armv6" {
		view.Status = "arch_unsupported"
		return view, nil
	}
	catalog, err := h.haPortsCatalogOnce(ctx)
	if status, ok := haPortsStatus(err); ok {
		view.Status = status
		return view, nil
	}
	if err != nil {
		return nil, haPortsFailure(err)
	}
	installed := h.haPortsInstalled()
	offers := haports.Offer(catalog.cat, manifest.Arch, pythonMinor(manifest.PythonABI), manifest.Components["energy_node_common"])
	for _, o := range offers {
		v := hostapi.HAPortView{
			Domain:      o.Domain,
			Version:     o.Version,
			Title:       o.Title,
			Description: o.Description,
			Icon:        o.Icon,
			Available:   o.Available,
			Reason:      o.Reason,
		}
		if version, ok := installed[o.Domain]; ok {
			v.Installed = version
			v.UpdateAvailable = version != o.Version
		}
		view.Ports = append(view.Ports, v)
	}
	return view, nil
}

// expertCacheDir is the cache root of the expert-mode builds and their
// staging copies. It is "" when the node has no package source.
func (h *Host) expertCacheDir() string {
	if h.cfg.Resolver == nil {
		return ""
	}
	dir := h.cfg.Resolver.CacheDir
	if dir == "" {
		dir = h.cfg.Resolver.WorkDir
	}
	return dir
}

// haPortsCacheDir is the directory the ports download caches its wheels in.
func (h *Host) haPortsCacheDir() string {
	dir := h.expertCacheDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "ha-ports")
}

// stageHAPorts puts the selected ports on the node in <RemoteStateDir>/ha-ports
// before the run. A port the offer does not mark as available is dropped with
// a log line. With no port left, the folder is emptied. Any download failure
// stops the run. Expert-mode ports go to ha-ports/expert/<domain>, each from a
// successful build on this PC. A missing build stops the run before anything
// is uploaded.
func (h *Host) stageHAPorts(ctx context.Context, client *transport.Client, sel *selection.Selection, sink hostapi.Sink) error {
	dir := path.Join(h.cfg.RemoteStateDir, "ha-ports")
	noProgress := func(int64, int64) {}
	manifest, _, err := h.loaded()
	if err != nil {
		return err
	}
	if err := checkPortConflict(sel); err != nil {
		return err
	}
	experts, err := h.prepareExpertPorts(ctx, manifest, sel)
	if err != nil {
		return err
	}
	if err := h.stageCuratedPorts(ctx, client, dir, manifest, sel, sink); err != nil {
		return err
	}
	for _, port := range experts {
		if err := stagePackages(ctx, client, path.Join(dir, "expert", port.domain), port.files, noProgress); err != nil {
			return err
		}
	}
	return nil
}

// checkPortConflict refuses a domain that is both curated and expert-mode.
func checkPortConflict(sel *selection.Selection) error {
	curated := make(map[string]bool, len(sel.HAPorts))
	for _, d := range sel.HAPorts {
		curated[d] = true
	}
	for _, d := range sel.HAPortsExpert {
		if curated[d] {
			return &hostapi.Error{Code: "HA_PORT_CONFLICT", Detail: d, Status: http.StatusConflict}
		}
	}
	return nil
}

// stageCuratedPorts stages the catalog ports of the selection in dir.
func (h *Host) stageCuratedPorts(ctx context.Context, client *transport.Client, dir string, manifest *bundle.Manifest, sel *selection.Selection, sink hostapi.Sink) error {
	noProgress := func(int64, int64) {}
	if len(sel.HAPorts) == 0 {
		return stagePackages(ctx, client, dir, []bundlesource.LocalPackage{}, noProgress)
	}
	catalog, err := h.haPortsCatalogOnce(ctx)
	if err != nil {
		return haPortsFailure(err)
	}
	arch := manifest.Arch
	offers := haports.Offer(catalog.cat, arch, pythonMinor(manifest.PythonABI), manifest.Components["energy_node_common"])
	available := make(map[string]bool, len(offers))
	for _, o := range offers {
		available[o.Domain] = o.Available
	}
	var domains []string
	for _, domain := range sel.HAPorts {
		if !available[domain] {
			sink.Log(haPortsStep, fmt.Sprintf("Home Assistant port %s is not installed, it is not available on this node", domain))
			continue
		}
		domains = append(domains, domain)
	}
	if len(domains) == 0 {
		return stagePackages(ctx, client, dir, []bundlesource.LocalPackage{}, noProgress)
	}
	cacheDir := h.haPortsCacheDir()
	if cacheDir == "" {
		return &hostapi.Error{Code: "HA_PORTS_DOWNLOAD_FAILED", Detail: "no cache directory for the ports", Status: http.StatusBadGateway}
	}
	wheels, err := downloadPorts(ctx, haPortsClient, catalog.cat, domains, arch, cacheDir)
	if err != nil {
		return haPortsFailure(err)
	}
	files, err := haports.CatalogFiles(catalog.raw, catalog.sig, filepath.Join(cacheDir, "catalog"))
	if err != nil {
		return err
	}
	return stagePackages(ctx, client, dir, append(files, wheels...), noProgress)
}

// expertStage is the set of files one expert-mode port puts on the node.
type expertStage struct {
	domain string
	files  []bundlesource.LocalPackage
}

// prepareExpertPorts checks that every expert-mode port of the selection has a
// successful and current build for the node architecture and writes its staging
// copy on this PC.
func (h *Host) prepareExpertPorts(ctx context.Context, manifest *bundle.Manifest, sel *selection.Selection) ([]expertStage, error) {
	if len(sel.HAPortsExpert) == 0 {
		return nil, nil
	}
	builderSHA, layerSHA := h.buildHashes(ctx, manifest)
	var out []expertStage
	for _, domain := range sel.HAPortsExpert {
		devices, ok := sel.ExpertDevices[domain]
		if !ok {
			return nil, &hostapi.Error{Code: "HA_EXPERT_DEVICES_INVALID", Detail: domain, Status: http.StatusBadRequest}
		}
		var src *selection.ExpertSource
		if e, ok := sel.HAPortsExpertSources[domain]; ok && e.Kind == "hacs" {
			src = &e
		}
		files, err := h.stageExpertPort(domain, manifest.Arch, devices, sel.HAPortsExpertPolling[domain], src, builderSHA, layerSHA)
		if err != nil {
			return nil, err
		}
		out = append(out, expertStage{domain: domain, files: files})
	}
	return out, nil
}

// stageExpertPort copies the build of one expert-mode port into a staging
// folder, adds devices.json and sets devices_sha256 in port.json. A non-empty
// polling block is written into the manifest of that port.json. A HACS port
// (src not nil) stages only the build of the confirmed commit. A build of
// another builder or layer is refused, it may not run on the node.
func (h *Host) stageExpertPort(domain, arch string, devices, polling json.RawMessage, src *selection.ExpertSource, builderSHA, layerSHA string) ([]bundlesource.LocalPackage, error) {
	base := h.expertCacheDir()
	if base == "" {
		return nil, notBuiltError(domain, arch)
	}
	outDir, reportPath := expert.BuildPaths(base, domain, arch)
	if src != nil {
		outDir, reportPath = expert.HACSBuildPaths(base, domain, arch)
	}
	rep, err := expert.LoadReport(reportPath)
	if err != nil || rep.Status != "ok" || rep.Domain != domain {
		return nil, notBuiltError(domain, arch)
	}
	if _, err := os.Stat(filepath.Join(outDir, "port.json")); err != nil {
		return nil, notBuiltError(domain, arch)
	}
	if src != nil {
		if src.ConfirmedCommit != src.Commit {
			return nil, &hostapi.Error{Code: "HA_HACS_NOT_CONFIRMED", Detail: domain, Status: http.StatusConflict}
		}
		commit, err := portSourceCommit(filepath.Join(outDir, "port.json"))
		if err != nil || commit != src.Commit {
			return nil, notBuiltError(domain, arch)
		}
	}

	if expert.Outdated(rep, builderSHA, layerSHA) {
		return nil, &hostapi.Error{Code: "HA_EXPERT_BUILD_STALE", Detail: domain + " " + arch, Status: http.StatusConflict}
	}

	stageDir := filepath.Join(base, "ha-expert", "stage", domain)
	if err := os.RemoveAll(stageDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || e.Name() == "port.json" {
			continue
		}
		if err := copyFile(filepath.Join(outDir, e.Name()), filepath.Join(stageDir, e.Name())); err != nil {
			return nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(stageDir, "devices.json"), devices, 0o644); err != nil {
		return nil, err
	}
	devSum := sha256.Sum256(devices)
	if err := writePortJSON(filepath.Join(outDir, "port.json"), filepath.Join(stageDir, "port.json"), hex.EncodeToString(devSum[:]), polling); err != nil {
		return nil, err
	}

	entries, err = os.ReadDir(stageDir)
	if err != nil {
		return nil, err
	}
	var files []bundlesource.LocalPackage
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		full := filepath.Join(stageDir, e.Name())
		sum, err := fileSHA256(full)
		if err != nil {
			return nil, err
		}
		files = append(files, bundlesource.LocalPackage{Name: e.Name(), File: e.Name(), SHA256: sum, Path: full})
	}
	return files, nil
}

// portSourceCommit returns the commit in the source of a port.json, "" when
// the port has none.
func portSourceCommit(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var port struct {
		Source struct {
			Commit string `json:"commit"`
		} `json:"source"`
	}
	if err := json.Unmarshal(raw, &port); err != nil {
		return "", fmt.Errorf("parsing %s: %w", path, err)
	}
	return port.Source.Commit, nil
}

// notBuiltError is the stop for a run with an expert-mode port that has no
// successful build on this PC for the node architecture.
func notBuiltError(domain, arch string) error {
	return &hostapi.Error{Code: "HA_EXPERT_NOT_BUILT", Detail: domain + " " + arch, Status: http.StatusConflict}
}

// buildHashes returns the builder and layer a current build is made of. A hash
// that cannot be found out, like the builder's without the catalog, is "".
func (h *Host) buildHashes(ctx context.Context, manifest *bundle.Manifest) (builderSHA, layerSHA string) {
	if _, sha, err := layerWheel(manifest); err == nil {
		layerSHA = sha
	}
	if cat, err := h.haPortsCatalogOnce(ctx); err == nil && cat.cat.Builder != nil {
		builderSHA = cat.cat.Builder.SHA256
	}
	return builderSHA, layerSHA
}

// writePortJSON copies port.json and sets devices_sha256 in the copy. A
// non-empty polling block goes into the manifest object of the copy, the
// other manifest fields stay. Without a polling block the manifest is not
// touched.
func writePortJSON(src, dst, devicesSHA string, polling json.RawMessage) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("parsing %s: %w", src, err)
	}
	if len(polling) > 0 {
		var manifest map[string]json.RawMessage
		if err := json.Unmarshal(fields["manifest"], &manifest); err != nil || manifest == nil {
			return fmt.Errorf("%s has no manifest object for the polling mapping", src)
		}
		manifest["polling"] = polling
		enc, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		fields["manifest"] = enc
	}
	sum, err := json.Marshal(devicesSHA)
	if err != nil {
		return err
	}
	fields["devices_sha256"] = sum
	out, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(dst, out, 0o644)
}

// copyFile copies src to dst.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// fileSHA256 returns the hex SHA-256 of the file at path.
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

// listHasStep reports whether the step list names the given step id.
func listHasStep(list []bundle.StepEntry, id string) bool {
	for _, step := range list {
		if step.ID == id {
			return true
		}
	}
	return false
}

// expertBuildTimeout bounds one probe build of an expert-mode port.
const expertBuildTimeout = 10 * time.Minute

// Seams for the expert-mode builder on this PC; tests replace them.
var (
	findExpertPython   = expert.FindPython
	ensureExpertVenv   = expert.EnsureVenv
	fetchExpertBuilder = haports.FetchFile
	expertComponents   = expert.Components
	buildExpert        = expert.Build
)

var expertDomainRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// expertArch reports whether expert-mode ports exist for the node arch.
func expertArch(arch string) bool {
	return arch == "arm64" || arch == "amd64"
}

// ExpertPorts is the expert-mode offer: the Python of this PC, the integrations
// the builder knows and the reports of the builds for the node arch. Without a
// builder in the catalog, the component list stays empty.
func (h *Host) ExpertPorts(ctx context.Context) (*hostapi.ExpertPortsView, error) {
	manifest, bundleDir, err := h.loaded()
	if err != nil {
		return nil, err
	}
	view := &hostapi.ExpertPortsView{Status: "ok", Components: []hostapi.ExpertComponent{}, Builds: map[string]hostapi.ExpertReport{}}
	if !expertArch(manifest.Arch) {
		view.Status = "arch_unsupported"
		return view, nil
	}
	py, err := findExpertPython(ctx, expert.ExecRunner)
	if err != nil {
		view.Status = "no_python"
		return view, nil
	}
	view.Python = py.Version
	view.Pretest = py.Minor >= 13
	cacheDir, err := h.expertCacheRoot()
	if err != nil {
		return nil, err
	}
	cached, err := expert.LoadReports(cacheDir, manifest.Arch)
	if err != nil {
		return nil, err
	}
	session := h.expertSessionBuilds(manifest.Arch)
	// The hashes of the wheels are not known yet, so no build is stale.
	view.Builds = expertBuildViews(expert.ViewBuilds(cached, session, "", ""))

	cat, err := h.haPortsCatalogOnce(ctx)
	if status, ok := haPortsStatus(err); ok && status == "offline" {
		view.Status = status
		return view, nil
	}
	if err != nil {
		return nil, haPortsFailure(err)
	}
	if cat.cat.Builder == nil {
		return view, nil
	}
	if _, layerSHA, err := layerWheel(manifest); err == nil {
		view.Builds = expertBuildViews(expert.ViewBuilds(cached, session, cat.cat.Builder.SHA256, layerSHA))
	}
	vpy, err := h.expertBuilderPython(ctx, py, cat, manifest, bundleDir, cacheDir)
	if err != nil {
		return nil, err
	}
	comps, err := expertComponents(ctx, vpy, expert.ExecRunner)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILDER_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	for _, c := range comps {
		view.Components = append(view.Components, hostapi.ExpertComponent{Domain: c.Domain, Curated: c.Curated})
	}
	return view, nil
}

// BuildExpertPort runs the probe build of one expert-mode port and returns its
// report. It takes up to expertBuildTimeout and refuses a second build while
// one runs (BUSY).
func (h *Host) BuildExpertPort(ctx context.Context, domain string) (*hostapi.ExpertReport, error) {
	if !expertDomainRe.MatchString(domain) {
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
	rep, err := buildExpert(ctx, vpy, domain, manifest.Arch, cacheDir, expert.ExecRunner)
	if err != nil {
		return nil, &hostapi.Error{Code: "EXPERT_BUILD_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	h.rememberExpertBuild(domain, rep, cacheDir, cat, manifest)
	view := expertReportView(rep)
	return &view, nil
}

// rememberExpertBuild keeps the report of a build of this session. An ok build
// is stamped with the hashes it was made from, so it can be told apart from
// a build of newer wheels after a restart. A failed stamp is ignored, the build
// then shows as outdated later.
func (h *Host) rememberExpertBuild(domain string, rep *expert.Report, cacheDir string, cat *haPortsCatalog, manifest *bundle.Manifest) {
	if rep.Status == "ok" {
		if _, layerSHA, err := layerWheel(manifest); err == nil {
			builderSHA := cat.cat.Builder.SHA256
			if expert.StampReport(cacheDir, domain, manifest.Arch, builderSHA, layerSHA) == nil {
				rep.BuilderSHA, rep.LayerSHA = builderSHA, layerSHA
			}
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.expertSession == nil {
		h.expertSession = map[string]expert.Report{}
	}
	h.expertSession[domain+"-"+manifest.Arch] = *rep
}

// expertSessionBuilds returns the builds of arch made in this session, keyed by domain.
func (h *Host) expertSessionBuilds(arch string) map[string]expert.Report {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]expert.Report{}
	suffix := "-" + arch
	for key, rep := range h.expertSession {
		if strings.HasSuffix(key, suffix) {
			out[strings.TrimSuffix(key, suffix)] = rep
		}
	}
	return out
}

// beginExpertBuild marks a build as running. The returned func clears the mark.
func (h *Host) beginExpertBuild() (func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.expertBuilding {
		return nil, &hostapi.Error{Code: "BUSY", Status: http.StatusConflict}
	}
	h.expertBuilding = true
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.expertBuilding = false
	}, nil
}

// expertCacheRoot is the cache of the expert-mode builds. Without a package
// source there is nowhere to build.
func (h *Host) expertCacheRoot() (string, error) {
	dir := h.expertCacheDir()
	if dir == "" {
		return "", &hostapi.Error{Code: "NO_CACHE", Status: http.StatusInternalServerError}
	}
	return dir, nil
}

// expertBuilderPython returns the Python of the builder venv. The venv holds
// the builder wheel from the catalog and the energy_node_common wheel of the
// bundle, which is the layer the port is built against.
func (h *Host) expertBuilderPython(ctx context.Context, py expert.PythonInfo, cat *haPortsCatalog, manifest *bundle.Manifest, bundleDir, cacheDir string) (string, error) {
	builderPath, err := fetchExpertBuilder(ctx, haPortsClient, *cat.cat.Builder, filepath.Join(cacheDir, "ha-expert", "builder"))
	if err != nil {
		return "", haPortsFailure(err)
	}
	layerRel, layerSHA, err := layerWheel(manifest)
	if err != nil {
		return "", err
	}
	vpy, err := ensureExpertVenv(ctx, py, cacheDir,
		expert.LocalFile{Path: builderPath, SHA256: cat.cat.Builder.SHA256},
		expert.LocalFile{Path: filepath.Join(bundleDir, filepath.FromSlash(layerRel)), SHA256: layerSHA},
		expert.ExecRunner)
	if err != nil {
		return "", &hostapi.Error{Code: "EXPERT_BUILDER_FAILED", Detail: err.Error(), Status: http.StatusInternalServerError}
	}
	return vpy, nil
}

// layerWheel finds the energy_node_common wheel in the bundle. With more than
// one, the first by name wins, so the choice is the same on every run.
func layerWheel(manifest *bundle.Manifest) (string, string, error) {
	var found string
	for rel := range manifest.Files {
		if strings.HasPrefix(rel, "wheels/energy_node_common-") && strings.HasSuffix(rel, ".whl") {
			if found == "" || rel < found {
				found = rel
			}
		}
	}
	if found == "" {
		return "", "", &hostapi.Error{Code: "EXPERT_LAYER_MISSING", Status: http.StatusInternalServerError}
	}
	return found, manifest.Files[found], nil
}

// expertBuildViews copies the builder reports of the builds into the views.
func expertBuildViews(reports map[string]expert.Report) map[string]hostapi.ExpertReport {
	out := make(map[string]hostapi.ExpertReport, len(reports))
	for domain, rep := range reports {
		out[domain] = expertReportView(&rep)
	}
	return out
}

// expertReportView copies a builder report into the view.
func expertReportView(rep *expert.Report) hostapi.ExpertReport {
	return expert.ReportView(rep)
}
