package bundle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// StepEntry mirrors one entry of manifest.json's "steps" array (Vertrag 2).
type StepEntry struct {
	ID        string `json:"id"`
	Optional  bool   `json:"optional"`
	Default   bool   `json:"default,omitempty"`
	ServiceID string `json:"service_id,omitempty"`
	Dir       string `json:"dir,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Kind      string `json:"kind,omitempty"`
	// Version ist die Version genau dieses Dienstes ("vX.Y.Z"), aus dem
	// "version"-Feld seiner services/<dir>/manifest.json. Leer bei Schritten
	// ohne Dienst und bei Bundles, die vor der Umstellung gebaut wurden.
	Version string `json:"version,omitempty"`
	// DashboardKey ist, falls gesetzt, der Schluessel, unter dem
	// 65-dashboard-config.sh diesen Dienst in installed_services vermerkt
	// (Installer-Spec, Komponente A, E7). Leer heisst: dieser Schritt hat
	// keinen Dashboard-Tab, der aus- oder eingeblendet werden muesste.
	DashboardKey string `json:"dashboard_key,omitempty"`
	// Requires nennt, falls gesetzt, den Schritt, ohne den dieser nicht
	// laeuft (35 oeffnet den Port eines Listeners im Shelly-Dienst 83).
	// plan.sh, das Schritt-Skript und die Oberflaeche behandeln ihn dann als
	// abgewaehlt.
	Requires string `json:"requires,omitempty"`
	// FirstInstallOnly markiert einen Schritt, dessen Vorgabe nur bei der
	// Erstinstallation gilt (89 Beispiel). Gibt es schon einen installierten
	// Stand, ist er abgewaehlt (plan.sh).
	FirstInstallOnly bool `json:"first_install_only,omitempty"`
	// HAPorts markiert den Schritt, der die Home-Assistant-Ports einrichtet
	// (Dienst-Unit energy-node-ha@.service aus ha/). Fehlt das Feld, gilt der
	// Schritt als gewoehnlicher optionaler Schritt.
	HAPorts bool `json:"ha_ports,omitempty"`
	// Fingerprint deckt das Skript des Schritts und die Eingaben, die es in
	// "# step-inputs:" nennt (scripts/build/lib/manifest.sh). Solange er
	// gleich bleibt, gilt der Stempel auf dem Node auch ueber ein Update
	// hinweg. Leer: der Schritt laeuft einmal je Bundle-Version.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// CaddyInfo mirrors the "caddy" object of manifests written before the
// package pins (E13). Current bundles no longer carry it; it is only read so
// that old manifests still parse.
type CaddyInfo struct {
	Version string `json:"version"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
}

// PackagePin mirrors one entry of manifest.json's "packages" object: a
// third-party .deb pinned in scripts/build/packages.json for the bundle's
// architecture. The node downloads the file from URL and checks SHA256.
// FallbackURLs lists further sources for the same file, tried in order when
// the download from URL fails (the node does not fall back on a wrong
// checksum).
type PackagePin struct {
	Version      string   `json:"version"`
	File         string   `json:"file"`
	URL          string   `json:"url"`
	FallbackURLs []string `json:"fallback_urls,omitempty"`
	SHA256       string   `json:"sha256"`
	Update       string   `json:"update"`
}

// WheelPin mirrors one entry of manifest.json's "wheels" list: a third-party
// wheel the bundle does not ship. The node downloads it from URL and checks
// SHA256 (scripts/build/lib/wheel_pins.py).
type WheelPin struct {
	File   string `json:"file"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Manifest mirrors manifest.json exactly as Plan A-II's make_bundle.sh
// writes it (Vertrag 2). Field names and JSON tags are not renamed
// independently of that contract.
type Manifest struct {
	Version      string                `json:"version"`
	BuiltAt      string                `json:"built_at"`
	Arch         string                `json:"arch"`
	UnameMachine []string              `json:"uname_machine"`
	PythonMinor  string                `json:"python_minor"`
	PythonABI    string                `json:"python_abi"`
	TargetUser   string                `json:"target_user"`
	TargetBase   string                `json:"target_base"`
	Components   map[string]string     `json:"components"`
	Wheels       []WheelPin            `json:"wheels"`
	Packages     map[string]PackagePin `json:"packages,omitempty"`
	Caddy        *CaddyInfo            `json:"caddy,omitempty"`
	Steps        []StepEntry           `json:"steps"`
	Files        map[string]string     `json:"files"`
}

// LoadManifest reads manifest.json from a bundle directory. A missing file
// is reported as FaultManifestMissing -- the same code verify_bundle.sh
// uses for the identical situation on the node.
func LoadManifest(bundleDir string) (*Manifest, error) {
	path := filepath.Join(bundleDir, "manifest.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, &Error{Code: FaultManifestMissing, Message: path + " does not exist"}
		}
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &m, nil
}

// StepByID returns the step entry with the given id, or false if the
// manifest has none.
func (m *Manifest) StepByID(id string) (StepEntry, bool) {
	for _, s := range m.Steps {
		if s.ID == id {
			return s, true
		}
	}
	return StepEntry{}, false
}
