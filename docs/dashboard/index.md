---
title: "The dashboard, page by page"
redirect_from:
  - /dashboard.html
anchor_moves:
  start--the-overview-pages: overview.html
  the-layout-editor: overview.html#the-layout-editor
  devices: devices.html
  device-map: device-map.html
  history: history.html
  configuration: configuration.html
  energy: energy.html
  diagnostics: diagnostics.html
  automations: automations.html
  settings: settings.html
  general: settings-learning.html
  appearance: settings-appearance.html#appearance
  history-1: settings-history.html#history
  mqtt: settings-mqtt.html#mqtt
  tailscale: settings-wizards.html#tailscale
  tinytuya: settings-wizards.html#tinytuya
  versions: settings-versions.html#versions
  system: settings-system.html#system
  updating-from-the-dashboard: settings-versions.html#updating-from-the-dashboard
  colour-schemes: themes.html
---

# The dashboard, page by page

![The dashboard on a wide screen](../images/dashboard.png)

The Energy Node dashboard is a single statically linked Go binary. Templates,
CSS and JavaScript are compiled into it with `go:embed`. There is no build
step, no CDN and no server side database. The dashboard renders HTML on the
server, pushes value updates over SSE and keeps chart history in the browser.

The UI is in German and English. Each browser picks its language with the
`DE | EN` switch in the header (see the localization notes in the repository).
The screenshots and the labels quoted here are the English ones. Device and
entity names are not translated. They come from MQTT Discovery in whatever
language the devices announce them, which is German for the fixture devices in
the screenshots.

All screenshots come from the local smoke test with the `docs-screenshots`
preset: the real dashboard against a fixture broker, without a Raspberry Pi or
any device.

## The window frame

Every tab has the same frame.

The header shows the title, a status chip and the language switch. The chip says
Operational while everything runs. When something is wrong it turns yellow or
red and names the cause, for example a disconnected broker, undervoltage or a
bridge that stopped. A click opens all values: broker connection, cache,
remaining storage life, uptime, version, CPU temperature and load, RAM and
voltage. Notices such as an available update appear as slim rows below the
title.

The tab bar starts with the layout pages, which are your own overview pages
named in the layout editor. After the divider come the fixed tabs: Devices,
History, Configuration, Energy, Device Map, Diagnostics, Automations and
Settings. When they do not all fit in one row, the last ones move into a
**More** list. Under *Settings, Appearance* you can switch this to a dropdown
menu on narrow screens instead.

The frame also shows who you are logged in as. Over plain HTTP the dashboard
only offers *continue as guest* and refuses the admin login unless the request
arrives over HTTPS. A guest sees the overview, devices, history, statistics,
energy and the device map, and cannot change anything. An admin adjusts this
preset under [Settings, Users](settings-users.md#presets), or switches guest access off. Then the
dashboard offers no guest session, and over plain HTTP only the sign-in with
`http_login` remains. The protected actions need a registered user with the
matching role and HTTPS: the MQTT and bridge configuration (`mqtt_config`) and
restart, reboot and shutdown (`system_actions`). See
[operating/secrets](../operating/secrets.md).

Panels load lazily. The browser only fetches the HTML fragment, scripts and
stylesheets of the active tab, which keeps the first paint cheap on a
Raspberry Pi 1.

## Pages

- [Overview and layout editor](overview.md)
- [Devices](devices.md)
- [History](history.md)
- [Energy](energy.md)
- [Efficiency](efficiency.md)
- [Device map](device-map.md)
- [Automations](automations.md)
- [Monitoring](monitoring.md)
- [Diagnostics](diagnostics.md)
- [Configuration editor](configuration.md)
- [Settings](settings.md)
- [Colour schemes](themes.md)

## See also

- [Device services](../services/index.md): where the dashboard's data comes from
- [HTTP API](../developing/api.md): the `/api/v1` API behind every page
- [Data flows](../developing/data-flow.md): where each value comes from
- [Reverse proxy](../operating/reverse-proxy.md): running the dashboard under a sub-path
