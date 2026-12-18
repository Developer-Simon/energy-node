# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe fuer den Austausch (Lauf austausch, Form addon): der Quell-Broker traegt
# die Demo und den fremden Knoten aus fixtures/fremder-node.json, der Austausch-Broker
# ist leer. Geprueft wird die Trennung beider Verbindungen: Geraete der Quelle tragen
# den Vorsatz mqtt/, die Bilanz bleibt eigen, Befehle gehen nur an die Quelle, und der
# Knotenstatus liegt retained auf dem Austausch-Broker.
# Die Logs der Fake-Broker kommen ueber ihren Steuerport (GET /log, GET /state), weil
# minibroker.py nur dort Client-Publikationen protokolliert. Globals wie BASE, WORK,
# BROKER_CONTROL_PORT, EXCHANGE_BROKER_CONTROL_PORT kommen vom Aufrufer, check und api aus core.sh.

checks_exchange() {
  echo "==> Austausch: Quelle mit Vorsatz, eigene Bilanz, Befehle, Knotenstatus"

  # 1. Geraete: der fremde Knoten heisst mqtt/energy_node, ohne Vorsatz bleiben nur
  #    die eigenen Geraete energy_node (Knotenstatus) und automations (Regeln).
  check "Fremder Knoten ist als Geraet mqtt/energy_node da" \
    "'mqtt/energy_node' in [d['id'] for d in data]" \
    "$BASE/api/v1/devices"
  check "Ohne Vorsatz nur die eigenen Geraete energy_node und automations" \
    "all(d['id'].startswith('mqtt/') or d['id'] in ('energy_node', 'automations') for d in data)" \
    "$BASE/api/v1/devices"

  # 2. Eigene Bilanz (wie energy.sh): die Werte des fremden Knotens stehen nicht darin.
  check "Eigene Bilanz zeigt nicht die Werte aus fremder-node.json" \
    "data['balance'].get('pv') != 9999 and data['balance'].get('grid_export') != 8888" \
    "$BASE/api/v1/energy"

  # 3. Schaltbefehl ueber die API an ein Quell-Geraet: der Befehl erscheint im Log des
  #    Quell-Brokers mit seinem Topic ohne Vorsatz, nicht im Log des Austausch-Brokers.
  local target
  target="$(api "$BASE/api/v1/devices/switches" | python3 -c '
import json, sys
switches = [s for s in json.load(sys.stdin) if s["device_id"].startswith("mqtt/")]
print(switches[0]["entity_id"] if switches else "")
')"
  if [[ -z "$target" ]]; then
    echo "  FEHL Schaltbefehl: kein schaltbares Quell-Geraet gefunden"; FAILED=1
  else
    local command_topic
    command_topic="$(api "$BASE/api/v1/devices" | python3 -c '
import json, sys
uid = sys.argv[1]
for device in json.load(sys.stdin):
    for entity in device.get("entities", []):
        if entity.get("unique_id") == uid:
            print(entity.get("command_topic", ""))
' "$target")"
    local wire_topic="${command_topic#mqtt/}"
    local code
    code="$(curl -s "${CURL_INSECURE[@]}" -m 5 -o "$WORK/exchange-command.json" -w '%{http_code}' \
      -X POST -b "$COOKIES" -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
      -H 'Content-Type: application/json' -d '{"payload":"ON"}' \
      "$BASE/api/v1/entities/$target/command")"
    if [[ "$code" != "200" && "$code" != "202" ]]; then
      echo "  FEHL Schaltbefehl an $target abgelehnt (HTTP $code)"; FAILED=1
    else
      sleep 1
      curl -sf -m 5 "http://127.0.0.1:$BROKER_CONTROL_PORT/log?since=0" > "$WORK/exchange-source-log.json" || true
      curl -sf -m 5 "http://127.0.0.1:$EXCHANGE_BROKER_CONTROL_PORT/log?since=0" > "$WORK/exchange-exchange-log.json" || true
      check_command_on_broker "Schaltbefehl erscheint im Quell-Broker ohne Vorsatz" \
        "$WORK/exchange-source-log.json" "$wire_topic" "yes"
      check_command_on_broker "Schaltbefehl erscheint nicht im Austausch-Broker" \
        "$WORK/exchange-exchange-log.json" "$wire_topic" "no"
    fi
  fi

  # 4. Der Austausch-Broker hat das retained Knotenstatus des Dashboards (der Status
  #    wird periodisch gesendet, deshalb bis zu 20 s warten).
  local found=0
  for _ in $(seq 1 20); do
    if curl -sf -m 5 "http://127.0.0.1:$EXCHANGE_BROKER_CONTROL_PORT/state" \
      | python3 -c 'import json, sys; sys.exit(0 if "outstation/energy_node/state" in json.load(sys.stdin)["topic_names"] else 1)'; then
      found=1
      break
    fi
    sleep 1
  done
  if [[ $found -eq 1 ]]; then
    echo "  OK   Austausch-Broker hat retained outstation/energy_node/state des Dashboards"
  else
    echo "  FEHL Austausch-Broker hat kein retained outstation/energy_node/state"; FAILED=1
  fi
}

# Prueft, ob ein Client-PUBLISH auf dem Topic im Protokoll eines Brokers steht.
# Erwartet: yes oder no. Die Eintraege heissen "<client> sendet <topic>".
check_command_on_broker() { # Name, Log-Datei, Topic ohne Vorsatz, yes|no
  local name="$1" log="$2" topic="$3" erwartet="$4"
  if python3 -c '
import json, sys
log, topic, erwartet = sys.argv[1:4]
entries = json.load(open(log, encoding="utf-8"))["entries"]
hit = any(e["text"].endswith(" sendet " + topic) for e in entries)
sys.exit(0 if hit == (erwartet == "yes") else 1)
' "$log" "$topic" "$erwartet"; then
    echo "  OK   $name"
  else
    echo "  FEHL $name (Topic $topic, erwartet $erwartet)"; FAILED=1
  fi
}
