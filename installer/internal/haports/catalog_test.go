package haports

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Developer-Simon/energy-node-installer/internal/bundle"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading testdata %s: %v", name, err)
	}
	return data
}

func testPublicKey(t *testing.T, name string) []byte {
	t.Helper()
	pemBytes := readTestdata(t, name)
	if _, err := bundle.ParsePublicKeyPEM(pemBytes); err != nil {
		t.Fatalf("parsing %s: %v", name, err)
	}
	return pemBytes
}

func TestVerifyAcceptsOpensslSignature(t *testing.T) {
	pub, err := bundle.ParsePublicKeyPEM(testPublicKey(t, "test_pub.pem"))
	if err != nil {
		t.Fatal(err)
	}
	raw := readTestdata(t, "catalog.json")
	sig := readTestdata(t, "catalog.json.sig")
	if err := Verify(raw, sig, pub); err != nil {
		t.Fatalf("Verify rejected an openssl signature: %v", err)
	}
}

func TestVerifyRejectsChangedByte(t *testing.T) {
	pub, err := bundle.ParsePublicKeyPEM(testPublicKey(t, "test_pub.pem"))
	if err != nil {
		t.Fatal(err)
	}
	raw := readTestdata(t, "catalog.json")
	sig := readTestdata(t, "catalog.json.sig")
	changed := bytes.Replace(raw, []byte("nordpool"), []byte("nordpoot"), 1)
	if bytes.Equal(changed, raw) {
		t.Fatal("test setup did not change the catalog")
	}
	if err := Verify(changed, sig, pub); err == nil {
		t.Fatal("Verify accepted a catalog with a changed byte")
	}
}

func TestVerifyRejectsOtherKey(t *testing.T) {
	pub, err := bundle.ParsePublicKeyPEM(testPublicKey(t, "other_pub.pem"))
	if err != nil {
		t.Fatal(err)
	}
	raw := readTestdata(t, "catalog.json")
	sig := readTestdata(t, "catalog.json.sig")
	if err := Verify(raw, sig, pub); err == nil {
		t.Fatal("Verify accepted a signature made with another key")
	}
}

func TestParseRejectsFormat1(t *testing.T) {
	raw := []byte(`{"format":1,"tag":"v1","ports":[]}`)
	_, err := Parse(raw)
	if !errors.Is(err, ErrCatalogFormat) {
		t.Fatalf("Parse(format 1) error = %v, want ErrCatalogFormat", err)
	}
}

func TestParseReadsManifestTitles(t *testing.T) {
	c, err := Parse(readTestdata(t, "catalog.json"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(c.Ports) != 1 {
		t.Fatalf("ports = %d, want 1", len(c.Ports))
	}
	p := c.Ports[0]
	if p.Title["de"] != "Nord Pool" || p.Description["en"] != "Power prices" {
		t.Fatalf("title/description not read from manifest.ha_port: %v / %v", p.Title, p.Description)
	}
	if p.Wheel.Name != "energy_node_ha_nordpool-1-py3-none-any.whl" {
		t.Fatalf("wheel filename = %q", p.Wheel.Name)
	}
	if got := p.Arches["arm64"][0].DistName; got != "aiohttp" {
		t.Fatalf("arch dependency name = %q, want aiohttp", got)
	}
}

func TestEmbeddedKeyMatchesBootstrapCopy(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "bootstrap", "keys", "ha_ports_signing_key.pub.pem"))
	if err != nil {
		t.Fatalf("reading bootstrap key: %v", err)
	}
	if !bytes.Equal(embeddedPublicKeyPEM, want) {
		t.Fatal("installer/internal/haports/signing_key.pub.pem differs from scripts/bootstrap/keys/ha_ports_signing_key.pub.pem")
	}
	if _, err := EmbeddedPublicKey(); err != nil {
		t.Fatalf("EmbeddedPublicKey: %v", err)
	}
}
