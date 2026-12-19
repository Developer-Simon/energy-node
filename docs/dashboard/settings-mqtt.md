---
title: "Settings: MQTT"
---

# Settings: MQTT

![MQTT settings](../images/dashboard-settings-mqtt.png)

The tab **MQTT** under *Settings*. Which topics the dashboard reads and writes
is described in [Data flows](../developing/data-flow.md).

## Broker connection

The dashboard and all services use one MQTT broker. Its address, port, user and
password are stored in `config.json`, and this card shows them. The card also
shows a status table: whether the dashboard is connected, the broker, connected
since, the last error and the number of failed attempts. The password is never
shown.

Select **Change** to edit the address, port, user and password. An empty password
field keeps the saved password. **Test connection** checks the entries before
saving, and **Cancel** closes the form without changes. If the broker does not
answer, the dashboard asks whether to save anyway. Changing the broker needs the
MQTT configuration role, system rights and HTTPS. Other users see the connection
but cannot change it.

The broker and the bridge share one save bar at the bottom of the page. It lists
each change with its old and new value, and tap its text to show or hide the
list. **Save** stores all of them, and **Discard** puts back the saved values.
The bar only appears while something is unsaved. A new password is only shown as
changed, its text never appears in the list.

A saved change takes effect after a restart. The page names the services and
the dashboard that need one. A new password adds all of them, even when the
address stays the same, because the services read the password only when they
start. A fresh installation sets up the broker on this device again.

### Old separate connection

Dashboards from before the single broker could use their own connection to a
different broker. When the dashboard starts, such a connection is moved to
`mqtt-legacy.json`, but only if it is enabled and points to another broker.
Otherwise the old connection is removed. The same migration runs again after a
backup is restored.

While the old connection exists, the card shows a notice that the dashboard uses
a different broker than the services, with two choices:

- **Use for everything** makes the old connection the one broker for the
  dashboard and all services. It is not possible while the old connection uses
  TLS, because the services cannot connect over TLS yet.
- **Use the central broker** keeps the central broker and removes the old
  connection.

Both choices need system rights and take effect after a restart.

## MQTT

**Publish energy values as a Home Assistant device** makes the dashboard
announce itself over MQTT Discovery as the device "Energy Node" with PV, grid,
battery and house load sensors. The computed balance then reaches Home
Assistant without an extra service.

**Measurement chain sensors** appear under the energy device switch while it is
on. They add three sensors per measurement chain: the efficiency in percent, the
loss in W and the loss energy in kWh. The loss energy is a total that starts at 0
when the switch is first turned on, earlier values are not filled in, and standby
is not included. The sensors then show up in the additional sensors below, where
each one can be deselected.

**Additional sensors** under *Home Assistant & simulation* offers one sensor per
wallbox, heat pump and custom category. A sensor appears in Home Assistant only
once something is assigned to its role or category, so the list stays empty
until then. House load measured and House load calculated, offered once a house meter is assigned. Energy Node Companion uses the measured one for the house meter history. All of them are on by default. Deselect a sensor to have the
dashboard remove it from Home Assistant again, and select it to bring it back.

![Home Assistant and simulation card with the additional sensors](../images/dashboard-settings-mqtt-sensors.png)

A sensor is removed as well when its category is deleted or unassigned. This
also works after a restart of the dashboard, because the announced sensors are
remembered in `energydiscovery/announced.json`. In Home Assistant each category
sensor is named after the category's label and has the unique ID
`energy_node_custom_<id>`. Storage categories get a sensor too, but Energy Node
does not count them in its energy statistics.

Further down, the same tab configures the **Mosquitto bridge to the main site**
and can apply it and restart it.

**Published metrics** selects which system metrics this device publishes to MQTT
as diagnostic entities, for example Wi-Fi signal or undervoltage. Remove a metric
from the selection to stop publishing it and add it again to resume. Changes are
saved immediately. Guests see the selection but cannot change it. Changing it
needs a login with configuration rights over HTTPS.

![Published system metrics](../images/dashboard-settings-mqtt-metrics.png)

## Bridge to the main site

Users who can configure the bridge see the same steps at the top of the bridge section.

1. Run an MQTT broker on the main system, for example the Mosquitto add-on in
   Home Assistant.
2. Create a dedicated user for this bridge on the main system.
3. Put both systems into the same tailnet on the Tailscale page and use the main
   system's Tailscale IPv4 address as the bridge address.
4. Under bridge configuration, enter a name, the address and port of the main
   system, a unique client ID, and the user and password from step 2.
5. In the topic table, set for each topic whether it goes to the main system
   (out), comes from it (in) or runs both ways.
6. Save from the bar, check the preview, then select **Apply and restart
   Mosquitto** in the preview card. Applying writes the configuration to
   `/etc/mosquitto/conf.d/bridge.conf` and restarts Mosquitto, which briefly
   interrupts all MQTT connections of this device, including the dashboard's.
7. In the Mosquitto bridge status, check that the bridge connection shows as
   connected and that "Installed = saved" shows yes.

![Mosquitto bridge status](../images/dashboard-settings-mqtt-bridge.png)

### If applying fails

The root helper checks the generated file again before it installs anything. It
has to be small, owned by the dashboard user and made only of the known bridge
directives, so a file with anything else is rejected (`bridge_helper_failed`)
and nothing changes. If Mosquitto does not start with the new file, for example
because of a wrong address, the helper puts the previous configuration back and
restarts Mosquitto again (`bridge_restart_failed`). A typo in the bridge
address therefore does not leave the local broker down.

The bridge password is part of `/etc/mosquitto/conf.d/bridge.conf` in plain
text, because Mosquitto reads it from there. The file is readable only for root
and the dashboard user. The preview in the dialog masks the password, and it
never appears in revisions, logs or API responses.

Guests see the bridge status with a note that the bridge cannot be set up in their
session. The steps and the configuration form stay hidden for them.
