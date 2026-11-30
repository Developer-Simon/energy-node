package host

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"github.com/Developer-Simon/energy-node-installer/internal/media"
	"github.com/Developer-Simon/energy-node-installer/internal/transport"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// Die Vorgaben des Formulars fuer Rechnername und Benutzer.
const (
	defaultMediaHostname = "energy-node"
	defaultMediaUser     = "node"
)

// mediaWebsiteURL ist die Seite zum Herunterladen des Imagers.
const mediaWebsiteURL = "https://www.raspberrypi.com/software/"

var _ hostapi.MediaProvider = (*Host)(nil)

// imagerEnv ruft die echten Programme auf.
var imagerEnv = media.Env{
	LookPath: exec.LookPath,
	Output: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, name, args...).Output()
	},
}

// mediaProbe prueft einen Rechner per SSH. Tests ersetzen ihn.
var mediaProbe = media.Probe

// mediaSupported liefert MEDIA_UNSUPPORTED, wenn der Rechner keine Medien
// vorbereiten kann oder kein Medienverzeichnis gesetzt ist.
func (h *Host) mediaSupported() error {
	if supported, _ := mediaPlatform(); !supported || h.cfg.MediaDir == "" {
		return apiError(hostapi.MediaErrUnsupported, http.StatusNotImplemented, runtime.GOOS)
	}
	return nil
}

// writer legt den Schreiber beim ersten Aufruf an.
func (h *Host) writer() (*media.Writer, error) {
	h.mediaMu.Lock()
	defer h.mediaMu.Unlock()
	if h.mediaW != nil {
		return h.mediaW, nil
	}
	keyPath, _, err := GenerateEd25519(h.cfg.IdentityDir)
	if err != nil {
		return nil, err
	}
	h.mediaW = &media.Writer{
		Cache:      h.mediaCacheOrDefault(),
		Imager:     locateImager,
		Drives:     media.ListDrives,
		Run:        mediaRunner,
		Eject:      mediaEject,
		KnownHosts: h.cfg.KnownHostsPath,
		KeyPath:    keyPath,
		WorkDir:    filepath.Join(h.cfg.MediaDir, "jobs"),
		Debian: func(ctx context.Context, arch string) (media.DebianRelease, error) {
			rel, _, err := h.mediaCacheOrDefault().DebianRelease(ctx, arch)
			return rel, err
		},
	}
	return h.mediaW, nil
}

// mediaCacheOrDefault liefert den Zwischenspeicher des Katalogs; Tests setzen
// h.mediaCache, sonst gilt das Medienverzeichnis.
func (h *Host) mediaCacheOrDefault() *media.Cache {
	if h.mediaCache != nil {
		return h.mediaCache
	}
	return &media.Cache{Dir: h.cfg.MediaDir}
}

// execRunner startet name mit args. stdout und stderr laufen in eine Pipe;
// Cancel des Kontexts beendet den Prozess.
func execRunner(ctx context.Context, name string, args ...string) (io.ReadCloser, func() (int, error), error) {
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return nil, nil, err
	}
	pw.Close()
	wait := func() (int, error) {
		// Den Rest lesen, damit der Prozess nie an einer vollen Pipe haengt.
		_, _ = io.Copy(io.Discard, pr)
		err := cmd.Wait()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		if err != nil {
			return -1, err
		}
		return 0, nil
	}
	return pr, wait, nil
}

func (h *Host) MediaStatus(ctx context.Context) (hostapi.MediaStatus, error) {
	status := hostapi.MediaStatus{Platform: runtime.GOOS, Links: []hostapi.MediaLink{}}
	supported, links := mediaPlatform()
	if !supported {
		return status, nil
	}
	status.Supported = true
	status.Links = links
	im, ok := locateImager(ctx)
	status.Imager = hostapi.MediaImagerStatus{Found: ok}
	if ok {
		status.Imager.Kind = string(im.Kind)
		status.Imager.Version = im.Version
		status.Imager.TooOld = im.TooOld()
	}
	return status, nil
}

