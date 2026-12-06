#!/usr/bin/env bash
# Test for scripts/bootstrap/87-ha-ports.sh
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
script="$here/../bootstrap/87-ha-ports.sh"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# --- Fakes: pip und systemctl bleiben im Sandkasten -------------------------
mkdir -p "$tmp/bin" "$tmp/pip-state"
cat > "$tmp/bin/fakepip" <<'SH'
#!/usr/bin/env bash
printf 'pip %s\n' "$*" >> "$PIP_LOG"
name="${@: -1}"
case "$1" in
  install)
    # Das Wheel ist das letzte Argument, sein Dateiname nennt den Paketnamen.
    base="$(basename -- "$name")"
    pkg="${base%%-*}"
    touch "$PIP_STATE/${pkg//_/-}"
    ;;
  show) [ -e "$PIP_STATE/$name" ] ;;
  uninstall) rm -f "$PIP_STATE/$name" ;;
esac
SH
chmod +x "$tmp/bin/fakepip"
cat > "$tmp/bin/systemctl" <<'SH'
#!/usr/bin/env bash
printf 'systemctl %s\n' "$*" >> "$SYSTEMCTL_LOG"
exit 0
SH
chmod +x "$tmp/bin/systemctl"
export PATH="$tmp/bin:$PATH"
export PIP_LOG="$tmp/pip.log" PIP_STATE="$tmp/pip-state" SYSTEMCTL_LOG="$tmp/systemctl.log"

# --- Test-Bundle mit eigenem Schluessel --------------------------------------
bundle="$tmp/bundle"
mkdir -p "$bundle/bootstrap/keys" "$bundle/ha"
openssl genpkey -algorithm ed25519 -out "$tmp/sign.key" 2>/dev/null
openssl pkey -in "$tmp/sign.key" -pubout \
  -out "$bundle/bootstrap/keys/ha_ports_signing_key.pub.pem" 2>/dev/null
printf '[Service]\nUser=energynode\nWorkingDirectory=/home/energynode/ha\n' \
  > "$bundle/ha/energy-node-ha@.service"
printf '{"version": "v1.0.0", "arch": "arm64", "steps": []}\n' > "$bundle/manifest.json"

# --- Katalog Format 2 mit einem Port "demo" und einer Abhaengigkeit ----------
state="$tmp/state"
ports="$state/ha-ports"
mkdir -p "$ports"
printf 'demo wheel\n' > "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl"
printf 'dep wheel\n' > "$ports/dep_lib-1.0-py3-none-any.whl"
cat > "$tmp/mkcatalog.py" <<'PY'
import hashlib, json, pathlib, sys
ports = pathlib.Path(sys.argv[1])
def sha(name):
    return hashlib.sha256((ports / name).read_bytes()).hexdigest()
port_wheel = "energy_node_ha_demo-1.0.0-py3-none-any.whl"
dep_wheel = "dep_lib-1.0-py3-none-any.whl"
catalog = {
    "format": 2, "tag": "v1.0.0-ha", "ha_version": "1.0.0",
    "layer": {"ref": "main", "layer_min": "0.0"},
    "ports": [{
        "domain": "demo", "package": "energy-node-ha-demo", "version": "1.0.0",
        "requires_python": ">=3.8", "layer_min": "0.0",
        "manifest": {"domain": "demo"}, "schema": {"type": "object"},
        "wheel": {"filename": port_wheel, "url": "", "sha256": sha(port_wheel)},
        "arches": {"arm64": [{"name": "dep-lib", "version": "1.0", "filename": dep_wheel,
                              "url": "", "sha256": sha(dep_wheel)}]},
    }],
}
(ports / "catalog.json").write_text(json.dumps(catalog, indent=2), encoding="utf-8")
PY
python3 "$tmp/mkcatalog.py" "$ports"
openssl pkeyutl -sign -inkey "$tmp/sign.key" -rawin \
  -in "$ports/catalog.json" -out "$ports/catalog.json.sig"
cp "$ports/catalog.json" "$tmp/catalog.good"
cp "$ports/catalog.json.sig" "$tmp/catalog.sig.good"
cp "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl" "$tmp/wheel.good"

# --- Zielsystem ------------------------------------------------------------
root="$tmp/root"
mkdir -p "$root/etc/energy-node"
printf '{"mqtt": {}, "services": {"battery_soc": {"enabled": true}}}\n' \
  > "$root/etc/energy-node/config.json"

