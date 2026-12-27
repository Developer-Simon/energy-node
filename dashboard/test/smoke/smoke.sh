#!/usr/bin/env bash
# Smoke-Test: startet das Dashboard in mehreren Konfigurationen und prueft je Lauf
# die Gruppen aus checks/. Gemeinsamer Unterbau (Start, Konfiguration, Daten,
# Abbau) liegt in demo/lib/env.sh.
#
#   dashboard/test/smoke/smoke.sh                  # alle Laeufe nacheinander
#   dashboard/test/smoke/smoke.sh --run kern       # nur einen Lauf, mehrfach angebbar
#   dashboard/test/smoke/smoke.sh --run haupt      # kern, updates, zugang, system
#   dashboard/test/smoke/smoke.sh --list           # Laeufe und ihre Gruppen
#
# Laeufe in fester Reihenfolge, jeder frisch in .run/<name>-XXXXXX. Bestanden:
# der Ordner wird geloescht. Fehlgeschlagen: der Ordner bleibt fuer die Analyse.
# Exit 0 nur, wenn alle gewaehlten Laeufe gruen sind.
#
# Laeufe kern, updates, zugang, system: pruefen genau die Demo (demo/demo.sh,
#   Standard), weil die Demo dieselbe Fixture, dieselben Seeds und dieselben
#   Dienste zeigt. Vier Laeufe, damit die CI sie nebeneinander ausfuehren kann.
# Lauf ohne-dienste: widerspricht der Demo. Alle sieben Dienste sind aus, deshalb
#   nur die Gruppe services_off.
# Lauf bilanz: die Bilanz braucht exakte Werte ohne Simulation. Ueber HTTP laeuft
#   zusaetzlich die Probe "ohne HTTPS-Kennzeichen abgewiesen", die unter TLS
#   uebersprungen wird.
# Lauf austausch: Form addon mit Quell-Broker (Demo plus fremder Knoten aus
#   fixtures/fremder-node.json) und zweitem Broker fuer den Austausch.
# Lauf ha-quelle: Form addon, Geraete aus einem Fake-Home-Assistant (fakeha, Haus aus
#   fixtures/ha/haus.json) statt aus MQTT-Discovery. Prueft checks/ha_source.sh und
#   checks/ha_automation.sh (Automationsdienst schaltet ueber das Fake-HA) und
#   checks/ha_history.sh (Statistik des Vortags, Angebot im Austausch, Lernstatus).
# Lauf ha-wechsel: Form addon, Quelle mqtt mit Austausch-Broker. Das Fake-HA spiegelt vier
#   MQTT-Geraete (fixtures/ha/mqtt-spiegel.json, eines deaktiviert). Prueft checks/ha_switch.sh
#   (Angebot, Pruefung, Vorschau, Abwahl, Bleiben). Der Wechsel selbst laeuft nicht.

set -uo pipefail

SMOKE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=demo/lib/env.sh
source "$SMOKE_DIR/../../../demo/lib/env.sh"
# shellcheck source=dashboard/test/smoke/checks/core.sh
source "$SMOKE_DIR/checks/core.sh"
# shellcheck source=dashboard/test/smoke/checks/access.sh
source "$SMOKE_DIR/checks/access.sh"
# shellcheck source=dashboard/test/smoke/checks/config.sh
source "$SMOKE_DIR/checks/config.sh"
# shellcheck source=dashboard/test/smoke/checks/companion.sh
source "$SMOKE_DIR/checks/companion.sh"
# shellcheck source=dashboard/test/smoke/checks/energy.sh
source "$SMOKE_DIR/checks/energy.sh"
# shellcheck source=dashboard/test/smoke/checks/updates.sh
source "$SMOKE_DIR/checks/updates.sh"
# shellcheck source=dashboard/test/smoke/checks/onboarding.sh
source "$SMOKE_DIR/checks/onboarding.sh"
# shellcheck source=dashboard/test/smoke/checks/mqtt.sh
source "$SMOKE_DIR/checks/mqtt.sh"
# shellcheck source=dashboard/test/smoke/checks/backup.sh
source "$SMOKE_DIR/checks/backup.sh"
# shellcheck source=dashboard/test/smoke/checks/storage.sh
source "$SMOKE_DIR/checks/storage.sh"
# shellcheck source=dashboard/test/smoke/checks/network.sh
source "$SMOKE_DIR/checks/network.sh"
# shellcheck source=dashboard/test/smoke/checks/performance.sh
source "$SMOKE_DIR/checks/performance.sh"
# shellcheck source=dashboard/test/smoke/checks/monitoring.sh
source "$SMOKE_DIR/checks/monitoring.sh"
# shellcheck source=dashboard/test/smoke/checks/exchange.sh
source "$SMOKE_DIR/checks/exchange.sh"
# shellcheck source=dashboard/test/smoke/checks/ha_source.sh
source "$SMOKE_DIR/checks/ha_source.sh"
# shellcheck source=dashboard/test/smoke/checks/ha_automation.sh
source "$SMOKE_DIR/checks/ha_automation.sh"
# shellcheck source=dashboard/test/smoke/checks/ha_history.sh
source "$SMOKE_DIR/checks/ha_history.sh"
# shellcheck source=dashboard/test/smoke/checks/ha_switch.sh
source "$SMOKE_DIR/checks/ha_switch.sh"

