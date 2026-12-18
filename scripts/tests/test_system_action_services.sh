#!/usr/bin/env bash
# Test for dashboard/system/bin/energy-node-dashboard-system-action stop-services and start-services
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
helper_src="$here/../../dashboard/system/bin/energy-node-dashboard-system-action"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# Stub systemctl. "list-unit-files" prints LISTED_UNITS as enabled units and is
# not logged. "is-enabled --quiet UNIT" exits 0 only for units listed in
# ENABLED_UNITS. "VERB UNIT" is logged to SYSTEMCTL_LOG and exits 1 for units
# listed in FAIL_UNITS.
cat > "$tmp/systemctl" <<'SH'
#!/bin/sh
if [ "$1" = list-unit-files ]; then
  for unit in $LISTED_UNITS; do
    case "$unit" in
      $2) printf '%s enabled enabled\n' "$unit" ;;
    esac
  done
  exit 0
fi
if [ "$1" = is-enabled ]; then
  for unit in $ENABLED_UNITS; do
    [ "$unit" = "$3" ] && exit 0
  done
  exit 1
fi
printf '%s %s\n' "$1" "$2" >> "$SYSTEMCTL_LOG"
for unit in $FAIL_UNITS; do
  [ "$unit" = "$2" ] && exit 1
done
exit 0
SH
chmod +x "$tmp/systemctl"
export SYSTEMCTL_LOG="$tmp/calls"

# The helper runs as root with the real systemctl path; the copy under test
# points that path at the stub instead.
cp "$helper_src" "$tmp/helper"
chmod +x "$tmp/helper"
sed -i "s|^SYSTEMCTL=\"/bin/systemctl\"|SYSTEMCTL=\"$tmp/systemctl\"|" "$tmp/helper"
grep -q "^SYSTEMCTL=\"$tmp/systemctl\"" "$tmp/helper" || fail "test setup: SYSTEMCTL was not replaced"

# restart-service resolves ha-<domain> through the manifest folder and the HACS
# folder, so both point at temp dirs. Only ha_nina.json exists, as a manifest.
mkdir -p "$tmp/manifests" "$tmp/hacs"
: > "$tmp/manifests/ha_nina.json"
sed -i "s|^HA_MANIFEST_DIR=\"/etc/energy-node/manifests\"|HA_MANIFEST_DIR=\"$tmp/manifests\"|" "$tmp/helper"
grep -q "^HA_MANIFEST_DIR=\"$tmp/manifests\"" "$tmp/helper" || fail "test setup: HA_MANIFEST_DIR was not replaced"
sed -i "s|^HA_HACS_DIR=\"/opt/energy-node-ha-hacs\"|HA_HACS_DIR=\"$tmp/hacs\"|" "$tmp/helper"
grep -q "^HA_HACS_DIR=\"$tmp/hacs\"" "$tmp/helper" || fail "test setup: HA_HACS_DIR was not replaced"

ALL_UNITS="automation.service battery-soc.service shelly-rpc.service trucki-http.service tuya.service apsystems-ez1.service"

# run_case LABEL WANT_EXIT ENABLED_UNITS FAIL_UNITS ARGS...
LISTED_UNITS=""
export LISTED_UNITS

run_case() {
  label="$1"; want="$2"; export ENABLED_UNITS="$3" FAIL_UNITS="$4"; shift 4
  rm -f "$SYSTEMCTL_LOG"
  rc=0
  "$tmp/helper" "$@" </dev/null >"$tmp/out" 2>&1 || rc=$?
  [ "$rc" -eq "$want" ] || fail "$label: exit $rc, want $want" "$(cat "$tmp/out")"
}

# want_calls LABEL CALLS...: the logged systemctl calls, one per argument
want_calls() {
  label="$1"; shift
  printf '%s\n' "$@" > "$tmp/want"
  if [ "$#" -eq 0 ]; then
    rm -f "$tmp/want"; : > "$tmp/want"
  fi
  if [ -e "$SYSTEMCTL_LOG" ]; then
    cmp -s "$SYSTEMCTL_LOG" "$tmp/want" || fail "$label: wrong systemctl calls" "$(cat "$SYSTEMCTL_LOG")"
  else
    [ ! -s "$tmp/want" ] || fail "$label: systemctl was not called"
  fi
}

