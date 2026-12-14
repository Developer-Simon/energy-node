#!/usr/bin/env bash
# Test for dashboard/energy-node-dashboard-system-action set-timezone
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
helper_src="$here/../../dashboard/energy-node-dashboard-system-action"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# Stub timedatectl: every call is logged to TIMEDATECTL_LOG as its arguments
# and exits 0.
cat > "$tmp/timedatectl" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >> "$TIMEDATECTL_LOG"
exit 0
SH
chmod +x "$tmp/timedatectl"
export TIMEDATECTL_LOG="$tmp/calls"

# The helper runs as root with the real timedatectl and zoneinfo paths; the
# copy under test points them at the stub and a temp zoneinfo tree.
cp "$helper_src" "$tmp/helper"
chmod +x "$tmp/helper"
sed -i "s|^TIMEDATECTL=\"/usr/bin/timedatectl\"|TIMEDATECTL=\"$tmp/timedatectl\"|" "$tmp/helper"
grep -q "^TIMEDATECTL=\"$tmp/timedatectl\"" "$tmp/helper" || fail "test setup: TIMEDATECTL was not replaced"
sed -i "s|^ZONEINFO=\"/usr/share/zoneinfo\"|ZONEINFO=\"$tmp/zoneinfo\"|" "$tmp/helper"
grep -q "^ZONEINFO=\"$tmp/zoneinfo\"" "$tmp/helper" || fail "test setup: ZONEINFO was not replaced"

# Zone files: four valid names, a directory (Europe) and a file outside the
# zone tree (etc/passwd), which ../etc/passwd would reach.
mkdir -p "$tmp/zoneinfo/Europe" "$tmp/zoneinfo/America/Argentina" "$tmp/zoneinfo/Etc" "$tmp/etc"
: > "$tmp/zoneinfo/Europe/Berlin"
: > "$tmp/zoneinfo/America/Argentina/Buenos_Aires"
: > "$tmp/zoneinfo/UTC"
: > "$tmp/zoneinfo/Etc/GMT+5"
: > "$tmp/etc/passwd"
long_ok="$(printf 'a%.0s' $(seq 1 64))"
long_bad="$(printf 'a%.0s' $(seq 1 65))"
: > "$tmp/zoneinfo/$long_ok"

# run_case LABEL WANT_EXIT ARGS...
run_case() {
  label="$1"; want="$2"; shift 2
  rm -f "$TIMEDATECTL_LOG"
  rc=0
  "$tmp/helper" "$@" </dev/null >"$tmp/out" 2>&1 || rc=$?
  [ "$rc" -eq "$want" ] || fail "$label: exit $rc, want $want" "$(cat "$tmp/out")"
}

# want_calls LABEL CALLS...: the logged timedatectl calls, one per argument
want_calls() {
  label="$1"; shift
  if [ "$#" -eq 0 ]; then
    : > "$tmp/want"
  else
    printf '%s\n' "$@" > "$tmp/want"
  fi
  if [ -e "$TIMEDATECTL_LOG" ]; then
    cmp -s "$TIMEDATECTL_LOG" "$tmp/want" || fail "$label: wrong timedatectl calls" "$(cat "$TIMEDATECTL_LOG")"
  else
    [ ! -s "$tmp/want" ] || fail "$label: timedatectl was not called"
  fi
}

# Valid names are set through timedatectl
run_case "set Europe/Berlin" 0 set-timezone Europe/Berlin
want_calls "set Europe/Berlin" "set-timezone Europe/Berlin"
run_case "set America/Argentina/Buenos_Aires" 0 set-timezone America/Argentina/Buenos_Aires
want_calls "set America/Argentina/Buenos_Aires" "set-timezone America/Argentina/Buenos_Aires"
run_case "set UTC" 0 set-timezone UTC
want_calls "set UTC" "set-timezone UTC"
run_case "set Etc/GMT+5" 0 set-timezone Etc/GMT+5
want_calls "set Etc/GMT+5" "set-timezone Etc/GMT+5"
run_case "set 64 characters" 0 set-timezone "$long_ok"
want_calls "set 64 characters" "set-timezone $long_ok"

# Invalid names exit 65 and never reach timedatectl
run_case "traversal" 65 set-timezone ../etc/passwd
want_calls "traversal"
run_case "leading slash" 65 set-timezone /UTC
want_calls "leading slash"
run_case "shell metacharacters" 65 set-timezone "Europe/Berlin;reboot"
want_calls "shell metacharacters"
run_case "option-like name" 65 set-timezone --help
want_calls "option-like name"
run_case "empty name" 65 set-timezone ""
want_calls "empty name"
run_case "name with newline" 65 set-timezone "$(printf 'Europe/Berlin\nUTC')"
want_calls "name with newline"
run_case "unknown zone" 65 set-timezone Europe/Nirgendwo
want_calls "unknown zone"
run_case "directory" 65 set-timezone Europe
want_calls "directory"
run_case "65 characters" 65 set-timezone "$long_bad"
want_calls "65 characters"
run_case "double slash" 65 set-timezone Europe//Berlin
want_calls "double slash"
run_case "trailing slash" 65 set-timezone Europe/Berlin/
want_calls "trailing slash"
run_case "dot in name" 65 set-timezone Europe/Berlin.bak
want_calls "dot in name"

# Missing or extra arguments exit 64 before any validation
run_case "no name" 64 set-timezone
want_calls "no name"
run_case "extra argument" 64 set-timezone UTC extra
want_calls "extra argument"

echo "ok: set-timezone"
