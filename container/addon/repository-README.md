# Energy Node for Home Assistant

<img src="energy_node/icon.png" alt="Energy Node icon" width="100" align="right">

**Solar, batteries and loads at a glance, right in your Home Assistant sidebar.**

This add-on repository brings [Energy Node](https://github.com/Developer-Simon/energy-node) to Home Assistant: live energy flow, statistics and automations for any building with solar panels, a battery bank or loads worth switching.

![The Energy Node overview](https://developer-simon.github.io/energy-node/images/dashboard-overview.png)

## Install

[![Add this repository to your Home Assistant.](https://my.home-assistant.io/badges/supervisor_add_addon_repository.svg)](https://my.home-assistant.io/redirect/supervisor_add_addon_repository/?repository_url=https%3A%2F%2Fgithub.com%2FDeveloper-Simon%2Fenergy-node-ha)

1. Add this repository with the button above, or in the add-on store under ⋮ → **Repositories** with the address `https://github.com/Developer-Simon/energy-node-ha`.
2. Install the **Mosquitto broker** add-on if you do not have it yet.
3. Install **Energy Node**, start it and open it from the add-on page.

## Test versions

The repository also holds **Energy Node (Pre-release)** and, from time to time, **Energy Node (Beta)**. They are for testing. Each is an app of its own with its own data, so stop the other one before you start it.

## Status

The add-on is **experimental** and may still change. It runs on amd64 and aarch64.

- Devices reach it over MQTT only. Devices from other Home Assistant integrations do not show up yet.
- The device services for Shelly, Tuya and APsystems are not part of the add-on.
- Nothing is reported back to Home Assistant.

## Documentation

- [Energy Node documentation](https://developer-simon.github.io/energy-node/), a separate page for the add-on will follow
- [Add-on guide](energy_node/DOCS.md)

## Pull requests and issues

The add-on is developed in the [energy-node repository](https://github.com/Developer-Simon/energy-node). Pull requests and issues belong there. This repository is derived from it and regenerated with each release.

## Built with AI

Energy Node is written with AI assistance (Claude, via Claude Code), reviewed and maintained by [@Developer-Simon](https://github.com/Developer-Simon). See [AI-DISCLAIMER.md](https://github.com/Developer-Simon/energy-node/blob/main/AI-DISCLAIMER.md).

## License

MIT, see [LICENSE](https://github.com/Developer-Simon/energy-node/blob/main/LICENSE).
