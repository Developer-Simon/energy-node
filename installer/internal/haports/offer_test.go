package haports

import "testing"

func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := Parse(readTestdata(t, "catalog.json"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func findOffer(t *testing.T, offers []PortOffer, domain string) PortOffer {
	t.Helper()
	for _, o := range offers {
		if o.Domain == domain {
			return o
		}
	}
	t.Fatalf("no offer for %s", domain)
	return PortOffer{}
}

func TestOfferAvailable(t *testing.T) {
	o := findOffer(t, Offer(testCatalog(t), "arm64", "3.13", "0.6.1"), "nordpool")
	if !o.Available || o.Reason != "" {
		t.Fatalf("offer = %+v, want available", o)
	}
	if o.Version != "2026.12.0.post1" {
		t.Fatalf("version = %q", o.Version)
	}
}

func TestOfferArmv6(t *testing.T) {
	o := findOffer(t, Offer(testCatalog(t), "armv6", "3.13", "0.6.1"), "nordpool")
	if o.Available || o.Reason != "ARCH_UNSUPPORTED" {
		t.Fatalf("offer = %+v, want ARCH_UNSUPPORTED", o)
	}
}

func TestOfferArchMissingFromArches(t *testing.T) {
	c := testCatalog(t)
	delete(c.Ports[0].Arches, "amd64")
	o := findOffer(t, Offer(c, "amd64", "3.13", "0.6.1"), "nordpool")
	if o.Available || o.Reason != "ARCH_UNSUPPORTED" {
		t.Fatalf("offer = %+v, want ARCH_UNSUPPORTED", o)
	}
}

func TestOfferPythonTooOld(t *testing.T) {
	o := findOffer(t, Offer(testCatalog(t), "arm64", "3.11", "0.6.1"), "nordpool")
	if o.Available || o.Reason != "PYTHON_TOO_OLD" {
		t.Fatalf("offer = %+v, want PYTHON_TOO_OLD", o)
	}
}

func TestOfferLayerTooOld(t *testing.T) {
	o := findOffer(t, Offer(testCatalog(t), "arm64", "3.13", "0.6.0"), "nordpool")
	if o.Available || o.Reason != "LAYER_TOO_OLD" {
		t.Fatalf("offer = %+v, want LAYER_TOO_OLD", o)
	}
}

func TestOfferRequiresPythonUnsupported(t *testing.T) {
	raw := []byte(`{"format":2,"tag":"t","ha_version":"h","ports":[
{"domain":"x","package":"p","version":"1","requires_python":">=3.13,<3.15","layer_min":"0.1","manifest":{},"devices_schema":{},"wheel":{},"arches":{"arm64":[]}}]}`)
	c, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	o := findOffer(t, Offer(c, "arm64", "3.13", "0.6.1"), "x")
	if o.Available || o.Reason != "REQUIRES_PYTHON_UNSUPPORTED" {
		t.Fatalf("offer = %+v, want REQUIRES_PYTHON_UNSUPPORTED", o)
	}
}

func TestOfferSortedByDomain(t *testing.T) {
	raw := []byte(`{"format":2,"tag":"t","ha_version":"h","ports":[
{"domain":"zeta","package":"p","version":"1","requires_python":">=3.13","layer_min":"0.1","manifest":{},"devices_schema":{},"wheel":{},"arches":{"arm64":[]}},
{"domain":"alpha","package":"p","version":"1","requires_python":">=3.13","layer_min":"0.1","manifest":{},"devices_schema":{},"wheel":{},"arches":{"arm64":[]}}]}`)
	c, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	offers := Offer(c, "arm64", "3.13", "0.6.1")
	if len(offers) != 2 || offers[0].Domain != "alpha" || offers[1].Domain != "zeta" {
		t.Fatalf("offers not sorted by domain: %+v", offers)
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		have, min string
		want      bool
	}{
		{"0.6.1", "0.6.1-pre.1", true},
		{"0.6.1-pre.1", "0.6.1", false},
		{"0.7.0", "0.6.10", true},
		{"0.6.9", "0.6.10", false},
		{"", "0.1", false},
		{"0.6.1-pre.1", "0.6.1-pre.2", true},
		{"0.6.1-rc1", "0.6.1-b2", true},
		{"0.6.1", "0.6.1", true},
		{"2026.12.0.post1", "2026.12.0", true},
		{"2026.12.0", "2026.12.0.post1", true},
		{"0.6.1-pre.1", "0.6.1.post1", false},
		{"0.6.1.dev0", "0.6.1-rc1", true},
		// The bundle manifest writes component versions with a leading "v".
		{"v0.6.1-pre.3", "0.6.1-pre.3", true},
		{"v0.6.0", "0.6.1-pre.3", false},
	}
	for _, tc := range cases {
		if got := versionAtLeast(tc.have, tc.min); got != tc.want {
			t.Errorf("versionAtLeast(%q, %q) = %v, want %v", tc.have, tc.min, got, tc.want)
		}
	}
}
