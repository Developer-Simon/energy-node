#!/usr/bin/env bash
# Persistentes lokales Dashboard mit allen Fakes: Broker, Companion,
# Konsole und GitHub-Releases. Der Zustand (Benutzer, Layout, Verlauf)
# bleibt unter demo/.state erhalten, bis --reset ihn loescht.
#
#   demo/demo.sh                     # Demo starten, Zustand bleibt
#   demo/demo.sh --reset             # Zustand loeschen, dann neu einrichten
#   demo/demo.sh --docs              # Fixture fuer die Doku-Bilder, Zustand in demo/.run/docs
#   demo/demo.sh --example           # frischer leerer Node mit Beispiel-Set, Zustand in demo/.run/example
#   demo/demo.sh --no-simulate       # PV, Netz, Batterie und Last bleiben stehen
#   demo/demo.sh --new-cert          # TLS-Zertifikat neu erzeugen, Zustand bleibt
#   demo/demo.sh --devices DIR       # zusaetzliche Konfigurationen, spaetere Quelle gewinnt
#   demo/demo.sh --form addon        # Form des Knotens: pi (Standard), addon oder compose
#   demo/demo.sh --form addon --source ha   # Geraete aus einem Fake-Home-Assistant statt MQTT-Discovery
#   demo/demo.sh --ha-fixture mqtt-spiegel.json   # anderes Haus fuer das Fake-Home-Assistant (fixtures/ha/)
#   demo/demo.sh --stop              # laufende Demo beenden (mit --docs: die Docs-Instanz, mit --example: die Beispiel-Instanz)
#
# Abbruch mit Strg-C beendet Dashboard und alle Fakes.

set -uo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=demo/lib/env.sh
source "$SCRIPT_DIR/lib/env.sh"

usage() {
  cat >&2 <<'EOT'
Aufruf: demo/demo.sh [--reset] [--new-cert] [--docs | --example] [--no-simulate] [--devices DIR]...
        demo/demo.sh [--form <pi|addon|compose>] [--source <mqtt|ha>] [--ha-fixture <datei>]
        demo/demo.sh --stop [--docs | --example]
        demo/demo.sh -h | --help

Optionen:
  --reset          Zustand unter demo/.state loeschen, dann neu einrichten
  --new-cert       TLS-Zertifikat neu erzeugen, Zustand bleibt
  --docs           Fixture fuer die Doku-Bilder, Zustand in demo/.run/docs
  --example        frischer leerer Node mit Beispiel-Set, Zustand in demo/.run/example
  --no-simulate    PV, Netz, Batterie und Last bleiben stehen
  --devices DIR    zusaetzliche Konfigurationen, mehrfach moeglich, spaetere Quelle gewinnt
  --form FORM      Form des Knotens: pi (Standard), addon oder compose
  --source QUELLE  Geraetequelle: mqtt (Standard) oder ha (Fake-Home-Assistant), nur mit --form addon
  --ha-fixture DATEI  Haus des Fake-Home-Assistant, Datei in fixtures/ha (Standard haus.json)
  --stop           laufende Demo beenden (mit --docs: die Docs-Instanz, mit --example: die Beispiel-Instanz)
  -h, --help       diese Hilfe

Umgebungsvariablen (Ports, Standard in Klammern):
  DASHBOARD_DEMO_PORT               Dashboard (18200)
  DASHBOARD_DEMO_COMPANION_PORT     Companion (18201)
  DASHBOARD_DEMO_CONSOLE_PORT       Fake-Konsole (18202)
  DASHBOARD_DEMO_MQTT_PORT          MQTT-Broker (18283)
  DASHBOARD_DEMO_UPDATES_API_PORT   GitHub-Releases-Fake (18284)
  DASHBOARD_DEMO_BROKER_CONTROL_PORT  Steuerport des Brokers (18285)
  DASHBOARD_DEMO_HA_PORT            Fake-Home-Assistant bei --source ha (18450)
  DASHBOARD_DEMO_INGRESS_PORT       Ingress-Proxy fuer die Form addon (18310)
EOT
}

