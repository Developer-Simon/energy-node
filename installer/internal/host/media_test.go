package host

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/media"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"golang.org/x/crypto/ssh"
)

// newMediaHost baut einen Wirt mit Medienverzeichnis und Schluesselordner in tmp.
func newMediaHost(t *testing.T, mediaDir string) *Host {
	t.Helper()
	h, err := New(Config{
		BundleDir:      t.TempDir(),
		IdentityDir:    t.TempDir(),
		KnownHostsPath: filepath.Join(t.TempDir(), "known_hosts"),
		MediaDir:       mediaDir,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

func TestDescribeOffersMediaFirst(t *testing.T) {
	with := newMediaHost(t, t.TempDir()).Describe().EntryPoints
	if len(with) == 0 || with[0] != "media" {
		t.Errorf("EntryPoints with MediaDir = %v, want media first", with)
	}
	without := newMediaHost(t, "").Describe().EntryPoints
	if slices.Contains(without, "media") {
		t.Errorf("EntryPoints without MediaDir = %v, want no media", without)
	}
}

func TestMediaWriteFillsTheInstallerKey(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	h := newMediaHost(t, t.TempDir())
	var got media.WriteRequest
	h.mediaStart = func(_ context.Context, req media.WriteRequest) error {
		got = req
		return nil
	}
	err := h.MediaWrite(context.Background(), hostapi.MediaWriteRequest{
		Device:   "pi4",
		Drive:    "/dev/sdb",
		Confirm:  "yes",
		Settings: hostapi.MediaSettings{Hostname: "energy-node", User: "node", Timezone: "Europe/Berlin", Keyboard: "de"},
	})
	if err != nil {
		t.Fatalf("MediaWrite: %v", err)
	}
	if !strings.HasPrefix(got.Settings.AuthorizedKey, "ssh-ed25519 ") {
		t.Errorf("AuthorizedKey = %q, want an ssh-ed25519 line", got.Settings.AuthorizedKey)
	}
}

func TestMediaUnsupportedWithoutLinux(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("checks the non-Linux answer")
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("media mode is supported on Windows and macOS, so the unsupported answer does not apply")
	}
	h := newMediaHost(t, t.TempDir())
	_, err := h.MediaCatalog(context.Background())
	assertAPIError(t, err, hostapi.MediaErrUnsupported, http.StatusNotImplemented)
}

func TestMediaCatalogListsTheDebianDevicesAndMarksI386Unsupported(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	h := newMediaHost(t, t.TempDir())
	catalog, err := h.MediaCatalog(context.Background())
	if err != nil {
		t.Fatalf("MediaCatalog: %v", err)
	}
	if len(catalog.Devices) != 8 {
		t.Fatalf("catalog has %d devices, want 8", len(catalog.Devices))
	}
	for _, d := range catalog.Devices {
		if d.ID == "deb-i386" && !d.Unsupported {
			t.Errorf("deb-i386.unsupported = false, want true")
		}
	}
}

// newDebianCatalogHost baut einen Wirt, dessen Katalog-Zwischenspeicher offline
// arbeitet: Debian-Release und OS-Liste kommen nur aus dir.
func newDebianCatalogHost(t *testing.T, dir string, keys openpgp.EntityList) *Host {
	t.Helper()
	h := newMediaHost(t, dir)
	h.mediaCache = &media.Cache{
		Dir:       dir,
		DebianURL: "http://127.0.0.1:1",
		OSListURL: "http://127.0.0.1:1/os_list.json",
		DebianKey: keys,
	}
	return h
}

func TestMediaCatalogOffersTheCachedDebianISO(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	dir := t.TempDir()
	keys := hostTestKeys(t)
	iso := []byte("debian netinst test image")
	isoSum := sha512.Sum512(iso)
	name := "debian-13.7.0-amd64-netinst.iso"
	signed := []byte(hex.EncodeToString(isoSum[:]) + "  " + name + "\n")
	sig := hostTestSignature(t, keys, signed)

	// Der gespeicherte Stand: signiertes SHA512SUMS und die geprueften ISO-Dateien.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "debian-amd64.SHA512SUMS"), signed, 0o644))
	must(os.WriteFile(filepath.Join(dir, "debian-amd64.SHA512SUMS.sign"), sig, 0o644))
	must(os.MkdirAll(filepath.Join(dir, "images"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "images", name), iso, 0o644))
	must(os.WriteFile(filepath.Join(dir, "images", name+".sha512"), signed, 0o644))

	catalog, err := newDebianCatalogHost(t, dir, keys).MediaCatalog(context.Background())
	if err != nil {
		t.Fatalf("MediaCatalog: %v", err)
	}
	var amd64, arm64 *hostapi.MediaDevice
	for i := range catalog.Devices {
		switch catalog.Devices[i].ID {
		case "deb-amd64":
			amd64 = &catalog.Devices[i]
		case "deb-arm64":
			arm64 = &catalog.Devices[i]
		}
	}
	if amd64 == nil || amd64.Image == nil {
		t.Fatalf("deb-amd64 has no image: %+v", amd64)
	}
	img := amd64.Image
	if img.Name != name || img.Arch != "amd64" {
		t.Errorf("image = %q/%q, want %q/amd64", img.Name, img.Arch, name)
	}
	if img.DownloadSize != int64(len(iso)) || img.ExtractSize != int64(len(iso)) {
		t.Errorf("sizes = %d/%d, want %d", img.DownloadSize, img.ExtractSize, len(iso))
	}
	if !img.Cached {
		t.Error("Cached = false for the stored ISO")
	}
	if arm64 == nil || arm64.Image != nil {
		t.Errorf("deb-arm64.image = %+v, want nil without a stored release", arm64)
	}
}

func TestMediaCatalogSkipsTheDebianLookupForUnsupportedDevices(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	var i386Hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/i386/") {
			atomic.AddInt32(&i386Hits, 1)
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	h := newMediaHost(t, t.TempDir())
	h.mediaCache = &media.Cache{
		Dir:       t.TempDir(),
		DebianURL: srv.URL,
		OSListURL: "http://127.0.0.1:1/os_list.json",
		DebianKey: hostTestKeys(t),
	}
	catalog, err := h.MediaCatalog(context.Background())
	if err != nil {
		t.Fatalf("MediaCatalog: %v", err)
	}
	var found bool
	for _, d := range catalog.Devices {
		if d.ID != "deb-i386" {
			continue
		}
		found = true
		if d.Image != nil {
			t.Errorf("deb-i386 has an image %+v, want nil (unsupported)", d.Image)
		}
	}
	if !found {
		t.Fatal("catalog has no deb-i386 device")
	}
	if n := atomic.LoadInt32(&i386Hits); n != 0 {
		t.Errorf("requests for the i386 release = %d, want 0", n)
	}
}

func TestMediaCatalogLeavesDebianImageNilWithoutAStoredRelease(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	catalog, err := newDebianCatalogHost(t, t.TempDir(), hostTestKeys(t)).MediaCatalog(context.Background())
	if err != nil {
		t.Fatalf("MediaCatalog: %v", err)
	}
	for _, d := range catalog.Devices {
		if d.Image != nil {
			t.Errorf("device %s has an image offline without any stored data", d.ID)
		}
	}
}

// hostTestKeys erzeugt einen Wegwerfschluessel, mit dem die Tests das
// SHA512SUMS signieren.
func hostTestKeys(t *testing.T) openpgp.EntityList {
	t.Helper()
	entity, err := openpgp.NewEntity("Test Signer", "", "test@example.invalid", nil)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	return openpgp.EntityList{entity}
}

// hostTestSignature liefert eine ASCII-geschuetzte losgeloeste Signatur ueber data.
func hostTestSignature(t *testing.T, keys openpgp.EntityList, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, "PGP SIGNATURE", nil)
	if err != nil {
		t.Fatalf("armor.Encode: %v", err)
	}
	if err := openpgp.DetachSign(w, keys[0], bytes.NewReader(data), nil); err != nil {
		t.Fatalf("DetachSign: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close armor: %v", err)
	}
	return buf.Bytes()
}

func TestMediaReachableRejectsBadHosts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	h := newMediaHost(t, t.TempDir())
	for _, host := range []string{"", "a/b", "energy node.local"} {
		_, err := h.MediaReachable(context.Background(), host)
		assertAPIError(t, err, "BAD_REQUEST", http.StatusBadRequest)
	}
}

func TestPinnedKeyReadsTheKnownHostsEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	hk, err := media.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.PinHostKey(path, "energy-node.local", hk.Public); err != nil {
		t.Fatal(err)
	}
	got := pinnedKey(path, "energy-node.local")
	if got == nil || !bytes.Equal(got.Marshal(), hk.Public.Marshal()) {
		t.Errorf("pinnedKey = %v, want the pinned installer key", got)
	}
	if got := pinnedKey(path, "other.local"); got != nil {
		t.Errorf("pinnedKey for an unknown host = %v, want nil", got)
	}
}

func TestMediaErrorsMapToCodes(t *testing.T) {
	cases := []struct {
		err    error
		code   string
		status int
	}{
		{media.ErrBusy, hostapi.MediaErrBusy, http.StatusConflict},
		{media.ErrDriveGone, hostapi.MediaErrDriveGone, http.StatusConflict},
		{media.ErrConfirm, hostapi.MediaErrConfirmMismatch, http.StatusBadRequest},
		{media.ErrSettings, hostapi.MediaErrInvalidSettings, http.StatusBadRequest},
		{media.ErrImagerMissing, hostapi.MediaErrImagerMissing, http.StatusConflict},
		{media.ErrTooSmall, hostapi.MediaErrTooSmall, http.StatusBadRequest},
		{media.ErrSignature, hostapi.MediaErrSignatureInvalid, http.StatusBadGateway},
		{media.ErrDebianUnavailable, hostapi.MediaErrDebianUnavailable, http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		assertAPIError(t, mediaError(c.err), c.code, c.status)
	}
	if err := mediaError(nil); err != nil {
		t.Errorf("mediaError(nil) = %v", err)
	}
}

// debianWriteRequest ist ein gueltiger Schreibauftrag fuer den amd64-Stick.
func debianWriteRequest() hostapi.MediaWriteRequest {
	return hostapi.MediaWriteRequest{
		Device:  "deb-amd64",
		Drive:   "/dev/sdb",
		Confirm: "yes",
		Settings: hostapi.MediaSettings{
			Hostname:    "energy-node",
			User:        "node",
			Timezone:    "Europe/Berlin",
			Keyboard:    "de",
			InstallLang: "de",
			SystemLang:  "de",
		},
	}
}

// useFakeStick ersetzt die Laufwerkssuche des Schreibers durch einen USB-Stick.
func useFakeStick(t *testing.T, h *Host) *media.Writer {
	t.Helper()
	w, err := h.writer()
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	w.Drives = func(context.Context) ([]media.Drive, error) {
		return []media.Drive{{Path: "/dev/sdb", Model: "Stick", Size: 64 << 30, Transport: "usb", Removable: true}}, nil
	}
	return w
}

func TestDebianWriteWithBadSignatureStartsNoJob(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/SHA512SUMS.sign"):
			_, _ = w.Write([]byte("garbage, not a signature"))
		case strings.HasSuffix(r.URL.Path, "/SHA512SUMS"):
			_, _ = w.Write([]byte("0000  netinst.iso\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	h := newMediaHost(t, t.TempDir())
	h.mediaCache = &media.Cache{
		Dir:       t.TempDir(),
		DebianURL: srv.URL,
		OSListURL: "http://127.0.0.1:1/os_list.json",
		DebianKey: hostTestKeys(t),
	}
	w := useFakeStick(t, h)
	err := h.MediaWrite(context.Background(), debianWriteRequest())
	assertAPIError(t, err, hostapi.MediaErrSignatureInvalid, http.StatusBadGateway)
	if state := w.View().State; state != media.JobIdle {
		t.Errorf("job state = %s after a bad signature, want idle", state)
	}
}

func TestDebianWriteWithUnreachableReleaseStartsNoJob(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	h := newMediaHost(t, t.TempDir())
	h.mediaCache = &media.Cache{
		Dir:       t.TempDir(),
		DebianURL: "http://127.0.0.1:1",
		OSListURL: "http://127.0.0.1:1/os_list.json",
		DebianKey: hostTestKeys(t),
	}
	w := useFakeStick(t, h)
	err := h.MediaWrite(context.Background(), debianWriteRequest())
	assertAPIError(t, err, hostapi.MediaErrDebianUnavailable, http.StatusServiceUnavailable)
	if state := w.View().State; state != media.JobIdle {
		t.Errorf("job state = %s with no release, want idle", state)
	}
}

func TestMediaWriteAskBeforeEraseDecodesNilWhenMissing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("media mode is Linux only")
	}
	cases := []struct {
		name string
		body string
		want *bool
	}{
		{
			name: "missing",
			body: `{"device":"deb-amd64","drive":"/dev/sdb","confirm":"yes","settings":{"hostname":"energy-node","user":"node","install_lang":"de","system_lang":"en"}}`,
			want: nil,
		},
		{
			name: "explicit false",
			body: `{"device":"deb-amd64","drive":"/dev/sdb","confirm":"yes","settings":{"hostname":"energy-node","user":"node","ask_before_erase":false,"install_lang":"de","system_lang":"en"}}`,
			want: new(bool),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var req hostapi.MediaWriteRequest
			if err := json.Unmarshal([]byte(c.body), &req); err != nil {
				t.Fatalf("Unmarshal: %v", err)
			}
			h := newMediaHost(t, t.TempDir())
			var got media.WriteRequest
			h.mediaStart = func(_ context.Context, r media.WriteRequest) error {
				got = r
				return nil
			}
			if err := h.MediaWrite(context.Background(), req); err != nil {
				t.Fatalf("MediaWrite: %v", err)
			}
			switch {
			case c.want == nil && got.AskBeforeErase != nil:
				t.Errorf("AskBeforeErase = %v, want nil", *got.AskBeforeErase)
			case c.want != nil && (got.AskBeforeErase == nil || *got.AskBeforeErase):
				t.Errorf("AskBeforeErase = %v, want false", got.AskBeforeErase)
			}
			if got.InstallLang != "de" || got.SystemLang != "en" {
				t.Errorf("languages = %q/%q, want de/en", got.InstallLang, got.SystemLang)
			}
		})
	}
}

