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

New installations read the devices directly from Home Assistant. Existing installations stay on MQTT until you switch them over, see [Switching from MQTT to Home Assistant](#switching-from-mqtt-to-home-assistant). Mosquitto is only needed for the exchange connection with other Energy Node systems.

## History and statistics

Energy Node fills its history and energy statistics from Home Assistant. It reads the recorded states of your power sensors and the energy counters of the Home Assistant energy dashboard. You do not need the Energy Node companion for this.

Where Energy Node has measured a value itself, its own measurement counts first. Home Assistant only fills the hours that Energy Node has no measurement for. The statistics show how many hours came from each source.

The counters come from the energy dashboard in Home Assistant. Set up the energy dashboard there, and Energy Node uses the same solar, grid and battery counters.

The first fill runs in the background after the start. It can take a while and adds some load to Home Assistant until it is done.

## Notifications

Rules and scenarios that send a notification show up in the notifications of Home Assistant. Each rule or scenario has its own entry in the bell. When it fires again while the entry is still there, the title gets a counter such as `(2×)` and the text shows the newest message. After you dismiss the entry, counting starts again.

The same notification is also sent as the event `energy_node_notification`, so your own Home Assistant automations can react to it. You do not need the Energy Node companion for this, as long as Home Assistant is the device source.

If Home Assistant cannot be reached, the add-on keeps up to 20 notifications for one hour and sends them once the connection is back. A restart of the add-on drops them.

Whether notifications are sent, and the lowest severity that is sent, is set in the settings of the automations in the dashboard.

To pass a notification on to your phone, add a Home Assistant automation that uses the event:

```yaml
triggers:
  - trigger: event
    event_type: energy_node_notification
    event_data:
      severity: critical
actions:
  - action: notify.mobile_app_<device>
    data:
      title: "{{ trigger.event.data.title }}"
      message: "{{ trigger.event.data.message }}"
```

Replace `<device>` with the name of your phone in Home Assistant.

## Switching from MQTT to Home Assistant

Installations that still read the devices over MQTT get an offer to switch to Home Assistant. The offer is on the Home Assistant page in Settings. Installations that already read from Home Assistant do not see it. If the Mosquitto add-on is missing, the page says so, because no devices arrive without a broker.

The switch has four steps:

1. Check: Energy Node checks that Home Assistant can be reached and that its MQTT integration is active. It also looks for your current devices in Home Assistant. Nothing changes yet. The check stays valid for 15 minutes, after that run it again.
2. Devices: Choose the devices to take over. Devices you read over MQTT so far are marked as such. Devices from other integrations can be added.
3. Preview: Shows what is carried over, area by area: energy roles, device map and layout, measurement chains, rules, favourites, and history with learned values. Nothing is deleted. The preview also shows what starts over.
4. Switch: Energy Node creates a backup, rewrites all references from MQTT to the Home Assistant entities, sets Home Assistant as the device source and restarts. Automations pause for a few seconds. Afterwards the page checks that Home Assistant is connected and that devices arrive.

Roles, the device map and layout, chains, rules, favourites, energy statistics and learned values carry over. Two things start over: the minute values of the learning features, which are not part of the backup, and the browser history, which the browser keeps for 6 hours. The preview names both.

Rules with a reference that cannot be resolved are turned off, not deleted. A reference cannot be resolved when Home Assistant does not know the device or has it disabled, when you did not take the device over, or when its switch value cannot be translated. You can adjust these rules and turn them on again.

Before the switch, Energy Node creates a backup named "Before switching to HA" in the backup list. It contains everything except access data. Energy Node keeps only the latest one, so a later switch replaces it. Switching needs the rights to restore backups and to delete device discovery.

After the switch, "Back to MQTT" restores that backup, and the installation reads the devices over MQTT again. Anything you changed since the switch is lost, so choose it only if you are sure. If the switch fails, Energy Node keeps using MQTT and restores the old configuration on its own.

## Sign in

Admin rights in Energy Node follow the admin rights in Home Assistant. If that does not work, enter the users in `admin_users`. This is the way back in.

The add-on has no user management of its own. Home Assistant administrators therefore get all rights, including system actions, backup and MQTT settings.

## Sidebar

The `panel_admin` option sets whether the sidebar entry is visible to admins only. After changing `panel_admin`, turn "Show in sidebar" off and on again so that the change takes effect.

## Documentation

The pages of Energy Node are described in the [Energy Node documentation](https://developer-simon.github.io/energy-node/). There is no separate page for the add-on yet.
