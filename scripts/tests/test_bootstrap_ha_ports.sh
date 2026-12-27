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
    # Mit --target (HACS-Ports) entsteht nur der Ordner, nie ein Systempaket.
    target=""; prev=""
    for a in "$@"; do
      [ "$prev" = --target ] && target="$a"
      prev="$a"
    done
    if [ -n "$target" ]; then
      mkdir -p "$target"
      [ -n "${PIP_FAIL:-}" ] && exit 1
      printf '%s\n' "${FAKE_MARKER:-x}" > "$target/marker.txt"
      exit 0
    fi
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
cat > "$tmp/bin/fakesystemdrun" <<'SH'
#!/usr/bin/env bash
printf '%s\n' "$*" >> "$SYSTEMD_RUN_LOG"
case "${SMOKE_MODE:-ok}" in
  ok) echo "ok: 3 messages published"; exit 0 ;;
  network) echo "network error: timed out" >&2; exit 3 ;;
  *) echo "error: boom" >&2; exit 1 ;;
esac
SH
chmod +x "$tmp/bin/fakesystemdrun"
cat > "$tmp/bin/fakecleanup" <<'SH'
#!/usr/bin/env bash
printf 'cleanup %s\n' "$*" >> "$SYSTEMCTL_LOG"
[ -z "${CLEANUP_FAIL:-}" ] || { echo "cleanup failed: no MQTT connection" >&2; exit 1; }
SH
chmod +x "$tmp/bin/fakecleanup"
export EN_HA_CLEANUP="$tmp/bin/fakecleanup"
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
if stand.get("ports") != {"demo": {"version": "1.0.0", "wheel_sha256": wheel_sha,
                                   "unit": "energy-node-ha@demo.service"}}:
    sys.exit("installierter Stand falsch: %r" % stand)
PY

# Das Dashboard liest die Manifeste nur beim Start, Schritt 65 startet es vor 87.
dashboard_restart='systemctl try-restart energy-node-dashboard.service'
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  || fail "Dashboard nach neuem Port nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"

# --- zweiter Lauf: nichts aendert sich, kein pip, kein Neustart -------------
reset_logs
run
[ "$rc" = 0 ] || fail "zweiter Lauf: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "zweiter Lauf nicht ok" "$out"
grep -q '^pip install' "$PIP_LOG" && fail "zweiter Lauf hat pip install aufgerufen" "$(cat "$PIP_LOG")"
grep -q '^systemctl restart' "$SYSTEMCTL_LOG" && fail "zweiter Lauf hat neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  && fail "zweiter Lauf hat das Dashboard neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'systemctl enable energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "zweiter Lauf: Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"

# --- neue Kompatibilitaetsschicht: unveraenderter Port startet neu -----------
cp "$bundle/manifest.json" "$tmp/manifest.saved"
printf '{"arch": "arm64", "steps": [], "components": {"energy_node_common": "0.6.0"}}\n' \
  > "$state/installed-manifest.json"
printf '{"arch": "arm64", "steps": [], "components": {"energy_node_common": "0.6.1"}}\n' \
  > "$bundle/manifest.json"
reset_logs
run
[ "$rc" = 0 ] || fail "neue Schicht: Exit $rc" "$out"
grep -q '^pip install' "$PIP_LOG" && fail "neue Schicht hat den Port neu installiert" "$(cat "$PIP_LOG")"
grep -Fxq 'systemctl restart energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "neue Schicht: Port nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
cp "$tmp/manifest.saved" "$bundle/manifest.json"
rm "$state/installed-manifest.json"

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
export CLEANUP_FAIL=1
run
unset CLEANUP_FAIL
mv "$tmp/ports-away" "$ports"
[ "$rc" = 0 ] || fail "Abwahl: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Abwahl nicht ok" "$out"
grep -Fxq 'systemctl disable --now energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Dienst nicht gestoppt" "$(cat "$SYSTEMCTL_LOG")"
# Retained Themen erst nach dem Stoppen loeschen, ein Fehler bricht nichts ab.
grep -A1 -Fx 'systemctl disable --now energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  | grep -Fxq "cleanup demo --config $root/etc/energy-node/config.json" \
  || fail "Abwahl: MQTT-Themen nicht geloescht" "$(cat "$SYSTEMCTL_LOG")"
