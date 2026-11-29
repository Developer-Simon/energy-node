//go:build !linux && !windows && !darwin

package host

import (
	"context"

	"github.com/Developer-Simon/energy-node-installer/internal/media"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// mediaPlatform meldet, dass dieser Rechner keine Medien vorbereitet.
func mediaPlatform() (supported bool, links []hostapi.MediaLink) {
	return false, []hostapi.MediaLink{}
}

var mediaRunner media.Runner = execRunner

// mediaEject ist nil: der Imager wirft das Medium selbst aus.
var mediaEject func(context.Context, media.Drive) error

// locateImager findet auf diesem System keinen Imager.
func locateImager(ctx context.Context) (media.Imager, bool) {
	return media.Imager{}, false
}
