# Dashboard Guidelines

These instructions apply to the Go dashboard and its embedded web UI.

## Architecture

- `cmd/dashboard/main.go` owns process wiring, lifecycle, environment defaults, and graceful shutdown.
- `internal/mqttclient` reads Home Assistant MQTT Discovery and dynamically subscribes to entity state and availability topics. It must remain independent of the Python bridge implementations.
- `internal/registry` owns synchronized in-memory device/entity state. HTTP and UI code should use snapshots or value copies rather than reaching into its locks.
- `internal/runtimecache` persists only reduced stale/fallback state. `internal/config` manages bridge JSON plus schemas and revisions; `internal/settings` manages dashboard-owned settings, energy assignments, and layout. Keep these data concerns separate.
- `internal/httpapi` owns versioned `/api/v1` routes. `internal/webui` owns server-rendered templates and locally embedded JavaScript/CSS assets.
- `internal/appconfig` embeds `config.schema.json` for the central `config.json`. That file is **generated**, not hand-edited: `cmd/schemagen` composes it from `cmd/schemagen/core.schema.json` plus one `services/<name>/config.schema.json` fragment per device service. After changing the core schema or a fragment, run `go run ./cmd/schemagen`; `go test ./...` (CI job *Dashboard (Go)*) guards it against drift.

## Development

Run commands from `dashboard/`; `go.mod` is located there, not at the repository root. Running `go test ./...` from the root fails with a module-directory error. From the root, use `cd dashboard && go test ./...` (and the same prefix for `go vet` and `go build`):

```sh
gofmt -w path/to/changed.go
go vet ./...
```

Use the `runTests` tool for Go tests in this module, selecting the relevant test files when possible. Run it from the `dashboard/` module context; use the shell commands above for formatting, vetting, and builds.

The static JS in `internal/webui/static/js/` (e.g. `config.page.js`) has its own regression tests under `test/`, run with Node's built-in test runner plus jsdom for DOM emulation (no browser or build step). From `dashboard/`:

```sh
npm install   # once, populates the gitignored node_modules/
npm test
```

For changes that unit tests alone can't convincingly cover (registry → HTTP
API → form, or visual/theme checks — a Sichtprüfung), this repo has a local
integration test: `test/smoke/smoke.sh` starts the real dashboard with the
fakes and checks it (no mosquitto, no Pi access, no real devices needed, see
`test/smoke/README.md`). To look at the same dashboard in a browser, start
`demo/demo.sh` from the repository root instead. It keeps running until Ctrl-C
(see `demo/README.md`).

