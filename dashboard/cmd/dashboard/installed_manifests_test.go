package main

import (
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/nodeagent"
)

func TestInstalledManifestsDropsDeselectedServices(t *testing.T) {
	all := []nodeagent.ServiceManifest{{ServiceID: "automation"}, {ServiceID: "shelly"}}
	got := installedManifests(all, func(id string) bool { return id != "shelly" })
	if len(got) != 1 || got[0].ServiceID != "automation" {
		t.Fatalf("got %+v, want automation only", got)
	}
}
