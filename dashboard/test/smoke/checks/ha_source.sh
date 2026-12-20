# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe fuer die Geraetequelle Home Assistant (Lauf ha-quelle, Form addon, device_source ha).
# Das Fake-Home-Assistant (fakeha) liefert das Haus aus fixtures/ha/haus.json. Geprueft werden
# Auswahl, Geraeteliste, Schaltbefehl, Neustart der Verbindung und ein spaeter dazukommendes Geraet.
# Die Steuerroute des Fakes antwortet ohne Anmeldung, der Dashboard-Zugang laeuft wie bei exchange.sh.
# Globals wie BASE, COOKIES, SECURE_HEADER, ADMIN_CSRF, CURL_INSECURE und FAKE_HA_PORT kommen vom Aufrufer.

# poll_check NAME BEDINGUNG URL SEKUNDEN: wiederholt die Probe jede Sekunde, bis sie gilt.
poll_check() {
  local name="$1" expression="$2" url="$3" seconds="$4" i
  for i in $(seq 1 "$seconds"); do
    if api "$url" | python3 -c "
import json, sys
data = json.load(sys.stdin)
sys.exit(0 if ($expression) else 1)
" 2>/dev/null; then
      echo "  OK   $name"
      return 0
    fi
    sleep 1
  done
  echo "  FEHL $name (nach ${seconds} s)"
  FAILED=1
}

checks_ha_source() {
  echo "==> Home Assistant als Geraetequelle: Auswahl, Befehl, Neustart, neues Geraet"
  local ha="http://127.0.0.1:$FAKE_HA_PORT"
  local summary="$BASE/api/v1/homeassistant/devices/summary"

  # 1. Vor der Auswahl: noch nicht uebernommen, neue Geraete warten.
  check "Auswahl noch nicht uebernommen, neue Geraete da" \
    "data['summary']['initialized'] is False and data['summary']['new'] > 0" \
    "$summary"

  # 2. Jedes Geraet ohne Gruppe entscheiden, wie der Dialog beim ersten Einrichten: die vorgeschlagenen
  # als belegt, die uebrigen als ignoriert. Gruppen werden nicht gesendet. Die Anzahl kommt aus dem Katalog.
  local body count
  body="$(api "$BASE/api/v1/homeassistant/devices" | python3 -c '
import json, sys
catalog = json.load(sys.stdin)["catalog"]
devices = {}
for d in catalog["devices"]:
    if d.get("group"):
        continue
    devices[d["key"]] = {"state": "taken" if d.get("suggested") else "ignored"}
print(json.dumps({"devices": devices, "reenable_rules": []}))
')"
  count="$(printf '%s' "$body" | python3 -c '
import json, sys
devices = json.load(sys.stdin)["devices"]
print(sum(1 for v in devices.values() if v["state"] == "taken"))
')"
  if [[ -z "$count" || "$count" == 0 ]]; then
    echo "  FEHL Auswahl: der Katalog schlaegt kein Geraet vor"; FAILED=1
  else
    local code
    code="$(curl -s "${CURL_INSECURE[@]}" -m 10 -o "$WORK/ha-selection-put.json" -w '%{http_code}' \
      -X PUT -b "$COOKIES" -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
      -H 'Content-Type: application/json' -d "$body" "$BASE/api/v1/homeassistant/devices")"
    if [[ "$code" != "200" ]]; then
      echo "  FEHL Auswahl speichern (HTTP $code)"; FAILED=1
    else
      check "Summary zeigt alle vorgeschlagenen Geraete als belegt" \
        "data['summary']['taken'] == $count" "$summary"
      check "Keine Entscheidung mehr offen" \
        "data['summary']['new'] == 0" "$summary"
    fi
  fi

  # 3. Die Geraeteliste enthaelt die Home-Assistant-Geraete mit Vorsatz ha/, dazu den Stromzaehler.
  # Die Geraeteliste folgt der Auswahl erst nach dem Neuladen der Quelle, daher wiederholt pruefen.
  poll_check "Geraeteliste enthaelt ha/-Geraete" \
    "any(d['id'].startswith('ha/') for d in data)" \
    "$BASE/api/v1/devices" 20
  poll_check "Stromzaehler ist als ha/-Geraet mit einem Wert da" \
    "any(d['id'].startswith('ha/') and 'Stromz' in d.get('name', '') and any(e.get('has_value') for e in d.get('entities', [])) for d in data)" \
    "$BASE/api/v1/devices" 20

  # Das Detail eines ha/-Geraets (Geraete-Modal): die ID enthaelt einen Schraegstrich, der Browser
  # schickt ihn als %2F. Die Route darf die ID nicht an dem Schraegstrich teilen.
  local detail_id
  detail_id="$(api "$BASE/api/v1/devices" | python3 -c '
