#!/usr/bin/env bash
#
# Shared component metadata for the version tooling. Sourced, not executed
# directly (scripts/version/bump-patch.sh).

# Jeder Dienst unter services/ traegt seine Version im "version"-Feld seiner
# manifest.json (nackte Semver, wie bei der HA-Integration). component_touched
# blendet nichts mehr aus, weil services/ keine Dach-Komponente mehr hat.
COMPONENTS=(
  "dashboard/:dashboard/VERSION"
  "services/apsystems_ez1/:services/apsystems_ez1/manifest.json"
  "services/automation/:services/automation/manifest.json"
  "services/battery_soc/:services/battery_soc/manifest.json"
  "services/shelly/:services/shelly/manifest.json"
  "services/trucki/:services/trucki/manifest.json"
  "services/tuya_mqtt/:services/tuya_mqtt/manifest.json"
  "libs/energy_node_common/:libs/energy_node_common/VERSION"
  "libs/battery_soc_core/:libs/battery_soc_core/VERSION"
  "scripts/bootstrap/:scripts/bootstrap/VERSION"
  # Nur der ausgelieferte Integrationscode zaehlt: Tests, README, Mirror-
  # Vorlagen und die Quellen des Icon-Sets unter integrations/homeassistant/
  # aendern die battery_soc-Integration nicht und duerfen sie nicht bumpen.
  "integrations/homeassistant/custom_components/battery_soc/:integrations/homeassistant/custom_components/battery_soc/manifest.json"
  "integrations/homeassistant/custom_components/energy_node_icons/:integrations/homeassistant/custom_components/energy_node_icons/manifest.json"
  "integrations/homeassistant/custom_components/energy_node_companion/:integrations/homeassistant/custom_components/energy_node_companion/manifest.json"
  "installer/:installer/VERSION"
  "installer/webui/:installer/webui/VERSION"
)

# Targets for scripts/release/generate_changelog.sh, in the order version-bump.yml
# runs them. The list lives in version-bump.yml (CHANGELOG_TARGETS); the test
# scripts/tests/test_components_table.py keeps both equal, so change them together.
# shellcheck disable=SC2034 # read by sourcing scripts, not by this file
CHANGELOG_TARGETS=(
  dashboard common battery_soc_core
  installer installer-webui bootstrap
  service:apsystems_ez1 service:automation service:battery_soc
  service:shelly service:trucki service:tuya_mqtt
)

# component_touched prueft, ob eine Datei-Liste (staged/changed, eine pro
# Zeile) eine Komponente betrifft. Dateien einer verschachtelten Komponente
# (z.B. libs/energy_node_common/ unterhalb eines umschliessenden Praefix)
# zaehlen dabei NICHT als den umgebenden Praefix betreffend - ein Commit, der
# ausschliesslich das gemeinsame Modul aendert, soll nur dessen eigenes
# VERSION bumpen, nicht auch noch das der Sammel-Komponente.
# Liest die aktuelle Version einer Komponente normalisiert als "vX.Y.Z".
# Bei .json-Dateien (z.B. manifest.json) wird das "version"-Feld gelesen -
# HACS/hassfest verlangt dort eine nackte Semver ohne "v"-Prefix - und fuer
# die Rueckgabe mit "v" versehen, damit alle Aufrufer dasselbe Format
# vergleichen koennen.
read_component_version() {
  local version_file="$1"
  if [[ "${version_file}" == *.json ]]; then
    local raw
    raw="$(python3 -c 'import json,sys
try:
    print(json.load(open(sys.argv[1])).get("version", ""))
except Exception:
    pass' "${version_file}" 2>/dev/null)"
    [[ -n "${raw}" ]] && printf 'v%s\n' "${raw}"
  else
    tr -d '[:space:]' < "${version_file}"
  fi
}

component_touched() {
  local dir_prefix="$1" version_file="$2" files="$3"
  local filtered other other_prefix
  filtered="$(printf '%s\n' "${files}" | grep "^${dir_prefix}" || true)"
  filtered="$(printf '%s\n' "${filtered}" | grep -v "^${version_file}$" || true)"
  # CHANGELOG.md is a generated artefact (scripts/release/generate_changelog.sh) - a
  # changelog-only change must not bump the component.
  filtered="$(printf '%s\n' "${filtered}" | grep -v "^${dir_prefix}CHANGELOG.md$" || true)"
  # Die Geraeteliste eines Dienstes (services/<dienst>/<name>_devices.json) ist
  # Nutzerdaten des Nodes, kein Code des Dienstes. Eine Aenderung daran (etwa
  # eine leer ausgelieferte Liste) bumpt den Dienst nicht. Die zugehoerige
  # *_devices.schema.json bleibt Code und zaehlt weiter.
  filtered="$(printf '%s\n' "${filtered}" | grep -vE "^${dir_prefix}[^/]*_devices\.json$" || true)"
  for other in "${COMPONENTS[@]}"; do
    other_prefix="${other%%:*}"
    if [[ "${other_prefix}" != "${dir_prefix}" && "${other_prefix}" == "${dir_prefix}"* ]]; then
      filtered="$(printf '%s\n' "${filtered}" | grep -v "^${other_prefix}" || true)"
    fi
  done
  [[ -n "${filtered}" ]]
}
