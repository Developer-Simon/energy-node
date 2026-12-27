---
title: "Deploying a node"
component: installer
anchor_moves:
  4-run: installer.html#5-run
  5-result: installer.html#6-result
  updating-a-node: installer-update.html
  diagnosing-a-node: installer-diagnose.html
---

# Deploying a node

The installer is a desktop program that puts Energy Node on a Raspberry Pi from
your own computer. You point it at the Pi and choose the services you want.
It then runs the same idempotent setup steps as a manual install: packages,
MQTT broker, firewall, Tailscale, the dashboard, HTTPS and one systemd unit per
device service. Nothing is built on the Pi.

The top bar of the window switches between three modes. **Set up** installs a
fresh Pi. **Update** brings an installed node to the version in the
installer's package. **Diagnose** checks an installed node and repairs one
failing part.

> The installer is in beta. It already sets up, updates and diagnoses real
> nodes, but 1.0 is not released yet. Until then, screens and steps can change
> between versions. [Manual installation](developing/manual-installation.md) documents what the
> installer automates and why.

The screenshots on this page come from the installer's demo host and not from
a real Pi. Window and screens are real, but the data behind them is canned, so
version numbers, service states and log lines are made up. The screenshot
notes in the repository explain how to run the demo yourself.

## Before you start

