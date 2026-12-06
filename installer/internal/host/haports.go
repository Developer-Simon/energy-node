package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
	"github.com/Developer-Simon/energy-node-installer/internal/haports"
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

// haPortsCacheDir is the directory the ports download caches its wheels in.
func (h *Host) haPortsCacheDir() string {
	if h.cfg.Resolver == nil {
		return ""
	}
	dir := h.cfg.Resolver.CacheDir
	if dir == "" {
		dir = h.cfg.Resolver.WorkDir
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "ha-ports")
}

// stageHAPorts puts the selected ports on the node in <RemoteStateDir>/ha-ports
// before the run. A port the offer does not mark as available is dropped with
// a log line. With no port left, the folder is emptied. Any download failure
// stops the run.
func (h *Host) stageHAPorts(ctx context.Context, client *transport.Client, sel *selection.Selection, sink hostapi.Sink) error {
	dir := path.Join(h.cfg.RemoteStateDir, "ha-ports")
	noProgress := func(int64, int64) {}
	manifest, _, err := h.loaded()
	if err != nil {
		return err
	}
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

// listHasStep reports whether the step list names the given step id.
func listHasStep(list []bundle.StepEntry, id string) bool {
	for _, step := range list {
		if step.ID == id {
			return true
		}
	}
	return false
}
