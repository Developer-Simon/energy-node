#!/usr/bin/env bash
#
# Schritt 87: Home-Assistant-Ports installieren, aktualisieren und entfernen.
#
# Die gewaehlten Ports liegen als Wheels samt signiertem Katalog unter
# ${EN_STATE_DIR}/ha-ports. lib/ha_ports.py prueft die Auswahl gegen den
# Katalog und schreibt Manifeste und Schemas; dieser Schritt setzt das Ergebnis
# um: pip, Unit, Konfiguration, Dienst. Ports sind Opt-in, ohne Auswahl wird
# jeder installierte Port entfernt.
# HACS-Ports (Art ha-hacs) landen nie in den Systempaketen: sie liegen in
# eigenen Ordnern unter opt/energy-node-ha-hacs und laufen in der Sandbox-Unit
# energy-node-ha-hacs@.service. Ihr Live-Test laeuft nur ueber systemd-run.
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
hacs_unit_template="energy-node-ha-hacs@.service"
hacs_root="${EN_ROOT}/opt/energy-node-ha-hacs"
hacs_conf="${EN_BUNDLE_DIR}/ha/ha-hacs-sandbox.conf"
devices="${EN_ROOT}${EN_TARGET_BASE}/devices"

# EN_PIP existiert der Testbarkeit wegen, wie in 50-python-deps.sh.
read -r -a PIP <<< "${EN_PIP:-python3 -m pip}"
# EN_HA_SMOKE ersetzt den Live-Test eines Expertenports (wie EN_PIP).
read -r -a HA_SMOKE <<< "${EN_HA_SMOKE:-python3 -m energy_node_common.ha.smoke}"
# EN_HA_CLEANUP ersetzt das Loeschen der MQTT-Themen eines entfernten Ports.
read -r -a HA_CLEANUP <<< "${EN_HA_CLEANUP:-python3 -m energy_node_common.ha.cleanup}"
# EN_SYSTEMD_RUN ersetzt systemd-run fuer den Live-Test eines HACS-Ports.
read -r -a SYSTEMD_RUN <<< "${EN_SYSTEMD_RUN:-systemd-run}"

step_begin 87

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
hacs_unit="${work}/${hacs_unit_template}"
hacs_props="${work}/hacs-props.txt"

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

# Das Dashboard liest die Manifeste nur beim Start, und Schritt 65 startet es
# schon vorher. Aendert sich hier ein Port-Manifest, startet es am Ende neu,
# sonst fehlt der Port in seiner Dienstueberwachung.
port_manifests() {
  local file
  for file in "${EN_ROOT}/etc/energy-node/manifests"/ha_*.json; do
    if [[ -f "${file}" ]]; then
      cksum "${file}"
    fi
  done
}
manifests_before="$(port_manifests)"

# Ein Port laeuft mit der Schicht aus energy_node_common. Aendert sie sich,
# startet er neu, auch wenn sein Wheel gleich bleibt (wie LIBRARY_USERS in
# lib/restart_rule.py fuer die eigenen Dienste).
layer_changed="$(python3 - "${EN_BUNDLE_DIR}/manifest.json" "${EN_STATE_DIR}/installed-manifest.json" <<'PY'
import json, sys
def layer(path):
    try:
        return json.load(open(path, encoding="utf-8"))["components"]["energy_node_common"]
    except (OSError, ValueError, KeyError, TypeError):
        return None
new, old = layer(sys.argv[1]), layer(sys.argv[2])
print(1 if new and old and new != old else 0)
PY
)"

installs=()
removes=()
smoke_args=()
failed_count=0
hacs_count=0
# Bei remove und oldunit steht die Art der Unit in der dritten Spalte (wheel).
declare -A old_unit=()
# Manifest oder Abschnitt in config.json hat sich geaendert: der Port startet neu.
declare -A manifest_changed=()
declare -A section_changed=()
while IFS=$'\t' read -r action domain wheel changed expert devices_changed unit; do
  case "${action}" in
    install)
      installs+=("${domain}"$'\t'"${wheel}"$'\t'"${changed}"$'\t'"${expert}"$'\t'"${devices_changed}"$'\t'"${unit}")
      if [[ "${unit}" == ha-hacs ]]; then
        hacs_count=$((hacs_count + 1))
      fi
      ;;
    remove) removes+=("${domain}"$'\t'"${wheel}") ;;
    oldunit) old_unit["${domain}"]="${wheel}" ;;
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

