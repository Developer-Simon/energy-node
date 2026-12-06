package haports

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
)

// useTestKey points the catalog signature check at the test key.
func useTestKey(t *testing.T) {
	t.Helper()
	pub, err := bundle.ParsePublicKeyPEM(testPublicKey(t, "test_pub.pem"))
	if err != nil {
		t.Fatal(err)
	}
	old := publicKey
	publicKey = func() (ed25519.PublicKey, error) { return pub, nil }
	t.Cleanup(func() { publicKey = old })
}

// useLocalHosts lets the downloads reach the httptest server on 127.0.0.1.
func useLocalHosts(t *testing.T) {
	t.Helper()
	old := allowedHosts
	allowedHosts = []string{"127.0.0.1"}
	t.Cleanup(func() { allowedHosts = old })
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

// hitServer serves files by URL path and counts the requests per path.
type hitServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newHitServer(t *testing.T, files map[string][]byte) *hitServer {
	t.Helper()
	hs := &hitServer{hits: map[string]int{}}
	hs.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hs.mu.Lock()
		hs.hits[r.URL.Path]++
		hs.mu.Unlock()
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(hs.Close)
	return hs
}

func (hs *hitServer) count(path string) int {
	hs.mu.Lock()
	defer hs.mu.Unlock()
	return hs.hits[path]
}

func sha256Hex(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func TestFetchOK(t *testing.T) {
	useTestKey(t)
	useLocalHosts(t)
	raw := readTestdata(t, "catalog.json")
	sig := readTestdata(t, "catalog.json.sig")
	srv := newHitServer(t, map[string][]byte{"/catalog.json": raw, "/catalog.json.sig": sig})

	cat, gotRaw, gotSig, err := Fetch(context.Background(), srv.Client(), srv.URL+"/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotRaw, raw) || !bytes.Equal(gotSig, sig) {
		t.Fatal("Fetch returned bytes that differ from the served files")
	}
	if cat.Tag != "v2026.12.0-1" || len(cat.Ports) != 1 || cat.Ports[0].Domain != "nordpool" {
		t.Fatalf("catalog = %+v", cat)
	}
	if cat.Ports[0].Title["de"] != "Nord Pool" {
		t.Fatalf("title not read from manifest: %v", cat.Ports[0].Title)
	}
}

func TestFetchOffline(t *testing.T) {
	useTestKey(t)
	useLocalHosts(t)
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	url := srv.URL + "/catalog.json"
	client := srv.Client()
	srv.Close()

	_, _, _, err := Fetch(context.Background(), client, url)
	wantCode(t, err, "HA_PORTS_OFFLINE")
}

func TestFetchBadSignature(t *testing.T) {
	useTestKey(t)
	useLocalHosts(t)
	raw := readTestdata(t, "catalog.json")
	sig := append([]byte(nil), readTestdata(t, "catalog.json.sig")...)
	sig[0] ^= 0xff
	srv := newHitServer(t, map[string][]byte{"/catalog.json": raw, "/catalog.json.sig": sig})

	_, _, _, err := Fetch(context.Background(), srv.Client(), srv.URL+"/catalog.json")
	wantCode(t, err, "HA_PORTS_CATALOG_INVALID")
}

func TestDownloadUsesCache(t *testing.T) {
	useLocalHosts(t)
	wheel := []byte("nordpool wheel")
	srv := newHitServer(t, map[string][]byte{"/np.whl": wheel})
	c := &Catalog{Format: 2, Ports: []Port{{
		Domain: "nordpool",
		Wheel:  File{Name: "energy_node_ha_nordpool-1-py3-none-any.whl", URL: srv.URL + "/np.whl", SHA256: sha256Hex(wheel)},
		Arches: map[string][]File{"arm64": nil},
	}}}
	dir := t.TempDir()

	first, err := Download(context.Background(), srv.Client(), c, []string{"nordpool"}, "arm64", dir)
	if err != nil {
		t.Fatal(err)
	}
	if srv.count("/np.whl") != 1 {
		t.Fatalf("first download made %d requests, want 1", srv.count("/np.whl"))
	}
	second, err := Download(context.Background(), srv.Client(), c, []string{"nordpool"}, "arm64", dir)
	if err != nil {
		t.Fatal(err)
	}
	if srv.count("/np.whl") != 1 {
		t.Fatalf("cached download made a request, total %d", srv.count("/np.whl"))
	}
	if len(first) != 1 || len(second) != 1 || first[0].Path != second[0].Path {
		t.Fatalf("results differ: %+v / %+v", first, second)
	}
	if first[0].Name != "energy_node_ha_nordpool-1-py3-none-any.whl" || first[0].SHA256 != sha256Hex(wheel) {
		t.Fatalf("package = %+v", first[0])
	}
}

func TestDownloadHashMismatch(t *testing.T) {
	useLocalHosts(t)
	wheel := []byte("wrong content")
	srv := newHitServer(t, map[string][]byte{"/np.whl": wheel})
	name := "energy_node_ha_nordpool-1-py3-none-any.whl"
	wantSHA := sha256Hex([]byte("expected content"))
	c := &Catalog{Format: 2, Ports: []Port{{
		Domain: "nordpool",
		Wheel:  File{Name: name, URL: srv.URL + "/np.whl", SHA256: wantSHA},
		Arches: map[string][]File{"arm64": nil},
	}}}
	dir := t.TempDir()

	_, err := Download(context.Background(), srv.Client(), c, []string{"nordpool"}, "arm64", dir)
	wantCode(t, err, "HA_PORTS_HASH_MISMATCH")
	if _, statErr := os.Stat(filepath.Join(dir, wantSHA, name)); !os.IsNotExist(statErr) {
		t.Fatalf("file with wrong checksum left in cache: %v", statErr)
	}
}

func TestDownloadRejectsForeignRedirect(t *testing.T) {
	useLocalHosts(t)
	redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/evil.whl", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)
	wheel := []byte("nordpool wheel")
	c := &Catalog{Format: 2, Ports: []Port{{
		Domain: "nordpool",
		Wheel:  File{Name: "np-1-py3-none-any.whl", URL: redirector.URL + "/np.whl", SHA256: sha256Hex(wheel)},
		Arches: map[string][]File{"arm64": nil},
	}}}
	dir := t.TempDir()

	_, err := Download(context.Background(), redirector.Client(), c, []string{"nordpool"}, "arm64", dir)
	wantCode(t, err, "HA_PORTS_URL_REJECTED")
}

func TestDownloadDedupesSharedDependency(t *testing.T) {
	useLocalHosts(t)
	npWheel := []byte("nordpool wheel")
	otherWheel := []byte("other wheel")
	aiohttp := []byte("aiohttp wheel")
	srv := newHitServer(t, map[string][]byte{
		"/np.whl":      npWheel,
		"/other.whl":   otherWheel,
		"/aiohttp.whl": aiohttp,
	})
	dep := File{Name: "aiohttp-3-arm64.whl", URL: srv.URL + "/aiohttp.whl", SHA256: sha256Hex(aiohttp), DistName: "aiohttp", Version: "3"}
	c := &Catalog{Format: 2, Ports: []Port{
		{
			Domain: "nordpool",
			Wheel:  File{Name: "np-1-py3-none-any.whl", URL: srv.URL + "/np.whl", SHA256: sha256Hex(npWheel)},
			Arches: map[string][]File{"arm64": {dep}},
		},
		{
			Domain: "other",
			Wheel:  File{Name: "other-1-py3-none-any.whl", URL: srv.URL + "/other.whl", SHA256: sha256Hex(otherWheel)},
			Arches: map[string][]File{"arm64": {dep}},
		},
	}}
	dir := t.TempDir()

	got, err := Download(context.Background(), srv.Client(), c, []string{"nordpool", "other"}, "arm64", dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := srv.count("/aiohttp.whl"); n != 1 {
		t.Fatalf("shared dependency requested %d times, want 1", n)
	}
	if len(got) != 3 {
		t.Fatalf("got %d packages, want 3: %+v", len(got), got)
	}
}

func TestDownloadConflictingSharedName(t *testing.T) {
	c := &Catalog{Format: 2, Ports: []Port{
		{
			Domain: "nordpool",
			Wheel:  File{Name: "shared-1-py3-none-any.whl", URL: "https://127.0.0.1/a.whl", SHA256: sha256Hex([]byte("a"))},
			Arches: map[string][]File{"arm64": nil},
		},
		{
			Domain: "other",
			Wheel:  File{Name: "shared-1-py3-none-any.whl", URL: "https://127.0.0.1/b.whl", SHA256: sha256Hex([]byte("b"))},
			Arches: map[string][]File{"arm64": nil},
		},
	}}

	_, err := Download(context.Background(), &http.Client{}, c, []string{"nordpool", "other"}, "arm64", t.TempDir())
	wantCode(t, err, "HA_PORTS_CONFLICT")
}

func TestDownloadRejectsPathInFileName(t *testing.T) {
	c := &Catalog{Format: 2, Ports: []Port{{
		Domain: "nordpool",
		Wheel:  File{Name: "../evil.whl", URL: "https://127.0.0.1/a.whl", SHA256: sha256Hex([]byte("a"))},
		Arches: map[string][]File{"arm64": nil},
	}}}

	_, err := Download(context.Background(), &http.Client{}, c, []string{"nordpool"}, "arm64", t.TempDir())
	wantCode(t, err, "HA_PORTS_CATALOG_INVALID")
}

func TestCatalogFilesWritesBoth(t *testing.T) {
	raw := readTestdata(t, "catalog.json")
	sig := readTestdata(t, "catalog.json.sig")
	dir := t.TempDir()

	got, err := CatalogFiles(raw, sig, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "catalog.json" || got[1].Name != "catalog.json.sig" {
		t.Fatalf("packages = %+v", got)
	}
	if got[0].SHA256 != sha256Hex(raw) || got[1].SHA256 != sha256Hex(sig) {
		t.Fatal("checksums do not match the written files")
	}
	written, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if err != nil || !bytes.Equal(written, raw) {
		t.Fatalf("catalog.json not written: %v", err)
	}
}
