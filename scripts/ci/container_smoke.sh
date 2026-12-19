#!/usr/bin/env bash
# Smoke test for the container image. Starts it with an empty /data and checks
# users, ports, data files, an automation restart and a restart on existing data.
# Usage: [CONTAINER_ENGINE=podman] [CONTAINER_SMOKE_PORT=18099] scripts/ci/container_smoke.sh IMAGE
set -euo pipefail

IMAGE=${1:?usage: container_smoke.sh IMAGE}
ENGINE=${CONTAINER_ENGINE:-docker}
HOST_PORT=${CONTAINER_SMOKE_PORT:-18099}
NAME="energy-node-smoke-$$"
SUPERVISOR="$NAME-supervisor"
SCRIPTS=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
WORK=$(mktemp -d)
DATA="$WORK/data"
mkdir "$DATA"
# Podman on SELinux hosts needs the volume relabelled.
VOLOPT=""
if [ "$ENGINE" = podman ]; then
    VOLOPT=":Z"
fi

ok() { echo "ok - $*"; }
info() { echo "info - $*"; }
fail() {
    echo "FAIL - $*" >&2
    "$ENGINE" logs --tail 60 "$NAME" >&2 2>&1 || true
    exit 1
}

cleanup() {
    # The app container shares the supervisor's network, so it goes first.
    "$ENGINE" rm -f "$NAME" >/dev/null 2>&1 || true
    "$ENGINE" rm -f "$SUPERVISOR" >/dev/null 2>&1 || true
    # The container user's files are owned by mapped ids the host user cannot remove
    # (rootless engines), so the throwaway container, as root, empties the folder.
    if [ -d "$DATA" ]; then
        "$ENGINE" run --rm -u 0 -v "$DATA:/data$VOLOPT" --entrypoint sh "$IMAGE" \
            -c 'rm -rf /data/* /data/.[!.]* 2>/dev/null; true' >/dev/null 2>&1 || true
    fi
    rm -rf "$WORK" 2>/dev/null || true
}
trap cleanup EXIT

# Explicit widths: ps cuts the default user column to 8 characters.
ps_table() { "$ENGINE" exec "$NAME" ps -eo pid=,user:20=,comm:30=; }

automation_pid() { awk '$3 == "python3" {print $1; exit}' <<<"$(ps_table)"; }

start_container() {
    "$ENGINE" run -d --name "$NAME" -p "127.0.0.1:$HOST_PORT:8099" \
        -v "$DATA:/data$VOLOPT" "$IMAGE" >/dev/null
}

wait_for_health() {
    local code="" deadline=$((SECONDS + 60))
    while [ "$SECONDS" -lt "$deadline" ]; do
        if [ "$("$ENGINE" inspect -f '{{.State.Running}}' "$NAME")" != true ]; then
            fail "container stopped during start"
        fi
        code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 3 \
            "http://127.0.0.1:$HOST_PORT/api/v1/health" || true)
        # 401 is the answer without a login until the auth stage lands.
        if [ "$code" = 200 ] || [ "$code" = 401 ]; then
            ok "health answers on /api/v1/health (HTTP $code)"
            return 0
        fi
        sleep 1
    done
    fail "health does not answer within 60 s (last HTTP code: ${code:-none})"
}

# 1. Start with an empty /data and wait for the dashboard.
start_container
wait_for_health

# 2. Long-running services run as energynode.
ps_out=$(ps_table) || fail "ps failed in the container"
for comm in energy-node-das python3 mosquitto; do
    user=$(awk -v c="$comm" '$3 == c {print $2; exit}' <<<"$ps_out")
    [ "$user" = energynode ] || fail "$comm runs as '${user:-nothing}', expected energynode"
    ok "$comm runs as energynode"
done
log_users=$(awk '$3 == "s6-log" {print $2}' <<<"$ps_out" | sort -u)
[ "$log_users" = energynode ] || fail "s6-log runs as '${log_users:-nothing}', expected energynode"
ok "s6-log loggers run as energynode"
info "root processes other than s6: $(awk '$2 == "root" && $3 !~ /^(s6-|ps$)/ {printf "%s ", $3}' <<<"$ps_out")"

