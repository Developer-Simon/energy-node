package haports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Developer-Simon/energy-node-installer/internal/bundlesource"
)

// CatalogURL is the latest published ports catalog. Its signature lives at
// the same URL with ".sig" appended.
const CatalogURL = "https://github.com/Developer-Simon/energy-node-ha-ports/releases/latest/download/catalog.json"

// Error codes of the ports download. Callers match them with errors.As.
const (
	CodeOffline        = "HA_PORTS_OFFLINE"
	CodeCatalogInvalid = "HA_PORTS_CATALOG_INVALID"
	CodeConflict       = "HA_PORTS_CONFLICT"
	CodeHashMismatch   = "HA_PORTS_HASH_MISMATCH"
	CodeURLRejected    = "HA_PORTS_URL_REJECTED"
)

// Error is a ports download failure with a stable code and a detail for the
// log, such as the file name.
type Error struct {
	Code   string
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

const (
	maxCatalogBytes = 4 << 20
	maxWheelBytes   = 128 << 20
	maxRedirects    = 5
)

// allowedHosts are the hosts a catalog or wheel URL may name. GitHub serves
// release downloads from its asset hosts. Tests replace the variable.
var allowedHosts = []string{
	"github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
	"files.pythonhosted.org",
}

// publicKey yields the key that signs the catalog. Tests replace it with
// the test key.
var publicKey = EmbeddedPublicKey

// Fetch downloads the catalog and its signature from url, checks the
// signature with the embedded key, and parses the catalog.
func Fetch(ctx context.Context, client *http.Client, url string) (cat *Catalog, raw, sig []byte, err error) {
	if err := checkURL(url); err != nil {
		return nil, nil, nil, err
	}
	raw, err = getFile(ctx, client, url, maxCatalogBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	sig, err = getFile(ctx, client, url+".sig", maxCatalogBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	pub, err := publicKey()
	if err != nil {
		return nil, nil, nil, &Error{Code: CodeCatalogInvalid, Detail: err.Error()}
	}
	if err := Verify(raw, sig, pub); err != nil {
		return nil, nil, nil, &Error{Code: CodeCatalogInvalid, Detail: err.Error()}
	}
	cat, err = Parse(raw)
	if err != nil {
		return nil, nil, nil, &Error{Code: CodeCatalogInvalid, Detail: err.Error()}
	}
	for _, p := range cat.Ports {
		if err := checkFileNames(p); err != nil {
			return nil, nil, nil, err
		}
	}
	return cat, raw, sig, nil
}

// Download fetches the wheels of the given ports for one arch into cacheDir,
// each under its SHA-256, and returns them as local packages. A file that is
// already cached with the right checksum is not fetched again.
func Download(ctx context.Context, client *http.Client, c *Catalog, domains []string, arch, cacheDir string) ([]bundlesource.LocalPackage, error) {
	files, err := wantedFiles(c, domains, arch)
	if err != nil {
		return nil, err
	}
	out := make([]bundlesource.LocalPackage, 0, len(files))
	for _, f := range files {
		path, err := fetchFile(ctx, client, f, cacheDir)
		if err != nil {
			return nil, err
		}
		out = append(out, bundlesource.LocalPackage{Name: f.Name, File: f.Name, SHA256: f.SHA256, Path: path})
	}
	return out, nil
}

// CatalogFiles writes the catalog and its signature into dir and returns
// them as local packages, so stagePackages can place them with the wheels.
func CatalogFiles(raw, sig []byte, dir string) ([]bundlesource.LocalPackage, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	files := []struct {
		name string
		data []byte
	}{{"catalog.json", raw}, {"catalog.json.sig", sig}}
	out := make([]bundlesource.LocalPackage, 0, len(files))
	for _, f := range files {
		path := filepath.Join(dir, f.name)
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(f.data)
		out = append(out, bundlesource.LocalPackage{Name: f.name, File: f.name, SHA256: hex.EncodeToString(sum[:]), Path: path})
	}
	return out, nil
}

// wantedFiles lists the wheels of the ports for arch, each once, in the
// order the ports are given. Two different files with one name are a conflict.
func wantedFiles(c *Catalog, domains []string, arch string) ([]File, error) {
	seen := map[string]File{}
	var files []File
	add := func(f File) error {
		if !validWheelName(f.Name) || !validSHA256(f.SHA256) {
			return &Error{Code: CodeCatalogInvalid, Detail: f.Name}
		}
		if prev, ok := seen[f.Name]; ok {
			if prev.SHA256 != f.SHA256 {
				return &Error{Code: CodeConflict, Detail: f.Name}
			}
			return nil
		}
		seen[f.Name] = f
		files = append(files, f)
		return nil
	}
	for _, domain := range domains {
		p, ok := findPort(c, domain)
		if !ok {
			return nil, &Error{Code: CodeCatalogInvalid, Detail: "unknown port " + domain}
		}
		deps, ok := p.Arches[arch]
		if !ok {
			return nil, &Error{Code: CodeCatalogInvalid, Detail: domain + " has no wheels for " + arch}
		}
		if err := add(p.Wheel); err != nil {
			return nil, err
		}
		for _, f := range deps {
			if err := add(f); err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

func findPort(c *Catalog, domain string) (Port, bool) {
	for _, p := range c.Ports {
		if p.Domain == domain {
			return p, true
		}
	}
	return Port{}, false
}

// checkFileNames rejects a catalog whose wheel names could leave the cache.
func checkFileNames(p Port) error {
	names := []File{p.Wheel}
	for _, files := range p.Arches {
		names = append(names, files...)
	}
	for _, f := range names {
		if !validWheelName(f.Name) {
			return &Error{Code: CodeCatalogInvalid, Detail: f.Name}
		}
	}
	return nil
}

// validWheelName accepts a plain wheel file name: no path parts, ending in .whl.
func validWheelName(name string) bool {
	return name != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, `/\`) && strings.HasSuffix(name, ".whl")
}

func validSHA256(sum string) bool {
	raw, err := hex.DecodeString(sum)
	return err == nil && len(raw) == sha256.Size && strings.ToLower(sum) == sum
}

// FetchFile returns the cached path of one catalog file, downloading it when
// the cache does not hold the right checksum. The expert-mode builder wheel
// comes this way.
func FetchFile(ctx context.Context, client *http.Client, f File, cacheDir string) (string, error) {
	return fetchFile(ctx, client, f, cacheDir)
}

// fetchFile returns the cached path of f, downloading it first when the cache
// does not hold a file with the right checksum. The download goes to a .part
// file that is renamed only after its checksum matches.
func fetchFile(ctx context.Context, client *http.Client, f File, cacheDir string) (string, error) {
	dir := filepath.Join(cacheDir, f.SHA256)
	path := filepath.Join(dir, f.Name)
	if sum, err := fileSHA256(path); err == nil && sum == f.SHA256 {
		return path, nil
	}
	if err := checkURL(f.URL); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	part := path + ".part"

	resp, err := get(ctx, client, f.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	out, err := os.Create(part)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, maxWheelBytes+1))
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(part)
		return "", &Error{Code: CodeOffline, Detail: err.Error()}
	}
	if n > maxWheelBytes {
		os.Remove(part)
		return "", &Error{Code: CodeCatalogInvalid, Detail: f.Name + " is larger than the size limit"}
	}
	if hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		os.Remove(part)
		return "", &Error{Code: CodeHashMismatch, Detail: f.Name}
	}
	if err := os.Rename(part, path); err != nil {
		os.Remove(part)
		return "", err
	}
	return path, nil
}

// getFile reads a small file, at most maxBytes long.
func getFile(ctx context.Context, client *http.Client, u string, maxBytes int64) ([]byte, error) {
	resp, err := get(ctx, client, u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, &Error{Code: CodeOffline, Detail: err.Error()}
	}
	if int64(len(data)) > maxBytes {
		return nil, &Error{Code: CodeCatalogInvalid, Detail: u + " is larger than the size limit"}
	}
	return data, nil
}

// get starts a GET request under the redirect policy. A redirect to a host
// outside allowedHosts is refused with CodeURLRejected. A transport failure
// is CodeOffline. The caller closes the body.
func get(ctx context.Context, client *http.Client, u string) (*http.Response, error) {
	var rejected error
	c := *client
	c.CheckRedirect = redirectPolicy(&rejected)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, &Error{Code: CodeURLRejected, Detail: u}
	}
	resp, err := c.Do(req)
	if rejected != nil {
		if resp != nil {
			resp.Body.Close()
		}
		return nil, rejected
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, &Error{Code: CodeOffline, Detail: err.Error()}
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, &Error{Code: CodeOffline, Detail: fmt.Sprintf("%s answered HTTP %d", u, resp.StatusCode)}
	}
	return resp, nil
}

// redirectPolicy follows a redirect only to https and an allowed host, and
// stores the refusal in rejected so the caller can report it.
func redirectPolicy(rejected *error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			*rejected = &Error{Code: CodeURLRejected, Detail: "too many redirects"}
			return *rejected
		}
		if err := checkURL(req.URL.String()); err != nil {
			*rejected = err
			return err
		}
		return nil
	}
}

// checkURL accepts only https URLs on an allowed host.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !hostAllowed(u.Hostname()) {
		return &Error{Code: CodeURLRejected, Detail: raw}
	}
	return nil
}

func hostAllowed(host string) bool {
	for _, a := range allowedHosts {
		if strings.EqualFold(a, host) {
			return true
		}
	}
	return false
}

// fileSHA256 returns the lower-case hex SHA-256 of a file.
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