// assertAPIError prueft, dass err ein *hostapi.Error mit Code und Status ist.
func assertAPIError(t *testing.T, err error, code string, status int) {
	t.Helper()
	var apiErr *hostapi.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v, want a hostapi.Error %s", err, code)
	}
	if apiErr.Code != code || apiErr.Status != status {
		t.Errorf("error = %s/%d, want %s/%d", apiErr.Code, apiErr.Status, code, status)
	}
}

func TestExecRunnerMergesOutputAndReportsTheExitCode(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses /bin/sh")
	}
	out, wait, err := execRunner(context.Background(), "/bin/sh", "-c", "echo out; echo err >&2; exit 3")
	if err != nil {
		t.Fatalf("execRunner: %v", err)
	}
	data, err := io.ReadAll(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	out.Close()
	code, werr := wait()
	if werr != nil || code != 3 {
		t.Errorf("wait() = %d, %v, want 3, nil", code, werr)
	}
	if got := string(data); !strings.Contains(got, "out") || !strings.Contains(got, "err") {
		t.Errorf("output = %q, want stdout and stderr merged", got)
	}
}

func TestExpectedMediaKeyBorrowsTheKeyOfTheMedium(t *testing.T) {
	path := filepath.Join(t.TempDir(), "known_hosts")
	hk, err := media.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.PinHostKey(path, "energy-node.local", hk.Public); err != nil {
		t.Fatal(err)
	}

	key, borrowed := expectedMediaKey(path, "energy-node.local", "energy-node.local")
	if key == nil || borrowed {
		t.Errorf("own entry: key %v, borrowed %v, want the key and false", key, borrowed)
	}

	key, borrowed = expectedMediaKey(path, "192.0.2.10", "energy-node.local")
	if key == nil || !bytes.Equal(key.Marshal(), hk.Public.Marshal()) || !borrowed {
		t.Errorf("IP address: key %v, borrowed %v, want the medium key and true", key, borrowed)
	}

	if key, borrowed = expectedMediaKey(path, "192.0.2.10", ""); key != nil || borrowed {
		t.Errorf("no medium: key %v, borrowed %v, want nil and false", key, borrowed)
	}
}