MODE=demo
RESET=0
NEW_CERT=0
STOP=0
SIMULATE=1
EXTRA_DEVICES=()
SOURCE=mqtt
HA_FIXTURE_FILE=haus.json
FORM_CHOICE=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --reset) RESET=1; shift ;;
    --new-cert) NEW_CERT=1; shift ;;
    --stop) STOP=1; shift ;;
    --docs)
      if [[ "$MODE" == example ]]; then
        echo "FEHLER: --example und --docs schliessen sich aus" >&2
        exit 2
      fi
      MODE=docs; shift
      ;;
    --example)
      if [[ "$MODE" == docs ]]; then
        echo "FEHLER: --example und --docs schliessen sich aus" >&2
        exit 2
      fi
      MODE=example; shift
      ;;
    --no-simulate) SIMULATE=0; shift ;;
    --devices)
      if [[ $# -lt 2 ]]; then
        echo "FEHLER: --devices braucht ein Verzeichnis" >&2
        exit 2
      fi
      if ! dir="$(cd "$2" 2>/dev/null && pwd)"; then
        echo "FEHLER: Verzeichnis $2 existiert nicht" >&2
        exit 2
      fi
      EXTRA_DEVICES+=("$dir")
      shift 2
      ;;
    --form)
      if [[ $# -lt 2 ]]; then
        echo "FEHLER: --form braucht eine Form (pi, addon, compose)" >&2
        exit 2
      fi
      case "$2" in
        pi|addon|compose) export ENERGY_NODE_FORM="$2"; FORM_CHOICE="$2" ;;
        *) echo "FEHLER: unbekannte Form $2, erlaubt: pi, addon, compose" >&2; exit 2 ;;
      esac
      shift 2
      ;;
    --source)
      if [[ $# -lt 2 ]]; then
        echo "FEHLER: --source braucht eine Quelle (mqtt, ha)" >&2
        exit 2
      fi
      case "$2" in
        mqtt|ha) SOURCE="$2" ;;
        *) echo "FEHLER: unbekannte Quelle $2, erlaubt: mqtt, ha" >&2; exit 2 ;;
      esac
      shift 2
      ;;
    --ha-fixture)
      if [[ $# -lt 2 ]]; then
        echo "FEHLER: --ha-fixture braucht eine Datei aus fixtures/ha" >&2
        exit 2
      fi
      if [[ ! -f "$FIXTURES/ha/$2" ]]; then
        echo "FEHLER: Haus $2 fehlt in fixtures/ha" >&2
        exit 2
      fi
      HA_FIXTURE_FILE="$2"
      shift 2
      ;;
    -h|--help) usage; exit 0 ;;
    *) echo "FEHLER: unbekannte Option $1" >&2; usage; exit 2 ;;
  esac
done

# --source ha gibt es nur in der Form addon (wie die Dashboard-Pruefung von device_source).
if [[ "$SOURCE" == ha && "$FORM_CHOICE" != addon ]]; then
  echo "FEHLER: --source ha braucht --form addon" >&2
  exit 2
fi

# Die Variablen dieses Blocks werden von env.sh gelesen.
# shellcheck disable=SC2034
# Demo-Ports. Smoke-Test nutzt 181xx, die Demo 182xx.
HTTP_PORT="${DASHBOARD_DEMO_PORT:-18200}"
COMPANION_PORT="${DASHBOARD_DEMO_COMPANION_PORT:-18201}"
CONSOLE_PORT="${DASHBOARD_DEMO_CONSOLE_PORT:-18202}"
MQTT_PORT="${DASHBOARD_DEMO_MQTT_PORT:-18283}"
UPDATES_API_PORT="${DASHBOARD_DEMO_UPDATES_API_PORT:-18284}"
BROKER_CONTROL_PORT="${DASHBOARD_DEMO_BROKER_CONTROL_PORT:-18285}"
HA_PORT="${DASHBOARD_DEMO_HA_PORT:-18450}"
INGRESS_PORT="${DASHBOARD_DEMO_INGRESS_PORT:-18310}"