grep -q 'MQTT-Themen von Port demo' <<<"$out" || fail "Abwahl: Cleanup-Fehler nicht gemeldet" "$out"
grep -Fxq 'pip uninstall -y --break-system-packages energy-node-ha-demo' "$PIP_LOG" \
  || fail "Paket nicht entfernt" "$(cat "$PIP_LOG")"
[ -e "$root/etc/energy-node/manifests/ha_demo.json" ] && fail "Manifest blieb nach Abwahl"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  || fail "Abwahl: Dashboard nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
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

# --- Expertenports: Smoke-Test vor der Aktivierung --------------------------
export EN_HA_SMOKE="$tmp/bin/fakesmoke" SMOKE_LOG="$tmp/smoke.log"
cat > "$tmp/bin/fakesmoke" <<'SH'
#!/usr/bin/env bash
printf 'smoke %s\n' "$*" >> "$SMOKE_LOG"
case "${SMOKE_MODE:-ok}" in
  ok) echo "ok: 3 messages published"; exit 0 ;;
  missed) echo "ok: 3 messages published"
     echo "polling missed: coordinator:Gone" >&2; exit 0 ;;
  network) echo "network error: timed out" >&2; exit 3 ;;
  *) echo "error: boom" >&2
     echo "issue: https://github.com/Developer-Simon/energy-node-ha-ports/issues/new?title=xp" >&2
     exit 1 ;;
esac
SH
chmod +x "$tmp/bin/fakesmoke"

# mk_expert <devices.json-Inhalt>: Ablage expert/xp mit port.json, Wheel und Geraetedatei
mk_expert() {
  local d="$ports/expert/xp"
  mkdir -p "$d"
  printf 'xp wheel\n' > "$d/energy_node_ha_xp-1.0.0-py3-none-any.whl"
  printf '%s\n' "$1" > "$d/devices.json"
  python3 - "$d" <<'EOFPY'
import hashlib, json, pathlib, sys
d = pathlib.Path(sys.argv[1])
def sha(name):
    return hashlib.sha256((d / name).read_bytes()).hexdigest()
whl = "energy_node_ha_xp-1.0.0-py3-none-any.whl"
port = {
    "format": 1, "expert": True, "domain": "xp", "version": "1.0.0",
    "ha_version": "1.0.0", "requires_python": ">=3.8", "layer_min": "0.0",
    "wheel": {"filename": whl, "sha256": sha(whl)}, "deps": [],
    "manifest": {"domain": "xp", "ha_port": {"expert": True}},
    "devices_sha256": sha("devices.json"),
    "built": {"python": "3.12.8", "builder": "test", "arch": "arm64"},
}
(d / "port.json").write_text(json.dumps(port), encoding="utf-8")
EOFPY
}
select_expert() { printf '{"steps": {"87": true}, "ha_ports": [], "ha_ports_expert": ["xp"]}\n' > "$EN_SELECTION"; }
reset_smoke() { : > "$SMOKE_LOG"; }

# expert_port_smoke_ok_enables
mk_expert '[]'
select_expert
reset_logs
reset_smoke
SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "Expertport ok: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Expertport ok: kein ok-Marker" "$out"
grep -Fq -- "--find-links $ports/expert/xp " "$PIP_LOG" \
  || fail "Expertport: pip nicht auf expert/xp als Find-Links" "$(cat "$PIP_LOG")"
grep -Fq -- "$ports/expert/xp/energy_node_ha_xp-1.0.0-py3-none-any.whl" "$PIP_LOG" \
  || fail "Expertport: Wheel nicht aus expert/xp installiert" "$(cat "$PIP_LOG")"
