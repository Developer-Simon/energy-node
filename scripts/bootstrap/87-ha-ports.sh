#!/usr/bin/env bash
#
# Schritt 87: Home-Assistant-Ports installieren, aktualisieren und entfernen.
#
# Die gewaehlten Ports liegen als Wheels samt signiertem Katalog unter
# ${EN_STATE_DIR}/ha-ports. lib/ha_ports.py prueft die Auswahl gegen den
# Katalog und schreibt Manifeste und Schemas; dieser Schritt setzt das Ergebnis
# um: pip, Unit, Konfiguration, Dienst. Ports sind Opt-in, ohne Auswahl wird
# jeder installierte Port entfernt.
# Eingaben fuer den Fingerabdruck (scripts/build/lib/manifest.sh): solange
# sie gleich bleiben, ueberspringt ein Update diesen Schritt nicht - der Schritt
# laeuft bei jedem Lauf, weil sich die Auswahl ohne neuen Fingerabdruck aendert.
# step-inputs: bootstrap/lib/step.sh bootstrap/lib/render.sh bootstrap/lib/ha_ports.py bootstrap/keys/ ha/
set -euo pipefail
# shellcheck source=scripts/bootstrap/lib/step.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib/step.sh"
# shellcheck source=scripts/bootstrap/lib/render.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib/render.sh"

HA_LIB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib"
planner="${HA_LIB_DIR}/ha_ports.py"
ports_dir="${EN_STATE_DIR}/ha-ports"
installed="${EN_STATE_DIR}/ha-ports-installed.json"
cfg="${EN_ROOT}/etc/energy-node/config.json"
unit_template="energy-node-ha@.service"
devices="${EN_ROOT}${EN_TARGET_BASE}/devices"

# EN_PIP existiert der Testbarkeit wegen, wie in 50-python-deps.sh.
read -r -a PIP <<< "${EN_PIP:-python3 -m pip}"
# EN_HA_SMOKE ersetzt den Live-Test eines Expertenports (wie EN_PIP).
read -r -a HA_SMOKE <<< "${EN_HA_SMOKE:-python3 -m energy_node_common.ha.smoke}"

step_begin 87

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

# Eine kaputte selection.json darf nicht als "nichts gewaehlt" durchgehen,
# sonst wuerde jeder installierte Port entfernt (wie 65-dashboard-config.sh).
if [[ -f "${EN_SELECTION}" ]] && ! python3 -c "import json,sys; json.load(open(sys.argv[1], encoding='utf-8'))" "${EN_SELECTION}" 2>/dev/null; then
  step_fail SELECTION_UNREADABLE
fi

arch="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1], encoding="utf-8")).get("arch", ""))' "${EN_BUNDLE_DIR}/manifest.json" 2>/dev/null || true)"

# Abgewaehlt oder armv6 heisst: die Auswahl ist leer. Dann entfernt der
# Planer installierte Ports, ohne dass ein Port neu gewaehlt werden kann.
selection="${EN_SELECTION}"
if [[ ! -f "${EN_SELECTION}" ]] || ! step_selected 87 || [[ "${arch}" == armv6 ]]; then
  selection="${work}/selection.json"
  printf '{"ha_ports": []}\n' > "${selection}"
fi

# Nur bei gewaehlten Ports muss der Katalog signiert sein. Ohne Auswahl wird
# nichts installiert, also reicht der Planer mit dem bisherigen Stand.
wanted_count="$(python3 - "${selection}" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
ports = data.get("ha_ports") if isinstance(data, dict) else None
print(len(ports) if isinstance(ports, list) else 0)
PY
)"
if [[ "${wanted_count}" != 0 ]]; then
  if ! openssl pkeyutl -verify -pubin \
      -inkey "${EN_BUNDLE_DIR}/bootstrap/keys/ha_ports_signing_key.pub.pem" \
      -rawin -in "${ports_dir}/catalog.json" \
      -sigfile "${ports_dir}/catalog.json.sig" >/dev/null 2>&1; then
    step_fail HA_PORTS_CATALOG_INVALID
  fi
fi

# planner_fail <fehlerdatei> <ersatzcode>: die FEHLER-Zeile des Planers wird
# zum Schrittfehler. Ohne sie (Absturz) gilt der Ersatzcode.
planner_fail() {
  local line code
  line="$(head -n 1 "$1")"
  if [[ "${line}" == "FEHLER "* ]]; then
    sed 's/^/    /' "$1"
    read -r _ code _ <<< "${line}"
    step_fail "${code}"
  fi
  sed 's/^/    /' "$1"
  step_fail "$2"
}

out="${work}/out"
mkdir -p "${out}"
plan="${work}/plan.txt"
if ! python3 "${planner}" plan "${ports_dir}" "${EN_BUNDLE_DIR}/manifest.json" \
    "${selection}" "${installed}" "${out}" > "${plan}" 2> "${work}/plan.err"; then
  planner_fail "${work}/plan.err" HA_PORTS_PLAN_FAILED
fi

if [[ ! -s "${plan}" ]]; then
  # Ohne Stempel meldete plan.sh den Schritt dauerhaft als offen.
  step_write_stamp 87
  step_skip "keine Ports gewählt"
  exit 0