# stop-services stops only the enabled units
run_case "stop enabled only" 0 "automation.service tuya.service" "" stop-services
want_calls "stop enabled only" "stop automation.service" "stop tuya.service"

# A failing unit does not stop the loop, and the verb exits non-zero
run_case "stop with one failing unit" 1 "$ALL_UNITS" "battery-soc.service" stop-services
want_calls "stop with one failing unit" \
  "stop automation.service" "stop battery-soc.service" "stop shelly-rpc.service" \
  "stop trucki-http.service" "stop tuya.service" "stop apsystems-ez1.service"

# No enabled units: nothing is called, exit 0
run_case "stop with nothing enabled" 0 "" "" stop-services
want_calls "stop with nothing enabled"

# start-services mirrors stop-services
run_case "start enabled only" 0 "shelly-rpc.service trucki-http.service" "" start-services
want_calls "start enabled only" "start shelly-rpc.service" "start trucki-http.service"

run_case "start with one failing unit" 1 "$ALL_UNITS" "tuya.service" start-services
want_calls "start with one failing unit" \
  "start automation.service" "start battery-soc.service" "start shelly-rpc.service" \
  "start trucki-http.service" "start tuya.service" "start apsystems-ez1.service"

# Enabled Home Assistant port units are stopped and started after the fixed units
LISTED_UNITS="energy-node-ha@nordpool.service"
export LISTED_UNITS
run_case "stop enabled port unit" 0 "energy-node-ha@nordpool.service" "" stop-services
want_calls "stop enabled port unit" "stop energy-node-ha@nordpool.service"
run_case "start enabled port unit" 0 "energy-node-ha@nordpool.service" "" start-services
want_calls "start enabled port unit" "start energy-node-ha@nordpool.service"

LISTED_UNITS="automation.service energy-node-ha@nordpool.service"
export LISTED_UNITS
run_case "stop fixed and port units" 0 "automation.service energy-node-ha@nordpool.service" "" stop-services
want_calls "stop fixed and port units" "stop automation.service" "stop energy-node-ha@nordpool.service"

# A port unit that fails does not stop the loop, and the verb exits non-zero
run_case "stop with failing port unit" 1 "energy-node-ha@nordpool.service tuya.service" \
  "energy-node-ha@nordpool.service" stop-services
want_calls "stop with failing port unit" "stop tuya.service" "stop energy-node-ha@nordpool.service"

# Names that do not match the domain pattern are dropped, even when enabled
LISTED_UNITS="energy-node-ha@.service energy-node-ha@Nord.service energy-node-ha@a.b.service energy-node-ha@nord;rm.service energy-node-ha@$(printf 'a%.0s' $(seq 1 41)).service"
export LISTED_UNITS
run_case "stop drops invalid port names" 0 "$LISTED_UNITS" "" stop-services
want_calls "stop drops invalid port names"

# A disabled port unit is not stopped
LISTED_UNITS="energy-node-ha@nordpool.service"
export LISTED_UNITS
run_case "stop with port disabled" 0 "" "" stop-services
want_calls "stop with port disabled"
LISTED_UNITS=""
export LISTED_UNITS

# HACS port units follow the same rules and use their own template
LISTED_UNITS="energy-node-ha-hacs@hx.service energy-node-ha@nordpool.service"
export LISTED_UNITS
run_case "stop enabled hacs port unit" 0 "energy-node-ha-hacs@hx.service" "" stop-services
want_calls "stop enabled hacs port unit" "stop energy-node-ha-hacs@hx.service"
run_case "start enabled hacs port unit" 0 "energy-node-ha-hacs@hx.service" "" start-services
want_calls "start enabled hacs port unit" "start energy-node-ha-hacs@hx.service"

# Core and HACS port units are both stopped, core first
run_case "stop core and hacs port units" 0 \
  "energy-node-ha@nordpool.service energy-node-ha-hacs@hx.service" "" stop-services
want_calls "stop core and hacs port units" \
  "stop energy-node-ha@nordpool.service" "stop energy-node-ha-hacs@hx.service"

