---
title: "Settings"
anchor_moves:
  general: settings-learning.html
  learning-features: settings-learning.html
  chains: settings-learning.html#chains
  automations: settings-learning.html#automations
  recording: settings-learning.html#recording
  new-features: settings-learning.html#new-features
  appearance: settings-appearance.html#appearance
  history: settings-history.html#history
  mqtt: settings-mqtt.html#mqtt
  tailscale: settings-wizards.html#tailscale
  tinytuya: settings-wizards.html#tinytuya
  versions: settings-versions.html#versions
  system: settings-system.html#system
  updating-from-the-dashboard: settings-versions.html#updating-from-the-dashboard
---

# Settings

Settings has fourteen pages: Learning features, Appearance, History, Network,
MQTT, Tailscale, TinyTuya, Users, Backup, Storage, Performance, Versions,
Checklist and System. Tailscale and TinyTuya only appear when the matching
service is installed.

On wide screens the pages are listed in a sidebar next to the content, each
with an icon and a short description. On narrow screens a button above the
content shows the current page. Tapping it opens the full list as a sheet from
the bottom. Swiping sideways on the button moves to the previous or next page.

## Moved settings

The General page is gone. Its settings moved:

- **Health threshold** is now **Stale values** on the [MQTT](settings-mqtt.md) page.
- **Save running values**, the former sweep interval, and the storage health
  check are on the Storage page, see [Additional drive](../operating/storage.md).
- **Settings revisions** sit at the bottom of the Learning features and
  Appearance pages.
- The live update interval is a row on the [Performance](settings-performance.md) page.
- The list of bundled libraries with their licences is at the bottom of every
  settings page.

## Other pages

| Page | Tabs | What you set there |
|---|---|---|
| [Learning features](settings-learning.md) | Chains, Automations, Recording | learning of chains and automations, how long daily profiles are kept, deleting the learned data |
| [Appearance](settings-appearance.md) | Appearance | default view, colour scheme, language and number format |
| [History](settings-history.md) | History | recording and retention in the browser, exchange between devices, recording of the energy statistics |
| [Network](settings-network.md) | Network | the connection over LAN and Wi-Fi, scanning for Wi-Fi networks, connecting and forgetting networks |
| [MQTT](settings-mqtt.md) | MQTT | broker connection, the "Energy Node" device in Home Assistant, the bridge to the main site |
| [Tailscale & TinyTuya](settings-wizards.md) | Tailscale, TinyTuya | the setup wizards for the tailnet and for Tuya devices |
| [Users](settings-users.md) | Me, Accounts, Sessions | sign-in and password, accounts and permissions, presets, guest access, Home Assistant users, signed-in sessions |
| [Backup](settings-backup.md) | Backup | backup archives of the settings, devices, users, statistics and history, automatic backups before updates and on a schedule, restore |
| [Storage](../operating/storage.md) | Storage | the system drive, an additional drive, the storage health check and how often running values are saved |
| [Performance](settings-performance.md) | Performance | the CPU budget, the polling rates of the services and the learning level |
| [Versions & updates](settings-versions.md) | Versions | installed versions, changelogs, update check and the update from the dashboard |
| [Checklist](settings-checklist.md) | Checklist | the steps of the first-time setup and the tours of new features |
| [System](settings-system.md) | System | system actions (restart and shutdown), the central configuration file |
