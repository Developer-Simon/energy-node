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

![The settings with the list of pages next to the content](../images/dashboard-settings.png)

Settings has fourteen pages: Appearance, History, Learning features, Network,
MQTT, Tailscale, TinyTuya, Users, Backup, Storage, Performance, Versions,
Checklist and System. Tailscale and TinyTuya only appear when the matching
service is installed.

On wide screens the pages are listed in a sidebar next to the content, each
with an icon and a short description. On narrow screens a button above the
content shows the current page. Tapping it opens the full list as a sheet from
the bottom. Swiping sideways on the button moves to the previous or next page.

The Appearance and Learning features pages keep their earlier versions under
**Settings revisions** at the bottom. The list of bundled libraries with their
licences is at the bottom of every settings page.

## Saving

Appearance, History and Learning features share one save bar. It appears at the
bottom with the first change and stays while you switch between the three pages.
Tap the bar to see each changed setting with its old and new value. **Discard**
puts the saved values back, **Save** stores only the settings you changed. The
System page uses the same bar for its own settings. Choices that belong to this
browser or take effect at once, such as the navigation style or the exchange
mode, do not appear in the bar.

## Pages

| Page | Tabs | What you set there |
|---|---|---|
| [Appearance](settings-appearance.md) | Appearance | default view, colour scheme, language and number format |
| [History](settings-history.md) | History | recording and retention in the browser, exchange between devices, recording of the energy statistics |
| [Learning features](settings-learning.md) | Chains, Automations, Recording | learning of chains and automations, how long daily profiles are kept, deleting the learned data |
| [Network](settings-network.md) | Network | the connection over LAN and Wi-Fi, scanning for Wi-Fi networks, connecting and forgetting networks |
| [MQTT](settings-mqtt.md) | MQTT | broker connection, the "Energy Node" device in Home Assistant, the bridge to the main site |
| [Tailscale & TinyTuya](settings-wizards.md) | Tailscale, TinyTuya | the setup wizards for the tailnet and for Tuya devices |
| [Users](settings-users.md) | Me, Accounts, Sessions | sign-in and password, accounts and permissions, presets, guest access, Home Assistant users, signed-in sessions |
| [Home Assistant](settings-homeassistant.md) | Home Assistant | the pairing with the companion, the companion port, sign-in of Home Assistant users and the return path of energy values to Home Assistant |
| [Backup](settings-backup.md) | Backup | backup archives of the settings, devices, users, statistics and history, automatic backups before updates and on a schedule, restore |
| [Storage](settings-storage.md) | Storage | the system drive, an additional drive, the storage health check and how often running values are saved |
| [Performance](settings-performance.md) | Performance | the CPU budget, the polling rates of the services and the learning level |
| [Versions & updates](settings-versions.md) | Versions | installed versions, changelogs, update check and the update from the dashboard |
| [Checklist](settings-checklist.md) | Checklist | the steps of the first-time setup and the tours of new features |
| [System](settings-system.md) | System | system actions (restart and shutdown), the central configuration file |