// stubMediaProbe ersetzt die SSH-Pruefung. Der Rechner antwortet immer und zeigt key.
func stubMediaProbe(t *testing.T, key ssh.PublicKey) *ssh.PublicKey {
	t.Helper()
	var probed ssh.PublicKey
	orig := mediaProbe
	mediaProbe = func(_ context.Context, _ string, want ssh.PublicKey) media.Reachability {
		probed = want
		return media.Reachability{Reachable: true, KeyMatches: want != nil && bytes.Equal(want.Marshal(), key.Marshal())}
	}
	t.Cleanup(func() { mediaProbe = orig })
	return &probed
}

func TestMediaReachablePinsTheMediumKeyForAnIPAddress(t *testing.T) {
	h := newMediaHost(t, t.TempDir())
	hk, err := media.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.PinHostKey(h.cfg.KnownHostsPath, "energy-node.local", hk.Public); err != nil {
		t.Fatal(err)
	}
	probed := stubMediaProbe(t, hk.Public)

	got := h.mediaReachable(context.Background(), "192.0.2.10", "energy-node.local")
	if !got.Reachable || !got.KeyMatches {
		t.Fatalf("mediaReachable = %+v, want reachable with matching key", got)
	}
	if *probed == nil || !bytes.Equal((*probed).Marshal(), hk.Public.Marshal()) {
		t.Errorf("probe got %v, want the medium key", *probed)
	}
	if key := pinnedKey(h.cfg.KnownHostsPath, "192.0.2.10"); key == nil || !bytes.Equal(key.Marshal(), hk.Public.Marshal()) {
		t.Errorf("pinnedKey(192.0.2.10) = %v, want the medium key", key)
	}
	if key := pinnedKey(h.cfg.KnownHostsPath, "energy-node.local"); key == nil {
		t.Error("the pin for energy-node.local is gone")
	}
}

func TestMediaReachableDoesNotPinAForeignDevice(t *testing.T) {
	h := newMediaHost(t, t.TempDir())
	hk, err := media.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	other, err := media.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := transport.PinHostKey(h.cfg.KnownHostsPath, "energy-node.local", hk.Public); err != nil {
		t.Fatal(err)
	}
	stubMediaProbe(t, other.Public)

	got := h.mediaReachable(context.Background(), "192.0.2.10", "energy-node.local")
	if !got.Reachable || got.KeyMatches {
		t.Fatalf("mediaReachable = %+v, want reachable with a foreign key", got)
	}
	if key := pinnedKey(h.cfg.KnownHostsPath, "192.0.2.10"); key != nil {
		t.Errorf("pinnedKey(192.0.2.10) = %v, want no pin for a foreign device", key)
	}
}