export EN_STATE_DIR="$state" EN_ROOT="$root" EN_BUNDLE_DIR="$bundle"
export EN_BUNDLE_VERSION=v1.0.0 EN_SUDO="" EN_TARGET_BASE=/home/pruef EN_TARGET_USER=pruef
export EN_SELECTION="$state/selection.json" EN_PIP="$tmp/bin/fakepip"

select_ports() { printf '{"steps": {"87": true}, "ha_ports": %s}\n' "$1" > "$EN_SELECTION"; }
reset_logs() { : > "$PIP_LOG"; : > "$SYSTEMCTL_LOG"; }
run() { rc=0; out="$(bash "$script")" || rc=$?; }

# --- ohne Auswahl und ohne Ports: Schritt wird uebersprungen ---------------
select_ports '[]'
reset_logs
run
[ "$rc" = 0 ] || fail "leere Auswahl: Exit $rc" "$out"
grep -Fxq '##STEP 87 skip keine Ports gewählt' <<<"$out" \
  || fail "leere Auswahl nicht uebersprungen" "$out"
[ -s "$PIP_LOG" ] && fail "leere Auswahl hat pip aufgerufen" "$(cat "$PIP_LOG")"

# --- Erstinstallation --------------------------------------------------------
select_ports '["demo"]'
reset_logs
run
[ "$rc" = 0 ] || fail "Erstinstallation: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "kein ok-Marker" "$out"
grep -q '^pip install .*energy_node_ha_demo' "$PIP_LOG" \
  || fail "Port nicht per pip installiert" "$(cat "$PIP_LOG")"
grep -q -- '--no-index' "$PIP_LOG" || fail "ohne --no-index" "$(cat "$PIP_LOG")"
grep -q -- '--break-system-packages' "$PIP_LOG" \
  || fail "ohne --break-system-packages" "$(cat "$PIP_LOG")"
grep -q -- '--upgrade\|--ignore-installed' "$PIP_LOG" \
  && fail "Port-pip mit --upgrade oder --ignore-installed" "$(cat "$PIP_LOG")"
grep -Fxq 'systemctl daemon-reload' "$SYSTEMCTL_LOG" || fail "kein daemon-reload" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'systemctl enable energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'systemctl restart energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Dienst bei Erstinstallation nicht gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'User=pruef' "$root/etc/systemd/system/energy-node-ha@.service" \
  || fail "Unit nicht fuer den Zielbenutzer gerendert" "$(cat "$root/etc/systemd/system/energy-node-ha@.service")"
[ -f "$root/etc/energy-node/manifests/ha_demo.json" ] || fail "Manifest fehlt"
[ -f "$root/home/pruef/devices/ha_demo_devices.schema.json" ] || fail "Schema fehlt"
[ "$(cat "$root/home/pruef/devices/ha_demo_devices.json")" = "[]" ] || fail "Geraetedatei nicht []"

python3 - "$root/etc/energy-node/config.json" "$state/ha-ports-installed.json" \
    "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl" <<'PY' || fail "Config oder Stand falsch"
import hashlib, json, sys
cfg = json.load(open(sys.argv[1], encoding="utf-8"))
stand = json.load(open(sys.argv[2], encoding="utf-8"))
wheel_sha = hashlib.sha256(open(sys.argv[3], "rb").read()).hexdigest()
if cfg.get("services", {}).get("ha_demo") != {"service_id": "ha_demo"}:
    sys.exit("services.ha_demo fehlt: %r" % cfg.get("services"))
if cfg["services"].get("battery_soc") != {"enabled": True} or cfg.get("mqtt") != {}:
    sys.exit("andere Config-Abschnitte veraendert")
if stand.get("catalog_tag") != "v1.0.0-ha":
    sys.exit("catalog_tag falsch: %r" % stand)
if stand.get("ports") != {"demo": {"version": "1.0.0", "wheel_sha256": wheel_sha}}:
    sys.exit("installierter Stand falsch: %r" % stand)
PY

# --- zweiter Lauf: nichts aendert sich, kein pip, kein Neustart -------------
reset_logs
run
[ "$rc" = 0 ] || fail "zweiter Lauf: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "zweiter Lauf nicht ok" "$out"
grep -q '^pip install' "$PIP_LOG" && fail "zweiter Lauf hat pip install aufgerufen" "$(cat "$PIP_LOG")"
grep -q '^systemctl restart' "$SYSTEMCTL_LOG" && fail "zweiter Lauf hat neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'systemctl enable energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "zweiter Lauf: Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"