# Smoke-Ports. Die Demo nutzt 182xx, der Smoke-Test 181xx.
HTTP_PORT="${DASHBOARD_SMOKE_PORT:-18100}"
MQTT_PORT="${DASHBOARD_SMOKE_MQTT_PORT:-18883}"
UPDATES_API_PORT="${DASHBOARD_SMOKE_UPDATES_API_PORT:-18884}"
COMPANION_PORT="${DASHBOARD_SMOKE_COMPANION_PORT:-18101}"
CONSOLE_PORT="${DASHBOARD_SMOKE_CONSOLE_PORT:-18102}"
# Lauf austausch: Austausch-Broker und die Steuerports beider Broker (nur dieser Lauf).
EXCHANGE_MQTT_PORT="${DASHBOARD_SMOKE_EXCHANGE_MQTT_PORT:-18885}"
BROKER_CONTROL_PORT="${DASHBOARD_SMOKE_BROKER_CONTROL_PORT:-18886}"
EXCHANGE_BROKER_CONTROL_PORT="${DASHBOARD_SMOKE_EXCHANGE_BROKER_CONTROL_PORT:-18887}"
# Lauf ha-quelle: Fake-Home-Assistant (nur dieser Lauf).
HA_SMOKE_PORT="${DASHBOARD_SMOKE_HA_PORT:-18888}"

RUN_DIR="$SMOKE_DIR/.run"
BIN="$RUN_DIR/bin/dashboard"
FAILED=0

# Laeufe in Ausfuehrungsreihenfolge.
HAUPT_LAEUFE=(kern updates zugang system)
ALLE_LAEUFE=("${HAUPT_LAEUFE[@]}" ohne-dienste bilanz seed falsches-passwort austausch ha-quelle ha-wechsel)

trap env_cleanup EXIT
trap 'exit 130' INT TERM

usage() {
  echo "Aufruf: dashboard/test/smoke/smoke.sh [--run NAME]... | --list" >&2
  echo "Laeufe: ${ALLE_LAEUFE[*]}, haupt (= ${HAUPT_LAEUFE[*]})" >&2
}

# Die Gruppen eines Laufs, in Ausfuehrungsreihenfolge. Jede Gruppe aus gruppe()
# gehoert in mindestens einen Lauf (scripts/tests/test_smoke_runs.py).
gruppen_fuer() {
  case "$1" in
    kern) echo "topics battery_config shelly seed dataflow live_push" ;;
    updates) echo "update_offer package installed update_install" ;;
    zugang) echo "journal users onboarding companion history_exchange" ;;
    system) echo "backup storage network settings_subpages performance monitoring" ;;
    ohne-dienste) echo "services_off" ;;
    bilanz) echo "seed energy_balance companion" ;;
    seed) echo "onboarding_seed" ;;
    falsches-passwort) echo "mqtt_falsch" ;;
    austausch) echo "exchange" ;;
    ha-quelle) echo "ha_source ha_automation ha_history" ;;
    ha-wechsel) echo "ha_switch" ;;
    *) return 1 ;;
  esac
}

