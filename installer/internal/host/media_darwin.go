//go:build darwin

package host

import (
	"context"

	"github.com/Developer-Simon/energy-node-installer/internal/media"
	"github.com/Developer-Simon/energy-node-webui/hostapi"
)

// mediaBrewCommand installiert den Imager ueber Homebrew.
const mediaBrewCommand = "brew install --cask raspberry-pi-imager"

// mediaPlatform meldet, dass dieser Rechner Medien vorbereiten kann.
func mediaPlatform() (supported bool, links []hostapi.MediaLink) {
	return true, []hostapi.MediaLink{
		{Kind: "website", URL: mediaWebsiteURL},
		{Kind: "brew", Command: mediaBrewCommand},
	}
}

var mediaRunner media.Runner = execRunner

// mediaEject ist nil: der Imager wirft das Medium selbst aus.
var mediaEject func(context.Context, media.Drive) error

// locateImager sucht den installierten Imager im Programme-Ordner.
func locateImager(ctx context.Context) (media.Imager, bool) {
	return media.LocateMacImager()
}