The Pi needs Raspberry Pi OS (or Debian) with SSH enabled and a user that may
use `sudo`. The installer's first action is to create a working directory
under `/var/lib`, which needs root. If `sudo` asks that user for a password,
the installer sets up passwordless `sudo` once, see
[sudo password](#sudo-password). The Pi also needs
internet access for the system packages and for Tailscale, and your computer
must reach it by name or IP address.

Which image fits which Pi is listed under
[Operating system](installer-operating-system.md). The **Media** tab can write
the card for you, see [Preparing a storage medium](#preparing-a-storage-medium).

Your computer can run Windows, macOS or Linux. On Windows the window uses the
Edge WebView2 runtime, which current Windows 10 and 11 installations include.
On Linux it needs GTK with WebKitGTK. If no window can be opened, the installer
falls back to a browser, see [The window](#the-window).

## Getting the installer

Every release on the repository's GitHub releases page includes the installer:

| Your computer | File |
|---|---|
| Windows | `energy-node-installer_windows_amd64.exe`, start it with a double click |
| macOS (Intel and Apple Silicon) | `energy-node-installer_macos_universal.zip`, unzip it and start `energy-node-installer` |
| Linux (x86-64) | `energy-node-installer_linux_amd64.tar.gz` |
| Linux (ARM64) | `energy-node-installer_linux_arm64.tar.gz` |

`SHA256SUMS.installer` lists their checksums. The builds are unsigned, so
Windows SmartScreen and macOS Gatekeeper warn before the first start. The
installer downloads the signed installation package for your Pi from the same
releases, so the program is all you need.

To run the installer from a checkout with a locally built package instead:

```sh
bash scripts/build/make_bundle.sh --arch armv6
mkdir -p installer/bundle
tar -xzf dist/energy-node-*-armv6.tar.gz -C installer/bundle
scripts/dev/run-installer.sh
```

`--arch` is the Pi's architecture: `armv6` for a Pi 1 or Pi Zero (the default
target), otherwise `arm64` or `amd64`. `run-installer.sh` builds the program
and starts it (`--no-build` skips the build). The
[Installer developer CLI](developing/installer-cli.md) page has the details,
such as a quicker package build for a first try.

## Preparing a storage medium

The **Media** tab writes an SD card for a Raspberry Pi so that you do not need a
second tool for the image. The tab works on Linux, Windows and macOS. It needs
the Raspberry Pi Imager 2.0 or newer. On macOS it needs version 2.0.12 or newer.

On Linux that is the Flatpak or a package. If it is missing, the tab links to
Discover and to the download page. On Windows the tab links to the download page
and shows the command
`winget install -e --id RaspberryPiFoundation.RaspberryPiImager`. Run the
command or install the Imager from the page, then use **check again**. The Imager
setup also installs a USB driver (`rpiboot-winusb`) and may ask you to confirm
it.

On macOS the tab links to the download page of the Imager and shows the command
`brew install --cask raspberry-pi-imager` for Homebrew. Run the command or
install the Imager from the page, then use **check again**. The installer does
not accept version 2.0.11.1 on macOS, because that version can hang when the
card is ejected.

macOS support has so far only been checked by automated tests, not on a real
Mac.

The same tab also builds a USB stick that installs Debian on other hardware, see
[Other hardware (Debian)](#other-hardware-debian).

### Raspberry Pi

![The Settings step of the Media tab for a Raspberry Pi](images/installer-media-pi.png)

1. **Device.** Pick the Pi model. The box below the list shows the image, the
   installation package and the download size. Models that have not been tested
   yet carry an experimental label.
2. **Settings.** Choose a device name, which the installer checks on the
   network, and a user. The Pi gets user `node`, login with a key only,
   passwordless `sudo`, and the time zone and keyboard layout of this computer,
   which you can change under **Region**. An emergency password for a screen
   and keyboard on the Pi is off by default. If you set one, you can also allow
   SSH login with it, which helps with debugging.

   With **Connect to Wi-Fi** switched on, pick a network from the list of
   networks in range or choose **Other network** and type its name. The network
   this computer is connected to is selected first. On Windows this needs
   location access for desktop apps. Without it no networks are suggested, you
   type the name yourself, and the password check still works. On macOS no
   networks are suggested and the installer does not check the password, so
   type the name and the password yourself. If this computer
   knows the
   password of that network, or of the same network on the other band, the
   installer tells you whether yours matches, and otherwise says that it cannot
   check it. The Wi-Fi password only goes onto the card and the installer does
   not store it. The Wi-Fi country follows the time zone. On macOS the time zone,
   the keyboard layout and the Wi-Fi country come from the Mac. A Raspberry Pi 3B or
   Zero W only reaches 2.4 GHz networks, so the installer warns about a network
   that only uses 5 GHz and offers the 2.4 GHz network of the same name when
   there is one.
3. **Drive.** Plug in the card. Removable drives appear in the list as soon as
   they are connected. Internal drives only show up with the **Also show internal
   drives** switch, and the drive this computer runs from never does. For a card
   you tick a box, for an internal drive you type the drive's name.
4. **Write.** The installer downloads the image, checks its checksum, writes the
   card with the Imager and ejects it. The Imager asks for administrator rights
   through the system's own dialog. On Windows the prompt names the Energy Node
   installer, because only a small helper started from it runs with those
   rights. On macOS the Imager asks for your administrator password. If you
   refuse, the job ends without writing. On macOS the Imager then opens the
   privacy settings, where you may need to allow access to removable volumes
   before you try again. Cancelling takes a few
   seconds until the Imager has ended, and the card is then incomplete, so write
   it again.
5. **Done.** Put the card into the Pi, connect it and switch it on. The installer
   waits for the Pi and then offers **Continue to setup**.

The installer creates the Pi's SSH host key itself and remembers it, so
[Setting up a node](#setting-up-a-node) connects without the fingerprint
question.

### Other hardware (Debian)

![The Settings step of the Media tab for a Debian USB stick](images/installer-media-debian.png)

For x86 64-bit computers, such as the AMD GX-424CC or Intel N100 thin clients,
and for 64-bit ARM computers with UEFI, the installer builds a USB stick that
installs Debian 13 on the device by itself. Pick the **Generic** entries in the
device list. The installer downloads the Debian 13 netinst image for the
architecture, checks the signature of its checksum file and then builds the
stick from the image on this computer. Like the Pi card, the stick can be built
on Linux, Windows and macOS. 32-bit x86 (i386) is not supported.

1. **Settings.** Choose a device name and a user, as for the Pi. The emergency
   password for a screen and keyboard is on by default here, and you can
   switch it off. Debian installs over the network cable, so the installer
   does not offer Wi-Fi for it.
2. **Drive.** Plug in the USB stick. Removable drives appear in the list as soon
   as they are connected.
3. **Write.** The installer builds the stick and writes it. The stick holds the
   installer, and the rest of the stick stays unused.
4. **Install on the device.** Before you start, unplug all drives on the target
   device except its internal disk, for example USB disks, memory cards or a
   second disk. The installation only touches the internal disk. Plug in the
   stick and connect the network cable, then boot from the stick. The boot menu
   usually opens with F12 or F11. After 10 seconds in the boot menu the
   installation starts by itself and takes about 15 minutes.

   By default the device asks once before it erases its internal disk. It shows
   the disk with its model and size and asks whether it may be erased. You can
   switch this question off in the installer. Without it, the installation runs
   without any input and erases the internal disk as soon as the device starts
   from the stick.

   When the installation is done, the device switches itself off. Unplug the
   stick before you switch it on again. If the stick stays plugged in, the
   installation starts again, and without the question it erases the disk once
   more.
5. **Done.** The installer waits for the device at `<device name>.local` and
   shows a clock while it waits. When the device answers over SSH with the host
   key the installer created, **Continue to setup** becomes active. If the
   device does not answer after 30 minutes, the page lists the usual causes:
   no network connection, mDNS blocked on the network, the wrong boot drive, or
   no DHCP on the cable. You can also enter the device's IP address there. The
   installer checks the device at that address against the same host key.

The installer chooses the target disk by its size:

| Internal disk | What the installation does |
| --- | --- |
| Under 3 GB | Too small, the installation stops. |
| 3 to under 8 GB | EFI partition of 256 MB, or a BIOS boot partition, zram instead of a swap file, journal limited to 50 MB. |
| 8 to 34 GB | EFI partition of 512 MB, or a BIOS boot partition, swap file of 1 GB, journal limited to 200 MB. |
| Over 34 GB | EFI partition of 512 MB, or a BIOS boot partition, swap file as large as the RAM, at most 4 GB, no journal limit. |

If the computer has several internal disks, the installation stops instead of
guessing which one to use. USB disks, memory cards and the boot drive of the
stick are never touched.

The stick contains the device's SSH host key and a hash of the emergency
password. Treat it as sensitive. Once the installation is done, erase the stick
or write a new image to it before you use it for anything else.

## Setting up a node

### 1. Connect

![The connection screen](images/installer-connect.png)

Enter the Pi's address and the SSH user, then either the password or a key
file. With a password, leave **Create and install a key** on. The installer
then generates a key pair and installs the public half on the Pi, so later
runs for updates or diagnostics connect without asking for the password.

**Remember access details** keeps the address, the user and the password or key
file in your computer's keychain: Windows Credential Manager, macOS Keychain or
the Secret Service on Linux. On the next start the form is filled in and the
password field shows **Saved password**, so you only press **Connect**. The
saved password is only used for the same address and user. To delete the entry,
switch the option off and connect once. Without a keychain, for example on a
Linux desktop without a Secret Service, the switch is hidden.

The card on the right shows which installation package is used and for which
architecture. It has to match the Pi, and the next step checks that.

The first time you connect to a Pi, the installer shows its host key
fingerprint.

![The fingerprint dialog](images/installer-fingerprint.png)

Compare it once on the Pi itself, then confirm. The installer remembers the
key in `~/.energy-node/known_hosts` and warns if it ever changes.

When the package still has to be fetched or checked, a short **Prepare
package** screen follows. It downloads the newest signed package from GitHub,
transfers it to the Pi and verifies it there.

#### Python version of the Pi

If the Pi runs a different Python version than the package was built for,
preparing stops with **Process paused, confirmation required**. **Load
dependencies online** continues: the Pi then loads its Python dependencies from
the internet (piwheels or PyPI). This needs internet access on the Pi, and the
package signature does not cover those files. The pre-check then notes that
the dependencies come from the internet.

### 2. Pre-check

![The pre-check](images/installer-precheck.png)

Before it changes anything, the installer checks the Pi: operating system,
architecture and Python version against the package, free disk space, `sudo`
without a password, internet access and the time zone. A finding either blocks
the installation or is a note you can ignore. A package built for a different
architecture or Python version than the Pi's blocks. A Pi still on UTC only
gets a note. The card on the right lists what will be transferred. Nothing on
the Pi has changed yet.

#### sudo password

![The sudo password dialog](images/installer-sudo.png)

If you connected with a key file and `sudo` on the Pi asks for a password, the
pre-check opens the dialog **sudo password needed**. Enter the password of the
SSH user and choose **Allow sudo**. The installer uses it once to add
`/etc/sudoers.d/90-energy-node-installer`, which lets this user run `sudo`
without a password. The password is not stored and appears in no log. A wrong
password is rejected, and you can try again.

### 3. Configuration

![The configuration screen](images/installer-configure.png)

This screen asks for two passwords, the services you want, and an optional
hotspot password.

The credentials are a password for the MQTT broker and one for the dashboard's
admin login. They are only written to the Pi (`/etc/energy-node/mqtt.pw` and
`/etc/energy-node-dashboard/auth.pw`, mode `0640`). The installer does not
store them on your computer and keeps them out of its log.

The field **Hotspot password (optional)** is only on this screen. Leave it empty
and the node creates the password of its emergency hotspot, as described in
[Settings: Network](dashboard/settings-network.md#emergency-hotspot). Otherwise
enter 8 to 63 printable ASCII characters or 64 hex digits. A password you enter
replaces the one the node already has, and the [result screen](#6-result) shows
it afterwards.

The core always runs: broker, firewall, MQTT bridge and dashboard. On top of
that you choose Automation, the individual device services (APsystems,
Battery SoC, Shelly, Trucki, Tuya), Tailscale and HTTPS via Caddy. A service
you deselect is hidden in the dashboard as well. The Pi remembers the
selection in `config.json` (`installed_services`, see
[Configuration file](operating/configuration.md)), and an update applies the
same selection again.

Below the services the same grid lists Home Assistant integrations, ready-made
ports of integrations such as Nord Pool that run on the node without Home
Assistant itself. The grid shows the selected ones first. **Show all** opens a
list with search for the rest. An integration the node cannot run is locked and
says why, for example because the node needs a newer Python. They need a 64-bit
node with Python 3.13 or newer, and the installer needs internet access to
fetch the signed list. Without it the grid simply shows no integrations. You
set them up in the dashboard after the installation. They are derived from Home
Assistant and licensed under Apache 2.0.

**Update system packages** is on by default. It installs pending Debian
updates once per installer version and tells you when the node needs a reboot.
In the update preview, **Check for updates** counts the pending updates, and
the diagnose lists them. Both use the package lists from the node's last
refresh (apt-daily runs daily) and say when that was. **Fetch again now** in
the diagnose refreshes the lists first.

Under **Target system** you set the service user and its base directory on the
Pi.

**Continue** opens the Dashboard step.

### 4. Dashboard

![The Dashboard step](images/installer-dashboard-step.png)

This step presets the dashboard for its first start. Every setting is
optional. **Configure later** skips the whole step, and the dashboard's
first-time setup asks for the same things after the first sign-in.

- **Users and access:** the admin user name, more users with the template
  Admin, Operate or View only and a password of at least 10 characters, and
  the switch **Allow guest access**. The installer creates these accounts
  right away, and the passwords stay on the Pi.
- **Appearance:** colour scheme, title and subtitle of the header, and the
  tab width. It applies to everyone until someone changes it in the dashboard.
- **System:** the system status in the header and its items, the published
  system metrics for Home Assistant, and **Check for updates automatically**.

The dashboard takes the presets over at its first start. Its
[first-time setup](dashboard/onboarding.md) then shows these steps as *Set in
the installer*.

**Start installation** starts changing the Pi. There is no way back after
this point.

### 5. Run

![A running installation](images/installer-run.png)

The left column follows the steps and the right one shows the live log. When a
step needs you, for example because Tailscale wants a login in a browser, it
shows the address and an **Open in browser** button and waits.

If a step fails or you cancel, the steps that finished are kept. Starting again
continues where the run stopped, because every step checks whether its work is
already done.

### 6. Result

![The result screen](images/installer-result.png)

The result page lists the dashboard's addresses: HTTPS through Caddy, which
the admin login requires, and plain HTTP on port 8080. It also lists what the
installer cannot do for you, such as turning off Tailscale key expiry and
trusting Caddy's local certificate. A block
shows the name and password of its emergency hotspot. Write them down. When the
node finds no network, it opens this hotspot after 5 minutes, see
[Settings: Network](dashboard/settings-network.md#emergency-hotspot). **Save log**
writes the full log to a file.

## Expert mode

Expert mode builds a Home Assistant integration that is not in the curated
list and runs it on the node. The integration is not signed. We check its code
only with automated static checks and a live test on a node, so a passing test
does not make an integration safe or supported. Use it only if you accept that
risk.

**Requirements.** The computer that runs the installer needs Python 3.12 or
newer. For the pre-test on your computer, use Python 3.13. With Python 3.12 the
pre-test is skipped, and the node checks the integration before it turns it on.

**Steps.**

1. Open **Expert mode** on the configuration screen and search for the domain of
   the integration, for example `nina`. Domains are lowercase letters, digits
   and underscores. A domain from the curated list is listed above and does not
   need expert mode.
2. Start the **Trial build**. It can take several minutes. The installer shows
   the result when it is done.
3. Fill in the fields under **Device settings**. After a successful trial build
   there is one field for each key that the integration reads from its
   configuration. Where the integration ships a default value, it is already
   filled in. Hidden fields hold passwords or tokens. The list can be
   incomplete if the integration works out some keys only while it runs.

   If you are not sure what a field needs, select **Copy prompt for a coding
   agent** and paste it into the agent you use. The prompt contains the keys and
   an empty template, never the values you typed.

   **Edit as JSON** shows the same data as a list in the format of a Home
   Assistant config entry, where each entry has an `id`, a `name`, `data` and
   `options`. Use it for a second device or for values the fields cannot
   express:

   ```json
   [
     {
       "id": "1",
       "name": "Balcony inverter",
       "data": {"host": "192.168.1.20"},
       "options": {}
     }
   ]
   ```

4. Check the **Polling** card. It says which requests of the integration
   follow the polling rate of the node and which one follows the diagnostic
   factor. A suggestion is filled in. For an option of the device settings you
   also choose its unit. Without a mapping the integration sets its own
   interval, and values without a mapping can count as stale too early. The
   values apply to the first setup, later you change the rate in the dashboard
   under **Performance**. The card is only shown if the builder reports the
   polling of the integration.

5. Select **Use integration**, confirm that you know the code is not checked,
   and continue to the run as usual. The integration is installed with the
   other steps, see [Run](#5-run).

**Earlier builds.** Successful builds stay in the list after you restart the
installer. A build made with an older builder or an older compatibility layer is
marked **outdated, rebuild recommended**. You can still use it.

**If the test on the node fails.** The installer does not stop. The
integration package stays installed and its service stays off. The log shows
the reason and a link to the error report. The other steps of the run continue.

**Error report.** **Create error report** opens GitHub with a prefilled draft.
Nothing is sent until you confirm it on GitHub. The device file is never part
of the report, so your device data stays on your computer.

**Limits.**

- Only 64-bit nodes are supported, arm64 and amd64.
- Integrations that find devices through Bluetooth, Zeroconf, USB, DHCP, SSDP,
  HomeKit or MQTT discovery do not work on the node.
- An integration may only depend on the components `http`, `network` and
  `zone`.

### HACS integrations (experimental)

Expert mode can also build custom integrations from
[HACS](https://hacs.xyz), the community store of Home Assistant, or from any
GitHub repository with a `custom_components` folder. Nobody has reviewed this
code, and it does not come from this project. Many custom integrations use parts
of Home Assistant that the node does not provide yet, so expect some of them to
fail the trial build.

**Find an integration.** Open **Expert mode** and go to **HACS
(experimental)**. Search the HACS directory and select a result, or enter the
GitHub address of a repository. The installer uses the latest release. Without a
release it uses the current state of the default branch and says so.

**Confirm and use it.** After a successful trial build the installer shows the
repository, the version or commit, the license and any warnings. Fill in the
device settings, tick the confirmation and select **Use integration**. The
confirmation counts for exactly this commit. Nothing from the repository is run
on your computer during the build.

**What the node allows.** A HACS integration runs on its own, as a temporary
user without rights, from its own folder:

- It cannot read the device files of other services, the dashboard passwords or
  the home folders, and it cannot change the system.
- It **does** get the password of the MQTT broker, so it can read and publish
  every topic, including commands to switches.
- It **does** have network access, both to the internet and to your local
  network.

The same limits apply to the live test on the node.

**Updates.** The installer shows when the directory lists a newer version. An
update needs a new trial build and a new confirmation. Nothing updates on its
own.

**Licenses.** The code is built on your computer for your node only and is not
shared with anyone. Check the license of the repository, some have none.

**GitHub rate limit.** GitHub limits anonymous requests per hour. If a build
reports the limit, wait until the time it names, or set the environment variable
`GITHUB_TOKEN` to a personal access token before you start the installer. The
installer does not store it.

**Error reports** for HACS integrations go to this project, not to the author of
the integration.

## Updating and diagnosing

Once a node runs, the installer also updates it and checks it. Both have a
page of their own: [Updating a node](installer-update.md) and
[Diagnosing a node](installer-diagnose.md).

## The window

The installer runs a small web server on `127.0.0.1` and opens its page with a
one-time token in the address, so no other program on your computer can talk
to it. It shows the page in the first of these that works:

1. An embedded system window (WebView), the normal case.
2. A Chrome, Chromium or Edge app window without tabs or address bar.
3. A normal tab in your default browser.
4. No window at all. The address is printed in the terminal and you open it
   yourself.

`--no-window` goes straight to the fourth option, for example when you run the
installer over SSH on a headless machine. Closing the embedded window ends the
program. In the other modes, press `Ctrl+C`.

| Flag | Purpose |
| --- | --- |
| `--bundle <dir>` | Use the installation package in this directory instead of `bundle/` next to the program |
| `--lang <code>` | Interface language, `de` or `en`. Default: your operating system's locale |
| `--port <n>` | Port on `127.0.0.1`. Default: any free port |
| `--no-window` | Do not open a window, only print the address |

You can also switch the interface language in the top bar.

## For developers

The installer also has a command line mode that builds a bundle from your
checkout and deploys it to a Pi over SSH. See
[Installer developer CLI](developing/installer-cli.md).

To set up a node without the installer, follow the
[Manual installation](developing/manual-installation.md). It documents what
the installer does step by step.