grep -Fq -- "smoke xp --devices $root/home/pruef/devices/ha_xp_devices.json --ha-version 1.0.0 --timeout 60" "$SMOKE_LOG" \
  || fail "Expertport: Smoke-Aufruf falsch" "$(cat "$SMOKE_LOG")"
grep -Fq -- "--manifest $root/etc/energy-node/manifests/ha_xp.json" "$SMOKE_LOG" \
  || fail "Expertport: Smoke ohne Manifest" "$(cat "$SMOKE_LOG")"
grep -Fxq 'systemctl enable energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  || fail "Expertport ok: Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'systemctl restart energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  || fail "Expertport ok: Dienst nicht gestartet" "$(cat "$SYSTEMCTL_LOG")"
[ -f "$root/etc/energy-node/manifests/ha_xp.json" ] || fail "Expertport: Manifest fehlt"
[ -e "$root/home/pruef/devices/ha_xp_devices.schema.json" ] && fail "Expertport: Schema angelegt"
grep -Fxq 'Gerätedatei für xp aus dem Installer übernommen.' <<<"$out" \
  || fail "Expertport: Geraetedatei-Meldung fehlt" "$out"

# expert_port_smoke_network_enables_with_warning
select_expert
reset_logs
reset_smoke
SMOKE_MODE=network run
[ "$rc" = 0 ] || fail "Expertport Netz: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Expertport Netz: kein ok ohne Zusatz" "$out"
grep -Fxq 'Port xp aktiviert, der Test erreichte das Netz nicht.' <<<"$out" \
  || fail "Expertport Netz: Warnung fehlt" "$out"
grep -Fxq 'systemctl enable energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  || fail "Expertport Netz: Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"
# Unveraenderter Port und aktiver Dienst: wie bei kuratierten Ports kein Neustart.

# expert_port_smoke_fail_stays_disabled_and_step_ok
select_expert
reset_logs
reset_smoke
SMOKE_MODE=fail run
[ "$rc" = 0 ] || fail "Expertport Fehler: Exit $rc statt 0" "$out"
grep -Fxq '##STEP 87 ok 1 Expertenport(s) nicht aktiviert' <<<"$out" \
  || fail "Expertport Fehler: falscher Abschluss" "$out"
grep -Fq 'Fehlerbericht: https://github.com/Developer-Simon/energy-node-ha-ports/issues/new' <<<"$out" \
  || fail "Expertport Fehler: Fehlerbericht fehlt" "$out"
grep -Fxq 'systemctl disable --now energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  || fail "Expertport Fehler: Dienst nicht abgeschaltet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fq 'systemctl enable energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  && fail "Expertport Fehler: Dienst aktiviert" "$(cat "$SYSTEMCTL_LOG")"
grep -Fq 'systemctl restart energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  && fail "Expertport Fehler: Dienst gestartet" "$(cat "$SYSTEMCTL_LOG")"
python3 - "$state/ha-ports-installed.json" <<'EOFPY' || fail "Stand nach Fehler falsch"
import json, sys
stand = json.load(open(sys.argv[1], encoding="utf-8"))
entry = stand["ports"].get("xp", {})
if entry.get("expert") is not True or entry.get("smoke") != "failed":
    sys.exit("xp-Eintrag: %r" % entry)
EOFPY

# expert_port_devices_from_installer_only_when_changed
mk_expert '[1]'
select_expert
reset_logs
reset_smoke
SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "Geraetedatei Erstlauf: Exit $rc" "$out"
[ "$(cat "$root/home/pruef/devices/ha_xp_devices.json")" = "[1]" ] \
  || fail "Geraetedatei nicht aus dem Installer uebernommen" "$(cat "$root/home/pruef/devices/ha_xp_devices.json")"
