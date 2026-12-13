#!/usr/bin/env bash
# Test for dashboard/energy-node-dashboard-system-action apply-mqtt-password
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
helper_src="$here/../../dashboard/energy-node-dashboard-system-action"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# The password marker must never show up in the helper output or in a failure.
SECRET="marker-mqtt-7f3a9c"

# Stub install: logs its arguments and copies the source over the target with
# the mode of -m. Owner and group are only logged, so the test runs as the
# current user and not as root.
cat > "$tmp/install" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$INSTALL_LOG"
src=""
dst=""
mode=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o|-g) shift ;;
    -m) mode="$2"; shift ;;
    -*) : ;;
    *) if [ -z "$src" ]; then src="$1"; else dst="$1"; fi ;;
  esac
  shift
done
cp "$src" "$dst" && chmod "$mode" "$dst"
SH
chmod +x "$tmp/install"
export INSTALL_LOG="$tmp/install.log"

me="$(id -un)"
mygroup="$(id -gn)"

# make_helper DIR OWNER: copies the helper into DIR with the MQTT paths of DIR,
# the expected owner OWNER and the group of the test user.
make_helper() {
  dir="$1"
  mkdir -p "$dir/data" "$dir/etc"
  helper="$dir/helper"
  cp "$helper_src" "$helper"
  chmod +x "$helper"
  sed -i "s|^MQTT_PW_STAGED=\"/home/energynode/dashboard/data/mqtt-password.staged\"|MQTT_PW_STAGED=\"$dir/data/mqtt-password.staged\"|" "$helper"
  sed -i "s|^MQTT_PW_TARGET=\"/etc/energy-node/mqtt.pw\"|MQTT_PW_TARGET=\"$dir/etc/mqtt.pw\"|" "$helper"
  sed -i "s|^MQTT_PW_OWNER=\"energynode\"|MQTT_PW_OWNER=\"$2\"|" "$helper"
  sed -i "s|^MQTT_PW_GROUP=\"energynode\"|MQTT_PW_GROUP=\"$mygroup\"|" "$helper"
  sed -i "s|/usr/bin/install|$tmp/install|g" "$helper"
  grep -q "^MQTT_PW_STAGED=\"$dir/data/mqtt-password.staged\"" "$helper" || fail "test setup: MQTT_PW_STAGED was not replaced"
  grep -q "^MQTT_PW_TARGET=\"$dir/etc/mqtt.pw\"" "$helper" || fail "test setup: MQTT_PW_TARGET was not replaced"
  grep -q "^MQTT_PW_OWNER=\"$2\"" "$helper" || fail "test setup: MQTT_PW_OWNER was not replaced"
  grep -q "^MQTT_PW_GROUP=\"$mygroup\"" "$helper" || fail "test setup: MQTT_PW_GROUP was not replaced"
  grep -q "$tmp/install" "$helper" || fail "test setup: install was not replaced"
}

# run_helper DIR ARGS...: runs the helper copy in DIR and sets RC and OUT.
run_helper() {
  dir="$1"
  shift
  set +e
  OUT="$("$dir/helper" "$@" 2>&1)"
  RC=$?
  set -e
  case "$OUT" in
    *"$SECRET"*) fail "helper output contains the password" "$OUT" ;;
  esac
}

# expect_refused LABEL DIR: the helper exits 65 and the target keeps its content.
expect_refused() {
  label="$1"
  dir="$2"
  rm -f "$INSTALL_LOG"
  run_helper "$dir" apply-mqtt-password
  [ "$RC" -eq 65 ] || fail "$label: exit $RC, want 65" "$OUT"
  [ "$(cat "$dir/etc/mqtt.pw")" = "old-password" ] || fail "$label: target was changed"
  [ ! -s "$INSTALL_LOG" ] || fail "$label: install was called" "$(cat "$INSTALL_LOG")"
}

# Missing staged file.
make_helper "$tmp/missing" "$me"
printf 'old-password\n' > "$tmp/missing/etc/mqtt.pw"
expect_refused "missing staged file" "$tmp/missing"

# Staged file owned by someone else than the expected owner.
make_helper "$tmp/foreign" "someone-else-$me"
printf 'old-password\n' > "$tmp/foreign/etc/mqtt.pw"
printf '%s\n' "$SECRET" > "$tmp/foreign/data/mqtt-password.staged"
expect_refused "foreign owner" "$tmp/foreign"