# Setzt alle Schalter auf den Stand "aus". Jeder Lauf schaltet nur sein Noetiges an.
setze_grundstand() {
  FIXTURE=""
  SEED_DATA=""
  SEED_ENERGY=""
  DEVICE_SOURCES=()
  SIMULATE=0
  HTTPS=0
  JOURNAL=0
  INSTALLED=0
  PACKAGE=0
  UPDATES=0
  SERVICES_OFF=0
  PACKAGE_ARCHIVE=""
  SEED_JSON=""
  MQTT_USERNAME=""
  MQTT_PASSWORD=""
  MQTT_BROKER_PASSWORD=""
  PERFORMANCE_FAKE=0
  PORT_MANIFESTS=0
  FORM=""
  EXCHANGE_MQTT_PORT=""
  BROKER_CONTROL_PORT=""
  EXCHANGE_BROKER_CONTROL_PORT=""
  FAKE_HA_PORT=""
  HISTORY_DAYS=""
  DEVICE_SOURCE=""
  AUTOMATION=0
  HA_FIXTURE=""
  unset ENERGY_NODE_HA_URL SUPERVISOR_TOKEN
}

# Lauf seed: Vorgaben des Installers als onboarding-seed.json neben auth.pw.
konfiguriere_seed() {
  setze_demo_quellen
  SEED_JSON='{"version":1,"theme":"stromblau","users":[{"name":"smoke-seed","template":"view","password":"smoke-seed-pass-1"}],"later":["guest"]}'
}

# Quellen und Fixture wie die Demo (demo/demo.sh, Standard).
setze_demo_quellen() {
  FIXTURE="$FIXTURES/demo.json"
  SEED_DATA="$FIXTURES/seed/demo"
  DEVICE_SOURCES=(
    "$REPO_DIR/services/battery_soc"
    "$REPO_DIR/services/automation"
    "$REPO_DIR/services/shelly"
    "$FIXTURES/devices/demo"
  )
}

# Lauf falsches-passwort: der Broker verlangt ein Passwort, das Dashboard schickt ein anderes.
konfiguriere_falsches_passwort() {
  setze_demo_quellen
  MQTT_USERNAME="smoke-mqtt"
  MQTT_PASSWORD="smoke-falsch-1"
  MQTT_BROKER_PASSWORD="smoke-richtig-1"
}

# Lauf ha-quelle: Form addon, Geraetequelle ha. Das Fake-Home-Assistant liest das Haus
# aus fixtures/ha/haus.json, der Broker traegt wie in der Demo weiter MQTT.
konfiguriere_ha_quelle() {
  setze_demo_quellen
  FORM=addon
  DEVICE_SOURCE=ha
  SEED_ENERGY="$FIXTURES/seed/ha/energy.json"
  AUTOMATION=1
  FAKE_HA_PORT="$HA_SMOKE_PORT"
  HISTORY_DAYS=3
  export ENERGY_NODE_HA_URL="ws://127.0.0.1:$FAKE_HA_PORT/core/websocket"
  export SUPERVISOR_TOKEN=fake-token
}

# Lauf austausch: Form addon, Quell-Broker mit der Demo und dem fremden Knoten, zweiter
# Broker leer auf EXCHANGE_MQTT_PORT. Beide Broker haben einen Steuerport fuer /log und /state.
# Der Quell-Broker kennt nur eine Fixture, deshalb wird die Demo mit fremder-node.json
# zusammengefuegt (nach $RUN_DIR, nicht in die Demo-Fixtures).
konfiguriere_austausch() {
  setze_demo_quellen
  FORM=addon
  EXCHANGE_MQTT_PORT="${DASHBOARD_SMOKE_EXCHANGE_MQTT_PORT:-18885}"
  BROKER_CONTROL_PORT="${DASHBOARD_SMOKE_BROKER_CONTROL_PORT:-18886}"
  EXCHANGE_BROKER_CONTROL_PORT="${DASHBOARD_SMOKE_EXCHANGE_BROKER_CONTROL_PORT:-18887}"
  FIXTURE="$RUN_DIR/austausch-quelle.json"
  python3 -c '
import json, sys
demo, fremd, ziel = sys.argv[1:4]
daten = json.load(open(demo, encoding="utf-8")) + json.load(open(fremd, encoding="utf-8"))
json.dump(daten, open(ziel, "w", encoding="utf-8"), ensure_ascii=False)
' "$FIXTURES/demo.json" "$FIXTURES/fremder-node.json" "$FIXTURE" || {
    echo "FEHLER: Fixture fuer den Austausch-Lauf konnte nicht gebaut werden" >&2
    exit 1
  }
}