# 3. The exchange broker listens on the loopback address only.
listen=$("$ENGINE" exec "$NAME" sh -c 'ss -ltn || netstat -ltn') || fail "ss failed in the container"
addrs=$(awk '$4 ~ /:1884$/ {print $4}' <<<"$listen" | sort -u)
[ -n "$addrs" ] || fail "port 1884 is not listening"
[ "$addrs" = "127.0.0.1:1884" ] || fail "port 1884 listens on '$(tr '\n' ' ' <<<"$addrs")', expected 127.0.0.1 only"
ok "port 1884 listens on 127.0.0.1 only"

# 4. Restarting automation through s6 works as energynode.
pid_before=$(automation_pid)
[ -n "$pid_before" ] || fail "no python3 (automation) process before the restart"
"$ENGINE" exec -u energynode "$NAME" s6-svc -r /run/service/automation \
    || fail "s6-svc -r as energynode failed"
restarted=""
pid_now=""
deadline=$((SECONDS + 15))
while [ "$SECONDS" -lt "$deadline" ]; do
    up=$("$ENGINE" exec -u energynode "$NAME" s6-svstat -o up /run/service/automation || true)
    pid_now=$(automation_pid)
    if [ "$up" = true ] && [ -n "$pid_now" ] && [ "$pid_now" != "$pid_before" ]; then
        restarted=1
        break
    fi
    sleep 1
done
[ -n "$restarted" ] || fail "automation is not up again with a new pid within 15 s"
ok "automation restarted through s6-svc as energynode (pid $pid_before -> $pid_now)"

# 5. config.json and the broker password have the expected content and modes.
port=$("$ENGINE" exec "$NAME" jq -r '.exchange.port' /data/config.json) \
    || fail "config.json is not readable in the container"
[ "$port" = 1884 ] || fail "exchange.port is '$port', expected 1884"
ok "config.json has exchange.port 1884"
pw_mode=$("$ENGINE" exec "$NAME" stat -c %a /data/secrets/exchange.pw)
[ "$pw_mode" = 600 ] || fail "exchange.pw has mode $pw_mode, expected 600"
secrets_mode=$("$ENGINE" exec "$NAME" stat -c %a /data/secrets)
[ "$secrets_mode" = 700 ] || fail "secrets folder has mode $secrets_mode, expected 700"
ok "exchange.pw is mode 600, secrets folder mode 700"

# 6. The dashboard log has lines with the s6-log timestamp.
first=""
deadline=$((SECONDS + 15))
while [ "$SECONDS" -lt "$deadline" ]; do
    first=$("$ENGINE" exec "$NAME" sh -c \
        'test -s /data/logs/dashboard/current && head -n 1 /data/logs/dashboard/current' || true)
    [ -n "$first" ] && break
    sleep 1
done
grep -Eq '^[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9:.]+[^ ]* ' <<<"$first" \
    || fail "dashboard log is empty or its first line has no s6-log timestamp: '$first'"
ok "dashboard log has timestamped lines"
info "container timezone: $("$ENGINE" exec "$NAME" date +%Z)"

# 6b. Only the automation counts as installed.
off=$("$ENGINE" exec "$NAME" jq -r '[.installed_services | to_entries[] | select(.value == false) | .key] | sort | join(" ")' /data/config.json)
[ "$off" = "apsystems battery_soc shelly trucki tuya" ] || fail "services marked as not installed: '$off'"
ok "only automation is installed"

# 6c. The rules document and its schema exist, the automation accepts it.
"$ENGINE" exec "$NAME" jq -e '.version == 1 and .rules == []' /data/devices/automation_rules.json >/dev/null \
    || fail "automation_rules.json is missing or not empty"
"$ENGINE" exec "$NAME" test -s /data/devices/automation_rules.schema.json || fail "rules schema is missing"
if "$ENGINE" logs "$NAME" 2>&1 | grep -q 'Regeldatei abgelehnt'; then fail "automation rejects the rules file"; fi
ok "automation rules and schema are in place"

# 6d. The automation writes its messages to its own log.
"$ENGINE" exec "$NAME" grep -q 'Automations-Dienst gestartet' /data/logs/automation/current \
    || fail "automation log has no start message"
