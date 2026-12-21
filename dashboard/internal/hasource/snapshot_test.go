package hasource_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource"
	"github.com/Developer-Simon/energy-node-dashboard/internal/hasource/hafake"
)

func snapshotFixture() hafake.Fixture {
	return hafake.Fixture{
		Areas: []hasource.Area{{ID: "keller", Name: "Keller"}},
		Devices: []hasource.Device{
			{ID: "wp", Name: "Wärmepumpe", Manufacturer: "Shelly"},
		},
		Entities: []hasource.Entity{
			{ID: "wp_power", EntityID: "sensor.wp_leistung", DeviceID: "wp", Platform: "mqtt", UniqueID: "shelly_wp_power"},
		},
		States: []hasource.State{
			{EntityID: "sensor.wp_leistung", State: "120", Attributes: map[string]any{
				"device_class": "power", "unit_of_measurement": "W"}},
		},
	}
}

func TestReadSnapshotReadsRegistriesAndStates(t *testing.T) {
	srv := httptest.NewServer(hafake.New(snapshotFixture()))
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	snap, err := hasource.ReadSnapshot(ctx, url, hafake.Token)
	if err != nil {
		t.Fatalf("ReadSnapshot: %v", err)
	}
	if len(snap.Areas) != 1 || len(snap.Devices) != 1 {
		t.Errorf("areas=%d devices=%d, want 1 and 1", len(snap.Areas), len(snap.Devices))
	}
	if len(snap.Entities) != 1 {
		t.Fatalf("entities = %d, want 1", len(snap.Entities))
	}
	if got := snap.Entities[0].UniqueID; got != "shelly_wp_power" {
		t.Errorf("UniqueID = %q, want %q", got, "shelly_wp_power")
	}
	if _, ok := snap.States["sensor.wp_leistung"]; !ok {
		t.Errorf("state sensor.wp_leistung missing, states = %v", snap.States)
	}
}

func TestReadSnapshotAuthFailed(t *testing.T) {
	srv := httptest.NewServer(hafake.New(snapshotFixture()))
	t.Cleanup(srv.Close)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	if _, err := hasource.ReadSnapshot(ctx, url, "wrong-token"); err == nil {
		t.Fatal("ReadSnapshot with wrong token: no error, want one")
	}
}