The deployment target is a statically linked ARMv6 binary without CGO:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -o energy-node-dashboard ./cmd/dashboard
```

Use `../scripts/deploy/deploy_dashboard_to_remote.sh` for the established remote deployment flow. Keep frontend dependencies local and embedded; do not add CDN runtime dependencies.

`VERSION` holds the release triple shown on the settings page (`major.minor` hand-edited, `patch` bumped on the PR branch by the `Version bump` workflow, `../scripts/version/bump-patch.sh`). The build binds it via `-ldflags "-X main.buildVersion=..."`; see `scripts/deploy/deploy_dashboard_to_remote.sh` for how the branch prerelease suffix is computed. A plain `go build` without that flag reports version `dev`.

The settings page Versionen shows every component version from the installer's `installed-manifest.json`.

## Invariants

- Treat Home Assistant MQTT Discovery as the dashboard input contract, not bridge-specific Python code. The current supported topic shape is the retained three-level form `homeassistant/{component}/{device_id}/{object_id}/config`; do not expand to four-level Discovery without an explicit scope decision. Device/bridge configuration files and the automation service's persisted trigger history are the established exception: both are read directly from the shared devices directory (`internal/config`, and `GET /api/v1/automations/history/{rule_id}`) — not a new input channel, the same convention `automation_rules.json` already uses.
- The dashboard stays read-only with three named exceptions: registry-validated entity commands; its own energy-balance broadcast on outstation/energy_node/energy/balance (retained, no discovery entry); and POST /api/v1/automations/test, which forwards an operator's explicit "test this action" request to the automation service on the fixed topic outstation/automation/test/set (non-retained, RoleAutomations + CSRF, payload restricted to {rule_id, action_index}). The third exception is deliberate: a test is not a rule-driven write but an explicit human action, the same category as an entity command, and every substantive check — does the rule exist, is the index valid, is the target topic allowed — happens in the service, not here. Rule-driven write paths still belong explicitly outside the dashboard, in services/automation/.
- Mark restored runtime-cache values as stale/non-live and let a fresh MQTT state message replace them. Cache writes must remain atomic and must not happen for a timestamp-only change.
- Validate persisted JSON against its schema before saving, use atomic writes, and keep revisions in the configured data directory. Never treat runtime state or layout as bridge device configuration.
- Preserve `/api/v1` versioning and use consistent JSON errors for API failures. Add method checks to handlers that do not support every HTTP method.
- Keep Raspberry Pi resource use in mind: avoid unnecessary dependencies, background work, and broker-wide wildcard subscriptions. Durable server-side history is avoided with three named exceptions: the Verläufe history lives entirely in the browser's IndexedDB, the Go process stores only its configuration; the automation service's persisted, opt-in, per-rule trigger history file, which the dashboard only reads — bounded and capped by the service, not evaluated or accumulated by the Go process, and the learned measurement chain table `energystats/chains/learned.json`, which the dashboard writes itself and which holds only learned loss values per segment and load class, never automation logic. SQLite, four-level Discovery, plugins, backup/import/export, and device commands are currently excluded; no automation engine and no automation runtime state in the Go process.
The dashboard also stores backup archives under `data_dir/backups` and stages them under `data_dir/backup-staging`; `internal/energystats` and these archives are the named lasting exceptions.
- Do not commit credentials from environment files. Do not change existing bridge topics or Python services as part of an unrelated dashboard change.
- The in-memory exchange buffer may additionally be fed by the dashboard itself with `role:grid` and the automation service's scenario output sensors, sampled once per minute from the registry. Display only, never read back by the service.
- Every dashboard highlight needs a tour in `changelog/highlights/<PR>.json`, see [tours for web UI highlights](../docs/developing/releasing.md#tours-for-web-ui-highlights). Write the tour together with the highlight and pass it to `scripts/dev/create-pr.sh` with `PR_TOUR_FILE`. Add an `exempt` with its reason only after asking the user explicitly and getting their consent, never on your own. Without a tour CI waits for the owner's reaction on a PR comment after the build, never add that reaction yourself.

## References

- [MQTT and Discovery format](../docs/_internal/mqtt-topics-und-discovery-format.md) records the verified bridge conventions; it is not a replacement for the Home Assistant Discovery contract.
- [Service unit](system/energy-node-dashboard.service) and [deployment script](../scripts/deploy/deploy_dashboard_to_remote.sh) define runtime paths and remote installation behavior.
- [Reverse proxy subpath](../docs/operating/reverse-proxy.md) documents `internal/basepath`: how a proxy-supplied prefix reaches templates, JS and cookies, and the rule that template URLs arrive prefixed while JS literals prefix themselves.
- [Layout editor notes](../docs/_internal/layout-editor.md) cover what a new overview card type needs, including the rule that its live values come from an SSE push branch and are patched in place, never through the fragment swap.
- If the target is online, it is reachable at its configured hostname or LAN IP on port 8080.

## Web UI file layout

- New scripts go into an area folder under `internal/webui/static/js/` (`core`, `shared`, `devices`, `automations`, `devicemap`, `energy`, `history`, `onboarding`, `monitoring`, `settings`, `users`, `pages`). The root of `static/js/` stays empty, `TestScriptsLiveInAreaFolders` fails otherwise.
- Tests mirror the areas under `test/unit/<area>/`. Tests resolve web UI paths only through `test/helpers/paths.mjs`, never relative to their own location.