func (h *Host) MediaCatalog(ctx context.Context) (hostapi.MediaCatalog, error) {
	if err := h.mediaSupported(); err != nil {
		return hostapi.MediaCatalog{}, err
	}
	cache := h.mediaCacheOrDefault()
	list, offline, err := cache.OSList(ctx)
	if err != nil {
		// Ohne Liste und ohne gespeicherte Kopie bleibt nur die Geraeteliste ohne Images.
		list, offline = nil, true
	}
	defaults := media.HostDefaults()
	defaults.WifiNetworks = h.wifiSeen.Merge(defaults.WifiNetworks)
	view := hostapi.MediaCatalog{Offline: offline, Defaults: mediaDefaults(defaults)}
	for _, d := range media.Devices() {
		device := hostapi.MediaDevice{ID: d.ID, Group: d.Group, Experimental: d.Experimental, Unsupported: d.Unsupported}
		if d.Kind == "debian" && !d.Unsupported {
			device.Image = debianImage(ctx, cache, d)
		} else if list != nil {
			if img, ok := list.Find(d.ImageName, d.Tag); ok {
				device.Image = &hostapi.MediaImage{
					Name:         img.Name,
					Arch:         d.Arch,
					DownloadSize: img.DownloadSize,
					ExtractSize:  img.ExtractSize,
					Cached:       cache.Cached(img),
					ReleaseDate:  img.ReleaseDate,
				}
			}
		}
		view.Devices = append(view.Devices, device)
	}
	return view, nil
}

// debianImage liefert das Netinst-ISO des Geraets aus dem signierten Debian-Release.
// Ohne Release (offline und nichts gespeichert) ist das Image nil.
func debianImage(ctx context.Context, cache *media.Cache, d media.Device) *hostapi.MediaImage {
	rel, _, err := cache.DebianRelease(ctx, d.Arch)
	if err != nil {
		return nil
	}
	return &hostapi.MediaImage{
		Name:         rel.Name,
		Arch:         d.Arch,
		DownloadSize: rel.Size,
		ExtractSize:  rel.Size,
		Cached:       cache.CachedISO(rel),
	}
}

func mediaDefaults(d media.Defaults) hostapi.MediaDefaults {
	return hostapi.MediaDefaults{
		Hostname:      defaultMediaHostname,
		User:          defaultMediaUser,
		Timezone:      d.Timezone,
		Keyboard:      d.Keyboard,
		WifiCountry:   d.WifiCountry,
		WifiSSID:      d.WifiSSID,
		WifiFreqMHz:   d.WifiFreqMHz,
		WifiNetworks:  mediaWifiNetworks(d.WifiNetworks),
		ZoneCountries: d.ZoneCountries,
		Timezones:     d.Timezones,
		Keyboards:     d.Keyboards,
	}
}

func mediaWifiNetworks(nets []media.WifiNetwork) []hostapi.MediaWifiNetwork {
	out := []hostapi.MediaWifiNetwork{}
	for _, n := range nets {
		out = append(out, hostapi.MediaWifiNetwork{SSID: n.SSID, Signal: n.Signal, Band24: n.Band24, Band5: n.Band5})
	}
	return out
}

func (h *Host) MediaDrives(ctx context.Context, internal bool) ([]hostapi.MediaDrive, error) {
	if err := h.mediaSupported(); err != nil {
		return nil, err
	}
	drives, err := media.ListDrives(ctx)
	if err != nil {
		return nil, err
	}
	out := []hostapi.MediaDrive{}
	for _, d := range media.Visible(drives, internal) {
		parts := []hostapi.MediaPartition{}
		for _, p := range d.Partitions {
			parts = append(parts, hostapi.MediaPartition{Name: p.Name, Label: p.Label, FSType: p.FSType, Used: p.Used})
		}
		out = append(out, hostapi.MediaDrive{
			Path:       d.Path,
			Model:      d.Model,
			Size:       d.Size,
			Transport:  d.Transport,
			Removable:  d.Removable,
			Partitions: parts,
		})
	}
	return out, nil
}

func (h *Host) MediaCheckName(ctx context.Context, name string) (hostapi.MediaNameCheck, error) {
	if err := h.mediaSupported(); err != nil {
		return hostapi.MediaNameCheck{}, err
	}
	c := media.CheckName(ctx, net.DefaultResolver, name)
	return hostapi.MediaNameCheck{Valid: c.Valid, Taken: c.Taken, Suggestion: c.Suggestion}, nil
}

