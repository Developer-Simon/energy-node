package devicefilter

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Developer-Simon/energy-node-dashboard/internal/registry"
)

func TestStoreIgnorePresenceAndReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ignored_devices.json")
	store := NewStore(path)
	view := registry.DeviceView{ID: "node", Name: "Node", Entities: []registry.EntityView{{
		UniqueID: "node_temp", Name: "Temperature", DiscoveryTopic: "homeassistant/sensor/node/temp/config",
		StateTopic: "node/state", Availability: []registry.AvailabilityInfo{{Topic: "node/status"}},
	}}}
	if err := store.Ignore(view); err != nil {
		t.Fatal(err)
	}
	if !store.IsIgnored("node") {
		t.Fatal("device was not ignored")
	}
	if missing, stale := store.Missing("node"); stale || len(missing) != 0 {
		t.Fatalf("initial presence = missing %v, stale %v", missing, stale)
	}
	if err := store.MarkMissing(view.Entities[0].DiscoveryTopic); err != nil {
		t.Fatal(err)
	}
	if _, stale := store.Missing("node"); !stale {
		t.Fatal("single missing discovery was not stale")
	}
	loaded := NewStore(path)
	if err := loaded.Load(); err != nil {
		t.Fatal(err)
	}
	if summaries := loaded.Summaries(); len(summaries) != 1 || !summaries[0].Stale {
		t.Fatalf("loaded summaries = %#v", summaries)
	}
}

func TestStoreDiscoveryPresenceCanReturn(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "ignored_devices.json"))
	view := registry.DeviceView{ID: "node", Entities: []registry.EntityView{{
		UniqueID: "node_temp", DiscoveryTopic: "homeassistant/sensor/node/temp/config",
	}}}
	if err := store.Ignore(view); err != nil {
		t.Fatal(err)
	}
	discovery := registry.Discovery{Device: registry.DeviceInfo{ID: "node"}, DiscoveryTopic: view.Entities[0].DiscoveryTopic, Entity: registry.EntityInfo{UniqueID: "node_temp", ObjectID: "temp"}}
	if err := store.MarkMissing(discovery.DiscoveryTopic); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPresent(discovery); err != nil {
		t.Fatal(err)
	}
	if _, stale := store.Missing("node"); stale {
		t.Fatal("present discovery remained stale")
	}
}

func ignoredStore(t *testing.T, n int) (*Store, []registry.Discovery) {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), "ignored_devices.json"))
	view := registry.DeviceView{ID: "node", Name: "Node"}
	discoveries := make([]registry.Discovery, 0, n)
	for i := 0; i < n; i++ {
		entity := registry.EntityView{
			UniqueID:          fmt.Sprintf("node_e%d", i),
			Component:         "sensor",
			ObjectID:          fmt.Sprintf("e%d", i),
			Name:              fmt.Sprintf("Entität %d", i),
			DiscoveryTopic:    fmt.Sprintf("homeassistant/sensor/node/e%d/config", i),
			StateTopic:        fmt.Sprintf("node/e%d/state", i),
			AvailabilityTopic: "node/status",
		}
		view.Entities = append(view.Entities, entity)
		discoveries = append(discoveries, registry.Discovery{
			Device:         registry.DeviceInfo{ID: "node", Name: "Node"},
			DiscoveryTopic: entity.DiscoveryTopic,
			Entity: registry.EntityInfo{
				UniqueID: entity.UniqueID, Component: entity.Component, ObjectID: entity.ObjectID, Name: entity.Name,
				StateTopic: entity.StateTopic, AvailabilityTopic: entity.AvailabilityTopic,
			},
		})
	}
	if err := store.Ignore(view); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 {
		t.Fatalf("saves after Ignore = %d, want 1", store.saves)
	}
	return store, discoveries
}

