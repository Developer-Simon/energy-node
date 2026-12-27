---
title: "Automation notifications in Home Assistant"
component: ha-energy-node-companion
---

# Automation notifications in Home Assistant

A **Notify** action of a rule or scenario on your node shows up in Home
Assistant. Phone push is up to your own Home Assistant automations.

## Requirements

- The Companion is paired with the node, see [Setup & options](companion-setup.md).
- **Forward to Home Assistant** is on in the
  [automation settings](../dashboard/automations.md#settings) of the dashboard.
  It is on by default. **Minimum severity** starts at info.
- The action has **Send to Home Assistant** switched on, which is the default.

## What appears

- A persistent notification, one per rule or scenario. When it fires again while
  the notification is still there, the title gets a counter such as `(2×)` and
  the text is replaced. After you dismiss it, counting starts again. You can
  switch these notifications off with the option **Create persistent
  notifications**.
- The event `energy_node_notification` with `id`, `rule_id`, `rule_name`,
  `kind`, `severity`, `title`, `message`, `at` and `count`.
- The event entity **Automation notification** with the event types `info`,
  `warning` and `critical`.

If Home Assistant is offline, the node keeps up to 20 notifications for one hour
and delivers them when the Companion reconnects. A restart of the dashboard
drops them.

## Push to your phone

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

## Without the Companion

The add-on with Home Assistant as device source sends the same notifications
and the same event `energy_node_notification` directly, without the Companion.
It does not create the event entity or the option to switch off the persistent
notifications, so those exist only with the Companion.
