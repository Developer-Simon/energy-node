// Package haports reads the Home Assistant ports catalog that the release
// job publishes next to each bundle, checks its signature, and works out
// which ports a given node can run.
package haports

import (
	"crypto/ed25519"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
)

//go:embed signing_key.pub.pem
var embeddedPublicKeyPEM []byte

// catalogFormat is the only catalog format this installer understands.
const catalogFormat = 2

// ErrCatalogFormat marks a catalog whose format or content this installer
// cannot read. Callers compare with errors.Is.
var ErrCatalogFormat = errors.New("CATALOG_FORMAT")

// Catalog mirrors the format 2 catalog file.
type Catalog struct {
	Format    int    `json:"format"`
	Tag       string `json:"tag"`
	HAVersion string `json:"ha_version"`
	Ports     []Port `json:"ports"`
	// Builder is the expert-mode builder wheel. It is optional: catalogs
	// without expert mode omit it.
	Builder *File `json:"builder,omitempty"`
}

// Port is one Home Assistant port entry of the catalog.
type Port struct {
	Domain         string            `json:"domain"`
	Package        string            `json:"package"`
	Version        string            `json:"version"`
	RequiresPython string            `json:"requires_python"`
	LayerMin       string            `json:"layer_min"`
	Manifest       json.RawMessage   `json:"manifest"`
	DevicesSchema  json.RawMessage   `json:"devices_schema"`
	Wheel          File              `json:"wheel"`
	Arches         map[string][]File `json:"arches"`
	Title          map[string]string `json:"-"`
	Description    map[string]string `json:"-"`
	Icon           string            `json:"-"`
}

// File is a downloadable wheel. Wheels of the port itself use Name as the
// filename; dependency entries also carry their distribution name and version.
type File struct {
	Name     string `json:"filename"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	DistName string `json:"name"`
	Version  string `json:"version"`
}

// EmbeddedPublicKey parses the ed25519 key compiled into this binary.
func EmbeddedPublicKey() (ed25519.PublicKey, error) {
	return bundle.ParsePublicKeyPEM(embeddedPublicKeyPEM)
}

// Verify checks an ed25519 signature over the raw catalog bytes, the same
// message openssl signs with -rawin.
func Verify(raw, sig []byte, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("public key has %d bytes, want %d", len(pub), ed25519.PublicKeySize)
	}
	if !ed25519.Verify(pub, raw, sig) {
		return errors.New("catalog signature does not match")
	}
	return nil
}

// Parse decodes a format 2 catalog and fills each port's title and
// description from its manifest.
// iconPathRe is the only icon form the installer renders: the "d" attribute of
// one SVG path on a 24x24 grid. Anything else is dropped, never rendered.
var iconPathRe = regexp.MustCompile(`^[MmLlHhVvCcSsQqTtAaZz0-9 .,-]{1,1000}$`)

func Parse(raw []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalogFormat, err)
	}
	if c.Format != catalogFormat {
		return nil, fmt.Errorf("%w: format %d, want %d", ErrCatalogFormat, c.Format, catalogFormat)
	}
	for i := range c.Ports {
		p := &c.Ports[i]
		var m struct {
			HAPort struct {
				Title       map[string]string `json:"title"`
				Description map[string]string `json:"description"`
				Icon        string            `json:"icon"`
			} `json:"ha_port"`
		}
		if len(p.Manifest) > 0 {
			if err := json.Unmarshal(p.Manifest, &m); err != nil {
				return nil, fmt.Errorf("%w: manifest of %s: %v", ErrCatalogFormat, p.Domain, err)
			}
		}
		p.Title = m.HAPort.Title
		p.Description = m.HAPort.Description
		if iconPathRe.MatchString(m.HAPort.Icon) {
			p.Icon = m.HAPort.Icon
		}
	}
	return &c, nil
}
