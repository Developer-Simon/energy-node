#!/usr/bin/env bash
#
# Faehrt die gesamte Bootstrap-Kette zweimal und prueft, dass der zweite
# Lauf nichts mehr tut (Abnahmekriterium 3).
#
# Alle Systemkommandos sind Attrappen; bewiesen wird Idempotenz und
# Verdrahtung, nicht das Verhalten auf echtem Raspberry Pi OS.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
scripts="$(cd "$here/.." && pwd)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fail() { echo "FAIL: $1"; [ -n "${2:-}" ] && printf '%s\n' "$2"; exit 1; }

# Gebaut wird fuer die Architektur und den Interpreter, unter denen dieser
# Test laeuft - 50-python-deps.sh prueft beides gegen das Manifest und
# braeche sonst mit ARCH_MISMATCH ab.
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  armv6l|armv7l) arch=armv6 ;;
  *) fail "unbekannte Testarchitektur: $(uname -m)" ;;
esac
minor="$(python3 -c 'import sys; print("%d.%d" % sys.version_info[:2])')"

# --- Attrappen fuer alles, was das System anfasst -------------------------
mkdir -p "$tmp/bin"
# shellcheck disable=SC1091
source "$here/lib/fake_system_commands.sh"
install_fake_system_commands "$tmp/bin"
cat > "$tmp/bin/fakepip" <<'SH'
#!/usr/bin/env bash
printf 'pip %s\n' "$*" >> "$CMD_LOG"
exit 0
SH
chmod +x "$tmp/bin/fakepip"
# Schritt 89 spricht den Broker an (example_apply.py publish). In der Kette
# laeuft kein Broker, also ersetzt diese Attrappe den Aufruf.
cat > "$tmp/bin/fake-example-publish" <<'SH'
#!/usr/bin/env bash
cat > /dev/null
printf 'example-publish %s\n' "$*" >> "$CMD_LOG"
exit 0
SH
chmod +x "$tmp/bin/fake-example-publish"
export EN_EXAMPLE_PUBLISH_CMD="$tmp/bin/fake-example-publish"
# apt-mark gehoert zu den Schritten 40 und 70 (hold, unhold); ohne Attrappe
# wuerde das echte Programm auf dem Testrechner laufen.
cat > "$tmp/bin/apt-mark" <<'SH'
#!/usr/bin/env bash
printf 'apt-mark %s\n' "$*" >> "$CMD_LOG"
exit 0
SH
chmod +x "$tmp/bin/apt-mark"
export PATH="$tmp/bin:$PATH" CMD_LOG="$tmp/cmd.log"

# --- Bundle bauen, ohne Netz und ohne Go ----------------------------------
printf '#!/bin/sh\n' > "$tmp/fake-dashboard"

bash "$scripts/build/make_bundle.sh" \
  --arch "$arch" --python-minor "$minor" \
  --user pruef --base /home/pruef --out "$tmp/dist" \
  --dashboard-binary "$tmp/fake-dashboard" \
  --skip-wheels >"$tmp/build.log" 2>&1 \
  || fail "Bundle-Bau scheiterte" "$(cat "$tmp/build.log")"

bundle="$tmp/bundle"
mkdir -p "$bundle"
tar -xzf "$(find "$tmp/dist" -maxdepth 1 -name 'energy-node-*.tar.gz' | head -n 1)" -C "$bundle"
# --skip-wheels laesst wheels/ leer; 50-python-deps.sh verlangt aber
# mindestens ein Rad. Geprueft wird hier die Verdrahtung, nicht pip - ein
# Platzhalter genuegt und haelt den Test netzfrei.
rm -f "$bundle/wheels/LEER"
printf 'platzhalter\n' > "$bundle/wheels/energy_node_common-0.0.0-py3-none-any.whl"

# Schritte 40 und 70 installieren die gepinnten .deb aus EN_STATE_DIR/packages.
# Echte Pakete sind zu gross fuer den Test; also bekommt jedes Paket eine kleine
# Attrappe, und die Pruefsumme im Test-Manifest (manifest.packages) passt zu ihr.
# Das Manifest ist eine Kopie aus dem eigenen Test-Bundle, die Signatur wird
# hier nicht geprueft (Schritte nutzen --target-only).
python3 - "$bundle/manifest.json" "$tmp/state/packages" <<'PY'
import hashlib, json, pathlib, sys
manifest_path = pathlib.Path(sys.argv[1])
packages_dir = pathlib.Path(sys.argv[2])
manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
packages_dir.mkdir(parents=True, exist_ok=True)
for name, entry in sorted(manifest["packages"].items()):
    payload = ("Attrappe fuer das Paket %s\n" % name).encode("utf-8")
    (packages_dir / entry["file"]).write_bytes(payload)
    entry["sha256"] = hashlib.sha256(payload).hexdigest()