# Form addon: der zweite Broker ergibt den Abschnitt exchange. Nur damit tragen die
# MQTT-Geraete die Kennung mqtt/, die der Wechsel auf Home Assistant braucht.
if [[ "$MODE" == demo && "$FORM_CHOICE" == addon ]]; then
  EXCHANGE_MQTT_PORT="${EXCHANGE_MQTT_PORT:-${DASHBOARD_DEMO_EXCHANGE_MQTT_PORT:-18290}}"
fi

HTTPS=1
JOURNAL=1
INSTALLED=1
PACKAGE=1
UPDATES=1
SERVICES_OFF=0

if [[ "$MODE" == docs ]]; then
  WORK="$DEMO_DIR/.run/docs"
  FIXTURE="$FIXTURES/alle-funktionen.json"
  SEED_DATA="$FIXTURES/seed/docs-screenshots"
  DEVICE_SOURCES=(
    "$REPO_DIR/services/battery_soc"
    "$REPO_DIR/services/automation"
    "$FIXTURES/devices/docs-screenshots"
  )
elif [[ "$MODE" == example ]]; then
  # Frische Installation: kein Layout, keine Einstellungen, Einrichtung offen.
  # Das Beispiel-Set kommt erst in env_apply_example, keine Demo-Geraete aus fixtures/devices.
  WORK="$DEMO_DIR/.run/example"
  FIXTURE="$FIXTURES/leer.json"
  SEED_DATA=""
  SIMULATE=0
  EXAMPLE_SERVICES=1
  DEVICE_SOURCES=(
    "$REPO_DIR/services/battery_soc"
    "$REPO_DIR/services/automation"
    "$REPO_DIR/services/shelly"
    "$REPO_DIR/services/apsystems_ez1"
  )
else
  WORK="$DEMO_DIR/.state"
  FIXTURE="$FIXTURES/demo.json"
  SEED_DATA="$FIXTURES/seed/demo"
  DEVICE_SOURCES=(
    "$REPO_DIR/services/battery_soc"
    "$REPO_DIR/services/automation"
    "$REPO_DIR/services/shelly"
    "$FIXTURES/devices/demo"
  )
fi
# Startet die Quelle ha, tragen die Energie-Zuordnungen die Kennungen ha/<Registry-ID>.
if [[ "$SOURCE" == ha ]]; then
  SEED_ENERGY="$FIXTURES/seed/ha/energy.json"
