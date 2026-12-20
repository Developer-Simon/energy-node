# Energy Node

Energy Node shows the energy balance of your home, statistics and automations right inside Home Assistant.

## Stage

This version is experimental. It shows the current state of development and may still change.

## Requirements

- New installations read the devices from Home Assistant, including those of other integrations.
- Existing installations still read the devices over MQTT and need the Mosquitto add-on. Devices from other integrations are missing there.

## Data flow

Devices and their states flow from Home Assistant to Energy Node. When you switch a device in Energy Node, or an automation does, the command goes to Home Assistant.

With MQTT as the device source, data flows towards Energy Node only.

## Device source

New installations read the devices directly from Home Assistant. Existing installations stay on MQTT for now, switching them over comes later. Mosquitto is only needed for the exchange connection with other Energy Node systems.

## Sign in

Admin rights in Energy Node follow the admin rights in Home Assistant. If that does not work, enter the users in `admin_users`. This is the way back in.

The add-on has no user management of its own. Home Assistant administrators therefore get all rights, including system actions, backup and MQTT settings.

## Sidebar

The `panel_admin` option sets whether the sidebar entry is visible to admins only. After changing `panel_admin`, turn "Show in sidebar" off and on again so that the change takes effect.

## Documentation

The pages of Energy Node are described in the [Energy Node documentation](https://developer-simon.github.io/energy-node/). There is no separate page for the add-on yet.
