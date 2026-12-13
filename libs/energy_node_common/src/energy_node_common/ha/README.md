# energy_node_common.ha

A small compatibility layer that lets a ported Home Assistant integration run as
an energy-node service. It follows the Home Assistant API surface that simple
polling integrations use and turns every entity into MQTT discovery and state
topics. No Home Assistant code is copied into this package.

Requires Python 3.11 or newer and the `ha` extra (`pip install "energy-node-common[ha]"`,
which pulls in aiohttp). No other module of `energy_node_common` imports this
package, so services on older Python versions are unaffected.

## Scope

Supported platforms: `sensor` and `binary_sensor`. Forwarding any other platform
fails with `unsupported platform '<name>'`.

Supported surface:

- `core`: `HomeAssistant` (`loop`, `data`, `config`, `bus`, `async_add_executor_job`, `async_create_task`), `callback`, `Event`, `CALLBACK_TYPE`
- `config_entries`: `ConfigEntry` (with `state`), `ConfigEntryState`, `ConfigSubentry`
- `const`, `exceptions` (`ConfigEntryError`, `ConfigEntryNotReady`, `ConfigEntryAuthFailed`, `HomeAssistantError`, `ServiceValidationError`)
- `helpers.update_coordinator`: `DataUpdateCoordinator`, `CoordinatorEntity`, `UpdateFailed`
- `helpers.entity`, `helpers.device_registry` (`DeviceInfo`, `DeviceEntryType`), `helpers.entity_platform`, `helpers.typing`, `helpers.config_validation`
- `helpers.aiohttp_client.async_get_clientsession` (one session per config entry)
- `helpers.event.async_track_point_in_utc_time`
- `helpers.debounce.Debouncer`
- `helpers.entity_registry` (empty registry, lookups return `None`)
- `util` (`slugify`) and `util.dt` (`utcnow`, `get_time_zone`)
- `components.sensor` and `components.binary_sensor` with their entity descriptions

Not supported: config flows, services, recorder, repairs, bluetooth, zeroconf,
and any platform other than the two above.

## Port contract

A port is a Python package named `energy_node_ha_<domain>`, built as a wheel in
the ports repository. It contains the integration code with these rewrites:

1. Every `from homeassistant.` import becomes `from energy_node_common.ha.`.
2. Every module starts with `from __future__ import annotations`. Without it,
   class annotations on names imported only under `TYPE_CHECKING` fail on
   Python 3.13.
3. `services.py` becomes a stub, `config_flow.py` and `diagnostics.py` are dropped.

Ports need Python 3.12 or newer, because current integrations and their
libraries use newer syntax. That limits them to nodes on Debian Trixie or later.

Translations stay where Home Assistant keeps them: `translations/<lang>.json`,
with `strings.json` as the last fallback. Entity names come from
`entity.<platform>.<translation_key>.name`, placeholders included.

The configuration lives in `ha_<domain>_devices.json` in the devices directory.
It is a top-level array, and each record mirrors a Home Assistant config entry:

```json
[
  {
    "id": "home",
    "name": "Home",
    "data": {"latitude": 52.5, "longitude": 13.4},
    "options": {},
    "subentries": [
      {"type": "plane", "title": "South roof", "data": {"declination": 30}}
    ]
  }
]
```

The older `{"devices": [...]}` object is still read, but new files use the array.

Subentries get the IDs `<id>_0`, `<id>_1` and so on.

## Running

The runner starts one integration with all its configured records:

```sh
python3 -m energy_node_common.ha <domain> --config /etc/energy-node/config.json --language de
```

The runner also takes `--devices FILE` and `--mqtt-password-file FILE`. They
replace the devices file from the config and the MQTT password file, and without
them the runner behaves as before.

The systemd template `energy-node-ha@.service` runs it as
`energy-node-ha@<domain>.service` and restarts it after a failure. If setup
fails, for example because the API is not reachable, the runner reports the
service offline with the reason and exits with code 1. With a devices file it
cannot read at start, or when the port package `energy_node_ha_<domain>` is not
installed, it exits with code 2 before it connects to MQTT.

Without a configured device the runner stays online and rereads the devices file
every 30 seconds. It starts the integration with the first record it finds. A
running integration still needs a restart to pick up changes. With `--devices`
it exits with code 2 instead: that file is a systemd credential, a copy that
only a restart renews.

While it runs, set up or waiting for its first device, the runner renews
`last_update` on `outstation/ha_<domain>/settings/status` every 30 seconds. The
dashboard uses that stamp to show a port that is installed but not running.

## Sandboxed unit for HACS ports

`energy-node-ha-hacs@.service` runs a port from a Custom Integration without
`User=`. It leaves the choice of the user to `DynamicUser=yes` and gets the
hardening from `ha-hacs-sandbox.conf`. Step 87 replaces the line `@SANDBOX@` with
the conf and fills in its placeholders. The devices file and the MQTT password
come in as systemd credentials (`LoadCredential=`) and reach the runner through
`--devices` and `--mqtt-password-file`.

## Smoke test

The smoke test checks an installed port in two steps. The static check imports
every module of `energy_node_ha_<domain>`. The live run starts the integration
for one record and waits for its state topic:

```sh
python3 -m energy_node_common.ha.smoke <domain> --static-only
python3 -m energy_node_common.ha.smoke <domain> --timeout 60 --devices devices.json
```

Without `--devices` the record is the `smoke_record` of the port's `port.json`.
`--devices` takes the first record of a devices file, in the array or the
`{"devices": [...]}` form. `--package` overrides the package name.

Exit codes: 0 ok, 1 port error, 3 network error only. With `--ha-version` a
port error also prints an `issue:` line on stderr. It is a link to a prefilled
issue that lists the names the port imports but the layer lacks, including
missing members of the layer's enums. With `--hacs-repo <owner/name>` the link
names that repository and carries the label `hacs` instead of `expert-mode`.

## Topics

For a record with ID `<id>`, the base topic is `ha_<domain>/<id>`.

- Discovery: `homeassistant/<component>/<device_id>/<object_id>/config`
- `device_id` is the slugified `<identifier domain>_<identifier>` from the first
  sorted `identifiers` entry of the entity's device info, otherwise the record ID
- `object_id` is the slugified `unique_id`
- State: `<base>/<object_id>`, attributes as JSON on `<base>/<object_id>/attributes`
- Availability: each entity needs both `<base>/status/online` (the source can be read,
  off only when every coordinator failed) and `<base>/<object_id>/availability`
  (the entity has a value). One availability discovery per device
- Service status: `outstation/ha_<domain>/status/online` and `.../settings/status`
- Removing a port: step 87 runs `python3 -m energy_node_common.ha.cleanup <domain>`,
  which deletes the retained topics, so no ghost entities stay behind

Enum values are published as their value, dicts and lists as JSON, everything
else as text.

## License

This layer is energy-node code under the MIT license. Ported integration code
stays under Apache-2.0 and lives in the separate ports repository, together
with its notice file.
