---
title: "Settings: System"
---

# Settings: System

![System settings](../images/dashboard-settings-system.png)

The tab **System** under *Settings* holds what belongs to the node as a whole.
Each area is a card. The cards are shown in this order.

Without the permission *Services and bridge* (`system_actions`) or outside
HTTPS, every card is visible but nothing can be changed. A note under the title
says so. Who you are signed in as and **Sign out** are under
[Settings, Users, Me](settings-users.md#me).

## Restart needed

When a saved change needs a restart that has not happened yet, a banner
**Restart needed** appears at the top of the page and names the affected
services and the dashboard. **Restart now** starts the restarts. It restarts the
services first and the dashboard last, so the dashboard can still record which
services have restarted.

## Restart and power off

- **Dashboard** restarts the dashboard. It is unreachable for a few seconds.
- **All services** restarts every enabled service. The dashboard keeps running.
- **Device** restarts the device. Services stop until it has booted.
- **Power off** shuts the device down. Turning it on again works only at the
  device.

Each action asks for confirmation first.

## Access to the dashboard

- **Reachable from** sets the bind address. *Whole network* lets every device in
  the network open the sign-in page. *This device only* accepts connections
  from the node itself, usually through a proxy. An own address shows up as a
  third choice when the configuration sets one.
- **Port** is the HTTP port of the dashboard, 8080 by default. A different port
  gets a hint, because the installer's firewall rule opens only 8080.
- **Home Assistant Companion** switches the companion port 8081 on or off. The
  port is always HTTPS. While it is off, the node does not listen on 8081, so the
  Home Assistant integration cannot connect. Port 8081 cannot be the dashboard
  port.
- **HTTPS** turns on HTTPS with your own certificate file and key file. Both
  paths are needed. Without HTTPS, sign-in works only through an HTTPS proxy.

## Log

Choose how much the node writes to its logs: *Error*, *Warning*, *Info*
(recommended) or *Debug*. The setting applies to the dashboard and to all
services. *Debug* writes a lot and is meant for finding faults.

## Name in Home Assistant

The name under which this node appears as a device in Home Assistant.

## Time zone

The system time zone, with the current local time. The zone is stored in the
system, not in `config.json`. Changing it asks for a restart of the dashboard and
all services, because they read the zone when they start.

## Services

Each service has its own row that opens to show its settings. Settings that
exist only on this page, such as the wake-up message of Shelly or the wait time
of a device, come first. The poll interval is at the bottom of each row, with a
link to [Performance](settings-performance.md), where the rates are also set.

Services that are switched off in `installed_services` do not appear in this
list.

## Technical details

Five rows with a short summary on the right, one of them open at a time:

- **Installation** shows which services the installer set up, which Home
  Assistant ports are in use, the MQTT broker and the first admin.
- **Earlier versions** lists the earlier saves of `config.json`. **Bring back**
  copies an earlier version into the form as an unsaved change. Nothing is
  written until you save.
- **Storage places** shows the folders and the password files.
- **Programs** shows the paths of the helper programs, the waiting times and the
  MQTT identity and file of the Mosquitto bridge.
- **config.json** shows the whole file read-only. Passwords are never in it, only
  the paths of the files that hold them.

Clicking a path copies it. The row then shows **Copied**.

## Saving

A bar appears with the first change. It counts the changes, and you can open it
to compare the old and the new value. Before you save, the bar says whether a
change **takes effect now** or needs a restart, and which services need it.
Saving is blocked while a value is invalid, and the bar shows the error.

After saving, each changed service shows its state:

- **Being applied** while the service has not yet reported back.
- **Applied** once the service reports that it runs the new value.
- **Rejected, keeps the old value** when the service refuses the value.
- **No response** when the service does not report back within 10 seconds.

A value that a service rejects is not applied, and the service keeps running
with the old one.

The settings are saved to `/etc/energy-node/config.json`. Keys that the page does
not show are kept as they are.