manifest_path.write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
PY

# Schritt 40 richtet den apt-Quelleintrag nach VERSION_CODENAME aus der
# os-release unterhalb von EN_ROOT ein (die des Testrechners bleibt aussen vor).
mkdir -p "$tmp/root/etc"
printf 'VERSION_CODENAME=bookworm\n' > "$tmp/root/etc/os-release"
# Schritt 67 braucht eine Kennung fuer den Hotspot-Namen, wenn kein WLAN-Geraet
# da ist (der Testrechner hat keins unter EN_SYSFS).
printf 'a1b2c3d4e5f60718a9b0c1d2e3f40516\n' > "$tmp/root/etc/machine-id"

printf 'geheim\n' > "$tmp/mqtt.pw"; chmod 600 "$tmp/mqtt.pw"
printf 'geheim\n' > "$tmp/admin.pw"; chmod 600 "$tmp/admin.pw"

export EN_BUNDLE_DIR="$bundle" EN_STATE_DIR="$tmp/state" EN_ROOT="$tmp/root"
export EN_SUDO="" EN_TARGET_BASE=/home/pruef EN_TARGET_USER=pruef
export EN_PIP="$tmp/bin/fakepip" EN_TAILSCALE_LOGIN_WAIT=1
EN_BUNDLE_VERSION="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["version"])' \
  "$bundle/manifest.json")"
export EN_BUNDLE_VERSION

# Opt-in-Schritte (Manifest-Vorgabe "aus", z. B. 35) laufen nur mit
# ausdruecklicher Zustimmung. Ohne Auswahl wuerden sie hier uebersprungen und
# blieben in der Kette ungeprueft: also fuer jeden von ihnen zustimmen. Alle
# anderen optionalen Schritte gelten weiter als "an" (nicht genannt).
python3 - "$bundle/manifest.json" "$EN_STATE_DIR/selection.json" <<'PY'
import json, pathlib, sys
manifest = json.load(open(sys.argv[1], encoding="utf-8"))
steps = {e["id"]: True for e in manifest["steps"] if e.get("optional") and not e.get("default", True)}
path = pathlib.Path(sys.argv[2])
path.parent.mkdir(parents=True, exist_ok=True)
path.write_text(json.dumps({"steps": steps}) + "\n", encoding="utf-8")
PY

# Die Schrittliste kommt aus dem Manifest - nicht aus einer Kopie hier.
mapfile -t STEP_IDS < <(python3 -c '
import json, sys
data = json.load(open(sys.argv[1]))
for entry in sorted(data["steps"], key=lambda e: e["id"]):
    print(entry["id"])
' "$bundle/manifest.json")
[ "${#STEP_IDS[@]}" -ge 13 ] || fail "Schrittliste zu kurz" "${STEP_IDS[*]}"

script_for() {
  local id="$1" match
  match="$(find "$bundle/bootstrap" -maxdepth 1 -name "${id}-*.sh" | head -n 1)"
  [ -n "$match" ] || fail "kein Skript fuer Schritt $id"
  printf '%s' "$match"
}

run_chain() {
  local id script out rc
  : > "$1"
  for id in "${STEP_IDS[@]}"; do
    script="$(script_for "$id")"
    rc=0
    case "$id" in
      20) out="$(bash "$script" --user knoten --password-file "$tmp/mqtt.pw")" || rc=$? ;;
      60) out="$(bash "$script" --mqtt-password-file "$tmp/mqtt.pw" \
                                --admin-password-file "$tmp/admin.pw")" || rc=$? ;;
      *)  out="$(bash "$script")" || rc=$? ;;
    esac
    printf '%s\n' "$out" >> "$1"
    # Ein Schritt, der mit Fehler endet, bricht sonst lautlos den Test ab.
    [ "$rc" -eq 0 ] || fail "Schritt $id beendete sich mit Code $rc" "$out"
  done
}

# --- erster Lauf: jeder Schritt meldet ok ---------------------------------
run_chain "$tmp/lauf1.log"
# 87-ha-ports.sh ist ohne gewaehlte Ports bewusst ein Skip-Schritt (eigener
# Grund, in beiden Laeufen gleich); sein Ablauf mit Ports steht in
# test_bootstrap_ha_ports.sh.
for id in "${STEP_IDS[@]}"; do
  if [ "$id" = "87" ]; then
    grep -q '^##STEP 87 skip keine Ports gewählt$' "$tmp/lauf1.log" \
      || fail "Schritt 87 im ersten Lauf nicht uebersprungen" "$(cat "$tmp/lauf1.log")"
    continue
  fi
  grep -q "^##STEP $id ok\$" "$tmp/lauf1.log" \
    || fail "Schritt $id im ersten Lauf nicht ok" "$(cat "$tmp/lauf1.log")"