# The HACS template and invalid HACS names are dropped, even when enabled
LISTED_UNITS="energy-node-ha-hacs@.service energy-node-ha-hacs@Hx.service energy-node-ha-hacs@a.b.service energy-node-ha-hacs@hx;rm.service"
export LISTED_UNITS
run_case "stop drops invalid hacs names" 0 "$LISTED_UNITS" "" stop-services
want_calls "stop drops invalid hacs names"
LISTED_UNITS=""
export LISTED_UNITS

# Extra arguments and unknown verbs are rejected before systemctl is called
run_case "stop with extra argument" 64 "$ALL_UNITS" "" stop-services extra
want_calls "stop with extra argument"
run_case "start with extra argument" 64 "$ALL_UNITS" "" start-services extra
want_calls "start with extra argument"
run_case "unknown verb" 64 "$ALL_UNITS" "" stop-everything
want_calls "unknown verb"

# restart-services restarts the fixed units, then the enabled port units
LISTED_UNITS="energy-node-ha@nordpool.service energy-node-ha-hacs@hx.service"
export LISTED_UNITS
run_case "restart all enabled" 0 \
  "$ALL_UNITS energy-node-ha@nordpool.service energy-node-ha-hacs@hx.service" "" restart-services
want_calls "restart all enabled" \
  "restart automation.service" "restart battery-soc.service" "restart shelly-rpc.service" \
  "restart trucki-http.service" "restart tuya.service" "restart apsystems-ez1.service" \
  "restart energy-node-ha@nordpool.service" "restart energy-node-ha-hacs@hx.service"
LISTED_UNITS=""
export LISTED_UNITS

# restart-service KEY restarts the one unit of the key
run_case "restart-service shelly" 0 "shelly-rpc.service" "" restart-service shelly
want_calls "restart-service shelly" "restart shelly-rpc.service"

# ha-<domain> uses the core template, or the HACS template when a HACS folder exists
run_case "restart-service ha-nina" 0 "energy-node-ha@nina.service" "" restart-service ha-nina
want_calls "restart-service ha-nina" "restart energy-node-ha@nina.service"
mkdir -p "$tmp/hacs/nina"
run_case "restart-service ha-nina hacs" 0 "energy-node-ha-hacs@nina.service" "" restart-service ha-nina
want_calls "restart-service ha-nina hacs" "restart energy-node-ha-hacs@nina.service"
rmdir "$tmp/hacs/nina"

# A disabled service is not restarted
run_case "restart-service not enabled" 66 "" "" restart-service shelly
want_calls "restart-service not enabled"
run_case "restart-service port not enabled" 66 "" "" restart-service ha-nina
want_calls "restart-service port not enabled"

# A domain without a manifest is rejected like an unknown key
run_case "restart-service ha without manifest" 65 "energy-node-ha@x.service" "" restart-service ha-x
want_calls "restart-service ha without manifest"

# A failing systemctl restart exits 1
run_case "restart-service fails" 1 "shelly-rpc.service" "shelly-rpc.service" restart-service shelly
want_calls "restart-service fails" "restart shelly-rpc.service"

# Keys outside the allowlist, and names with newlines, slashes or semicolons, are
# rejected with 65 before systemctl is called. All units are enabled, so a key
# that slipped through would be restarted.
for key in dashboard updater mosquitto caddy tailscale '../shelly' 'shelly;reboot' '' \
  "$(printf 'shelly\nreboot')" 'ha-../x'; do
  run_case "restart-service rejects key" 65 "$ALL_UNITS" "" restart-service "$key"
  want_calls "restart-service rejects key"
done

# Argument counts: restart-service takes exactly one key, restart-services none
run_case "restart-service without key" 64 "$ALL_UNITS" "" restart-service
want_calls "restart-service without key"
run_case "restart-service with two keys" 64 "$ALL_UNITS" "" restart-service shelly extra
want_calls "restart-service with two keys"
run_case "restart-services with argument" 64 "$ALL_UNITS" "" restart-services x
want_calls "restart-services with argument"

echo "PASS: test_system_action_services"