printf '[2]\n' > "$root/home/pruef/devices/ha_xp_devices.json"
reset_logs
SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "Geraetedatei zweiter Lauf: Exit $rc" "$out"
[ "$(cat "$root/home/pruef/devices/ha_xp_devices.json")" = "[2]" ] \
  || fail "Geraetedatei unveraendert, aber ueberschrieben" "$(cat "$root/home/pruef/devices/ha_xp_devices.json")"
grep -Fq 'aus dem Installer übernommen' <<<"$out" \
  && fail "Geraetedatei unveraendert, aber Meldung" "$out"
mk_expert '[3]'
reset_logs
SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "Geraetedatei geaendert: Exit $rc" "$out"
[ "$(cat "$root/home/pruef/devices/ha_xp_devices.json")" = "[3]" ] \
  || fail "Geraetedatei geaendert, aber nicht uebernommen" "$(cat "$root/home/pruef/devices/ha_xp_devices.json")"

# expert_port_missed_polling_target_is_reported_and_enabled
select_expert
reset_logs
reset_smoke
SMOKE_MODE=missed run
[ "$rc" = 0 ] || fail "Verfehltes Ziel: Exit $rc" "$out"
grep -Fxq 'Port xp: Abfrage coordinator:Gone nicht gefunden, sie läuft im eigenen Takt.' <<<"$out" \
  || fail "Verfehltes Ziel: Hinweis fehlt" "$out"
grep -Fxq 'systemctl enable energy-node-ha@xp.service' "$SYSTEMCTL_LOG" \
  || fail "Verfehltes Ziel: Port nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"

# curated_port_no_smoke: kuratierte Ports laufen ohne Live-Test
rm -rf "$ports/expert"
select_ports '["demo"]'
reset_logs
reset_smoke
run
[ "$rc" = 0 ] || fail "kuratiert: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "kuratiert: kein ok-Marker" "$out"
[ -s "$SMOKE_LOG" ] && fail "kuratierter Port hat den Smoke-Test aufgerufen" "$(cat "$SMOKE_LOG")"

# --- HACS-Ports: eigener Ordner, Sandbox-Unit, Smoke nur ueber systemd-run ---
cp "$here/../../libs/energy_node_common/systemd/energy-node-ha-hacs@.service" "$bundle/ha/"
cp "$here/../../libs/energy_node_common/systemd/ha-hacs-sandbox.conf" "$bundle/ha/"
export EN_SYSTEMD_RUN="$tmp/bin/fakesystemdrun" SYSTEMD_RUN_LOG="$tmp/systemd-run.log"
hacs_unit="$root/etc/systemd/system/energy-node-ha-hacs@.service"

# mk_hacs <domain> <wheel-inhalt>: HACS-Port in expert/<domain> mit source in port.json
mk_hacs() {
  local dom="$1" d="$ports/expert/$1"
  mkdir -p "$d"
  printf '%s\n' "$2" > "$d/energy_node_ha_$dom-1.0.0-py3-none-any.whl"
  printf 'dep wheel\n' > "$d/dep_lib-1.0-py3-none-any.whl"
  printf '[]\n' > "$d/devices.json"
  python3 - "$d" "$dom" <<'EOFPY'
import hashlib, json, pathlib, sys
d = pathlib.Path(sys.argv[1])
dom = sys.argv[2]
def sha(name):
    return hashlib.sha256((d / name).read_bytes()).hexdigest()
whl = f"energy_node_ha_{dom}-1.0.0-py3-none-any.whl"
dep = "dep_lib-1.0-py3-none-any.whl"
port = {
    "format": 1, "expert": True, "domain": dom, "version": "1.0.0",
    "ha_version": "1.0.0", "requires_python": ">=3.8", "layer_min": "0.0",
    "wheel": {"filename": whl, "sha256": sha(whl)},
    "deps": [{"name": "dep-lib", "version": "1.0", "filename": dep, "sha256": sha(dep)}],
    "manifest": {"domain": dom, "ha_port": {"expert": True}},
    "devices_sha256": sha("devices.json"),
    "built": {"python": "3.13.1", "builder": "test", "arch": "arm64"},
    "source": {"kind": "hacs", "repo": "owner/name", "listed": True, "commit": "a" * 40},
}
(d / "port.json").write_text(json.dumps(port), encoding="utf-8")
EOFPY
}
# hacs_config <password_file>: config.json mit Geraete- und Passwortpfad
hacs_config() {
  printf '{"paths": {"devices_dir": "%s"}, "mqtt": {"password_file": "%s"}, "services": {}}\n' \
    "$root/home/pruef/devices" "$1" > "$root/etc/energy-node/config.json"
}
select_expert_list() { printf '{"steps": {"87": true}, "ha_ports": [], "ha_ports_expert": %s}\n' "$1" > "$EN_SELECTION"; }
reset_sysd() { : > "$SYSTEMD_RUN_LOG"; }