fi
if (( ${#EXTRA_DEVICES[@]} > 0 )); then
  DEVICE_SOURCES+=("${EXTRA_DEVICES[@]}")
fi

# Beendet die laufende Demo ueber ihre PID-Datei. Ihr Trap raeumt Dashboard und Fakes ab.
stop_demo() {
  local pidfile="$WORK/demo.pid" pid
  if [[ ! -f "$pidfile" ]] || ! pid="$(<"$pidfile")" || [[ ! "$pid" =~ ^[0-9]+$ ]] \
    || ! tr '\0' ' ' < "/proc/$pid/cmdline" 2>/dev/null | grep -q 'demo\.sh'; then
    echo "Keine laufende Demo gefunden ($pidfile)"
    rm -f "$pidfile"
    return 0
  fi
  kill "$pid" 2>/dev/null
  local _
  for _ in $(seq 1 50); do
    kill -0 "$pid" 2>/dev/null || { echo "Demo beendet (PID $pid)"; return 0; }
    sleep 0.2
  done
  echo "FEHLER: Demo (PID $pid) laeuft nach 10 s noch" >&2
  return 1
}
if [[ $STOP -eq 1 ]]; then
  stop_demo
  exit $?
fi

# Eine zweite Instanz mit demselben Zustandsordner loescht oder verfaelscht den
# Zustand der laufenden (docs und example raeumen ihn beim Start weg). Die
# Portpruefung faengt das nicht ab, wenn die zweite Instanz andere Ports nimmt.
if [[ -f "$WORK/demo.pid" ]] && running_pid="$(<"$WORK/demo.pid")" && [[ "$running_pid" =~ ^[0-9]+$ ]] \
  && tr '\0' ' ' < "/proc/$running_pid/cmdline" 2>/dev/null | grep -q 'demo\.sh'; then
  stop_hint="demo/demo.sh --stop"
  [[ "$MODE" == demo ]] || stop_hint+=" --$MODE"
  echo "FEHLER: In $WORK laeuft schon eine Demo (PID $running_pid). Erst beenden: $stop_hint" >&2
  exit 1
fi

# Nichts starten und nichts loeschen, solange einer der Ports belegt ist.
for port in "$HTTP_PORT" "$COMPANION_PORT" "$CONSOLE_PORT" "$MQTT_PORT" "$UPDATES_API_PORT" "$BROKER_CONTROL_PORT" "$INGRESS_PORT" ${EXCHANGE_MQTT_PORT:-}; do
  env_require_port "$port" || exit 1
done
# Das Fake-Home-Assistant laeuft in jeder Demo, damit man zur Laufzeit auf ha wechseln kann.
# Ausserhalb der Demo nur bei ha oder der Form addon.
WITH_HA=0
if [[ "$MODE" == demo || "$SOURCE" == ha || "$FORM_CHOICE" == addon ]]; then
  WITH_HA=1
  env_require_port "$HA_PORT" || exit 1
fi
# Die Konfiguration setzt device_source, das Dashboard liest das Fake-HA ueber diese Adresse.
# Die Zugangsdaten gelten auch, wenn die Quelle erst zur Laufzeit auf ha wechselt.
if [[ "$SOURCE" == ha ]]; then
  export DEVICE_SOURCE=ha
fi
export ENERGY_NODE_HA_URL="ws://127.0.0.1:$HA_PORT/core/websocket"
export SUPERVISOR_TOKEN=fake-token
# Die Quelle, die gerade gilt. Der Automationsdienst laeuft in der Form addon und bei ha.
RUN_SOURCE="$SOURCE"
automation_wanted() {
  [[ "${ENERGY_NODE_FORM:-}" == addon || "$RUN_SOURCE" == ha ]]
}

PIDFILE="$WORK/demo.pid"
cleanup_all() {
  env_cleanup
  [[ "$(cat "$PIDFILE" 2>/dev/null)" == "$$" ]] && rm -f "$PIDFILE"
  if [[ "$MODE" == docs || "$MODE" == example ]]; then
    rm -rf "$WORK"
  fi
}
trap cleanup_all EXIT
trap 'exit 130' INT TERM

if [[ "$MODE" == docs || "$MODE" == example ]]; then
  rm -rf "$WORK"
fi
if [[ $RESET -eq 1 ]]; then
  rm -rf "$WORK"
  echo "Demo-Zustand geloescht"
fi

mkdir -p "$WORK/bin" "$WORK/data" || exit 1
echo "$$" > "$PIDFILE"
# Neustart der Container-Formen (Wechsel der Geraetequelle). $WORK/bin steht beim Dashboard im PATH.
cp "$FAKES/fake_s6_svc.sh" "$WORK/bin/s6-svc" && chmod +x "$WORK/bin/s6-svc" || exit 1
export FAKE_S6_WORK="$WORK"
if [[ ! -f "$WORK/.initialized" ]]; then
  echo "Erster Start, Zustand wird eingerichtet"
  # Ein abgebrochener Erststart hinterlaesst halbe Daten. Die werden verworfen.
  rm -rf "$WORK/data" "$WORK/installer-state"
  mkdir -p "$WORK/data" || exit 1
fi

# Jeder Start: Seed, Installer-Zustand, Paket und Zertifikat sind idempotent,
# Konfigurationen werden neu geprueft (Schemas immer erneuert).
env_seed_data || exit 1
# Messketten-Verlauf der letzten 14 Tage fuer den Reiter Effizienz. Vorhandene Monatsdateien bleiben.
if [[ "$MODE" == demo ]]; then
  python3 "$DEMO_DIR/lib/seed_chain_stats.py" "$WORK/data" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" || exit 1
  # Meldungen der Messkette nach 30 s statt nach Minuten, damit man sie in der Sichtpruefung sieht.
  export ENERGY_NODE_CHAIN_HOLD_SECONDS=30
  # Messketten-Vorschlaege ohne Mindesttage und schon mit 3 aktiven Minuten, statt mit 720.
  export ENERGY_NODE_CHAIN_SUGGEST_FAST=1
  # Regelpruefung der Automationen schon ab 3 Ausloesungen pro Stunde statt 12.
  export ENERGY_NODE_AUTOLEARN_FAST=1
  # Der Automationsdienst laedt alle Manifeste, also auch fuer Dienste ohne Demo-Geraete.
  export AUTOMATION=1
  # Home-Assistant-Ports: ein Expertenport (nina) und ein kuratierter (forecast_solar) fuer die Protokolle.
  env_seed_port_manifests || exit 1
  PORT_MANIFESTS=1
  # Seite Leistung mit erfundenen Messwerten, sonst liest sie den echten Prozessverbrauch des Rechners.
  export ENERGY_NODE_PERFORMANCE_FAKE=1
  # Szenario der Demo-Konsole (Tab Leistung): ohne Datei gilt das Preset good.
  rm -f "$WORK/fake-performance.json"
  export ENERGY_NODE_PERFORMANCE_FAKE_FILE="$WORK/fake-performance.json"
fi
env_installed_state || exit 1
env_make_package || exit 1
# --new-cert verwirft das vorhandene Zertifikat, env_write_cert legt dann ein
# neues an. Mit --reset ist das ohnehin der Fall, weil WORK geleert wird.
if [[ "$NEW_CERT" == "1" ]]; then
  rm -f "$WORK/tls.crt" "$WORK/tls.key"
fi
env_write_cert || exit 1
env_prepare_devices || exit 1
if [[ "$MODE" == example ]]; then
  env_apply_example || exit 1
fi
env_prepare_storage || exit 1
env_write_config || exit 1

echo "Baue Dashboard"
env_build_dashboard "$WORK/bin/dashboard" || {
  echo "FEHLER: Dashboard konnte nicht gebaut werden" >&2
  exit 1
}
if [[ "$WITH_HA" == 1 ]]; then
  echo "Baue Fake-Home-Assistant"
  env_build_fakeha "$WORK/bin/fakeha" || {
    echo "FEHLER: Fake-Home-Assistant konnte nicht gebaut werden" >&2
    exit 1
  }
fi

env_start_broker
env_start_fake_github
if [[ "$WITH_HA" == 1 ]]; then
  # Vor dem Dashboard, damit der erste Verbindungsversuch schon ins Leere geht. Tick: Leistungen schwanken.
  # 14 Tage Verlauf und Statistik mit Zaehlern. In der Demo immer, weil die Konsole zur Laufzeit
  # auf ha wechseln kann.
  HA_HISTORY_ARGS=()
  if [[ "$MODE" == demo || "$SOURCE" == ha ]]; then
    HA_HISTORY_ARGS=(--history-days 14)
  fi
  env_start_fakeha "$WORK/bin/fakeha" "$FIXTURES/ha/$HA_FIXTURE_FILE" "$HA_PORT" --tick 2s ${HA_HISTORY_ARGS[@]+"${HA_HISTORY_ARGS[@]}"}
fi
env_start_dashboard "$WORK/bin/dashboard"
env_wait_dashboard || exit 1
if [[ "$MODE" == demo ]]; then
  # Ingress-Proxy vor dem Dashboard: die Form addon nimmt nur seine Anfragen an.
  env_start_ingress_proxy
fi
env_start_fake_companion
COMPANION_PID="${ENV_PIDS[-1]}"
# Reiter Form der Konsole: aktuelle Form und Anfrage fuer einen Wechsel (siehe supervise_dashboard).
FORM_TAB=1
rm -f "$WORK/form-request"
printf '%s\n' "${ENERGY_NODE_FORM:-pi}" | tr '[:upper:]' '[:lower:]' > "$WORK/form-current"
# Reiter Container der Konsole: aktuelle Quelle und Anfrage fuer einen Wechsel (siehe supervise_dashboard).
rm -f "$WORK/source-request"
printf '%s\n' "$SOURCE" > "$WORK/source-current"
env_start_console
if [[ "$MODE" == example ]]; then
  env_start_example_services
fi
if automation_wanted; then
  env_start_automation
fi

echo "Startcheck:"
check_part() { # Name, Log, Befehl...
  local name="$1" log="$2"
  shift 2
  if "$@" > /dev/null 2>&1; then
    echo "  ok    $name"
  else
    echo "  FEHLT $name (Log: $log)"
  fi
}
check_dashboard() { # Health verlangt eine Anmeldung
  env_login && api "$BASE/api/v1/health" > /dev/null
}
check_broker() {
  [[ -n "$(ss -lntH "sport = :$MQTT_PORT" 2>/dev/null)" ]]
}
check_companion() {
  kill -0 "$COMPANION_PID" || return 1
  # Der Peer hat sich angemeldet und sein Angebot gesendet (sonst fuellt sich die Statistik nicht)
  local _
  for _ in $(seq 1 20); do
    grep -q "Angebot gesendet" "$WORK/fake-companion.log" && return 0
    sleep 0.5
  done
  return 1
}
check_console() {
  curl -sf -m 5 "http://127.0.0.1:$CONSOLE_PORT/" > /dev/null
}
check_broker_control() {
  curl -sf -m 5 "http://127.0.0.1:$BROKER_CONTROL_PORT/state" > /dev/null
}
check_updates() {
  curl -sf -m 5 "http://127.0.0.1:$UPDATES_API_PORT/" > /dev/null
}
check_fakeha() {
  curl -sf -m 5 "http://127.0.0.1:$HA_PORT/control/calls" > /dev/null
}
check_part "Dashboard" "$WORK/dashboard.log" check_dashboard
check_part "MQTT-Broker" "$WORK/broker.log" check_broker
check_part "Broker-Steuerung" "$WORK/broker.log" check_broker_control
check_part "Fake-Companion" "$WORK/fake-companion.log" check_companion
check_part "Fake-Konsole" "$WORK/fake-console.log" check_console
check_ingress() {
  [[ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$INGRESS_PORT/api/v1/health")" != 000 ]]
}
check_part "Fake-GitHub" "$WORK/updates-api.log" check_updates
if [[ "$WITH_HA" == 1 ]]; then
  check_part "Fake-Home-Assistant" "$WORK/fakeha.log" check_fakeha
fi
if [[ "$MODE" == demo ]]; then
  check_part "Ingress-Proxy" "$WORK/ingress-proxy.log" check_ingress
fi
if [[ "$MODE" == example ]]; then
  # Ein Dienst mit falscher Konfiguration stirbt in Sekunden, daher kurz warten.
  sleep 3
  check_alive() { kill -0 "$1"; }
  check_part "Shelly-Dienst" "$WORK/shelly.log" check_alive "$SHELLY_PID"
  check_part "AP-Systems-Dienst" "$WORK/apsystems.log" check_alive "$APSYSTEMS_PID"
fi

touch "$WORK/.initialized"

echo ""
echo "Dashboard:    $BASE"
echo "Login admin / $PASSWORD"
echo "Konsole:      http://127.0.0.1:$CONSOLE_PORT"
if [[ "$MODE" == demo ]]; then
  echo "Add-on Zugang:  http://127.0.0.1:$INGRESS_PORT (Ingress-Proxy, setzt den HA-Benutzer)"
fi
if [[ "$SOURCE" == ha ]]; then
  echo "Home Assistant: http://127.0.0.1:$HA_PORT (Geraetequelle ha)"
fi
echo "Datenordner:  $WORK"
echo "Selbstsigniertes Zertifikat im Browser bestaetigen."
echo "Nach Codeaenderung neu starten."
echo "Abbruch mit Strg-C."

# Der Fake des Systemhelfers legt bei einem Neustart eine Anfrage ab. Dann startet
# die Schleife das Dashboard neu, damit gestagte Konfiguration und Laufwerke greifen.
# Ohne Anfrage endet die Demo mit dem Dashboard.
# Startet das Dashboard neu: alten Prozess beenden, dann mit der aktuellen Umgebung starten.
restart_dashboard() {
  local pid="$DASHBOARD_PID"
  kill "$pid" 2>/dev/null
  for _ in $(seq 1 50); do
    kill -0 "$pid" 2>/dev/null || break
    sleep 0.2
  done
  kill -9 "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  env_start_dashboard "$WORK/bin/dashboard"
  env_wait_dashboard
}

# Nimmt die Quellenanfrage der Konsole auf. Gueltige Quelle: mqtt oder ha, ha nur mit Form addon.
# Schreibt source-current und device_source in config.json. Die Anfrage wird immer geloescht.
take_source_request() {
  local source=""
  read -r source < "$WORK/source-request" 2>/dev/null || true
  rm -f "$WORK/source-request"
  source="$(printf '%s' "$source" | tr '[:upper:]' '[:lower:]')"
  case "$source" in
    mqtt) ;;
    ha)
      if [[ "${ENERGY_NODE_FORM:-}" != addon ]]; then
        echo "Quelle ha braucht die Form addon, Anfrage verworfen"
        return 1
      fi
      ;;
    *) echo "Unbekannte Quelle '$source', Anfrage verworfen"; return 1 ;;
  esac
  RUN_SOURCE="$source"
  export DEVICE_SOURCE="$source"
  printf '%s\n' "$source" > "$WORK/source-current"
  python3 - "$WORK/config.json" "$source" <<'PY' || return 1
import json
import sys

path, source = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    config = json.load(f)
config["device_source"] = source
with open(path, "w", encoding="utf-8") as f:
    json.dump(config, f, indent=2, ensure_ascii=False)
    f.write("\n")
PY
  echo "Quelle wird auf $source gewechselt"
}

