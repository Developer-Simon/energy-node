#!/usr/bin/env bash
# Test for dashboard/system/bin/energy-node-network-watch: the WLAN fallback (standby and
# parallel) and the emergency hotspot. nmcli, ip, iw and systemctl are stubs on
# PATH, the sysfs is faked and the clock is set with NOW.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
watch_src="$here/../../dashboard/system/bin/energy-node-network-watch"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

[ -x "$watch_src" ] || fail "watcher is not executable"

export CALL_LOG="$tmp/calls.log"
export FX="$tmp/fx"
export SWITCH_ACTIVE="$tmp/switch-active"
export SYSFS="$tmp/sys"
export NETWORK_JSON="$tmp/network.json"
export STATE_DIR="$tmp/state"
export SCAN_WAIT_S=0
export NM_CONF_DIR="$tmp/conf.d"
mkdir -p "$tmp/bin"
export PATH="$tmp/bin:$PATH"

# Stub systemctl. The switch unit counts as active while SWITCH_ACTIVE exists.
cat > "$tmp/bin/systemctl" <<'SH'
#!/bin/sh
case "$*" in
  "is-active --quiet energy-node-wifi-switch.service")
    if [ -e "$SWITCH_ACTIVE" ]; then exit 0; fi
    exit 3
    ;;
  *) echo "unexpected systemctl call: $*" >&2; exit 2 ;;
esac
SH

# Stub nmcli. Reads come from FX/devices and FX/active. Changing calls are
# logged to CALL_LOG. A hotspot or WLAN connect fails when FX/hotspot-fail or
# FX/wifi-fail exists.
cat > "$tmp/bin/nmcli" <<'SH'
#!/bin/sh
case "$*" in
  "-t -f DEVICE,STATE device") cat "$FX/devices" ;;
  "-t -f NAME connection show --active") cat "$FX/active" ;;
  "device wifi rescan")
    echo "nmcli $*" >> "$CALL_LOG"
    exit 0
    ;;
  "-t -f IN-USE,SSID,SIGNAL,FREQ,CHAN,SECURITY device wifi list --rescan no")
    if [ -e "$FX/scan" ]; then cat "$FX/scan"; fi
    exit 0
    ;;
  "connection up id energy-node-hotspot")
    echo "nmcli $*" >> "$CALL_LOG"
    if [ -e "$FX/hotspot-fail" ]; then exit 4; fi
    grep -qx energy-node-hotspot "$FX/active" 2>/dev/null || echo energy-node-hotspot >> "$FX/active"
    exit 0
    ;;
  "connection down id energy-node-hotspot")
    echo "nmcli $*" >> "$CALL_LOG"
    grep -vx energy-node-hotspot "$FX/active" > "$FX/active.new" || true
    mv "$FX/active.new" "$FX/active"
    exit 0
    ;;
  "device set wlan0 autoconnect yes"|"device set wlan0 autoconnect no")
    echo "nmcli $*" >> "$CALL_LOG"
    exit 0
    ;;
  "device disconnect wlan0")
    echo "nmcli $*" >> "$CALL_LOG"
    echo "wlan0:disconnected" > "$FX/devices"
    exit 0
    ;;
  "device connect wlan0"|"--wait 60 device connect wlan0")
    echo "nmcli $*" >> "$CALL_LOG"
    exit 4
    ;;
  "-t -f UUID,TYPE connection show") cat "$FX/profiles" ;;
  "-g 802-11-wireless.mode connection show uuid u-home") echo infrastructure ;;
  "-g 802-11-wireless.mode connection show uuid u-ap") echo ap ;;
  "connection up uuid u-home"|"--wait 60 connection up uuid u-home")
    echo "nmcli $*" >> "$CALL_LOG"
    if [ -e "$FX/wifi-fail" ]; then exit 4; fi
    echo "wlan0:connected" > "$FX/devices"
    exit 0
    ;;
  "connection up uuid u-ap"|"--wait 60 connection up uuid u-ap")
    echo "nmcli $*" >> "$CALL_LOG"
    exit 0
    ;;
  "general reload conf")
    echo "nmcli $*" >> "$CALL_LOG"
    exit 0
    ;;
  *) echo "unexpected nmcli call: $*" >&2; exit 2 ;;
