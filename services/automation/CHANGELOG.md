# Changelog

## v0.8.1-pre.3 (2026-12-21)

### Features

- **automations:** forward notifications to Home Assistant (#334) (f3b7731)
- **automation:** switch Home Assistant devices from rules (#367) (79d9bf2)
- **automation:** map Home Assistant states and commands from the shared cases (0cdfd60)
- **automation:** talk to the Home Assistant websocket (0860035)
- **automation:** read and switch taken Home Assistant entities (24b19ea)
- **automation:** route ha/ addresses and protect the selection topic (badf5c8)
- **automation:** switch Home Assistant devices from rules and scenarios (5f2406a)
- **automation:** add a topic router for source and exchange (879cead)
- **automation:** split device source and exchange connections (ef5ea5e)

### Fixes

- **automation:** read the selection as an entity_ids object (9629e4a)

### Refactors

- **dashboard:** split device source and exchange connections (#350) (670f915)

## v0.8.0 (2026-12-02)

### Features

- **automation:** react to measurement chains in automations (#226) (0066f15)
- **storage:** Add an additional drive for running data and backups (#233) (015cc2c)
- **automations:** flag rules that do not work and offer a fix (#278) (d369133)
- **automations:** Rules can follow learned values with bounds and react to a quiet or active house (#284) (8aae55b)
- **autolearn:** The node records minute values and keeps every regulator step as a base for learning (#293) (19e65e7)
- **autolearn:** Automation suggestions for surplus and load shifts are checked against your data (#295) (6c255ad)
- **automations:** Monitoring checks the results of adopted suggestions and rules report a season drift (#300) (d9e023b)
- **automation:** add Home Assistant forwarding settings to the rules schema (9669401)
- **automation:** publish fired notifications as events (e06e27d)
- **automation:** forward notifications to Home Assistant by default (5e7937d)
- **automation:** forward from severity info by default (235851c)
- **automations:** mark rules that came from a learned suggestion (f85130f)
- **automation:** compare a learned number in a condition (service) (9f690c9)
- **automation:** publish every regulator step of a scenario (b82ff94)
- **automation:** resolve learned values with bounds and a fallback (1049a08)
- **automation:** compare against learned values and the learned house state (e27f41c)
- **automations:** accept learned values in the rule schema (a8c404d)
- **automation:** report trigger_count per rule in the state document (c238d9d)

### Fixes

- **automations:** correct the learning feature after the full review (#296) (88f3c75)
- **automations:** reject learned bounds on save that the service would reject (15cd9c7)
- **automation:** keep resolving learned values exception free and allow hold_seconds on all conditions (081dfed)
- **automation:** reject malformed learned references consistently (934c418)

### Tests

- **automation:** add replay vectors for rules and scenarios (7f83702)

### Chores

- **release:** prepare v0.12.0 (8b39d99)

## v0.7.2 (2026-10-27)

### Features

- **automations:** A template assistant creates scenarios and rules from a few questions, with five templates such as zero feed-in and surplus charging. (#166) (2011db4)
- **automations:** New assistant templates for heat pump, low tariff charging, grid cap, §14a control signal, heating rod and missing PV yield. (#172) (b9759f5)
- **automation:** Automation windows can be limited to days of the month. (#175) (c658804)
- **automation:** Automation rules can repeat their actions while their conditions hold. (#163) (1f30b74)
- **automation:** month days for windows and a stale comparison (9de52d4)
- **automation:** minimum run time and pause for scenarios (16bade7)
- **automations:** minimum run time and pause fields in the scenario editor (5d8e12a)
- **automations:** maximum duration field in the scenario editor (2d7cf1a)
- **automations:** validated assistant template fixture (7b58e68)
- **automation:** whole-day time windows and a maximum scenario duration (5483950)

### Fixes

- **automation:** schema descriptions name seconds, not minutes (960698a)

### Tests

- **automation:** pin stale-balance regulation and scenario removal (17a4855)

### Chores

- **automation:** scenario smoke fixture and 0.6.0 manifest (dcd062c)

## v0.5.3 (2026-10-21)

### Features

- **automation:** configurable publish minimum and regulator interval (df47655)
- **automation:** repeat a rule's actions while its conditions hold (4e3707d)
- **automation:** regulator step and shared value quantizing (af319df)
- **automation:** validate scenarios (de7556c)
- **automation:** scenario state machine (5692aa1)
- **automation:** feedback regulator for scenarios (97e8dd7)
- **automation:** publish scenario state, history and discovery (48c7dfa)

### Fixes

- **automation:** use plain types in the scenario schema (56e2c04)

### Refactors

- **common:** clean up the slave status and hooks (#155) (00ddbed)
- **automation:** share condition evaluation between engines (a96a4e4)
- **common:** drop unused poll fields and pending from the slave status (00528ff)
- **services:** name the slave poll rates after what they are (7cd303e)

### Tests

- **automation:** pin episode reset and repeat result (7f939e0)

## v0.5.2 (2026-10-18)

### Documentation

- move internal notes on automations and overview cards into the docs (#140) (4651b98)
- **automations:** explain rule evaluation and document guest roles (1c2c2ab)

## v0.5.1 (2026-10-12)

### Features

- **devicemap:** hang the automation device under the node and link its rules (#127) (c4c2401)
- **automation:** announce the service device via the energy node (b9f3207)

## v0.5.0 (2026-10-10)

### Features

- **dashboard:** data flow and balance layers on the device map (#109) (bbe604b)
- custom energy categories in automations and editor polish (#115) (38776fb)
- **automation:** accept custom energy categories as balance fields (e7952c5)
- **services:** declare data flow of topic fields with x-dataflow (dfa0420)

### Documentation

- redesign the documentation site with an Energy Node layout (#94) (5a7080f)
- point the repository at the new pages and add site search (72fa46e)

### Chores

- **release:** bump the dashboard to v0.9.0 (#116) (9a051aa)
- **release:** bump automation to v0.5.0 and the icon set to v0.2.0 (2a937dd)

## v0.4.4 (2026-09-28)

### Features

- **battery_soc:** DC-only systems in the MQTT service and conditional config forms (#58) (89bacae)
- **automation:** weekdays in the editor and a sun_window condition (#63) (b32936a)
- **dashboard:** localize the system configuration form (#72) (c716d05)
- **dashboard:** localize the device configuration forms (#73) (180110d)
- **dashboard:** write the central schema in English and move German to the catalog (bd26f60)
- **dashboard:** describe every field of the system configuration form (012ea1c)
- **services:** start with an invalid device file and report it as rejected (029c604)

### Fixes

- **services:** write every schema text in English without semicolons (e3cbcf6)

## v0.4.0 (2026-09-21)

### Features

- **services:** give every service its own version and changelog (#45) (5bc91b8)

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