// MediaCheckWifi vergleicht das WLAN-Passwort mit den Profilen dieses Rechners.
func (h *Host) MediaCheckWifi(ctx context.Context, req hostapi.MediaWifiCheck) (hostapi.MediaWifiCheckResult, error) {
	if err := h.mediaSupported(); err != nil {
		return hostapi.MediaWifiCheckResult{}, err
	}
	result, via := media.CheckWifiKey(ctx, req.SSID, req.Password)
	return hostapi.MediaWifiCheckResult{Result: result, Via: via}, nil
}

// MediaWifiNetworks sucht die Netze in Reichweite neu.
func (h *Host) MediaWifiNetworks(ctx context.Context) ([]hostapi.MediaWifiNetwork, error) {
	if err := h.mediaSupported(); err != nil {
		return nil, err
	}
	return mediaWifiNetworks(h.wifiSeen.Merge(media.WifiInRange(ctx))), nil
}

func (h *Host) MediaWrite(ctx context.Context, req hostapi.MediaWriteRequest) error {
	if err := h.mediaSupported(); err != nil {
		return err
	}
	w, err := h.writer()
	if err != nil {
		return err
	}
	_, authorizedKey, err := GenerateEd25519(h.cfg.IdentityDir)
	if err != nil {
		return err
	}
	mreq := media.WriteRequest{
		Device:  req.Device,
		Drive:   req.Drive,
		Confirm: req.Confirm,
		Settings: media.Settings{
			Hostname:      req.Settings.Hostname,
			User:          req.Settings.User,
			AuthorizedKey: authorizedKey,
			Timezone:      req.Settings.Timezone,
			Keyboard:      req.Settings.Keyboard,
			SSHPassword:   req.Settings.SSHPassword,
		},
		Password:       req.Settings.Password,
		AskBeforeErase: req.Settings.AskBeforeErase,
		InstallLang:    req.Settings.InstallLang,
		SystemLang:     req.Settings.SystemLang,
	}
	if wifi := req.Settings.Wifi; wifi != nil {
		mreq.Settings.Wifi = &media.Wifi{SSID: wifi.SSID, Password: wifi.Password, Country: wifi.Country}
	}
	start := w.Start
	if h.mediaStart != nil {
		start = h.mediaStart
	}
	return mediaError(start(ctx, mreq))
}

func (h *Host) MediaJob(ctx context.Context) (hostapi.MediaJob, error) {
	if err := h.mediaSupported(); err != nil {
		return hostapi.MediaJob{}, err
	}
	w, err := h.writer()
	if err != nil {
		return hostapi.MediaJob{}, err
	}
	v := w.View()
	job := hostapi.MediaJob{
		State:      string(v.State),
		Steps:      []hostapi.MediaStep{},
		Percent:    v.Percent,
		BytesDone:  v.BytesDone,
		BytesTotal: v.BytesTotal,
		Rate:       v.Rate,
		Cancelling: v.Cancelling,
		Log:        append([]string{}, v.Log...),
	}
	for _, s := range v.Steps {
		job.Steps = append(job.Steps, hostapi.MediaStep{ID: string(s.ID), State: string(s.State)})
	}
	if v.Error != nil {
		job.Error = &hostapi.ErrorView{Code: v.Error.Code, Detail: v.Error.Detail}
	}
	if v.Target != nil {
		job.Target = &hostapi.MediaTarget{Host: v.Target.Host, User: v.Target.User, KeyPath: v.Target.KeyPath}
	}
	return job, nil
}

func (h *Host) MediaCancel(ctx context.Context) error {
	if err := h.mediaSupported(); err != nil {
		return err
	}
	w, err := h.writer()
	if err != nil {
		return err
	}
	w.Cancel()
	return nil
}