# Startet den Automationsdienst nach jedem Neustart des Dashboards neu. Laeuft er in
# der neuen Form oder Quelle nicht mehr, endet er.
restart_automation() {
  if [[ -n "${AUTOMATION_PID:-}" ]]; then
    kill "$AUTOMATION_PID" 2>/dev/null
    wait "$AUTOMATION_PID" 2>/dev/null
    AUTOMATION_PID=""
  fi
  if automation_wanted; then
    env_start_automation
  fi
}

# Nimmt die Formanfrage der Konsole auf. Gueltige Form: ENERGY_NODE_FORM setzen, form-current
# schreiben, Erfolg (0). Unbekannte Form wird verworfen (1). Die Anfrage wird immer geloescht.
take_form_request() {
  local form=""
  read -r form < "$WORK/form-request" 2>/dev/null || true
  rm -f "$WORK/form-request"
  form="$(printf '%s' "$form" | tr '[:upper:]' '[:lower:]')"
  case "$form" in
    pi|addon|compose) ;;
    *) echo "Unbekannte Form '$form', Anfrage verworfen"; return 1 ;;
  esac
  export ENERGY_NODE_FORM="$form"
  printf '%s\n' "$form" > "$WORK/form-current"
  echo "Form wird auf $form gewechselt"
}

supervise_dashboard() {
  local request="$WORK/restart-request" form_request="$WORK/form-request"
  local source_request="$WORK/source-request" form_switch source_switch
  while true; do
    while kill -0 "$DASHBOARD_PID" 2>/dev/null \
      && [[ ! -f "$request" && ! -f "$form_request" && ! -f "$source_request" ]]; do
      sleep 1
    done
    if [[ ! -f "$request" && ! -f "$form_request" && ! -f "$source_request" ]]; then
      wait "$DASHBOARD_PID" 2>/dev/null
      return 0
    fi
    # Erst die Form, dann die Quelle, die dann die (moeglicherweise neue) Form prueft.
    # Eine Anfrage startet nur neu, wenn sie gueltig ist.
    form_switch=0
    if [[ -f "$form_request" ]] && take_form_request; then form_switch=1; fi
    source_switch=0
    if [[ -f "$source_request" ]] && take_source_request; then source_switch=1; fi
    if [[ ! -f "$request" && "$form_switch" == 0 && "$source_switch" == 0 ]]; then
      continue
    fi
    rm -f "$request"
    echo "Dashboard wird neu gestartet"
    restart_dashboard || return 1
    restart_automation
  done
}
supervise_dashboard || exit 1
