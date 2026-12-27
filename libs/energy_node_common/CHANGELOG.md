# Changelog

## v0.6.1-pre.11 (2026-12-27)

### Features

- **common:** add a Home Assistant compat layer for ported integrations (#319) (fb0eb1c)
- **ha:** install and run Home Assistant ports on the node (#320) (e64ed29)
- **ha:** Try any Home Assistant integration as an unsigned expert-mode port, marked in the dashboard (#322) (c083d3b)
- **ha:** Run HACS integrations on the node as experimental, isolated ports (#324) (90c9f0d)
- **automation:** switch Home Assistant devices from rules (#367) (79d9bf2)
- **dashboard:** change the polling rate of Home Assistant ports (#371) (55bcf25)
- **installer:** choose which polling of an expert port follows the node rates (#372) (3f219c2)
- **ha:** report polling targets a port does not use (7302109)
- **config:** accept polling rates for Home Assistant ports (1073f24)
- **ha:** add the polling policy of Home Assistant ports (aaffc62)
- **ha:** let ports follow the polling rates of config.json (5a0e9ad)
- **automation:** read the device_source setting and add websocket-client (a3fdd96)
- **config:** add an optional exchange broker section (9bd7319)
- **ha:** check module aliases and allow custom issue titles and labels (a1754ae)
- **ha:** add a sandboxed unit for HACS ports and runner overrides for credentials (bab76fc)
- **ha:** move the port smoke test into the layer and report missing names (bbbc84b)
- **ha:** add ATTR_ID to the compat layer constants (69d1179)
- **ha:** add SensorDeviceClass.ENUM to the compat layer (ab41be6)
- **common:** read the devices file of a port as a top-level array (2218c4c)
- **common:** cover the Home Assistant 2026.12 surface of forecast_solar and nordpool (97a3e7a)

### Fixes

- **common:** keep the services starting after a Home Assistant port is deselected (#329) (c5e3399)
- **ha:** show stopped Home Assistant ports in the status badge (#331) (9a6c071)
- **ha:** Home Assistant ports stay reachable and leave no ghost devices behind when removed (#332) (f6e4f86)
- **ha:** keep the error chain of a failed first refresh (85dea82)
- **ha:** keep the device online while single entities have no value (c714c1e)
- **ha:** delete the retained topics of a removed port (5c85d61)
- **common:** do not let a deselected Home Assistant port stop the services (a20d318)
- **common:** add the date sensor device class to the compat layer (e9796d5)
- **ha:** avoid false missing names for shadowed or written aliases (1465a93)
- **common:** use English in the devices loader docstring (ee1f54c)

### Refactors

- **dashboard:** split device source and exchange connections (#350) (670f915)

### Tests

- **ha:** cover invalid polling targets and the warning (be6df69)

## v0.6.0 (2026-11-15)

### Features

- **automation:** react to measurement chains in automations (#226) (0066f15)
- **storage:** Add an additional drive for running data and backups (#233) (015cc2c)
- **performance:** show how much load the node puts on the device (#260) (b93bc98)
- **common:** add the base modules of the HA compat layer (c1260f4)
- **common:** add entities, coordinator and timers to the HA compat layer (f9b4f7e)
- **common:** host HA integrations and map entities to MQTT discovery (c4a7204)
- **common:** add the HA port runner and its systemd template (4a9d843)
- **common:** report the poll round duration in the service status (5a94108)
- **performance:** add the poll floor and the budget setting (7f324af)

### Fixes

- **common:** keep the coordinator timer alive after config entry errors (88f91d8)
- **common:** harden the HA runner against bad listeners and device files (4985c58)

### Refactors

- **common:** keep battery paths out of the common library (0e615bc)

### Documentation

- **common:** describe the HA port contract (fbb2196)
- **common:** align the HA port README with the runner behaviour (a493cd9)

## v0.5.1 (2026-11-06)

### Refactors

- point the remaining template readers at the new path (3cc3d01)

### Chores

- remove the shared services component (#209) (28d50a7)
- remove the shared services component and its docs (83fe1c1)

## v0.5.0 (2026-11-01)

### Features

- **battery-soc:** render tuning findings from a shared message catalog (#196) (2332ed5)
- **common:** add message catalog renderer (1dfda5a)

## v0.4.11 (2026-10-21)

### Refactors

- **common:** clean up the slave status and hooks (#155) (00ddbed)
- **common:** drop unused poll fields and pending from the slave status (00528ff)
- **common:** remove unused slave hooks and helpers (6cf2e60)
- **services:** name the slave poll rates after what they are (7cd303e)

## v0.4.10 (2026-09-30)

### Features

- **battery_soc:** save the state on an interval and recover after a crash (#78) (dc62037)
- **common:** read an optional state_save_interval_s per service (0fb6a35)

## v0.4.9 (2026-09-28)

### Features

- **battery_soc:** DC-only systems in the MQTT service and conditional config forms (#58) (89bacae)
- **dashboard:** localize the system configuration form (#72) (c716d05)
- **dashboard:** write the central schema in English and move German to the catalog (bd26f60)
- **common:** track config file revisions and allow a fallback start (6f38c33)
- **services:** start with an invalid device file and report it as rejected (029c604)

### Fixes

- **common:** keep a rejected config reload visible until a reload succeeds (26f1dcc)

## v0.4.7 (2026-09-23)

### Features

- **services:** give every service its own version and changelog (#45) (5bc91b8)
- **shelly:** optional wake webhook so a sleeping Gen1 device is polled the moment it wakes (3105234)

### Fixes

- **shelly:** support sleepy H&T devices with an opt-in wake webhook (#49) (1e6d571)

### Tests

- **services:** accept the new version field in a service manifest (6f55366)

## v0.4.5 (2026-09-15)

### Features

- **webui:** add the installer's layer-3 web UI, browser tests and CI (#28) (e819b5e)

## v0.4.4 (2026-09-12)

### Features

- **installer:** build the node-half bootstrap chain and signed bundle pipeline (#25) (f11e962)
- **installer:** deliver the node facts, service kinds and MQTT user the UI drafts need (ee7af39)

## v0.4.3 (2026-09-11)

### Features

- **dashboard:** migrate config.json schema_version 1 to 2 on load (#20) (b8f72d1)
- **deploy:** deliver service manifests, fix changelog bump ordering (#22) (a1f6ec6)

### Fixes

- **dashboard:** finish the config.json v1 -> v2 migration path (#21) (9d4fb53)

### Refactors

- **build:** derive the bash service table from service manifests (d6f39ff)

## v0.4.2 (2026-09-11)

### Features

- **⚠ Breaking:** move node telemetry into the dashboard nodeagent (#19) (8049117)
- make device services self-describing with per-service manifests (#12) (2e8c911)
- **⚠ Breaking:** fold the config.json node block into dashboard.node_* (schema_version 2) (#14) (e7f4ba1)
- **appconfig:** add dashboard.node_* alongside the node block (e1c73d1)
- add a manifest and schema fragment per device service (7124a64)

### Refactors

- split src/ into services/ and libs/, rename service-level device_id to service_id (#10) (75abe73)
- remove git hooks, and stop the per-PR CHANGELOG stacking (#13) (c643260)
- **appconfig:** derive the service set from manifests/, not a table (652345c)
- rename product Werkstatt-IoT to Energy Node repo-wide (3978730)
- rename Werkstatt-IoT to Energy Node, externalize deploy config, and document pi migration (daf06da)

### Documentation

- finish the energy-node -> energy_node rename and guard it (a01c32e)
- drop remaining git-hooks references (7786f6d)
- refresh changelogs before public fork (220794e)

### Tests

- **manifests:** lock the manifest set to the config.json template services (a0c71c9)

### Chores

- initial public release of Energy Node (e9c9417)

### Dev

- added version file to common package and adjusted versioning (3e10297)
- **changelog:** add changelog for dashboard, src, and energy_node_common (768b498)
- **scripts:** auto-generate battery_soc_core + HA integration changelogs, move deploy scripts under scripts/ (1f98ab1)

### Other

- feat!: drop the node block, bump schema_version to 2 (7990f5c)

## Unversioniert (bis 2026-08-24)

### Features

- created module for central refresh rate configuration (8f8382f)
- added central simulation mode (ad8311a)
- added availability topic for all devices (7704fc0)
- added reload for configurable services (e7af942)
- replace per-service *.env files with a central config.json (d060b5a)
- **automation:** add per-rule trigger history with dashboard view (7eb80b6)

### Fixes

- non-working install script (42dd7e8)
- slave.py doesn't update last_update (8bf2de3)

### Refactors

- no device ha discovery for services, only outstation topics (3a4e503)

### Other

- reduced diagnostics multiplier to a single setter in the node (c7180e8)

