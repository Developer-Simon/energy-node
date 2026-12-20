package httpapi

import (
	"strings"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/mqttclient"
)

// deviceIDPrefixes are the prefixes after which a device ID contains one more
// slash (ha/<key>, mqtt/<id>). A proxy such as the Home Assistant ingress turns
// the %2F a browser sends into a plain slash, so the route cannot rely on the
// escaped form and names these prefixes instead.
var deviceIDPrefixes = []string{hasource.Prefix, mqttclient.SourcePrefix}

// splitDevicePath splits the part of a path behind a device route into the
// device ID and the segments that follow it. rest is the decoded path without
// the route prefix and without a trailing slash.
func splitDevicePath(rest string) (id string, tail []string) {
	for _, prefix := range deviceIDPrefixes {
		if strings.HasPrefix(rest, prefix) {
			after := strings.TrimPrefix(rest, prefix)
			key, more, hasMore := strings.Cut(after, "/")
			if key == "" {
				return "", nil
			}
			id = prefix + key
			if hasMore {
				tail = strings.Split(more, "/")
			}
			return id, tail
		}
	}
	segments := strings.Split(rest, "/")
	return segments[0], segments[1:]
}