esac
SH

# Stub ip: eth0 has an IPv4 address when FX/eth0-addr exists.
cat > "$tmp/bin/ip" <<'SH'
#!/bin/sh
case "$*" in
  "-4 -o addr show dev eth0")
    if [ -e "$FX/eth0-addr" ]; then
      echo "2: eth0    inet 192.168.1.20/24 brd 192.168.1.255 scope global dynamic eth0"
    fi
    exit 0
    ;;
  *) echo "unexpected ip call: $*" >&2; exit 2 ;;
esac
SH

# Stub iw: the station dump is FX/clients, it fails when FX/iw-fail exists.
cat > "$tmp/bin/iw" <<'SH'
#!/bin/sh
case "$*" in
  "dev wlan0 station dump")
    if [ -e "$FX/iw-fail" ]; then exit 1; fi
    cat "$FX/clients"
    ;;
  *) echo "unexpected iw call: $*" >&2; exit 2 ;;
esac
SH
chmod +x "$tmp/bin"/*

# reset clears everything: LAN up, WLAN disconnected, no hotspot, standby.
reset() {
  rm -rf "$FX" "$STATE_DIR" "$SYSFS" "$SWITCH_ACTIVE" "$NETWORK_JSON" "$NM_CONF_DIR"
  mkdir -p "$FX" "$STATE_DIR" "$NM_CONF_DIR" "$SYSFS/class/net/eth0" "$SYSFS/class/net/wlan0/wireless"
  : > "$CALL_LOG"
  echo 1 > "$SYSFS/class/net/eth0/carrier"
  echo b8:27:eb:00:00:01 > "$SYSFS/class/net/eth0/address"
  echo b8:27:eb:00:00:02 > "$SYSFS/class/net/wlan0/address"
  touch "$FX/eth0-addr"
  echo "wlan0:disconnected" > "$FX/devices"
  : > "$FX/active"
  : > "$FX/clients"
  printf 'u-home:802-11-wireless\nu-ap:802-11-wireless\nu-eth:802-3-ethernet\n' > "$FX/profiles"
  printf '{"fallback":"standby","hotspot":true}\n' > "$NETWORK_JSON"
}

set_settings() {
  printf '%s\n' "$1" > "$NETWORK_JSON"
}

lan_up() {
  echo 1 > "$SYSFS/class/net/eth0/carrier"
  touch "$FX/eth0-addr"
}

lan_down() {
  echo 0 > "$SYSFS/class/net/eth0/carrier"
  rm -f "$FX/eth0-addr"
}

carrier_up_no_ip() { echo 1 > "$SYSFS/class/net/eth0/carrier"; rm -f "$FX/eth0-addr"; }
mac_conf() { echo "$NM_CONF_DIR/90-energy-node-wifi-mac.conf"; }

# tick NOW runs the watcher once at that time, its calls go to CALL_LOG.
tick() {
  : > "$CALL_LOG"
  rc=0
  NOW="$1" "$watch_src" </dev/null >"$tmp/out" 2>"$tmp/err" || rc=$?
  [ "$rc" -eq 0 ] || fail "tick $1: exit $rc" "$(cat "$tmp/err")"
  # Plain device connect is never used, and AP profiles are never brought up.
  if grep -qxF "nmcli device connect wlan0" "$CALL_LOG" ||
    grep -qxF "nmcli --wait 60 device connect wlan0" "$CALL_LOG"; then
    fail "tick $1: device connect called" "$(cat "$CALL_LOG")"
  fi
  if grep -q "connection up uuid u-ap" "$CALL_LOG"; then
    fail "tick $1: AP profile brought up" "$(cat "$CALL_LOG")"
  fi
}

has_call() {
  grep -qxF "nmcli $1" "$CALL_LOG"
}

no_calls() {
  [ ! -s "$CALL_LOG" ]
}

hotspot_active() {
  grep -qx energy-node-hotspot "$FX/active"
}

# line_of CALL prints the line number of the first call, empty if none.
line_of() {
  grep -nxF "nmcli $1" "$CALL_LOG" | head -1 | cut -d: -f1
}

# Case 1: standby, LAN there -> WLAN is switched off and disconnected.
reset
echo "wlan0:connected" > "$FX/devices"
tick 1000
has_call "device set wlan0 autoconnect no" || fail "standby LAN: autoconnect no missing" "$(cat "$CALL_LOG")"
has_call "device disconnect wlan0" || fail "standby LAN: disconnect missing" "$(cat "$CALL_LOG")"
has_call "device set wlan0 autoconnect yes" && fail "standby LAN: autoconnect yes called" "$(cat "$CALL_LOG")"
hotspot_active && fail "standby LAN: hotspot up"

# Case 2: standby, LAN gone for 20 s -> nothing yet.
reset
lan_down
tick 1000
tick 1020
no_calls || fail "standby LAN gone 20 s: calls made" "$(cat "$CALL_LOG")"

# Case 3: standby, LAN gone for 31 s -> WLAN on. LAN back -> WLAN off again.
tick 1031
has_call "device set wlan0 autoconnect yes" || fail "standby LAN gone 31 s: autoconnect yes missing" "$(cat "$CALL_LOG")"
has_call "connection up uuid u-home" || fail "standby LAN gone 31 s: connect missing" "$(cat "$CALL_LOG")"
# The stub left WLAN connected. The next tick must not connect again: nmcli
# re-activates a connected device, which drops the link every 15 s.
tick 1046
has_call "connection up uuid u-home" && fail "standby WLAN connected: connect called again" "$(cat "$CALL_LOG")"
lan_up
tick 1061
has_call "device set wlan0 autoconnect no" || fail "LAN back: autoconnect no missing" "$(cat "$CALL_LOG")"
has_call "device disconnect wlan0" || fail "LAN back: disconnect missing" "$(cat "$CALL_LOG")"

# Case 4: parallel -> only autoconnect yes, whatever the LAN does.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_up
tick 1000
has_call "device set wlan0 autoconnect yes" || fail "parallel: autoconnect yes missing" "$(cat "$CALL_LOG")"
has_call "device disconnect wlan0" && fail "parallel: disconnect called" "$(cat "$CALL_LOG")"
has_call "device set wlan0 autoconnect no" && fail "parallel: autoconnect no called" "$(cat "$CALL_LOG")"

# Case 5: no network.json -> standby: with the cable up WLAN goes off.
reset
rm -f "$NETWORK_JSON"
lan_up
tick 1000
has_call "device set wlan0 autoconnect no" || fail "missing settings: standby default missing" "$(cat "$CALL_LOG")"
has_call "device disconnect wlan0" || fail "missing settings: standby default missing (disconnect)" "$(cat "$CALL_LOG")"
has_call "device set wlan0 autoconnect yes" && fail "missing settings: parallel default used" "$(cat "$CALL_LOG")"

# Case 5b: broken network.json -> standby as well.
reset
printf 'kaputt' > "$NETWORK_JSON"
lan_up
tick 1000
has_call "device set wlan0 autoconnect no" || fail "broken settings: standby default missing" "$(cat "$CALL_LOG")"
has_call "device disconnect wlan0" || fail "broken settings: standby default missing (disconnect)" "$(cat "$CALL_LOG")"
has_call "device set wlan0 autoconnect yes" && fail "broken settings: parallel default used" "$(cat "$CALL_LOG")"

# Case 6: 5 min without LAN and WLAN -> hotspot up. Before that, nothing.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
tick 1000
has_call "connection up id energy-node-hotspot" && fail "offline 0 s: hotspot up too early"
tick 1299
has_call "connection up id energy-node-hotspot" && fail "offline 299 s: hotspot up too early"
tick 1300
has_call "connection up id energy-node-hotspot" || fail "offline 300 s: hotspot not up" "$(cat "$CALL_LOG")"
hotspot_active || fail "offline 300 s: hotspot not in active list"

# Case 7: the cable is back while the hotspot is up -> hotspot down.
lan_up
tick 1315
has_call "connection down id energy-node-hotspot" || fail "cable back: hotspot not down" "$(cat "$CALL_LOG")"
hotspot_active && fail "cable back: hotspot still active"

# Case 8: the hotspot is up, no client for 5 min, WLAN connect fails -> down,
# connect attempt, hotspot up again. Before 5 min since opening, nothing.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
echo energy-node-hotspot > "$FX/active"
touch "$FX/wifi-fail"
tick 1000
has_call "connection down id energy-node-hotspot" && fail "open hotspot, 0 s: hotspot went down" "$(cat "$CALL_LOG")"
tick 1299
has_call "--wait 60 connection up uuid u-home" && fail "open hotspot, 299 s: WLAN tried too early" "$(cat "$CALL_LOG")"
tick 1300
d="$(line_of "connection down id energy-node-hotspot")"
c="$(line_of "--wait 60 connection up uuid u-home")"
u="$(line_of "connection up id energy-node-hotspot")"
if [ -z "$d" ] || [ -z "$c" ] || [ -z "$u" ]; then
  fail "open hotspot, 300 s: down, connect or up missing" "$(cat "$CALL_LOG")"
fi
if [ "$d" -ge "$c" ] || [ "$c" -ge "$u" ]; then
  fail "open hotspot, 300 s: wrong order" "$(cat "$CALL_LOG")"
fi
hotspot_active || fail "open hotspot, 300 s: hotspot not up again after failed connect"

# Case 9: after the failed try the hotspot waits another 5 min before it tries again.
tick 1400
has_call "--wait 60 connection up uuid u-home" && fail "after failed try, 100 s: WLAN tried again too early" "$(cat "$CALL_LOG")"

# Case 10: the hotspot is up, the WLAN try works -> the hotspot stays down.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
echo energy-node-hotspot > "$FX/active"
echo 1000 > "$STATE_DIR/hotspot_since"
tick 1300
has_call "connection down id energy-node-hotspot" || fail "WLAN works: hotspot not down" "$(cat "$CALL_LOG")"
has_call "connection up id energy-node-hotspot" && fail "WLAN works: hotspot up again" "$(cat "$CALL_LOG")"
hotspot_active && fail "WLAN works: hotspot still active"

# Case 11: a client is connected to the open hotspot -> nothing, even after 5 min.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
echo energy-node-hotspot > "$FX/active"
echo 1000 > "$STATE_DIR/hotspot_since"
echo "Station aa:bb:cc:dd:ee:ff (on wlan0)" > "$FX/clients"
tick 1400
has_call "connection down id energy-node-hotspot" && fail "client connected: hotspot went down" "$(cat "$CALL_LOG")"
has_call "--wait 60 connection up uuid u-home" && fail "client connected: WLAN tried" "$(cat "$CALL_LOG")"

# Case 12: hotspot switched off in the settings -> an active hotspot goes down.
reset
set_settings '{"fallback":"parallel","hotspot":false}'
lan_down
echo energy-node-hotspot > "$FX/active"
tick 1000
has_call "connection down id energy-node-hotspot" || fail "hotspot off: hotspot not down" "$(cat "$CALL_LOG")"
hotspot_active && fail "hotspot off: hotspot still active"

# Case 13: hotspot switched off in the settings and not up -> no hotspot.
reset
set_settings '{"fallback":"parallel","hotspot":false}'
lan_down
tick 1000
tick 1400
has_call "connection up id energy-node-hotspot" && fail "hotspot off: hotspot came up" "$(cat "$CALL_LOG")"

# Case 14: no WLAN device -> no hotspot, even offline for 10 min.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
rm -rf "$SYSFS/class/net/wlan0"
lan_down
tick 1000
tick 1600
has_call "connection up id energy-node-hotspot" && fail "no WLAN device: hotspot came up" "$(cat "$CALL_LOG")"

# Case 15: the WLAN switch runs -> the watcher does nothing at all.
reset
lan_down
touch "$SWITCH_ACTIVE"
tick 1000
tick 1400
no_calls || fail "switch running: calls made" "$(cat "$CALL_LOG")"
hotspot_active && fail "switch running: hotspot came up"

# Case 16: standby, only the AP profile saved, LAN gone 31 s -> no connection
# up at all, the AP is never started and the run does not fail.
reset
printf 'u-ap:802-11-wireless\n' > "$FX/profiles"
lan_down
tick 1000
tick 1031
grep -q "connection up" "$CALL_LOG" && fail "AP only: connection up called" "$(cat "$CALL_LOG")"

# Case 17: the hotspot opens -> a Wi-Fi scan runs first and its list is saved.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
printf ':Haus:80:2412 MHz:1:WPA2\n:Nachbar:40:2437 MHz:6:WPA2\n' > "$FX/scan"
tick 1000
tick 1300
has_call "device wifi rescan" || fail "hotspot start: rescan missing" "$(cat "$CALL_LOG")"
r="$(line_of "device wifi rescan")"
u="$(line_of "connection up id energy-node-hotspot")"
if [ -z "$r" ] || [ -z "$u" ] || [ "$r" -ge "$u" ]; then
  fail "hotspot start: rescan not before hotspot" "$(cat "$CALL_LOG")"
fi
expected=':Haus:80:2412 MHz:1:WPA2
:Nachbar:40:2437 MHz:6:WPA2'
[ "$(cat "$STATE_DIR/wifi-scan")" = "$expected" ] || fail "hotspot start: wifi-scan wrong" "$(cat "$STATE_DIR/wifi-scan" 2>&1)"
[ "$(cat "$STATE_DIR/wifi-scan-at")" = 1300 ] || fail "hotspot start: wifi-scan-at wrong" "$(cat "$STATE_DIR/wifi-scan-at" 2>&1)"

# Case 18: the hotspot opens again with the same list -> the file is not rewritten.
inode="$(stat -c %i "$STATE_DIR/wifi-scan")"
: > "$FX/active"
tick 1700
has_call "device wifi rescan" || fail "repeat: rescan missing" "$(cat "$CALL_LOG")"
[ "$(stat -c %i "$STATE_DIR/wifi-scan")" = "$inode" ] || fail "repeat: same list rewritten"
[ "$(cat "$STATE_DIR/wifi-scan-at")" = 1300 ] || fail "repeat: wifi-scan-at changed"

# Case 19: empty scan, the good file stays and the hotspot still comes up.
old="$(cat "$STATE_DIR/wifi-scan")"
rm -f "$FX/scan"
: > "$FX/active"
tick 2100
has_call "connection up id energy-node-hotspot" || fail "empty scan: hotspot not up" "$(cat "$CALL_LOG")"
[ "$(cat "$STATE_DIR/wifi-scan")" = "$old" ] || fail "empty scan: wifi-scan changed"
[ "$(cat "$STATE_DIR/wifi-scan-at")" = 1300 ] || fail "empty scan: wifi-scan-at changed"

# Case 20: open hotspot, no client, WLAN connect fails -> the scan runs before
# the hotspot comes up again.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
echo energy-node-hotspot > "$FX/active"
touch "$FX/wifi-fail"
printf ':Haus:80:2412 MHz:1:WPA2\n' > "$FX/scan"
echo 1000 > "$STATE_DIR/hotspot_since"
tick 1300
has_call "device wifi rescan" || fail "retry branch: rescan missing" "$(cat "$CALL_LOG")"
r="$(line_of "device wifi rescan")"
u="$(line_of "connection up id energy-node-hotspot")"
if [ -z "$r" ] || [ -z "$u" ] || [ "$r" -ge "$u" ]; then
  fail "retry branch: rescan not before hotspot" "$(cat "$CALL_LOG")"
fi
[ -s "$STATE_DIR/wifi-scan" ] || fail "retry branch: wifi-scan missing"

# Case 21: the hotspot is already up and nothing restarts it -> no scan.
reset
set_settings '{"fallback":"parallel","hotspot":true}'
lan_down
echo energy-node-hotspot > "$FX/active"
printf ':Haus:80:2412 MHz:1:WPA2\n' > "$FX/scan"
echo 1000 > "$STATE_DIR/hotspot_since"
tick 1100
has_call "device wifi rescan" && fail "hotspot running: scan made" "$(cat "$CALL_LOG")"
[ -e "$STATE_DIR/wifi-scan" ] && fail "hotspot running: wifi-scan written"

# Case 1a: standby, cable unplugged -> drop-in with eth0 MAC, reload, before connect.
reset; lan_down; tick 1000
[ -f "$(mac_conf)" ] || fail "1a: drop-in missing"
grep -qx 'wifi.cloned-mac-address=b8:27:eb:00:00:01' "$(mac_conf)" || fail "1a: wrong MAC" "$(cat "$(mac_conf)")"
grep -qx 'match-device=interface-name:wlan0' "$(mac_conf)" || fail "1a: match missing"
head -1 "$(mac_conf)" | grep -qxF '# von energy-node verwaltet - Aenderungen gehen verloren' || fail "1a: marker missing"
has_call "general reload conf" || fail "1a: reload missing" "$(cat "$CALL_LOG")"
tick 1031
r="$(line_of "general reload conf" || true)"; c="$(line_of "connection up uuid u-home" || true)"
[ -z "$r" ] || fail "1a: reload again at 1031" "$(cat "$CALL_LOG")"
[ -n "$c" ] || fail "1a: connect missing at 1031" "$(cat "$CALL_LOG")"

# Case 1b: unchanged situation -> no write, no reload.
before="$(stat -c %Y.%i "$(mac_conf)")"; tick 1046
has_call "general reload conf" && fail "1b: reload without change" "$(cat "$CALL_LOG")"
[ "$(stat -c %Y.%i "$(mac_conf)")" = "$before" ] || fail "1b: drop-in rewritten"
if find "$NM_CONF_DIR" -name '.wifi-mac.*' | grep -q .; then fail "1b: temp file left" "$(ls -A "$NM_CONF_DIR")"; fi

# Case 1c: cable back -> drop-in removed, reload.
lan_up; tick 1061
[ -e "$(mac_conf)" ] && fail "1c: drop-in still there"
has_call "general reload conf" || fail "1c: reload missing" "$(cat "$CALL_LOG")"

# Case 1d: parallel, cable unplugged -> no drop-in.
reset; set_settings '{"fallback":"parallel","hotspot":true}'; lan_down; tick 1000
[ -e "$(mac_conf)" ] && fail "1d: drop-in in parallel mode"

# Case 1e: standby, carrier but no IPv4 -> no drop-in (eth0 still on the wire).
reset; carrier_up_no_ip; tick 1000; tick 1031
[ -e "$(mac_conf)" ] && fail "1e: drop-in with carrier"
has_call "connection up uuid u-home" || fail "1e: fallback connect missing" "$(cat "$CALL_LOG")"

# Case 1f: standby, cable unplugged, eth0 MAC unreadable -> no drop-in, own one removed.
reset; lan_down; tick 1000
: > "$SYSFS/class/net/eth0/address"; tick 1015
[ -e "$(mac_conf)" ] && fail "1f: drop-in kept without eth0 MAC"

# Case 1g: foreign file without marker is never touched.
reset; lan_down; printf '[connection-x]\nfoo=bar\n' > "$(mac_conf)"; tick 1000
[ "$(cat "$(mac_conf)")" = "$(printf '[connection-x]\nfoo=bar')" ] || fail "1g: foreign file changed"
lan_up; tick 1015
[ -f "$(mac_conf)" ] || fail "1g: foreign file removed"

# Case 1h: parallel, WLAN up with the cloned MAC -> one rebuild, then quiet.
reset; set_settings '{"fallback":"parallel","hotspot":true}'
echo "wlan0:connected" > "$FX/devices"
echo b8:27:eb:00:00:01 > "$SYSFS/class/net/wlan0/address"; tick 1000
d="$(line_of "device disconnect wlan0" || true)"; c="$(line_of "connection up uuid u-home" || true)"
if ! { [ -n "$d" ] && [ -n "$c" ] && [ "$d" -lt "$c" ]; }; then fail "1h: rebuild missing" "$(cat "$CALL_LOG")"; fi
echo b8:27:eb:00:00:02 > "$SYSFS/class/net/wlan0/address"; echo "wlan0:connected" > "$FX/devices"; tick 1015
has_call "device disconnect wlan0" && fail "1h: rebuilt twice" "$(cat "$CALL_LOG")"

echo "PASS: test_network_watch"