// MediaReachable prueft, ob der Node unter host antwortet. Der erwartete
// Schluessel ist der, den der Installer fuer diesen Host in known_hosts gepinnt hat.
// Ohne eigenen Eintrag, etwa bei einer eingetippten IP-Adresse, gilt der
// Schluessel des zuletzt geschriebenen Mediums.
func (h *Host) MediaReachable(ctx context.Context, host string) (hostapi.MediaReachability, error) {
	if err := h.mediaSupported(); err != nil {
		return hostapi.MediaReachability{}, err
	}
	if host == "" || strings.ContainsRune(host, '/') || strings.ContainsFunc(host, unicode.IsSpace) {
		return hostapi.MediaReachability{}, apiError("BAD_REQUEST", http.StatusBadRequest, host)
	}
	target := ""
	if w, err := h.writer(); err == nil {
		if t := w.View().Target; t != nil {
			target = t.Host
		}
	}
	return h.mediaReachable(ctx, host, target), nil
}

// mediaReachable prueft host gegen den erwarteten Schluessel. Passt ein vom
// Medium geliehener Schluessel, pinnt es ihn auch fuer host, damit Einrichten
// unter dieser Adresse ohne Fingerabdruck-Abfrage verbindet.
func (h *Host) mediaReachable(ctx context.Context, host, target string) hostapi.MediaReachability {
	want, borrowed := expectedMediaKey(h.cfg.KnownHostsPath, host, target)
	r := mediaProbe(ctx, host, want)
	if r.KeyMatches && borrowed {
		// Scheitert das Pinnen, fragt Einrichten wie sonst nach dem Fingerabdruck.
		_ = transport.PinHostKey(h.cfg.KnownHostsPath, host, want)
	}
	return hostapi.MediaReachability{Reachable: r.Reachable, KeyMatches: r.KeyMatches}
}

// expectedMediaKey liefert den Schluessel, den host zeigen muss. Hat host
// keinen eigenen Eintrag, gilt der des Mediums unter target, borrowed ist dann true.
func expectedMediaKey(path, host, target string) (ssh.PublicKey, bool) {
	if key := pinnedKey(path, host); key != nil {
		return key, false
	}
	if target == "" || knownhosts.Normalize(target) == knownhosts.Normalize(host) {
		return nil, false
	}
	key := pinnedKey(path, target)
	return key, key != nil
}

// pinnedKey liest den Schluessel, den known_hosts fuer host fuehrt. nil heisst: keiner.
func pinnedKey(path, host string) ssh.PublicKey {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	want := knownhosts.Normalize(host)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "@") {
			fields = fields[1:]
		}
		if len(fields) < 3 || strings.HasPrefix(fields[0], "|1|") {
			continue
		}
		for _, h := range strings.Split(fields[0], ",") {
			if knownhosts.Normalize(h) != want {
				continue
			}
			key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fields[1] + " " + fields[2]))
			if err != nil {
				return nil
			}
			return key
		}
	}
	return nil
}

// mediaError bildet die Fehler des Medienpakets auf Codes und Statuscodes ab.
func mediaError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, media.ErrBusy):
		return apiError(hostapi.MediaErrBusy, http.StatusConflict, err.Error())
	case errors.Is(err, media.ErrDriveGone):
		return apiError(hostapi.MediaErrDriveGone, http.StatusConflict, err.Error())
	case errors.Is(err, media.ErrConfirm):
		return apiError(hostapi.MediaErrConfirmMismatch, http.StatusBadRequest, err.Error())
	case errors.Is(err, media.ErrSettings):
		return apiError(hostapi.MediaErrInvalidSettings, http.StatusBadRequest, err.Error())
	case errors.Is(err, media.ErrImagerMissing):
		return apiError(hostapi.MediaErrImagerMissing, http.StatusConflict, err.Error())
	case errors.Is(err, media.ErrTooSmall):
		return apiError(hostapi.MediaErrTooSmall, http.StatusBadRequest, err.Error())
	case errors.Is(err, media.ErrSignature):
		return apiError(hostapi.MediaErrSignatureInvalid, http.StatusBadGateway, err.Error())
	case errors.Is(err, media.ErrDebianUnavailable):
		return apiError(hostapi.MediaErrDebianUnavailable, http.StatusServiceUnavailable, err.Error())
	}
	return err
}

func apiError(code string, status int, detail string) *hostapi.Error {
	return &hostapi.Error{Code: code, Status: status, Detail: detail}
}