# Lauf ha-wechsel: Form addon, Quelle mqtt. Der Broker hat vier Geraete (aus der Demo) und einen
# leeren Austausch-Broker, damit config.json den Abschnitt exchange bekommt und die Geraete den
# Vorsatz mqtt/ tragen. Das Fake-HA spiegelt die vier Geraete (mqtt-spiegel.json). Energierolle und
# Energierolle als Seed, Regeln als Geraetekonfiguration in $RUN_DIR (eine Regel auf dem gespiegelten
# Schalter, eine auf einem rohen Topic). Die Regeln liegen in devices/, deshalb kommt ihr Ordner
# nach den Demo-Quellen, die spaetere Quelle gewinnt.
konfiguriere_ha_wechsel() {
  setze_demo_quellen
  DEVICE_SOURCES+=("$RUN_DIR/ha-wechsel-geraete")
  FORM=addon
  EXCHANGE_MQTT_PORT="${DASHBOARD_SMOKE_EXCHANGE_MQTT_PORT:-18885}"
  FAKE_HA_PORT="$HA_SMOKE_PORT"
  HA_FIXTURE="$FIXTURES/ha/mqtt-spiegel.json"
  export ENERGY_NODE_HA_URL="ws://127.0.0.1:$FAKE_HA_PORT/core/websocket"
  export SUPERVISOR_TOKEN=fake-token
  FIXTURE="$RUN_DIR/ha-wechsel-quelle.json"
  SEED_DATA="$RUN_DIR/ha-wechsel-seed"
  rm -f "$SEED_DATA/automation_rules.json"
  mkdir -p "$SEED_DATA" "$RUN_DIR/ha-wechsel-geraete" || exit 1
  python3 - "$FIXTURES/demo.json" "$FIXTURES/seed/demo/energy.json" "$FIXTURE" "$SEED_DATA" "$RUN_DIR/ha-wechsel-geraete" <<'PY'
import json, sys
demo, energie, ziel, seed, geraete_dir = sys.argv[1:6]
geraete = {"plug_balkon", "relais_keller", "wallbox", "ht_bad"}
# Broker: nur die Discovery-Nachrichten der vier Geraete, damit die Quelle genau vier MQTT-Geraete hat.
nachrichten = [
    n for n in json.load(open(demo, encoding="utf-8"))
    if n["topic"].startswith("homeassistant/")
    and n["payload"].get("device", {}).get("identifiers", [None])[0] in geraete
]
json.dump(nachrichten, open(ziel, "w", encoding="utf-8"), ensure_ascii=False)
# Energierolle auf dem gespiegelten Schalter, sonst leere Zuordnung.
energy = json.load(open(energie, encoding="utf-8"))
energy["assignments"] = {"mqtt/plug_balkon_steckdose": {"role": "switch"}}
energy["groups"] = {}
energy["chains"] = {}
json.dump(energy, open(f"{seed}/energy.json", "w", encoding="utf-8"), ensure_ascii=False)
# Regeln: eine auf dem gespiegelten Schalter (Vorsatz mqtt/), eine auf einem Topic ohne Discovery.
def regel(rule_id, topic):
    return {
        "id": rule_id, "name": rule_id, "enabled": True, "cooldown_seconds": 60,
        "conditions": [{"type": "topic_value", "topic": "mqtt/plug/balkon/status",
                        "comparison": "above", "value": 0, "hold_seconds": 5}],
        "actions": [{"type": "publish", "topic": topic, "payload_source": "constant", "payload": "ON"}],
    }
rules = {
    "version": 1,
    "settings": {"tick_interval_s": 10, "settling_seconds": 60, "publish_allowed_prefixes": ["plug/"]},
    "rules": [
        regel("smoke_wechsel_gespiegelt", "mqtt/plug/balkon/output/set"),
        regel("smoke_wechsel_roh", "mqtt/steuerung/manuell/set"),
    ],
    "scenarios": [],
}
json.dump(rules, open(f"{geraete_dir}/automation_rules.json", "w", encoding="utf-8"), ensure_ascii=False)
PY
  if [[ $? -ne 0 ]]; then
    echo "FEHLER: Fixtures fuer den Wechsel-Lauf konnten nicht gebaut werden" >&2
    exit 1
  fi
}