# unit_service <domain> <art>: Dienstname zur Art ha oder ha-hacs.
unit_service() {
  if [[ "$2" == ha-hacs ]]; then
    echo "energy-node-ha-hacs@$1.service"
  else
    echo "energy-node-ha@$1.service"
  fi
}

# install_hacs_port <domain>: Wheel und Abhaengigkeiten in einen Ordner neben
# dem alten, ohne Systeminstallation und ohne Abhaengigkeiten aus dem Index.
# Schlaegt pip fehl, bleibt der alte Ordner stehen.
install_hacs_port() {
  local domain="$1" dir="${ports_dir}/expert/$1"
  local folder="${hacs_root}/$1" new="${hacs_root}/$1.new"
  local names name args=() names_arr=() log="${work}/pip-hacs.log"
  names="$(python3 - "${dir}/port.json" <<'PY'
import json, sys
port = json.load(open(sys.argv[1], encoding="utf-8"))
for name in [port["wheel"]["filename"]] + [dep["filename"] for dep in port["deps"]]:
    print(name)
PY
)" || return 1
  mapfile -t names_arr <<< "${names}"
  for name in "${names_arr[@]}"; do
    args+=("${dir}/${name}")
  done
  "${SUDO[@]}" mkdir -p "${hacs_root}" || return 1
  "${SUDO[@]}" rm -rf "${new}" || return 1
  if ! "${SUDO[@]}" "${PIP[@]}" install --no-index --no-deps --only-binary=:all: \
      --target "${new}" "${args[@]}" >"${log}" 2>&1; then
    sed 's/^/    /' "${log}"
    "${SUDO[@]}" rm -rf "${new}"
    return 1
  fi
  "${SUDO[@]}" chmod -R u=rwX,go=rX "${new}" || return 1
  "${SUDO[@]}" rm -rf "${folder}" || return 1
  "${SUDO[@]}" mv "${new}" "${folder}" || return 1
}

# render_hacs_unit: Sandbox-Unit und die Zeilen fuer systemd-run aus der
# Vorlage, der Sandbox-Konfiguration und config.json. Exit 2 heisst: die
# Konfiguration ist ungueltig. Jeder andere Fehler ist ein Unit-Fehler.
render_hacs_unit() {
  python3 - "${cfg}" "${EN_BUNDLE_DIR}/ha/${hacs_unit_template}" "${hacs_conf}" \
      "${hacs_unit}" "${hacs_props}" <<'PY'
import json, re, sys
cfg_path, tpl_path, conf_path, unit_out, props_out = sys.argv[1:6]
path_re = re.compile(r"/[A-Za-z0-9_./-]+")
try:
    cfg = json.load(open(cfg_path, encoding="utf-8"))
    devices = cfg["paths"]["devices_dir"]
    password = cfg["mqtt"]["password_file"]
except (OSError, ValueError, KeyError, TypeError):
    sys.exit(2)
if not isinstance(devices, str) or not path_re.fullmatch(devices):
    sys.exit(2)
if not isinstance(password, str) or (password and not path_re.fullmatch(password)):
    sys.exit(2)

# Kommentare und Leerzeilen der Sandbox-Konfiguration gehen nicht in die Unit.
lines = [line for line in open(conf_path, encoding="utf-8").read().splitlines()
         if line.strip() and not line.lstrip().startswith("#")]
if not password:
    lines = [line for line in lines if not line.startswith("LoadCredential=mqtt-password:")]
lines = [line.replace("@DEVICES_DIR@", devices).replace("@PASSWORD_FILE@", password)
         for line in lines]

# Auch die Kommentare der Vorlage gehen nicht in die Unit, sie nennen die Platzhalter.
out = []
for line in open(tpl_path, encoding="utf-8").read().splitlines():
    if line.lstrip().startswith("#"):
        continue
    out.extend(lines if line == "@SANDBOX@" else [line])
text = "\n".join(out) + "\n"
if not password:
    text = text.replace(" --mqtt-password-file ${CREDENTIALS_DIRECTORY}/mqtt-password", "")
if "@SANDBOX@" in text or "@DEVICES_DIR@" in text or "@PASSWORD_FILE@" in text:
    sys.exit(1)
open(unit_out, "w", encoding="utf-8").write(text)
open(props_out, "w", encoding="utf-8").write("\n".join(lines) + "\n")
PY
}

