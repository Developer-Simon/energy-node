#!/usr/bin/env bash
# Test for dashboard/system/bin/energy-node-dashboard-system-action read-journal
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
helper_src="$here/../../dashboard/system/bin/energy-node-dashboard-system-action"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# Stub journalctl: records its arguments one per line and prints a JSON line.
cat > "$tmp/journalctl" <<'SH'
#!/bin/sh
printf '%s\n' "$@" > "$JOURNAL_ARGS_FILE"
echo '{"MESSAGE":"x"}'
SH
chmod +x "$tmp/journalctl"
export JOURNAL_ARGS_FILE="$tmp/args"

# The helper runs as root with the real journalctl path; the copy under test
# points that path at the stub instead.
cp "$helper_src" "$tmp/helper"
chmod +x "$tmp/helper"
sed -i "s|^JOURNALCTL=\"/usr/bin/journalctl\"|JOURNALCTL=\"$tmp/journalctl\"|" "$tmp/helper"

# Port manifests live in a temp dir. ha_nordpool.json is the only valid port.
mkdir -p "$tmp/manifests"
printf '{}\n' > "$tmp/manifests/ha_nordpool.json"
printf '{}\n' > "$tmp/manifests/ha_$(printf 'a%.0s' $(seq 1 40)).json"
printf '{}\n' > "$tmp/manifests/ha_$(printf 'a%.0s' $(seq 1 41)).json"
printf '{}\n' > "$tmp/manifests/ha_nord"$'\n'"x.json"
sed -i "s|^HA_MANIFEST_DIR=\"/etc/energy-node/manifests\"|HA_MANIFEST_DIR=\"$tmp/manifests\"|" "$tmp/helper"
grep -q "^HA_MANIFEST_DIR=\"$tmp/manifests\"" "$tmp/helper" || fail "test setup: HA_MANIFEST_DIR was not replaced"

# HACS ports: a root-owned folder under HA_HACS_DIR marks the domain as a HACS port.
# hx has a folder, nordpool only a regular file of the same name, so it is not a HACS port.
printf '{}\n' > "$tmp/manifests/ha_hx.json"
mkdir -p "$tmp/hacs/hx"
printf 'x\n' > "$tmp/hacs/nordpool"
sed -i "s|^HA_HACS_DIR=\"/opt/energy-node-ha-hacs\"|HA_HACS_DIR=\"$tmp/hacs\"|" "$tmp/helper"
grep -q "^HA_HACS_DIR=\"$tmp/hacs\"" "$tmp/helper" || fail "test setup: HA_HACS_DIR was not replaced"

helper="$tmp/helper"

# run_case LABEL WANT_EXIT STUB_CALLED(yes|no) ARGS...
run_case() {
  label="$1"; want="$2"; stub="$3"; shift 3
  rm -f "$tmp/args"
  rc=0
  "$helper" "$@" </dev/null >"$tmp/out" 2>&1 || rc=$?
  [ "$rc" -eq "$want" ] || fail "$label: exit $rc, want $want" "$(cat "$tmp/out")"
  if [ "$stub" = no ]; then
    [ ! -e "$tmp/args" ] || fail "$label: journalctl stub was called"
  fi
}

# Case 1: dashboard, 60 min, 200 lines, no cursor
run_case "dashboard 60 200" 0 yes read-journal dashboard 60 200
cat > "$tmp/want" <<'EOF'
--no-pager
--quiet
--output=json
--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT
--unit=energy-node-dashboard.service
--since=-60min
--lines=200
EOF
cmp -s "$tmp/args" "$tmp/want" || fail "dashboard 60 200: wrong journalctl arguments" "$(cat "$tmp/args")"

# Case 2: tailscale, 15 min, 100 lines, with cursor
run_case "tailscale 15 100 cursor" 0 yes read-journal tailscale 15 100 's=ab12;i=3f;b=cd;m=1;t=2;x=ef'
cat > "$tmp/want" <<'EOF'
--no-pager
--quiet
--output=json
--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT
--unit=tailscaled.service
--since=-15min
--lines=100
--after-cursor=s=ab12;i=3f;b=cd;m=1;t=2;x=ef
EOF
cmp -s "$tmp/args" "$tmp/want" || fail "tailscale 15 100 cursor: wrong journalctl arguments" "$(cat "$tmp/args")"

