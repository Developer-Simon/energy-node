# Changelog

## v0.4.6 (2026-12-02)

### Features

- **onboarding:** start empty and offer an example to try out (#274) (35490ab)

### Chores

- **release:** prepare v0.12.0 (8b39d99)

## v0.4.5 (2026-11-15)

### Features

- **performance:** show how much load the node puts on the device (#260) (b93bc98)
- **shelly:** let the simulated 3EM feed in at times (68a992d)
- **performance:** add the poll floor and the budget setting (7f324af)

### Refactors

- **common:** clean up the slave status and hooks (#155) (00ddbed)
- **services:** name the slave poll rates after what they are (7cd303e)

## v0.4.4 (2026-10-06)

### Documentation

- redesign the documentation site with an Energy Node layout (#94) (5a7080f)
- point the repository at the new pages and add site search (72fa46e)

## v0.4.3 (2026-09-28)

### Features

- **battery_soc:** DC-only systems in the MQTT service and conditional config forms (#58) (89bacae)
- **dashboard:** localize the system configuration form (#72) (c716d05)
- **dashboard:** write the central schema in English and move German to the catalog (bd26f60)
- **dashboard:** describe every field of the system configuration form (012ea1c)
- **services:** start with an invalid device file and report it as rejected (029c604)

## v0.4.1 (2026-09-23)

### Features

- **services:** give every service its own version and changelog (#45) (5bc91b8)
- **shelly:** optional wake webhook so a sleeping Gen1 device is polled the moment it wakes (3105234)

### Fixes

- **shelly:** support sleepy H&T devices with an opt-in wake webhook (#49) (1e6d571)
- **shelly:** don't mark sleepy battery devices offline on a single missed poll (fa3a4d8)

## v0.3.2 (2026-09-15)

### Features

- **webui:** add the installer's layer-3 web UI, browser tests and CI (#28) (e819b5e)

## v0.3.1 (2026-09-12)

### Features

- **installer:** build the node-half bootstrap chain and signed bundle pipeline (#25) (f11e962)

## v0.3.0 (2026-09-10)

### Features

- **⚠ Breaking:** move node telemetry into the dashboard nodeagent (#19) (8049117)
- make device services self-describing with per-service manifests (#12) (2e8c911)
- **⚠ Breaking:** fold the config.json node block into dashboard.node_* (schema_version 2) (#14) (e7f4ba1)

### Refactors

- split src/ into services/ and libs/, rename service-level device_id to service_id (#10) (75abe73)

