# Changelog

## v0.4.2-pre.9 (2026-12-27)

### Features

- **ha:** install and run Home Assistant ports on the node (#320) (e64ed29)
- **ha:** Try any Home Assistant integration as an unsigned expert-mode port, marked in the dashboard (#322) (c083d3b)
- **ha:** Run HACS integrations on the node as experimental, isolated ports (#324) (90c9f0d)
- **installer:** Try HACS integrations in the installer's expert mode (experimental) (#328) (cf4d2fb)
- **dashboard:** change the polling rate of Home Assistant ports (#371) (55bcf25)
- **installer:** choose which polling of an expert port follows the node rates (#372) (3f219c2)
- **ha:** report polling targets a port does not use (7302109)
- **bootstrap:** write the default polling rates of ports (1d9bb3b)
- **bootstrap:** plan HACS ports with their own unit kind (99fabeb)
- **bootstrap:** install HACS ports into a sandboxed unit and smoke-test them sandboxed (1b87f1b)
- **diag:** follow the sandboxed unit of HACS ports (75d6323)
- **bootstrap:** plan unsigned expert-mode ports next to catalog ports (e7c4270)
- **bootstrap:** smoke-test expert-mode ports before enabling them (65d081e)
- **dashboard:** mark expert-mode ports as not signed (312a903)
- **bootstrap:** add the planner for Home Assistant port installs (e016b21)
- **bootstrap:** install, update and remove Home Assistant ports in step 87 (4b598c4)
- **dashboard:** list Home Assistant port units in diagnostics and service logs (4ab3000)

### Fixes

- make Home Assistant ports installable and keep the dashboard usable (#326) (f572063)
- **ha:** show stopped Home Assistant ports in the status badge (#331) (9a6c071)
- **ha:** Home Assistant ports stay reachable and leave no ghost devices behind when removed (#332) (f6e4f86)
- **installer:** claim a root-owned wheels directory before staging (#317) (5309c47)
- **ha:** delete the retained topics of a removed port (5c85d61)
- **bootstrap:** accept the local version of HACS ports (79b4ab3)
- **bootstrap:** compare port versions without pip or packaging (7168aee)
- **bootstrap:** stamp step 87 when no ports are selected (a6536f4)
- **bootstrap:** validate inputs of the port planner (55fa04e)
- **bootstrap:** let step 87 remove ports without a catalog and replace changed wheels (7104e99)

### Chores

- **bootstrap:** add the Home Assistant ports signing key (adb2e5d)

## v0.4.1 (2026-12-04)

_No changes yet._

## v0.4.0 (2026-11-20)

### Features

- **onboarding:** start empty and offer an example to try out (#274) (35490ab)
- **installer:** The configure screen of the installer shows its services and tuning as modules (#280) (f85e2a6)
- **installer:** apply a changed service selection without a full update (#282) (ab11a7a)
- **storage:** Add an additional drive for running data and backups (#233) (015cc2c)
- **network:** choose the Wi-Fi fallback and manage the emergency hotspot (#239) (83a275f)
- **installer:** stream the diagnose and show skeleton rows while it loads (#244) (faa61a6)
- **network:** open the dashboard when a phone joins the emergency hotspot (#264) (5620a3d)
- **network:** Keep one address when the node falls back to Wi-Fi and show an address for bookmarks (#267) (e1e256b)
- **bootstrap:** stop a deselected service and keep diagnose quiet about it (b724d76)
- **installer:** allow a step to require several steps (47b7493)
- **bootstrap:** add the example data and its apply helper (e96afa4)
- **bootstrap:** add step 89 for the optional example (d598545)
- **network:** keep the emergency hotspot on its own MAC (12960e9)
- **network:** send hotspot clients to the node for the captive portal check (11d9c1e)
- **network:** show a start page to emergency hotspot clients (c739a91)
- **network:** add the emergency hotspot bootstrap step (d30f816)
- **bootstrap:** let step 67 take the hotspot password from a file (312cdbd)

### Fixes

- **storage:** set up, back up and replug the additional drive reliably (#247) (b668394)
- **bootstrap:** read the real config keys in step 89 and fake the publish in the chain test (0cb5915)
- **network:** start the emergency hotspot with PMF off (93060d2)
- **network:** offer only RSN with CCMP and allow DHCP in the hotspot (0953912)
- **network:** leave the hotspot cipher suite at the defaults (53e5b88)
- **storage:** render the storage helper for the node user (00faf59)

### Refactors

- **bootstrap:** rename the example files and ids to English (73b83cf)

## v0.3.3 (2026-11-16)

### Fixes

- **system:** cut SD card writes from tailscaled logs and runtime.json (#271) (05dc304)

## v0.3.2 (2026-11-07)

### Features

- **installer:** The installer now fetches Caddy, Tailscale and the Python wheels itself and checks each file against the signed manifest, so releases are smaller. (#222) (f1344a1)
- **bundle:** pin the Caddy and Tailscale packages per architecture (009bba1)
- **bundle:** ship package pins instead of the Tailscale tarball (0a32dd8)
- **bootstrap:** add helpers to install pinned Debian packages (be678a4)
- **bootstrap:** install Tailscale from the pinned package (26e9d5b)
- **bootstrap:** install Caddy from the pinned package (7ba8a8b)
- **bootstrap:** fetch missing wheels on the node before installing (02b2a5c)

### Fixes

- **bootstrap:** release the Tailscale hold before installing a new package (2b25a62)
- **bootstrap:** update Tailscale after installing 1.62.0 on armv6 (888d0c9)

### Chores

- remove the shared services component (#209) (28d50a7)
- remove the shared services component and its docs (83fe1c1)

## v0.3.0 (2026-11-03)

### Features

- **auth:** sign in home assistant users through the companion (#174) (7b1ba8c)
- **installer:** The installer can load the Python dependencies online when the node's Python version differs from the package, after you confirm it. (#189) (86dfb1e)
- **installer:** The installer has a Dashboard step where users, guest access and the look of the dashboard can be preset or left for later. (#190) (f03d069)
- **installer:** The installer diagnose shows a live log of the dashboard and the updater service with their state. (#193) (c4b434a)
- **installer:** probe the MQTT login in the bootstrap diagnose (8f23e43)
- **installer:** hand the dashboard presets to the node (1fea19b)
- **installer:** let the node fetch Python dependencies online when the operator allows it (f8be687)
- **installer:** add an opt-in step that keeps the system journal in RAM only (fa45acc)
- **bundle:** ship a current Tailscale in the arm64 and amd64 bundles (eb7c3e9)
- **dashboard:** open the companion port 8081 (a44f4b2)

### Fixes

- **installer:** A fresh install now starts the dashboard. It no longer fails on a missing data folder or on an MQTT login the broker rejects. (#191) (a96bebf)
- **installer:** skip recommended apt packages and clean the package cache (#192) (bc356b2)
- **installer:** The installer diagnose now detects an MQTT login that the broker refuses and repairs it with a new password. (#194) (ef2d7d6)
- **onboarding:** apply the installer admin name and detect more setup steps as done (#202) (c3a37e8)
- **bootstrap:** write the installer's admin username into config.json on a fresh install (a685603)
- **installer:** run every step in a first setup, skip done steps only on update (5de64f7)
- **installer:** create dashboard/data so the dashboard unit can start (f625007)
- **installer:** write the broker user into config.json (1be6458)
- **installer:** install the Python dependencies next to system packages (4aa1498)

### Refactors

- **installer:** install the Python dependencies online from the installer itself (a626640)

## v0.2.3 (2026-10-20)

### Fixes

- clearer update notice, firewall station completes, service steps skip unchanged libraries (#153) (c184d81)
- **bootstrap:** service steps rerun only for their own library versions (cfa2a18)

## v0.2.2 (2026-10-06)

### Features

- **installer:** check and install system package updates (opt-out) (#90) (d898a63)
- **bootstrap:** report pending system package updates in plan and diagnose (670b080)
- **installer:** check system updates on request and refresh them in the diagnose (b00f687)

### Fixes

- **installer:** skip unchanged update steps and keep the session across the restart (#102) (726ad05)
- **installer:** skip unchanged steps on an update (446e9d2)
- **installer:** harden step 15 and select it on dashboard updates (bab88e1)
- **bootstrap:** give the ok detail its own function for shellcheck 0.9 (9c1a8b5)

### Documentation

- redesign the documentation site with an Energy Node layout (#94) (5a7080f)
- point the repository at the new pages and add site search (72fa46e)

## v0.1.13 (2026-10-01)

### Features

- **installer:** break down versions per service in preview and diagnostics (#76) (4719142)
- **installer:** transfer only changed bundle files to the node (#79) (f782acd)
- **bootstrap:** check and install system package updates in an opt-out step 15 (49f9389)
- **installer:** report a pending reboot in the diagnose and add APT_UPGRADE_FAILED (982395f)
- **bootstrap:** report installed versions, devices and never-installed services in diagnose.sh (1f57d70)

### Fixes

- **bootstrap:** hash-check unsigned bundles on the node with --no-signature (e0c8380)

## v0.1.11 (2026-09-28)

### Features

- **dashboard:** show installed component versions under settings (#71) (c8ef59b)

### Refactors

- **dashboard:** stop reading the services VERSION file on the node (c1e19de)

## v0.1.10 (2026-09-23)

### Features

- **dashboard:** download the newest release bundle from the redeploy page (#44) (245b277)
- **installer:** restart only the service units whose version changed (#48) (1d2c57f)
- **shelly:** optional wake webhook so a sleeping Gen1 device is polled the moment it wakes (3105234)
- **bootstrap:** support opt-in optional steps (3465818)
- **bootstrap:** open the Shelly wake webhook port only on explicit opt-in (18436ce)
- **bootstrap:** only open the wake webhook port while the Shelly service is selected (00a841a)
- **bootstrap:** report the Shelly wake webhook rule and listener in diagnose.sh (04b401b)
- **bootstrap:** add the rule that decides which service units restart (5405aca)
- **bootstrap:** restart a service unit only when its version or library changed (440f113)
- **installer:** show per service which units restart in the preview (e2464cb)

### Fixes

- **installer:** restart service units on update and record the installed manifest (#43) (0f2aec2)
- **installer:** make redeploy, repair and repo-built bundles install cleanly (#46) (bf1fe10)
- **shelly:** support sleepy H&T devices with an opt-in wake webhook (#49) (1e6d571)
- **bootstrap:** ignore a commented-out userspace-networking flag in step 40 (a1aeee1)
- **bootstrap:** let step 70 keep an installed Caddy when the bundle has no Caddy pack (f8fbc8d)

## v0.1.5 (2026-09-21)

### Fixes

- **bootstrap:** make steps 20, 40, 65, 70 and the diagnosis work on a real node (#37) (11eef9d)

## v0.1.4 (2026-09-16)

### Features

- **webui:** add the installer's layer-3 web UI, browser tests and CI (#28) (e819b5e)
- **installer:** hide dashboard tabs for deselected optional services (#31) (59f2d40)
- **installer:** add the dashboard's local self-update path (Plan D) (#33) (e50d236)

## v0.1.1 (2026-09-13)

### Features

- **installer:** build the node-half bootstrap chain and signed bundle pipeline (#25) (f11e962)
- **installer:** add the developer CLI's transport engine (#26) (1f8e44e)