func reloadStore(t *testing.T, store *Store) *Store {
	t.Helper()
	loaded := NewStore(store.path)
	if err := loaded.Load(); err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestEpochWritesOnceForManyEntities(t *testing.T) {
	store, discoveries := ignoredStore(t, 1000)
	store.BeginPresenceEpoch()
	for _, d := range discoveries {
		if err := store.MarkPresent(d); err != nil {
			t.Fatal(err)
		}
	}
	extra := discoveries[0]
	extra.DiscoveryTopic = "homeassistant/sensor/node/new/config"
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 {
		t.Fatalf("saves during epoch = %d, want 1", store.saves)
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves after epoch = %d, want 2", store.saves)
	}
	loaded := reloadStore(t, store)
	if got := len(loaded.DiscoveryTopics("node")); got != 1001 {
		t.Fatalf("reloaded discoveries = %d, want 1001", got)
	}
}

func TestTimestampOnlyNeverWrites(t *testing.T) {
	store, discoveries := ignoredStore(t, 3)
	for _, d := range discoveries {
		if err := store.MarkPresent(d); err != nil {
			t.Fatal(err)
		}
	}
	if store.saves != 1 {
		t.Fatalf("saves after timestamp-only MarkPresent = %d, want 1", store.saves)
	}
	store.BeginPresenceEpoch()
	for _, d := range discoveries {
		if err := store.MarkPresent(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 1 {
		t.Fatalf("saves after timestamp-only epoch = %d, want 1", store.saves)
	}
}

func TestOutsideEpochNewEntitySavesImmediately(t *testing.T) {
	store, discoveries := ignoredStore(t, 1)
	extra := discoveries[0]
	extra.DiscoveryTopic = "homeassistant/sensor/node/new/config"
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves = %d, want 2", store.saves)
	}
	if got := reloadStore(t, store).DiscoveryTopics("node"); len(got) != 2 {
		t.Fatalf("reloaded topics = %v, want 2 topics", got)
	}
}

func TestReturningEntityIsSaved(t *testing.T) {
	store, discoveries := ignoredStore(t, 1)
	if err := store.MarkMissing(discoveries[0].DiscoveryTopic); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves after MarkMissing = %d, want 2", store.saves)
	}
	store.BeginPresenceEpoch()
	if err := store.MarkPresent(discoveries[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 3 {
		t.Fatalf("saves after returning entity = %d, want 3", store.saves)
	}
	if missing, _ := store.Missing("node"); len(missing) != 0 {
		t.Fatalf("missing after return = %v, want none", missing)
	}
}

func TestReconnectKeepsDirtyAcrossEpochs(t *testing.T) {
	store, discoveries := ignoredStore(t, 1)
	extra := discoveries[0]
	extra.DiscoveryTopic = "homeassistant/sensor/node/new/config"
	store.BeginPresenceEpoch()
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	// Second connect re-announces the same entity, which is not a real change,
	// so only the dirty flag from the first epoch can cause the save.
	store.BeginPresenceEpoch()
	if err := store.MarkPresent(discoveries[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves = %d, want 2", store.saves)
	}
	found := false
	for _, topic := range reloadStore(t, store).DiscoveryTopics("node") {
		if topic == extra.DiscoveryTopic {
			found = true
		}
	}
	if !found {
		t.Fatal("new topic missing after reload")
	}
}

func TestFailedEpochSaveStaysDirty(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("read-only directory is not enforced for root")
	}
	store, discoveries := ignoredStore(t, 1)
	extra := discoveries[0]
	extra.DiscoveryTopic = "homeassistant/sensor/node/new/config"
	dir := filepath.Dir(store.path)
	store.BeginPresenceEpoch()
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0750) })
	if err := store.CompletePresenceEpoch(); err == nil {
		t.Fatal("CompletePresenceEpoch succeeded on read-only directory")
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	store.BeginPresenceEpoch()
	// Same discoveries again, not real changes: only the dirty flag can save it.
	if err := store.MarkPresent(discoveries[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves = %d, want 2", store.saves)
	}
}

func TestFailedImmediateSaveStaysDirty(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("read-only directory is not enforced for root")
	}
	store, discoveries := ignoredStore(t, 1)
	extra := discoveries[0]
	extra.DiscoveryTopic = "homeassistant/sensor/node/new/config"
	dir := filepath.Dir(store.path)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0750) })
	if err := store.MarkPresent(extra); err == nil {
		t.Fatal("MarkPresent outside an epoch succeeded on read-only directory")
	}
	if err := os.Chmod(dir, 0750); err != nil {
		t.Fatal(err)
	}
	store.BeginPresenceEpoch()
	// Same discoveries again, not real changes: only the dirty flag from the failed save can save it.
	if err := store.MarkPresent(discoveries[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkPresent(extra); err != nil {
		t.Fatal(err)
	}
	if err := store.CompletePresenceEpoch(); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Fatalf("saves = %d, want 2", store.saves)
	}
	if got := len(reloadStore(t, store).DiscoveryTopics("node")); got != 2 {
		t.Fatalf("reloaded discoveries = %d, want 2", got)
	}
}
