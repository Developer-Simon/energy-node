---
title: "Devices"
anchor_moves:
  device-map: device-map.html
  energy-groups: energy.html#groups
  custom-categories: energy.html#custom-categories
  energy-balance-layer: device-map.html#roles-layer
  data-flow-layer: device-map.html#data-flow-layer
  data-flow-for-service-developers: ../developing/data-flow-devices.html#12-data-flow-on-the-device-map
---

# Devices

Everything the node has seen through MQTT Discovery, grouped by device. The
button in the top right switches between two views.

![Device list, compact mode](../images/dashboard-devices.png)

The compact view shows the name, the availability and a few headline values.

![Device list, detailed mode](../images/dashboard-devices-detailed.png)

The detailed view shows every entity with its controls: sliders for `number`
entities, toggles for `switch` and live values for `sensor`.

Availability comes from each device's `availability_topic`. `Details` on a
device opens the [device dialog](device-modal.md). Besides measurements and
controls it shows the raw discovery payload, the topics involved and whether the
discovery message was retained. That is usually the quickest way to find out
why Home Assistant does not see a device.

The default view is a setting, so a tablet on the wall can open straight into
the compact view.

The dialog of a device that measures power lists its
[sub-devices](device-map.md#sub-devices). There you can create, edit and delete
a sub-device, which gives the measurement a name such as "Washing machine".

How the devices are wired and what they contribute to the energy balance is on
the [device map](device-map.md).

## Devices from Home Assistant

On the add-on with the device source *Devices from Home Assistant*, the node reads
only the devices you choose in Home Assistant. A hint at the top of this page
appears before the first choice and again when Home Assistant has new devices.
Its button opens the dialog *Devices from Home Assistant*. Once you have made
your choice and nothing new has arrived, the hint is gone. You change the choice
later with *Select devices* in the add-on block of the
[Home Assistant](settings-homeassistant.md#connection) page, which opens the same dialog.

The hint has two states. Before the first choice it says that nothing is read
yet and offers *Select devices*. When Home Assistant has new devices, it counts
them and offers *Show*, which lists only these devices.

Each device in the dialog has a checkbox. A taken device is read by the node and
can be used in automations. An ignored device is not read, and automations cannot
reach it. A device that measures power, energy or current is marked *suggested*.
A device that Home Assistant has added since your last visit is marked *new*.

Tick the checkbox to take all entities of a device. Expand a row to take or ignore
single entities. A device with only some entities taken is marked as partly taken.
Entities that the node does not use cannot be taken. Devices that have only such
entities are not listed, and the dialog says how many there are.

Changes are collected and not saved yet. The bar at the bottom lists them, and
*Apply* saves them. *Discard* drops them. Closing the dialog with open changes
asks whether to discard them or to keep editing. The bar also names the rules that
a change switches off. Rules are switched off, not deleted.

After a save, a message shows *Undo* for a few seconds. Undo restores the choice
from before that save and switches on again the rules that the save had switched
off. Automations do not switch devices from Home Assistant yet. That comes with a
later update.

Without the permission *Ignore and remove devices from discovery*, the dialog is
view only. While Home Assistant restarts, the list shows the last known state, and
changes are possible again once the connection is back.