fi

installs=()
removes=()
smoke_args=()
failed_count=0
# Die letzte Spalte (unit) ist noch ohne Verwendung, sie darf nicht in devices_changed landen.
# shellcheck disable=SC2034
while IFS=$'\t' read -r action domain wheel changed expert devices_changed unit; do
  case "${action}" in
    install) installs+=("${domain}"$'\t'"${wheel}"$'\t'"${changed}"$'\t'"${expert}"$'\t'"${devices_changed}") ;;
    remove) removes+=("${domain}") ;;
  esac
done < "${plan}"

# install_port <wheel> <find-links-ordner>: pip ohne Index, wie 50-python-deps.sh.
# Kuratierte Ports nutzen den Ports-Ordner, Expertenports ihren Unterordner.
# Kein --upgrade und kein --ignore-installed bei Ports.
install_port() {
  local log="${work}/pip.log"
  if "${SUDO[@]}" "${PIP[@]}" install --no-index --find-links "$2" \
      --break-system-packages "${ports_dir}/$1" >"${log}" 2>&1; then
    return 0
  fi
  if grep -q 'no such option' "${log}"; then
    step_log "Legacy-Image ohne Schalter fuer externe Umgebungen. Zweiter Versuch ohne ihn."
    if "${SUDO[@]}" "${PIP[@]}" install --no-index --find-links "$2" \
        "${ports_dir}/$1" >"${log}" 2>&1; then
      return 0
    fi
  fi
  sed 's/^/    /' "${log}"
  return 1
}

# uninstall_port <paketname>: pip uninstall mit demselben Rueckfall wie install_port.
uninstall_port() {
  local log="${work}/pip-uninstall.log"
  if "${SUDO[@]}" "${PIP[@]}" uninstall -y --break-system-packages "$1" >"${log}" 2>&1; then
    return 0
  fi
  if grep -q 'no such option' "${log}"; then
    step_log "Legacy-Image ohne Schalter fuer externe Umgebungen. Zweiter Versuch ohne ihn."
    if "${SUDO[@]}" "${PIP[@]}" uninstall -y "$1" >"${log}" 2>&1; then
      return 0
    fi
  fi
  sed 's/^/    /' "${log}"
  return 1
}