konfiguriere_haupt() {
  setze_demo_quellen
  HTTPS=1
  SIMULATE=1
  JOURNAL=1
  INSTALLED=1
  PACKAGE=1
  UPDATES=1
  SERVICES_OFF=0
  PERFORMANCE_FAKE=1
  PORT_MANIFESTS=1
}

konfiguriere_ohne_dienste() {
  setze_demo_quellen
  SERVICES_OFF=1
}

konfiguriere_bilanz() {
  FIXTURE="$FIXTURES/energie-ueberschuss.json"
  SEED_DATA="$FIXTURES/seed/energie-alle-karten"
  DEVICE_SOURCES=("$REPO_DIR/services/battery_soc")
}

# Eine Gruppe aus checks/ ausfuehren. Gruppen setzen FAILED=1 bei Fehlern.
gruppe() {
  case "$1" in
    topics) checks_topics ;;
    battery_config) checks_battery_config ;;
    shelly) checks_shelly ;;
    seed) checks_seed ;;
    dataflow) checks_dataflow ;;
    live_push) checks_live_push ;;
    update_offer) checks_update_offer ;;
    package) checks_package ;;
    installed) checks_installed ;;
    journal) checks_journal ;;
    users) checks_users ;;
    onboarding) checks_onboarding ;;
    onboarding_seed) checks_onboarding_seed ;;
    mqtt_falsch) checks_mqtt_falsch ;;
    update_install) checks_update_install ;;
    companion) checks_companion ;;
    history_exchange) checks_history_exchange ;;
    services_off) checks_services_off ;;
    energy_balance) checks_energy_balance ;;
    backup) checks_backup ;;
    storage) checks_storage ;;
    network) checks_network ;;
    settings_subpages) checks_settings_subpages ;;
    performance) checks_performance ;;
    monitoring) checks_monitoring ;;
    exchange) checks_exchange ;;
    ha_source) checks_ha_source ;;
    ha_automation) checks_ha_automation ;;
    ha_history) checks_ha_history ;;
    ha_switch) checks_ha_switch ;;
    *)
      echo "FEHLER: unbekannte Gruppe $1" >&2
      return 1
      ;;
  esac
}

# Start der Dienste und Ausfuehrung der Gruppen. Gibt 1 zurueck, wenn der Start
# scheitert oder eine Gruppe fehlschlaegt. WORK bleibt dann erhalten.
starte_und_pruefe() {
  local group
  env_seed_data || return 1
  env_installed_state || return 1
  env_make_package || return 1
  env_write_cert || return 1
  env_prepare_devices || return 1
  env_prepare_storage || return 1
  env_write_config || return 1
  if [[ "${PORT_MANIFESTS:-0}" == "1" ]]; then
    env_seed_port_manifests || return 1
  fi
  if [[ -n "$SEED_JSON" ]]; then
    printf '%s' "$SEED_JSON" > "$WORK/onboarding-seed.json" || return 1
  fi
  env_start_broker
  env_start_fake_github
  if [[ -n "$FAKE_HA_PORT" ]]; then
    env_start_fakeha "$RUN_DIR/bin/fakeha" "${HA_FIXTURE:-$FIXTURES/ha/haus.json}" "$FAKE_HA_PORT" ${HISTORY_DAYS:+--history-days "$HISTORY_DAYS"}
  fi
  env_start_dashboard "$BIN"
  env_wait_dashboard || return 1
  env_login || {
    echo "FEHLER: Admin-Anmeldung fehlgeschlagen" >&2
    return 1
  }
  if [[ "${AUTOMATION:-0}" == "1" ]]; then
    env_start_automation
  fi
  env_start_fake_companion
  env_start_console

  FAILED=0
  for group in "$@"; do
    gruppe "$group" || FAILED=1
  done
  [[ $FAILED -eq 0 ]]
}