# hacs_port_renders_sandbox_unit, hacs_port_smoke_via_systemd_run_only,
# hacs_port_installs_into_own_folder_not_system: erster Lauf, frischer Ordner
hacs_config "$tmp/mqtt.pw"
mk_hacs hk v1
select_expert_list '["hk"]'
rm -rf "$root/opt"
reset_logs; reset_smoke; reset_sysd
FAKE_MARKER=v1 SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "HACS erster Lauf: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "HACS erster Lauf: kein ok-Marker" "$out"

[ -f "$hacs_unit" ] || fail "HACS: Sandbox-Unit fehlt"
grep -Fxq 'DynamicUser=yes' "$hacs_unit" || fail "HACS: DynamicUser fehlt" "$(cat "$hacs_unit")"
grep -Fxq 'Environment=PYTHONPATH=/opt/energy-node-ha-hacs/%i' "$hacs_unit" \
  || fail "HACS: PYTHONPATH fehlt" "$(cat "$hacs_unit")"
grep -Fxq "LoadCredential=mqtt-password:$tmp/mqtt.pw" "$hacs_unit" \
  || fail "HACS: Passwort-Credential fehlt" "$(cat "$hacs_unit")"
grep -Fxq "LoadCredential=devices:$root/home/pruef/devices/ha_%i_devices.json" "$hacs_unit" \
  || fail "HACS: Geraete-Credential fehlt" "$(cat "$hacs_unit")"
grep -Fq '@SANDBOX@' "$hacs_unit" && fail "HACS: @SANDBOX@ blieb in der Unit"
grep -Fq '@DEVICES_DIR@' "$hacs_unit" && fail "HACS: @DEVICES_DIR@ blieb in der Unit"
grep -Fq 'Schritt 87 ersetzt' "$hacs_unit" && fail "HACS: Kommentare der Sandbox in der Unit"
# Der Ausdruck steht woertlich in der Unit, systemd setzt ihn ein.
# shellcheck disable=SC2016
grep -Fq -- '--mqtt-password-file ${CREDENTIALS_DIRECTORY}/mqtt-password' "$hacs_unit" \
  || fail "HACS: ExecStart ohne Passwortdatei" "$(cat "$hacs_unit")"
grep -Fxq 'systemctl enable energy-node-ha-hacs@hk.service' "$SYSTEMCTL_LOG" \
  || fail "HACS: Dienst nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"

[ -s "$SMOKE_LOG" ] && fail "HACS: Smoke-Seam wurde benutzt" "$(cat "$SMOKE_LOG")"
grep -Fq -- '-p DynamicUser=yes' "$SYSTEMD_RUN_LOG" || fail "HACS: systemd-run ohne DynamicUser" "$(cat "$SYSTEMD_RUN_LOG")"
grep -Fq -- '-p ProtectSystem=strict' "$SYSTEMD_RUN_LOG" || fail "HACS: systemd-run ohne ProtectSystem" "$(cat "$SYSTEMD_RUN_LOG")"
grep -Fq -- '-p Environment=PYTHONPATH=/opt/energy-node-ha-hacs/hk' "$SYSTEMD_RUN_LOG" \
  || fail "HACS: systemd-run ohne PYTHONPATH" "$(cat "$SYSTEMD_RUN_LOG")"