import json, sys
from urllib.parse import quote
ids = [d["id"] for d in json.load(sys.stdin) if d["id"].startswith("ha/")]
print(quote(ids[0], safe="") if ids else "")
')"
  if [[ -z "$detail_id" ]]; then
    echo "  FEHL Geraetedetail: kein ha/-Geraet in der Liste"; FAILED=1
  else
    check "Geraetedetail eines ha/-Geraets ist erreichbar" \
      "data.get('id', '').startswith('ha/')" "$BASE/api/v1/devices/$detail_id"
  fi

  # 4. Schaltbefehl an ein ha/-Schalter ueber die vorhandene Befehlsroute. Die Schalter aus Home Assistant
  # kennen die Werte on und off (wie ihr Discovery-Eintrag), der Fake protokolliert den Dienstaufruf.
  local target code
  poll_check "Schalter der ha/-Geraete sind da" \
    "any(s['device_id'].startswith('ha/') for s in data)" \
    "$BASE/api/v1/devices/switches" 20
  target="$(api "$BASE/api/v1/devices/switches" | python3 -c '
import json, sys
switches = [s for s in json.load(sys.stdin) if s["device_id"].startswith("ha/")]
print(switches[0]["entity_id"] if switches else "")
')"
  if [[ -z "$target" ]]; then
    echo "  FEHL Schaltbefehl: kein schaltbarer ha/-Schalter gefunden"; FAILED=1
  else
    code="$(curl -s "${CURL_INSECURE[@]}" -m 5 -o "$WORK/ha-command.json" -w '%{http_code}' \
      -X POST -b "$COOKIES" -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
      -H 'Content-Type: application/json' -d '{"payload":"on"}' \
      "$BASE/api/v1/entities/$target/command")"
    if [[ "$code" != "200" && "$code" != "202" ]]; then
      echo "  FEHL Schaltbefehl an $target abgelehnt (HTTP $code)"; FAILED=1
    else
      sleep 1
      curl -sf -m 5 "$ha/control/calls" > "$WORK/ha-calls.json" || true
      check_calls "Fake-HA hat turn_on oder turn_off erhalten" \
        "any(c['service'] in ('turn_on', 'turn_off') for c in data)" "$WORK/ha-calls.json"
    fi
  fi

  # 5. Neustart der Verbindung: Status meldet den Neustart, danach wieder verbunden.
  code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST "$ha/control/restart?seconds=3")"
  if [[ "$code" != "204" ]]; then
    echo "  FEHL Neustart des Fake-HA (HTTP $code)"; FAILED=1
  else
    check "Status meldet den Neustart" "data['status']['restarting'] is True" "$summary"
    poll_check "Nach dem Neustart wieder verbunden" "data['status']['connected'] is True" "$summary" 15
  fi

  # 6. Drei spaeter dazukommende Geraete des Fakes erscheinen als neu. Nach der Auswahl oben ist der
  # Zaehler "neu" vorher null, daher genau drei.
  code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST "$ha/control/add-later")"
  if [[ "$code" != "204" ]]; then
    echo "  FEHL Spaeter-Geraete des Fake-HA (HTTP $code)"; FAILED=1
  else
    poll_check "Drei neue Geraete nach add-later" "data['summary']['new'] == 3" "$summary" 10
  fi
}

# check_calls NAME BEDINGUNG DATEI: Probe ueber eine lokal gespeicherte JSON-Antwort des Fakes.
check_calls() {
  local name="$1" expression="$2" file="$3"
  if python3 -c "
import json, sys
data = json.load(open(sys.argv[1], encoding='utf-8'))
sys.exit(0 if ($expression) else 1)
" "$file"; then
    echo "  OK   $name"
  else
    echo "  FEHL $name"
    FAILED=1
  fi
}