# --- neu gebautes Wheel mit gleicher Version: erst deinstallieren, dann installieren
printf 'demo wheel v2\n' > "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl"
python3 "$tmp/mkcatalog.py" "$ports"
openssl pkeyutl -sign -inkey "$tmp/sign.key" -rawin \
  -in "$ports/catalog.json" -out "$ports/catalog.json.sig"
select_ports '["demo"]'
reset_logs
run
[ "$rc" = 0 ] || fail "geaendertes Wheel: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "geaendertes Wheel nicht ok" "$out"
u="$(grep -n '^pip uninstall -y --break-system-packages energy-node-ha-demo$' "$PIP_LOG" | cut -d: -f1 || true)"
i="$(grep -n '^pip install .*energy_node_ha_demo' "$PIP_LOG" | cut -d: -f1 || true)"
if [ -z "$u" ] || [ -z "$i" ] || [ "$u" -ge "$i" ]; then
  fail "geaendertes Wheel: uninstall fehlt oder steht nach install" "$(cat "$PIP_LOG")"
fi
grep -q 'dep' "$PIP_LOG" && fail "Abhaengigkeit wurde angefasst" "$(cat "$PIP_LOG")"
cp "$tmp/catalog.good" "$ports/catalog.json"
cp "$tmp/catalog.sig.good" "$ports/catalog.json.sig"
cp "$tmp/wheel.good" "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl"

# --- Abwahl ohne ha-ports/-Ordner: Dienst aus, Paket weg, Manifest und Schema weg
select_ports '[]'
mv "$ports" "$tmp/ports-away"
reset_logs
run
mv "$tmp/ports-away" "$ports"
[ "$rc" = 0 ] || fail "Abwahl: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Abwahl nicht ok" "$out"
grep -Fxq 'systemctl disable --now energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Dienst nicht gestoppt" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'pip uninstall -y --break-system-packages energy-node-ha-demo' "$PIP_LOG" \
  || fail "Paket nicht entfernt" "$(cat "$PIP_LOG")"
[ -e "$root/etc/energy-node/manifests/ha_demo.json" ] && fail "Manifest blieb nach Abwahl"
[ -e "$root/home/pruef/devices/ha_demo_devices.schema.json" ] && fail "Schema blieb nach Abwahl"
[ -f "$root/home/pruef/devices/ha_demo_devices.json" ] || fail "Geraetedatei nach Abwahl weg"
python3 - "$root/etc/energy-node/config.json" "$state/ha-ports-installed.json" <<'PY' \
  || fail "Config oder Stand nach Abwahl falsch"
import json, sys
cfg = json.load(open(sys.argv[1], encoding="utf-8"))
stand = json.load(open(sys.argv[2], encoding="utf-8"))
if cfg["services"].get("ha_demo") != {"service_id": "ha_demo"}:
    sys.exit("Config-Abschnitt nach Abwahl entfernt")
if stand.get("ports") != {}:
    sys.exit("Stand nach Abwahl nicht leer: %r" % stand)
PY

# --- Signatur nach Byte-Aenderung ungueltig: kein pip -----------------------
select_ports '["demo"]'
printf ' ' >> "$ports/catalog.json"
reset_logs
run
[ "$rc" = 1 ] || fail "manipulierter Katalog: Exit $rc statt 1" "$out"
grep -Fxq '##STEP 87 fail HA_PORTS_CATALOG_INVALID' <<<"$out" \
  || fail "kein Fehler HA_PORTS_CATALOG_INVALID" "$out"
[ -s "$PIP_LOG" ] && fail "manipulierter Katalog hat pip aufgerufen" "$(cat "$PIP_LOG")"
cp "$tmp/catalog.good" "$ports/catalog.json"

# --- falsche Wheel-Pruefsumme: kein pip ------------------------------------
printf 'kaputt\n' > "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl"
reset_logs
run
[ "$rc" = 1 ] || fail "falsche Pruefsumme: Exit $rc statt 1" "$out"
grep -Fxq '##STEP 87 fail HA_PORT_WHEEL_INVALID' <<<"$out" \
  || fail "kein Fehler HA_PORT_WHEEL_INVALID" "$out"
[ -s "$PIP_LOG" ] && fail "falsche Pruefsumme hat pip aufgerufen" "$(cat "$PIP_LOG")"
cp "$tmp/wheel.good" "$ports/energy_node_ha_demo-1.0.0-py3-none-any.whl"

echo "OK: $(basename "$0")"