if [[ "${#installs[@]}" -gt 0 ]]; then
  # Unit aus der Bundle-Vorlage fuer den Zielbenutzer rendern (lib/render.sh).
  rendered="${work}/unit"
  render_unit_as "${EN_BUNDLE_DIR}/ha/${unit_template}" "${rendered}" \
    "${EN_TARGET_USER}" "${EN_TARGET_BASE}" || step_fail TARGET_INVALID
  "${SUDO[@]}" mkdir -p "${EN_ROOT}/etc/systemd/system"
  "${SUDO[@]}" install -m 0644 "${rendered}" "${EN_ROOT}/etc/systemd/system/${unit_template}" \
    || step_fail SERVICE_UNIT_FAILED
  "${SUDO[@]}" systemctl daemon-reload

  "${SUDO[@]}" mkdir -p "${EN_ROOT}/etc/energy-node/manifests"
  mkdir -p "${devices}"

  installed_domains=()
  config_domains=()
  for row in "${installs[@]}"; do
    IFS=$'\t' read -r domain wheel changed expert devices_changed <<< "${row}"
    if [[ "${changed}" == 1 ]] || ! "${PIP[@]}" show "energy-node-ha-${domain}" >/dev/null 2>&1; then
      # Ein neu gebautes Wheel mit gleicher Version wuerde von pip uebersprungen.
      # Deshalb erst das installierte Paket entfernen; Abhaengigkeiten bleiben.
      if "${PIP[@]}" show "energy-node-ha-${domain}" >/dev/null 2>&1; then
        uninstall_port "energy-node-ha-${domain}" || step_fail HA_PORT_INSTALL_FAILED
      fi
      if [[ "${expert}" == 1 ]]; then
        install_port "${wheel}" "${ports_dir}/expert/${domain}" || step_fail HA_PORT_INSTALL_FAILED
      else
        install_port "${wheel}" "${ports_dir}" || step_fail HA_PORT_INSTALL_FAILED
      fi
    fi
    "${SUDO[@]}" install -m 0644 "${out}/manifests/ha_${domain}.json" \
      "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json" || step_fail HA_PORT_INSTALL_FAILED
    if [[ "${expert}" == 1 ]]; then
      # Expertenports haben kein Schema. Die Geraetedatei kommt aus dem Installer
      # und wird nur bei geaendertem devices.json uebernommen.
      if [[ "${devices_changed}" == 1 ]]; then
        install -m 0644 "${ports_dir}/expert/${domain}/devices.json" \
          "${devices}/ha_${domain}_devices.json" || step_fail HA_PORT_INSTALL_FAILED
        step_log "Gerätedatei für ${domain} aus dem Installer übernommen."
      fi
    else
      install -m 0644 "${out}/schemas/ha_${domain}_devices.schema.json" "${devices}/" \
        || step_fail HA_PORT_INSTALL_FAILED
    fi
    # Betreiberdaten: die Geraetedatei entsteht nur, wenn sie fehlt.
    if [[ ! -e "${devices}/ha_${domain}_devices.json" ]]; then
      printf '[]\n' > "${devices}/ha_${domain}_devices.json"
    fi
    installed_domains+=("${domain}")
    config_domains+=("${domain}")
  done

  # Konfiguration wie 65-dashboard-config.sh: neue Datei in der Arbeitsdatei,
  # dann per cp -p, tee und mv zurueck, damit Besitzer und Modus bleiben.
  [[ -f "${cfg}" ]] || step_fail CONFIG_JSON_MISSING
  new_cfg="${work}/config.json"
  python3 "${planner}" config "${cfg}" "${new_cfg}" "${config_domains[@]}" \
    2> "${work}/config.err" || planner_fail "${work}/config.err" HA_PORTS_CONFIG_INVALID
  "${SUDO[@]}" cp -p "${cfg}" "${cfg}.tmp" || step_fail CONFIG_WRITE_FAILED
  if ! "${SUDO[@]}" tee "${cfg}.tmp" < "${new_cfg}" >/dev/null; then
    "${SUDO[@]}" rm -f "${cfg}.tmp"
    step_fail CONFIG_WRITE_FAILED
  fi
  "${SUDO[@]}" mv "${cfg}.tmp" "${cfg}" || step_fail CONFIG_WRITE_FAILED

  for row in "${installs[@]}"; do
    IFS=$'\t' read -r domain wheel changed expert devices_changed <<< "${row}"
    service="energy-node-ha@${domain}.service"
    if [[ "${expert}" == 1 ]]; then
      # Expertenport: erst der Live-Test, dann die Aktivierung. Exit 3 heisst nur
      # Netzfehler, der Port laeuft trotzdem. Alles andere bleibt abgeschaltet.
      ha_version="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["ha_version"])' \
        "${ports_dir}/expert/${domain}/port.json" 2>/dev/null || true)"
      smoke_rc=0
      "${HA_SMOKE[@]}" "${domain}" --devices "${devices}/ha_${domain}_devices.json" \
        --ha-version "${ha_version}" --timeout 60 > "${work}/smoke.log" 2>&1 || smoke_rc=$?
      if [[ "${smoke_rc}" == 0 ]]; then
        smoke_result=ok
      elif [[ "${smoke_rc}" == 3 ]]; then
        smoke_result=network
        step_log "Port ${domain} aktiviert, der Test erreichte das Netz nicht."
      else
        smoke_result=failed
        sed 's/^/    /' "${work}/smoke.log"
        issue="$(grep -m 1 '^issue: ' "${work}/smoke.log" || true)"
        if [[ -n "${issue}" ]]; then
          step_log "Fehlerbericht: ${issue#issue: }"
        fi
        "${SUDO[@]}" systemctl disable --now "${service}" \
          || step_log "Port ${domain} konnte nicht gestoppt werden."
        step_log "Expertenport ${domain} nicht aktiviert, der Test ist fehlgeschlagen."
        failed_count=$((failed_count + 1))
        smoke_args+=(--smoke "${domain}=${smoke_result}")
        continue
      fi
      smoke_args+=(--smoke "${domain}=${smoke_result}")
    fi
    "${SUDO[@]}" systemctl enable "${service}" || step_fail SERVICE_START_FAILED
    if [[ "${changed}" == 1 || "${EN_RESTART:-}" == all ]] \
        || ! "${SUDO[@]}" systemctl is-active --quiet "${service}"; then
      "${SUDO[@]}" systemctl restart "${service}" || step_fail SERVICE_START_FAILED
      step_log "Port ${domain} eingerichtet und neu gestartet."
    else
      step_log "Port ${domain} eingerichtet, unveraendert, kein Neustart."
    fi
  done
fi

for domain in "${removes[@]}"; do
  "${SUDO[@]}" systemctl disable --now "energy-node-ha@${domain}.service" \
    || step_log "Port ${domain} konnte nicht gestoppt werden."
  uninstall_port "energy-node-ha-${domain}" || step_log "Port ${domain} konnte nicht entfernt werden."
  "${SUDO[@]}" rm -f "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json"
  rm -f "${devices}/ha_${domain}_devices.schema.json"
  step_log "Port ${domain} entfernt. Geraetedatei und Konfiguration bleiben."
done

# Der installierte Stand gilt fuer genau die Ports, die nach diesem Lauf
# laufen. Entfernte Ports fehlen darin.
recorded=()
if [[ "${#installs[@]}" -gt 0 ]]; then
  recorded=("${installed_domains[@]}")
fi
python3 "${planner}" record "${installed}" "${ports_dir}" "${smoke_args[@]}" "${recorded[@]}" \
  2> "${work}/record.err" || planner_fail "${work}/record.err" HA_PORTS_STATE_FAILED

if [[ "${failed_count}" -gt 0 ]]; then
  step_ok_with "${failed_count} Expertenport(s) nicht aktiviert"
else
  step_ok
fi