ok "automation log has its messages"

# 6e. The changelog state for the tours is part of the image.
# shellcheck disable=SC2016 # expanded in the container
"$ENGINE" exec "$NAME" sh -c 'test -s "$ENERGY_NODE_INSTALLER_STATE_DIR/installed-manifest.json" \
    && ls "$ENERGY_NODE_INSTALLER_STATE_DIR"/changelog/*.json >/dev/null' \
    || fail "installer state with the changelog is missing"
ok "changelog state is in the image"

# 7. Restart on existing data: a field added by the user stays, the owners are repaired.
"$ENGINE" stop "$NAME" >/dev/null
"$ENGINE" rm "$NAME" >/dev/null
# Done in a throwaway container: the file belongs to the container user and may not be readable on the host.
"$ENGINE" run --rm -u 0 -v "$DATA:/data$VOLOPT" --entrypoint sh "$IMAGE" -c \
    "printf '{\"version\":1,\"settings\":{\"tick_interval_s\":20},\"rules\":[]}' > /data/devices/automation_rules.json \
    && jq '.dashboard.log_level = \"debug\"' /data/config.json > /data/config.json.new \
    && mv -f /data/config.json.new /data/config.json && chown -R 0:0 /data" \
    || fail "could not add the test field to config.json and reset the owners"
start_container
wait_for_health

level=$("$ENGINE" exec "$NAME" jq -r '.dashboard.log_level' /data/config.json) \
    || fail "config.json is not readable after the restart"
[ "$level" = debug ] || fail "dashboard.log_level is '$level' after the restart, expected debug"
port=$("$ENGINE" exec "$NAME" jq -r '.exchange.port' /data/config.json)
[ "$port" = 1884 ] || fail "exchange.port is '$port' after the restart, expected 1884"
ok "config.json keeps the added field and exchange.port after the restart"
tick=$("$ENGINE" exec "$NAME" jq -r '.settings.tick_interval_s' /data/devices/automation_rules.json)
[ "$tick" = 20 ] || fail "the start script replaced the user's rules (tick_interval_s '$tick')"
ok "existing rules stay after the restart"
owners=$("$ENGINE" exec "$NAME" stat -c %U /data/secrets /data/dashboard /data/logs) \
    || fail "could not read the owners after the restart"
[ "$(sort -u <<<"$owners")" = energynode ] \
    || fail "owners after the restart are '$(tr '\n' ' ' <<<"$owners")', expected energynode"
ok "secrets, dashboard and logs are owned by energynode after the restart"

# 8. Add-on: with a Supervisor the start script takes the broker login from it.
# The fake runs in its own container, the app container shares its network.
"$ENGINE" rm -f "$NAME" >/dev/null
"$ENGINE" run -d --name "$SUPERVISOR" -p "127.0.0.1:$HOST_PORT:8099" \
    -v "$SCRIPTS/fake_supervisor.py:/fake_supervisor.py:ro${VOLOPT:+,Z}" \
    --entrypoint python3 "$IMAGE" /fake_supervisor.py >/dev/null
"$ENGINE" run -d --name "$NAME" --network "container:$SUPERVISOR" -v "$DATA:/data$VOLOPT" \
    -e SUPERVISOR_TOKEN=smoke-token -e SUPERVISOR_API=http://127.0.0.1:8800 "$IMAGE" >/dev/null
wait_for_health
mqtt=$("$ENGINE" exec "$NAME" jq -r '.mqtt | "\(.username)@\(.host):\(.port) \(.password_file)"' /data/config.json) \
    || fail "config.json is not readable with a Supervisor"
[ "$mqtt" = "smoke-addon@smoke-mosquitto:1885 /data/secrets/mqtt.pw" ] \
    || fail "mqtt login from the Supervisor is '$mqtt'"
[ "$("$ENGINE" exec "$NAME" cat /data/secrets/mqtt.pw)" = smoke-secret ] \
    || fail "mqtt.pw does not hold the password of the Supervisor"
ok "broker login comes from the Supervisor"

echo "all container smoke checks passed"