grep -Fq 'energy_node_common.ha.smoke hk' "$SYSTEMD_RUN_LOG" || fail "HACS: Smoke-Aufruf fehlt" "$(cat "$SYSTEMD_RUN_LOG")"
grep -Fq -- '--hacs-repo owner/name' "$SYSTEMD_RUN_LOG" \
  || fail "HACS: Smoke ohne Repo fuer den Fehlerbericht" "$(cat "$SYSTEMD_RUN_LOG")"

grep -q '^pip install' "$PIP_LOG" || fail "HACS: kein pip install" "$(cat "$PIP_LOG")"
grep '^pip install' "$PIP_LOG" | grep -vq -- '--target' \
  && fail "HACS: pip install ohne --target" "$(cat "$PIP_LOG")"
grep -Fq -- '--no-deps' "$PIP_LOG" || fail "HACS: ohne --no-deps" "$(cat "$PIP_LOG")"
[ -e "$PIP_STATE/energy-node-ha-hk" ] && fail "HACS: Systempaket installiert"
[ "$(cat "$root/opt/energy-node-ha-hacs/hk/marker.txt")" = v1 ] || fail "HACS: Ordner fehlt"
[ -e "$root/opt/energy-node-ha-hacs/hk.new" ] && fail "HACS: .new bleibt zurueck"
[ "$(stat -c %a "$root/opt/energy-node-ha-hacs/hk")" = 755 ] || fail "HACS: Ordnerrechte nicht 755"
[ "$(stat -c %a "$root/opt/energy-node-ha-hacs/hk/marker.txt")" = 644 ] || fail "HACS: Dateirechte nicht 644"

# hacs_port_no_password_file_drops_credential
hacs_config ""
reset_logs; reset_sysd; reset_smoke
SMOKE_MODE=ok run
[ "$rc" = 0 ] || fail "HACS ohne Passwortdatei: Exit $rc" "$out"
grep -Fq 'LoadCredential=mqtt-password' "$hacs_unit" && fail "HACS ohne Passwortdatei: Credential geblieben"
grep -Fq -- '--mqtt-password-file' "$hacs_unit" && fail "HACS ohne Passwortdatei: Flag geblieben"
grep -Fq 'LoadCredential=devices:' "$hacs_unit" || fail "HACS ohne Passwortdatei: Geraete-Credential fehlt"
grep -Fq 'mqtt-password' "$SYSTEMD_RUN_LOG" && fail "HACS ohne Passwortdatei: systemd-run mit Passwort" "$(cat "$SYSTEMD_RUN_LOG")"
hacs_config "$tmp/mqtt.pw"

# hacs_port_failed_pip_keeps_old_folder
mk_hacs hk v2
reset_logs; reset_sysd; reset_smoke
PIP_FAIL=1 FAKE_MARKER=v2 SMOKE_MODE=ok run
[ "$rc" = 1 ] || fail "HACS pip-Fehler: Exit $rc statt 1" "$out"
grep -Fxq '##STEP 87 fail HA_PORT_INSTALL_FAILED' <<<"$out" \
  || fail "HACS pip-Fehler: falscher Fehlercode" "$out"
[ "$(cat "$root/opt/energy-node-ha-hacs/hk/marker.txt")" = v1 ] \
  || fail "HACS pip-Fehler: alter Ordner ersetzt" "$(cat "$root/opt/energy-node-ha-hacs/hk/marker.txt")"
[ -e "$root/opt/energy-node-ha-hacs/hk.new" ] && fail "HACS pip-Fehler: .new bleibt zurueck"
mk_hacs hk v1