# run_hacs_smoke <domain> <ha-version> <repo>: Live-Test eines HACS-Ports, nur ueber
# systemd-run in der Sandbox. Der Smoke-Seam (EN_HA_SMOKE) wird dafuer nie benutzt.
run_hacs_smoke() {
  local domain="$1" ha_version="$2" repo="$3" prop
  local props=()
  while IFS= read -r prop; do
    props+=(-p "${prop//%i/${domain}}")
  done < "${hacs_props}"
  # systemd setzt ${CREDENTIALS_DIRECTORY} selbst ein, Bash darf es nicht.
  # shellcheck disable=SC2016
  "${SUDO[@]}" "${SYSTEMD_RUN[@]}" --wait --pipe --collect --quiet \
    --unit="energy-node-ha-hacs-smoke-${domain}" -p RuntimeMaxSec=180 "${props[@]}" \
    /usr/bin/python3 -m energy_node_common.ha.smoke "${domain}" \
    --devices '${CREDENTIALS_DIRECTORY}/devices' --ha-version "${ha_version}" --hacs-repo "${repo}" --timeout 60 \
    --manifest "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json"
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
    IFS=$'\t' read -r domain wheel changed expert devices_changed unit <<< "${row}"
    # Wechselt die Art der Unit, wird die alte Instanz zuerst gestoppt. Bei
    # ha-hacs geht ihr Ordner weg, ein Systempaket entfernt der HACS-Zweig unten.
    old="${old_unit[${domain}]:-}"
    if [[ -n "${old}" && "${old}" != "${unit}" ]]; then
      "${SUDO[@]}" systemctl disable --now "$(unit_service "${domain}" "${old}")" \
        || step_log "Port ${domain} konnte nicht gestoppt werden."
      if [[ "${old}" == ha-hacs ]]; then
        "${SUDO[@]}" rm -rf "${hacs_root}/${domain}" || step_fail HA_PORT_INSTALL_FAILED
      fi
    fi
    if [[ "${unit}" == ha-hacs ]]; then
      if [[ "${changed}" == 1 || ! -d "${hacs_root}/${domain}" ]]; then
        # Ein installiertes Systempaket desselben Ports wuerde doppelt laufen.
        if "${PIP[@]}" show "energy-node-ha-${domain}" >/dev/null 2>&1; then
          uninstall_port "energy-node-ha-${domain}" || step_fail HA_PORT_INSTALL_FAILED
        fi
        install_hacs_port "${domain}" || step_fail HA_PORT_INSTALL_FAILED
      fi
    elif [[ "${changed}" == 1 ]] || ! "${PIP[@]}" show "energy-node-ha-${domain}" >/dev/null 2>&1; then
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
    if ! cmp -s "${out}/manifests/ha_${domain}.json" "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json"; then
      manifest_changed["${domain}"]=1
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
  # Der Planer nennt die Domains, deren Abschnitt sich geaendert hat.
  python3 "${planner}" config --manifests "${out}/manifests" "${cfg}" "${new_cfg}" "${config_domains[@]}" \
    > "${work}/config-changed.txt" 2> "${work}/config.err" \
    || planner_fail "${work}/config.err" HA_PORTS_CONFIG_INVALID
  while IFS= read -r changed_domain; do
    section_changed["${changed_domain}"]=1
  done < "${work}/config-changed.txt"
  "${SUDO[@]}" cp -p "${cfg}" "${cfg}.tmp" || step_fail CONFIG_WRITE_FAILED
  if ! "${SUDO[@]}" tee "${cfg}.tmp" < "${new_cfg}" >/dev/null; then
    "${SUDO[@]}" rm -f "${cfg}.tmp"
    step_fail CONFIG_WRITE_FAILED
  fi
  "${SUDO[@]}" mv "${cfg}.tmp" "${cfg}" || step_fail CONFIG_WRITE_FAILED

  if [[ "${hacs_count}" -gt 0 ]]; then
    # Die Sandbox-Unit liest paths.devices_dir und mqtt.password_file aus der
    # config.json, die der Planer eben geschrieben hat.
    rc=0
    render_hacs_unit || rc=$?
    if [[ "${rc}" == 2 ]]; then
      step_fail HA_PORTS_CONFIG_INVALID
    elif [[ "${rc}" != 0 ]]; then
      step_fail SERVICE_UNIT_FAILED
    fi
    "${SUDO[@]}" install -m 0644 "${hacs_unit}" \
      "${EN_ROOT}/etc/systemd/system/${hacs_unit_template}" || step_fail SERVICE_UNIT_FAILED
    "${SUDO[@]}" systemctl daemon-reload
  fi

  for row in "${installs[@]}"; do
    IFS=$'\t' read -r domain wheel changed expert devices_changed unit <<< "${row}"
    service="$(unit_service "${domain}" "${unit}")"
    if [[ "${expert}" == 1 ]]; then
      # Expertenport: erst der Live-Test, dann die Aktivierung. Exit 3 heisst nur
      # Netzfehler, der Port laeuft trotzdem. Alles andere bleibt abgeschaltet.
      ha_version="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["ha_version"])' \
        "${ports_dir}/expert/${domain}/port.json" 2>/dev/null || true)"
      smoke_rc=0
      if [[ "${unit}" == ha-hacs ]]; then
        # Der Planer hat source.repo schon gegen sein Muster geprueft.
        repo="$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1], encoding="utf-8"))["source"]["repo"])' \
          "${ports_dir}/expert/${domain}/port.json" 2>/dev/null || true)"
        run_hacs_smoke "${domain}" "${ha_version}" "${repo}" > "${work}/smoke.log" 2>&1 || smoke_rc=$?
      else
        "${HA_SMOKE[@]}" "${domain}" --devices "${devices}/ha_${domain}_devices.json" \
          --ha-version "${ha_version}" --timeout 60 \
          --manifest "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json" > "${work}/smoke.log" 2>&1 || smoke_rc=$?
      fi
      if [[ "${smoke_rc}" == 0 ]]; then
        smoke_result=ok
        while IFS= read -r missed; do
          step_log "Port ${domain}: Abfrage ${missed#polling missed: } nicht gefunden, sie läuft im eigenen Takt."
        done < <(grep '^polling missed: ' "${work}/smoke.log" || true)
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
    if [[ "${changed}" == 1 || "${layer_changed}" == 1 || "${EN_RESTART:-}" == all \
        || -n "${manifest_changed[${domain}]:-}" || -n "${section_changed[${domain}]:-}" ]] \
        || ! "${SUDO[@]}" systemctl is-active --quiet "${service}"; then
      "${SUDO[@]}" systemctl restart "${service}" || step_fail SERVICE_START_FAILED
      step_log "Port ${domain} eingerichtet und neu gestartet."
    else
      step_log "Port ${domain} eingerichtet, unveraendert, kein Neustart."
    fi
  done
fi

for entry in "${removes[@]}"; do
  IFS=$'\t' read -r domain unit <<< "${entry}"
  if [[ "${unit}" == ha-hacs ]]; then
    # HACS-Port: Dienst stoppen und den eigenen Ordner entfernen, kein pip.
    "${SUDO[@]}" systemctl disable --now "energy-node-ha-hacs@${domain}.service" \
      || step_log "Port ${domain} konnte nicht gestoppt werden."
    "${SUDO[@]}" rm -rf "${hacs_root}/${domain}" \
      || step_log "Port ${domain} konnte nicht entfernt werden."
  else
    "${SUDO[@]}" systemctl disable --now "energy-node-ha@${domain}.service" \
      || step_log "Port ${domain} konnte nicht gestoppt werden."
    uninstall_port "energy-node-ha-${domain}" || step_log "Port ${domain} konnte nicht entfernt werden."
  fi
  # Erst jetzt, der Dienst ist aus: sonst bleiben die Entitaeten als Geister
  # im Broker. SUDO, weil das MQTT-Passwort nur fuer root lesbar ist.
  "${SUDO[@]}" "${HA_CLEANUP[@]}" "${domain}" --config "${cfg}" \
    || step_log "Die MQTT-Themen von Port ${domain} konnten nicht geloescht werden."
  "${SUDO[@]}" rm -f "${EN_ROOT}/etc/energy-node/manifests/ha_${domain}.json"
  rm -f "${devices}/ha_${domain}_devices.schema.json"
  step_log "Port ${domain} entfernt. Geraetedatei und Konfiguration bleiben."
done

if [[ "$(port_manifests)" != "${manifests_before}" || -s "${work}/config-changed.txt" ]]; then
  # Auch geaenderte Abschnitte in config.json. try-restart und "|| true" wie in 65-dashboard-config.sh.
  "${SUDO[@]}" systemctl try-restart "${BINARY_NAME:-energy-node-dashboard}.service" 2>/dev/null || true
fi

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
