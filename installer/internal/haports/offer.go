package haports

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PortOffer says whether one port can be installed on a node and, if not, why.
type PortOffer struct {
	Domain      string
	Version     string
	Title       map[string]string
	Description map[string]string
	Icon        string
	Available   bool
	Reason      string
}

var (
	requiresPythonRe = regexp.MustCompile(`^>=(\d+)\.(\d+)$`)
	pythonMinorRe    = regexp.MustCompile(`^(\d+)\.(\d+)$`)
	releaseRe        = regexp.MustCompile(`^(\d+(?:\.\d+)*)(.*)$`)
)

// Offer lists every port of the catalog for a node with the given arch,
// Python minor version (e.g. "3.13") and energy_node_common layer version.
// The result is sorted by domain.
func Offer(c *Catalog, arch, pythonMinor, layerVersion string) []PortOffer {
	offers := make([]PortOffer, 0, len(c.Ports))
	for _, p := range c.Ports {
		o := PortOffer{
			Domain:      p.Domain,
			Version:     p.Version,
			Title:       p.Title,
			Description: p.Description,
			Icon:        p.Icon,
		}
		o.Reason = unavailableReason(p, arch, pythonMinor, layerVersion)
		o.Available = o.Reason == ""
		offers = append(offers, o)
	}
	sort.SliceStable(offers, func(i, j int) bool { return offers[i].Domain < offers[j].Domain })
	return offers
}

// unavailableReason returns "" when the port can run on the node.
func unavailableReason(p Port, arch, pythonMinor, layerVersion string) string {
	if arch == "armv6" {
		return "ARCH_UNSUPPORTED"
	}
	if _, ok := p.Arches[arch]; !ok {
		return "ARCH_UNSUPPORTED"
	}
	m := requiresPythonRe.FindStringSubmatch(p.RequiresPython)
	if m == nil {
		return "REQUIRES_PYTHON_UNSUPPORTED"
	}
	wantMajor, _ := strconv.Atoi(m[1])
	wantMinor, _ := strconv.Atoi(m[2])
	haveMajor, haveMinor, ok := parseMinor(pythonMinor)
	if !ok || haveMajor < wantMajor || (haveMajor == wantMajor && haveMinor < wantMinor) {
		return "PYTHON_TOO_OLD"
	}
	if !versionAtLeast(layerVersion, p.LayerMin) {
		return "LAYER_TOO_OLD"
	}
	return ""
}

func parseMinor(v string) (int, int, bool) {
	m := pythonMinorRe.FindStringSubmatch(v)
	if m == nil {
		return 0, 0, false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return major, minor, true
}

// versionAtLeast reports whether have is at least min. Release segments
// compare numerically. A pre-release suffix ("-pre.1", "rc1", "b2") sorts
// below the same release without it, and two suffixes of the same release
// count as equal. Invalid or empty versions are never at least anything.
func versionAtLeast(have, min string) bool {
	hr, hs, okH := splitVersion(have)
	mr, ms, okM := splitVersion(min)
	if !okH || !okM {
		return false
	}
	if c := compareRelease(hr, mr); c != 0 {
		return c > 0
	}
	// Same release: a final release or a post-release beats a pre-release,
	// and two pre-releases of the same release count as equal.
	return !isPreRelease(hs) || isPreRelease(ms)
}

// isPreRelease reports whether a version suffix marks a pre-release
// (a, b, c, alpha, beta, pre, preview, rc, dev). Post-releases such as
// ".post1" are not pre-releases.
func isPreRelease(suffix string) bool {
	s := strings.ToLower(strings.TrimLeft(suffix, "-_."))
	for _, p := range []string{"alpha", "beta", "preview", "pre", "rc", "dev", "a", "b", "c"} {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func splitVersion(v string) ([]int, string, bool) {
	// The bundle manifest writes "v0.6.1", the catalog "0.6.1".
	m := releaseRe.FindStringSubmatch(strings.TrimPrefix(v, "v"))
	if m == nil {
		return nil, "", false
	}
	var segs []int
	for _, s := range splitDots(m[1]) {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, "", false
		}
		segs = append(segs, n)
	}
	return segs, m[2], true
}

func splitDots(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

// compareRelease compares two release segment lists, padding the shorter
// one with zeros, so "0.6" and "0.6.0" are equal.
func compareRelease(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
