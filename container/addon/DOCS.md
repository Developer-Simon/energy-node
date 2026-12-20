# Energy Node

Energy Node shows the energy balance of your home, statistics and automations right inside Home Assistant.

## Stage

This version is experimental. It shows the current state of development and may still change.

## Requirements

- The Mosquitto add-on has to be installed. Devices talk to Energy Node over MQTT only.
- Devices from other Home Assistant integrations are missing at this stage. They do not show up in Energy Node.

## Data flow

Data flows towards Energy Node only. Nothing goes back to Home Assistant.

## Device source

New installations read the devices directly from Home Assistant. Existing installations stay on MQTT for now, switching them over comes later. Mosquitto is still needed for the exchange connection.

## Sign in

Admin rights in Energy Node follow the admin rights in Home Assistant. If that does not work, enter the users in `admin_users`. This is the way back in.

The add-on has no user management of its own. Home Assistant administrators therefore get all rights, including system actions, backup and MQTT settings.

## Sidebar

The `panel_admin` option sets whether the sidebar entry is visible to admins only. After changing `panel_admin`, turn "Show in sidebar" off and on again so that the change takes effect.

## Documentation

The pages of Energy Node are described in the [Energy Node documentation](https://developer-simon.github.io/energy-node/). There is no separate page for the add-on yet.