# Symbolic link as staged file, pointing at a file with a plausible size.
make_helper "$tmp/symlink" "$me"
printf 'old-password\n' > "$tmp/symlink/etc/mqtt.pw"
printf '%s\n' "$SECRET" > "$tmp/symlink/real.txt"
ln -s "$tmp/symlink/real.txt" "$tmp/symlink/data/mqtt-password.staged"
expect_refused "symbolic link" "$tmp/symlink"

# Empty staged file.
make_helper "$tmp/empty" "$me"
printf 'old-password\n' > "$tmp/empty/etc/mqtt.pw"
: > "$tmp/empty/data/mqtt-password.staged"
expect_refused "0 bytes" "$tmp/empty"

# Staged file over 1024 bytes.
make_helper "$tmp/big" "$me"
printf 'old-password\n' > "$tmp/big/etc/mqtt.pw"
{ printf '%s' "$SECRET"; head -c 1025 /dev/zero | tr '\0' 'a'; } > "$tmp/big/data/mqtt-password.staged"
expect_refused "1025 bytes" "$tmp/big"

# An argument is refused with exit 64 before anything else happens.
make_helper "$tmp/arg" "$me"
printf 'old-password\n' > "$tmp/arg/etc/mqtt.pw"
printf '%s\n' "$SECRET" > "$tmp/arg/data/mqtt-password.staged"
set +e
OUT="$("$tmp/arg/helper" apply-mqtt-password extra 2>&1)"
RC=$?
set -e
[ "$RC" -eq 64 ] || fail "argument: exit $RC, want 64" "$OUT"
[ "$(cat "$tmp/arg/etc/mqtt.pw")" = "old-password" ] || fail "argument: target was changed"

# Success: a regular file of 16 bytes is installed with mode 0640, the staging
# file is removed and nothing is printed.
make_helper "$tmp/ok" "$me"
printf 'old-password\n' > "$tmp/ok/etc/mqtt.pw"
printf '%s\n' "$SECRET" > "$tmp/ok/data/mqtt-password.staged"
rm -f "$INSTALL_LOG"
run_helper "$tmp/ok" apply-mqtt-password
[ "$RC" -eq 0 ] || fail "success: exit $RC, want 0" "$OUT"
[ -z "$OUT" ] || fail "success: helper printed output" "$OUT"
[ "$(cat "$tmp/ok/etc/mqtt.pw")" = "$SECRET" ] || fail "success: target content is wrong"
[ "$(stat -c %a "$tmp/ok/etc/mqtt.pw")" = "640" ] || fail "success: mode is not 0640"
[ ! -e "$tmp/ok/data/mqtt-password.staged" ] || fail "success: staging file was not removed"
grep -q -- "-o root -g $mygroup -m 0640 " "$INSTALL_LOG" || fail "success: install arguments are wrong" "$(cat "$INSTALL_LOG")"
grep -q -- "$tmp/ok/etc/mqtt.pw\$" "$INSTALL_LOG" || fail "success: install target is wrong" "$(cat "$INSTALL_LOG")"
grep -q -- " $tmp/ok/etc/mqtt.pw\$" "$INSTALL_LOG" || fail "success: install target is wrong" "$(cat "$INSTALL_LOG")"
grep -q -- "$tmp/ok/data/mqtt-password.staged" "$INSTALL_LOG" && fail "success: install read the staged path" "$(cat "$INSTALL_LOG")"

# A file of exactly 1024 bytes is still accepted.
make_helper "$tmp/edge" "$me"
printf 'old-password\n' > "$tmp/edge/etc/mqtt.pw"
head -c 1024 /dev/zero | tr '\0' 'b' > "$tmp/edge/data/mqtt-password.staged"
run_helper "$tmp/edge" apply-mqtt-password
[ "$RC" -eq 0 ] || fail "1024 bytes: exit $RC, want 0" "$OUT"
[ "$(stat -c %s "$tmp/edge/etc/mqtt.pw")" = "1024" ] || fail "1024 bytes: target size is wrong"

echo "PASS: test_system_action_mqtt_password.sh"
