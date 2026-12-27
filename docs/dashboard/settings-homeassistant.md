---
title: "Settings: Home Assistant"
---

# Settings: Home Assistant

The tab **Home Assistant** under *Settings* holds the connection to Home Assistant.
Each area is a card. The cards are shown in this order.

Without the right to manage users, or outside HTTPS, the cards are visible but
pairing and the other changes stay locked. A note at the bottom of the page says
so. The page has two forms. On a Pi, the node runs on its own and pairs with
Home Assistant. As an add-on, the dashboard runs inside Home Assistant, so there
is nothing to pair. The sections below mark which parts apply to which form.

## Connection

The first card shows the state of the connection. The tag at the top says
*Unpaired*, *Waiting for code* or *Paired*. On the add-on the tag says *Add-on*.

On the Pi, the card pairs the companion with the dashboard:

- **Create pairing code** shows a code with 12 characters. The code is valid for
  a limited time, and a countdown shows how long. Enter it in the Home Assistant
  integration, as described in
  [Setup and options](../ha/companion-setup.md#pair-with-the-dashboard).
- **Copy** copies the code while it is shown. **Discard** drops the code.
- Once paired, the card shows the date of the pairing and the last connection
  from Home Assistant.
- **Pair again** creates a new code. The new pairing replaces the old one.
- **Unpair** asks for confirmation first. It ends all sessions of Home Assistant
  accounts at once. Local accounts stay signed in. A new pairing needs a new code.
- **HTTPS actions without HTTPS** lets the panel in Home Assistant use the actions
  that need HTTPS, even when Home Assistant reaches the node over plain HTTP. The
  switch is off by default. A warning appears while it is on, because passwords
  then travel unencrypted from the browser to Home Assistant. The details are in
  [Users, Home Assistant users](settings-users.md#https-actions-without-https).
- **Companion port 8081** switches the companion port on or off. The port is
  always HTTPS. While it is off, the node does not listen on 8081 and the
  integration cannot connect. The card warns about this while the node is paired.
  Port 8081 cannot be the dashboard port. The check for the dashboard port is
  described under [System](settings-system.md#access-to-the-dashboard).

On the add-on, the card shows two facts instead of the pairing:

- **Device source** says where the devices come from, either *Devices that report
  over MQTT* or *Devices from Home Assistant*. With Home Assistant, the line counts
  the taken devices, and **Select devices** opens the dialog described under
  [Devices from Home Assistant](devices.md#devices-from-home-assistant).
- **Broker** shows the host, the port and the user of the broker. Home Assistant
  supplies these login details from the Mosquitto add-on on every start, so they
  cannot be changed here. The broker line appears only with the MQTT source.

With the MQTT source, the add-on only receives devices that report over MQTT.
Devices from other Home Assistant integrations need the source *Devices from Home
Assistant*.

### Uses the connection

The last part of the card lists what depends on the connection:

- **History** pauses while Home Assistant delivers the values and loads missing
  values from Home Assistant. On the add-on the node counts by itself.
- **Learning features** pause the minute values while Home Assistant delivers
  them. The link opens the page
  [Learning features](settings-learning.md).
- **Automations** forward notifications to Home Assistant. The link opens the
  automations. This row appears only when you may use automations, and only with
  the paired Companion or with Home Assistant as the device source. With the MQTT
  source on the add-on it is missing.

Without pairing, these options stay greyed out.

## Sign-in

The card decides who may sign in through Home Assistant and with which
permissions.

On the Pi, Home Assistant users open the dashboard in the panel of the companion
and are signed in as that user. Their permissions follow two presets:

- **HA administrators** for Home Assistant administrators.
- **HA users** for all other Home Assistant users.

Each preset shows how many permissions it has. **In Users** opens the page
[Users](settings-users.md#home-assistant-users), where the presets are changed.
The presets are shown only to people who may manage users. Before pairing, the card
says that Home Assistant users can sign in only after pairing.

On the add-on, anyone signed in to Home Assistant is signed in here as well. The
add-on has no passwords, no sign-out and no guest access. The card shows:

- **You** with your name and whether you are a Home Assistant administrator or a
  Home Assistant user.
- **Administrator** is granted to members of the Home Assistant group
  *Administrators*.
- **Fallback** is the option `admin_users` of the add-on. It applies only when
  Home Assistant does not send the group. It is changed under Settings, Add-ons,
  Energy Node, Configuration.

The presets **HA administrators** and **HA users** can be adjusted here with
**Adjust**. Each permission is a checkbox, and **Done** closes the list. The
section **Signed in so far** lists every Home Assistant account that has signed in.
Each one has its own permissions under **Permissions**. The add-on has no Users
page, so these settings are kept here.

## Return path

The card sends energy values and system metrics from this node to Home Assistant.
The tag shows *MQTT* while the energy device is on, and *off* otherwise. Without a
return path in this version, the card says so.

On the Pi, the channel is MQTT discovery over the broker of this node. The add-on
has no channel line, because its values arrive over MQTT anyway.

- **Offer energy values as a device** makes the node announce itself in Home
  Assistant as the device Energy Node. It offers PV, grid, battery and house load
  sensors. The computed balance then reaches Home Assistant without an extra
  service. The switch is greyed out until the node has an energy device.
- **Chain sensors** appears while the energy device is on. It adds three sensors
  per measurement chain: the efficiency in percent, the loss in W and the loss
  energy in kWh. The loss energy is a total that starts at 0 when the switch is
  first turned on. Earlier values are not filled in, and standby is not included.
- **Additional sensors** are chips below the switch. They offer house load
  measured and house load calculated, once a house meter is assigned, and one
  sensor per wallbox, heat pump and custom category. A sensor appears in Home
  Assistant only once something is assigned to its role or category. Select a
  chip to bring a sensor back, and deselect it to have the dashboard remove it
  from Home Assistant again. All of them are on by default. A sensor is removed as
  well when its category is deleted or unassigned, also after a restart of the
  dashboard. Energy Node Companion uses the measured house load for the house
  meter history.
- **System metrics as diagnostic entities** shows one chip per metric, for
  example CPU temperature, storage, Wi-Fi signal, undervoltage or the IP address.
  Select a metric to publish it and deselect it to stop. This part appears only on
  the Pi and only for people who may configure the system metrics.

The bridge note at the bottom says that the values reach Home Assistant only when
the bridge forwards `outstation/#` to its broker. The bridge and the broker are
set up under [MQTT](settings-mqtt.md).

## Saving

Changes on this page are collected in the save bar at the bottom, as on the
[System](settings-system.md#saving) page. The bar counts the changes and says
whether a change takes effect now or needs a restart. After saving, it shows the
state of each service.