done
grep -q '^##STEP .* fail ' "$tmp/lauf1.log" \
  && fail "Fehlschlag im ersten Lauf" "$(cat "$tmp/lauf1.log")"

# --- Zustand einfrieren ----------------------------------------------------
before="$(find "$tmp/root" -type f -exec sha256sum {} + | sort)"

# --- zweiter Lauf: jeder Schritt meldet skip, ausser 65 und 67 -----------
# 65-dashboard-config.sh ist bewusst kein Skip-Schritt (siehe die Datei
# selbst): die Dienstauswahl kann sich per Re-Deploy aendern, ohne dass die
# Bundle-Version steigt, also schreibt er bei jedem Lauf neu und stoesst am
# Ende einen (hier per Attrappe abgefangenen) systemctl try-restart an.
# 67-network.sh schreibt das Hotspot-Profil ebenfalls bei jedem Lauf neu, damit
# ein spaeter gesetzter Laendercode greift.
: > "$CMD_LOG"
run_chain "$tmp/lauf2.log"
for id in "${STEP_IDS[@]}"; do
  if [ "$id" = "65" ] || [ "$id" = "67" ]; then continue; fi
  if [ "$id" = "87" ]; then
    grep -q '^##STEP 87 skip keine Ports gewählt$' "$tmp/lauf2.log" \
      || fail "Schritt 87 im zweiten Lauf nicht uebersprungen" "$(cat "$tmp/lauf2.log")"
    continue
  fi
  grep -q "^##STEP $id skip bereits erledigt\$" "$tmp/lauf2.log" \
    || fail "Schritt $id im zweiten Lauf nicht uebersprungen" "$(cat "$tmp/lauf2.log")"
done
grep -q '^##STEP 65 ok$' "$tmp/lauf2.log" \
  || fail "Schritt 65 im zweiten Lauf nicht erneut ok" "$(cat "$tmp/lauf2.log")"
grep -q '^##STEP 67 ok$' "$tmp/lauf2.log" \
  || fail "Schritt 67 im zweiten Lauf nicht erneut ok" "$(cat "$tmp/lauf2.log")"
grep -vE '^##STEP (65|67) ' "$tmp/lauf2.log" | grep -q '^##STEP .* ok$' \
  && fail "ein anderer Schritt als 65 und 67 lief im zweiten Lauf erneut" "$(cat "$tmp/lauf2.log")"
if [ -s "$CMD_LOG" ]; then
  # Schritt 67 ruft daemon-reload und den Timer-Start auf und setzt seine
  # ufw-Regeln fuer wlan0 erneut (oder raeumt sie ohne WLAN-Geraet ab). Alles
  # andere darf nur den try-restart des Dashboards anstossen.
  rest="$(grep -vE '^(systemctl (daemon-reload|enable --now energy-node-network-watch.timer)|ufw (allow|delete allow) in on wlan0 .*)$' "$CMD_LOG" || true)"
  [ "$rest" = "systemctl try-restart energy-node-dashboard.service" ] \
    || fail "zweiter Lauf hat unerwartete Systemkommandos aufgerufen" "$(cat "$CMD_LOG")"
fi

after="$(find "$tmp/root" -type f -exec sha256sum {} + | sort)"
[ "$before" = "$after" ] || fail "der zweite Lauf hat Dateien veraendert" \
  "$(diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") || true)"

# --- die Berichtsskripte laufen ueber denselben Zustand -------------------
bash "$bundle/bootstrap/plan.sh" > "$tmp/plan.json" || fail "plan.sh scheiterte"
python3 -c '
import json, sys
data = json.load(open(sys.argv[1]))
offen = [s["id"] for s in data["steps"] if s["state"] != "done"]
if offen:
    sys.exit("plan.sh meldet nach zwei Laeufen noch offene Schritte: %s" % offen)
' "$tmp/plan.json" || fail "plan.sh meldet offene Schritte" "$(cat "$tmp/plan.json")"

bash "$bundle/bootstrap/diagnose.sh" > "$tmp/diagnose.json" || fail "diagnose.sh scheiterte"
python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$tmp/diagnose.json" \
  || fail "diagnose.sh liefert kein gueltiges JSON" "$(cat "$tmp/diagnose.json")"

echo "OK: $(basename "$0") - Kette zweimal gefahren, zweiter Lauf ohne Wirkung"
