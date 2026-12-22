package hasource

import (
	"context"
	"fmt"
)

// ReadSnapshot connects to Home Assistant, reads the area, device and entity
// registries and the current states once, and closes the connection again.
// It is used for one-off reads that do not need a running Source.
func ReadSnapshot(ctx context.Context, url, token string) (Snapshot, error) {
	conn, err := Dial(ctx, url, token)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close()
	return readSnapshot(ctx, conn)
}

// readSnapshot reads the registries and every current state over an open
// connection. It is the shared core of ReadSnapshot and Source.readAll.
func readSnapshot(ctx context.Context, conn *Conn) (Snapshot, error) {
	areas, devices, entities, err := readRegistryLists(ctx, conn)
	if err != nil {
		return Snapshot{}, err
	}
	var list []State
	if err := callWithTimeout(ctx, conn, "get_states", &list); err != nil {
		return Snapshot{}, fmt.Errorf("hasource: get_states: %w", err)
	}
	states := make(map[string]State, len(list))
	for _, st := range list {
		states[st.EntityID] = st
	}
	return Snapshot{Areas: areas, Devices: devices, Entities: entities, States: states}, nil
}

// readRegistryLists reads the area, device and entity registries.
func readRegistryLists(ctx context.Context, conn *Conn) ([]Area, []Device, []Entity, error) {
	var areas []Area
	var devices []Device
	var entities []Entity
	if err := callWithTimeout(ctx, conn, "config/area_registry/list", &areas); err != nil {
		return nil, nil, nil, err
	}
	if err := callWithTimeout(ctx, conn, "config/device_registry/list", &devices); err != nil {
		return nil, nil, nil, err
	}
	if err := callWithTimeout(ctx, conn, "config/entity_registry/list", &entities); err != nil {
		return nil, nil, nil, err
	}
	return areas, devices, entities, nil
}

// callWithTimeout sends one request bounded by requestTimeout.
func callWithTimeout(ctx context.Context, conn *Conn, typ string, out any) error {
	cctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	return conn.Call(cctx, map[string]any{"type": typ}, out)
}