# hacs_port_remove_deletes_folder
select_expert_list '[]'
reset_logs; reset_sysd; reset_smoke
run
[ "$rc" = 0 ] || fail "HACS Abwahl: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "HACS Abwahl: kein ok-Marker" "$out"
[ -e "$root/opt/energy-node-ha-hacs/hk" ] && fail "HACS Abwahl: Ordner blieb"
grep -Fxq 'systemctl disable --now energy-node-ha-hacs@hk.service' "$SYSTEMCTL_LOG" \
  || fail "HACS Abwahl: Dienst nicht gestoppt" "$(cat "$SYSTEMCTL_LOG")"
grep -q 'uninstall' "$PIP_LOG" && fail "HACS Abwahl: pip uninstall aufgerufen" "$(cat "$PIP_LOG")"

# port_switch_core_to_hacs_disables_old_unit: demo laeuft als Kernport
select_ports '["demo"]'
reset_logs; reset_sysd; reset_smoke
run
[ "$rc" = 0 ] || fail "Vorbereitung Kernport demo: Exit $rc" "$out"
mk_hacs demo "demo hacs wheel"
select_expert_list '["demo"]'
reset_logs; reset_sysd; reset_smoke
run
[ "$rc" = 0 ] || fail "Wechsel Kern zu HACS: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Wechsel Kern zu HACS: kein ok-Marker" "$out"
grep -Fxq 'systemctl disable --now energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Wechsel Kern zu HACS: alte Unit nicht gestoppt" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq 'pip uninstall -y --break-system-packages energy-node-ha-demo' "$PIP_LOG" \
  || fail "Wechsel Kern zu HACS: Systempaket nicht entfernt" "$(cat "$PIP_LOG")"
grep -Fxq 'systemctl enable energy-node-ha-hacs@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Wechsel Kern zu HACS: neue Unit nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"
[ "$(cat "$root/opt/energy-node-ha-hacs/demo/marker.txt")" = x ] \
  || fail "Wechsel Kern zu HACS: Ordner fehlt"

# port_switch_hacs_to_core_removes_folder: zurueck auf den Kernport
select_ports '["demo"]'
reset_logs; reset_sysd; reset_smoke
run
[ "$rc" = 0 ] || fail "Wechsel HACS zu Kern: Exit $rc" "$out"
grep -Fxq '##STEP 87 ok' <<<"$out" || fail "Wechsel HACS zu Kern: kein ok-Marker" "$out"
grep -Fxq 'systemctl disable --now energy-node-ha-hacs@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Wechsel HACS zu Kern: HACS-Unit nicht gestoppt" "$(cat "$SYSTEMCTL_LOG")"
[ -e "$root/opt/energy-node-ha-hacs/demo" ] && fail "Wechsel HACS zu Kern: Ordner blieb"
grep '^pip install' "$PIP_LOG" | grep -q 'energy_node_ha_demo' \
  || fail "Wechsel HACS zu Kern: kein Systempaket installiert" "$(cat "$PIP_LOG")"
grep '^pip install' "$PIP_LOG" | grep -q -- '--target' \
  && fail "Wechsel HACS zu Kern: Kernport mit --target" "$(cat "$PIP_LOG")"
grep -Fxq 'systemctl enable energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Wechsel HACS zu Kern: Kern-Unit nicht aktiviert" "$(cat "$SYSTEMCTL_LOG")"