# Ein Lauf: Ports pruefen, frisch starten, Gruppen, Abbau, Aufraeumen.
# Aufruf: fuehre_lauf NAME GRUPPE...
fuehre_lauf() {
  local name="$1" ok=0 port
  shift
  echo "=== Lauf $name ==="
  for port in "$HTTP_PORT" "$MQTT_PORT" "$UPDATES_API_PORT" "$COMPANION_PORT" "$CONSOLE_PORT" \
    ${EXCHANGE_MQTT_PORT:+"$EXCHANGE_MQTT_PORT"} ${BROKER_CONTROL_PORT:+"$BROKER_CONTROL_PORT"} \
    ${EXCHANGE_BROKER_CONTROL_PORT:+"$EXCHANGE_BROKER_CONTROL_PORT"} ${FAKE_HA_PORT:+"$FAKE_HA_PORT"}; do
    if ! env_require_port "$port"; then
      echo "Lauf $name: FEHLGESCHLAGEN (Port $port belegt)"
      return 1
    fi
  done

  WORK="$(mktemp -d "$RUN_DIR/$name-XXXXXX")" || return 1
  ENV_PIDS=()
  starte_und_pruefe "$@" || ok=1
  env_cleanup

  if [[ $ok -eq 0 ]]; then
    rm -rf "$WORK"
    echo "Lauf $name: bestanden"
    return 0
  fi
  echo "Lauf $name: FEHLGESCHLAGEN ($WORK)"
  return 1
}

# Legt den Binary-Ordner an und baut das Dashboard genau einmal je Aufruf.
vorbereiten() {
  mkdir -p "$RUN_DIR/bin" || return 1
  echo "Baue Dashboard nach $BIN"
  env_build_dashboard "$BIN" || {
    echo "FEHLER: Dashboard konnte nicht gebaut werden" >&2
    return 1
  }
  env_build_fakeha "$RUN_DIR/bin/fakeha" || {
    echo "FEHLER: Fake-Home-Assistant konnte nicht gebaut werden" >&2
    return 1
  }
}

WANTED=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --run)
      if [[ $# -lt 2 ]]; then
        echo "FEHLER: --run braucht einen Namen" >&2
        usage
        exit 2
      fi
      if [[ "$2" == haupt ]]; then
        WANTED+=("${HAUPT_LAEUFE[@]}")
      elif gruppen_fuer "$2" >/dev/null; then
        WANTED+=("$2")
      else
        echo "FEHLER: unbekannter Lauf $2" >&2
        usage
        exit 2
      fi
      shift 2
      ;;
    --list)
      for name in "${ALLE_LAEUFE[@]}"; do
        echo "$name: $(gruppen_fuer "$name")"
      done
      exit 0
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "FEHLER: unbekannte Option $1" >&2; usage; exit 2 ;;
  esac
done
if (( ${#WANTED[@]} == 0 )); then
  WANTED=("${ALLE_LAEUFE[@]}")
fi

vorbereiten || exit 1

# Reihenfolge fest, egal in welcher Reihenfolge --run angegeben wurde.
RESULT=0
for name in "${ALLE_LAEUFE[@]}"; do
  wanted=0
  for w in "${WANTED[@]}"; do
    [[ "$w" == "$name" ]] && wanted=1
  done
  [[ $wanted -eq 1 ]] || continue

  setze_grundstand
  case "$name" in
    ohne-dienste) konfiguriere_ohne_dienste ;;
    bilanz) konfiguriere_bilanz ;;
    seed) konfiguriere_seed ;;
    falsches-passwort) konfiguriere_falsches_passwort ;;
    austausch) konfiguriere_austausch ;;
    ha-quelle) konfiguriere_ha_quelle ;;
    ha-wechsel) konfiguriere_ha_wechsel ;;
    *) konfiguriere_haupt ;;
  esac
  read -r -a GRUPPEN <<<"$(gruppen_fuer "$name")"
  fuehre_lauf "$name" "${GRUPPEN[@]}" || RESULT=1
done

exit "$RESULT"