# Every allowlisted key maps to its unit
while read -r key unit; do
  run_case "key $key" 0 yes read-journal "$key" 60 200
  grep -qx -- "--unit=$unit" "$tmp/args" || fail "key $key: expected --unit=$unit" "$(cat "$tmp/args")"
done <<'EOF'
dashboard energy-node-dashboard.service
updater energy-node-updater.service
automation automation.service
battery-soc battery-soc.service
shelly shelly-rpc.service
trucki trucki-http.service
tuya tuya.service
apsystems apsystems-ez1.service
mosquitto mosquitto.service
caddy caddy.service
tailscale tailscaled.service
EOF

# Home Assistant ports: a valid domain with a manifest reads its port unit
run_case "ha-nordpool 60 200" 0 yes read-journal ha-nordpool 60 200
cat > "$tmp/want" <<'EOF'
--no-pager
--quiet
--output=json
--output-fields=MESSAGE,PRIORITY,_SYSTEMD_UNIT
--unit=energy-node-ha@nordpool.service
--since=-60min
--lines=200
EOF
cmp -s "$tmp/args" "$tmp/want" || fail "ha-nordpool 60 200: wrong journalctl arguments" "$(cat "$tmp/args")"

# A HACS port reads the sandboxed template unit
run_case "ha-hx 60 200 hacs" 0 yes read-journal ha-hx 60 200
grep -qx -- "--unit=energy-node-ha-hacs@hx.service" "$tmp/args" \
  || fail "ha-hx: expected the HACS unit" "$(cat "$tmp/args")"
run_case "ha-hx 15 100 hacs cursor" 0 yes read-journal ha-hx 15 100 's=ab12'
grep -qx -- "--unit=energy-node-ha-hacs@hx.service" "$tmp/args" \
  || fail "ha-hx with cursor: expected the HACS unit" "$(cat "$tmp/args")"

# A HACS folder is needed: a domain without one keeps the core unit
run_case "ha-nordpool with a file, not a folder" 0 yes read-journal ha-nordpool 60 200
grep -qx -- "--unit=energy-node-ha@nordpool.service" "$tmp/args" \
  || fail "ha-nordpool: a file must not make it a HACS port" "$(cat "$tmp/args")"

# The domain may be 40 characters long at most
run_case "ha domain of 40 characters" 0 yes read-journal "ha-$(printf 'a%.0s' $(seq 1 40))" 60 200

# A valid domain without a manifest is refused and journalctl is not called
run_case "ha-demo without manifest" 65 no read-journal ha-demo 60 200

# Injection and malformed keys are refused even when a file of that name exists
run_case "ha-Nord;rm" 65 no read-journal 'ha-Nord;rm' 60 200
run_case "ha-../x" 65 no read-journal 'ha-../x' 60 200
run_case "ha- without domain" 65 no read-journal 'ha-' 60 200
run_case "ha-Nordpool uppercase" 65 no read-journal 'ha-Nordpool' 60 200
run_case "ha domain of 41 characters" 65 no read-journal "ha-$(printf 'a%.0s' $(seq 1 41))" 60 200
run_case "ha domain with newline" 65 no read-journal $'ha-nord\nx' 60 200
run_case "ha domain with a dot" 65 no read-journal 'ha-nord.x' 60 200

# Unit, since and lines are checked against fixed lists
run_case "unknown unit sshd" 65 no read-journal sshd 60 200
run_case "since 7 not allowed" 65 no read-journal dashboard 7 200
run_case "lines 5000 not allowed" 65 no read-journal dashboard 60 5000

# Cursor checks
run_case "cursor without s= prefix" 65 no read-journal dashboard 60 200 'i=1'
run_case "cursor with injected option" 65 no read-journal dashboard 60 200 's=1 --file=/x'
long_cursor="s=$(printf 'a%.0s' $(seq 1 255))"
[ "${#long_cursor}" -eq 257 ] || fail "test setup: cursor length is ${#long_cursor}"
run_case "cursor of 257 characters" 65 no read-journal dashboard 60 200 "$long_cursor"

# Argument count checks
run_case "missing lines argument" 64 no read-journal dashboard 60
run_case "extra argument" 64 no read-journal dashboard 60 200 s=1 extra
run_case "reboot with extra argument" 64 no reboot extra

echo "PASS: test_bootstrap_dashboard_read_journal"