# --- Abrufraten: Vorgaben aus dem Manifest landen in services.ha_demo ------------
# set_polling <polling-json|null>: Katalog mit neuem Manifest, neu signiert.
set_polling() {
  python3 - "$ports/catalog.json" "$1" <<'PY'
import json, sys
path, polling = sys.argv[1], json.loads(sys.argv[2])
cat = json.load(open(path, encoding="utf-8"))
manifest = {"domain": "demo"}
if polling is not None:
    manifest.update({"poll_floor_s": 60, "polling": polling})
cat["ports"][0]["manifest"] = manifest
open(path, "w", encoding="utf-8").write(json.dumps(cat, indent=2))
PY
  openssl pkeyutl -sign -inkey "$tmp/sign.key" -rawin \
    -in "$ports/catalog.json" -out "$ports/catalog.json.sig"
}
read_section() {
  python3 -c 'import json, sys; print(json.dumps(json.load(open(sys.argv[1], encoding="utf-8"))["services"]["ha_demo"]))' \
    "$root/etc/energy-node/config.json"
}
rates_5min='{"interval": {"default_s": 300, "targets": ["coordinator:*"]}, "diagnostic": {"default_multiplier": 12, "targets": ["coordinator:*"]}}'
rates_10min='{"interval": {"default_s": 600, "targets": ["coordinator:*"]}, "diagnostic": {"default_multiplier": 12, "targets": ["coordinator:*"]}}'

# Vorbereitung: Port abwaehlen, dann mit Raten wieder waehlen. Den Expertenordner
# aus dem HACS-Szenario weg, sonst gilt demo im Stand als Expertenport.
rm -rf "$ports/expert/demo"
select_ports '[]'
reset_logs
run
[ "$rc" = 0 ] || fail "Raten: Abwahl Vorbereitung: Exit $rc" "$out"
set_polling "$rates_5min"
select_ports '["demo"]'
reset_logs
run
[ "$rc" = 0 ] || fail "Raten: Erstinstallation: Exit $rc" "$out"
[ "$(read_section)" = '{"service_id": "ha_demo", "poll_interval_s": 300, "diagnostic_poll_multiplier": 12}' ] \
  || fail "Raten: Vorgaben nicht in config.json" "$(read_section)"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  || fail "Raten: Dashboard nach Erstinstallation nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"

# neue Rate im Manifest, gleiches Wheel: Port startet neu, Wheel bleibt
set_polling "$rates_10min"
reset_logs
run
[ "$rc" = 0 ] || fail "Raten: neue Rate: Exit $rc" "$out"
grep -q '^pip install' "$PIP_LOG" && fail "Raten: neue Rate hat das Wheel neu installiert" "$(cat "$PIP_LOG")"
grep -Fxq 'systemctl restart energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Raten: neue Rate: Port nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  || fail "Raten: neue Rate: Dashboard nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
# Der Nutzerwert bleibt, nur fehlende Felder bekommen die Vorgabe.
grep -Fq '"poll_interval_s": 300' <<<"$(read_section)" \
  || fail "Raten: vorhandener Wert ueberschrieben" "$(read_section)"

# gleiche Rate noch einmal: kein Neustart, kein Dashboard-Neustart
reset_logs
run
[ "$rc" = 0 ] || fail "Raten: unveraendert: Exit $rc" "$out"
grep -q '^systemctl restart' "$SYSTEMCTL_LOG" && fail "Raten: unveraenderte Rate hat neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  && fail "Raten: unveraenderte Rate hat das Dashboard neu gestartet" "$(cat "$SYSTEMCTL_LOG")"

# Manifest ohne polling: beide Felder fliegen aus dem Abschnitt, Port startet neu
set_polling null
reset_logs
run
[ "$rc" = 0 ] || fail "Raten: ohne polling: Exit $rc" "$out"
[ "$(read_section)" = '{"service_id": "ha_demo"}' ] || fail "Raten: Felder nicht entfernt" "$(read_section)"
grep -Fxq 'systemctl restart energy-node-ha@demo.service' "$SYSTEMCTL_LOG" \
  || fail "Raten: ohne polling: Port nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"
grep -Fxq "$dashboard_restart" "$SYSTEMCTL_LOG" \
  || fail "Raten: ohne polling: Dashboard nicht neu gestartet" "$(cat "$SYSTEMCTL_LOG")"

echo "OK: $(basename "$0")"
