# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe fuer den Automationsdienst mit Home Assistant als Geraetequelle (Lauf ha-quelle).
# Laeuft nach ha_source: die Auswahl ist dort gesetzt. Der Dienst liest die Auswahl vom Dashboard
# (retained ha/selection) und schaltet nur uebernommene Schalter. Das Regeldokument geht ueber die
# Konfigurationsroute des Dashboards an den Dienst. Die Probe prueft Schaltung, Blockade und
# Wiederverbindung. Globals wie BASE, COOKIES, SECURE_HEADER, ADMIN_CSRF, CURL_INSECURE und
# FAKE_HA_PORT kommen vom Aufrufer, poll_check und check_calls aus checks/ha_source.sh.

# calls_count ENTITY: Anzahl der turn_on-Aufrufe des Fakes fuer diese Entitaet.
calls_count() {
  local entity="$1"
  curl -sf -m 5 "http://127.0.0.1:$FAKE_HA_PORT/control/calls" | python3 -c '
import json, sys
calls = json.load(sys.stdin)
print(sum(1 for c in calls if c["service"] == "turn_on" and c["entity_id"] == sys.argv[1]))
' "$entity" 2>/dev/null || echo 0
}

# poll_calls NAME ENTITY MINDESTENS SEKUNDEN: wartet, bis der Fake mindestens so viele turn_on-Aufrufe hat.
poll_calls() {
  local name="$1" entity="$2" minimum="$3" seconds="$4" i count
  for i in $(seq 1 "$seconds"); do
    count="$(calls_count "$entity")"
    if (( count >= minimum )); then
      echo "  OK   $name"
      return 0
    fi
    sleep 1
  done
  echo "  FEHL $name (nach ${seconds} s, Aufrufe: ${count:-?})"
  FAILED=1
}

# rule_document SENSOR SCHALTER_UEBERNOMMEN SCHALTER_IGNORIERT: Regeldokument fuer den Lauf.
rule_document() {
  python3 - "$1" "$2" "$3" <<'PY'
import json, sys
sensor, taken, ignored = sys.argv[1:4]
settings = {
    # Schema-Minimum fuer tick_interval_s ist 5 s.
    "tick_interval_s": 5,
    "settling_seconds": 0,
    "publish_min_interval_s": 5,
    "publish_allowed_prefixes": [f"ha/{taken}/set", f"ha/{ignored}/set"],
}

def rule(rule_id, target):
    return {
        "id": rule_id,
        "name": rule_id,
        "enabled": True,
        "cooldown_seconds": 5,
        "conditions": [{
            "type": "topic_value",
            "topic": f"ha/{sensor}",
            "comparison": "above",
            "value": -1000000,
            # Der Validator verlangt fuer eine Regel mit publish mindestens publish_min_interval_s.
            "hold_seconds": 5,
        }],
        "actions": [{
            "type": "publish",
            "topic": f"ha/{target}/set",
            "payload_source": "constant",
            "payload": "on",
        }],
    }

print(json.dumps({
    "version": 1,
    "settings": settings,
    "rules": [rule("smoke_ha_an", taken), rule("smoke_ha_ignoriert", ignored)],
}, ensure_ascii=False))
PY
}

checks_ha_automation() {
  echo "==> Automationsdienst mit Home Assistant: Schaltung, Blockade, Wiederverbindung"
  local ha="http://127.0.0.1:$FAKE_HA_PORT"
  local state="$BASE/api/v1/automation/state"

  # 1. Der Dienst antwortet ueber das Dashboard.
  local i up=0
  for i in $(seq 1 30); do
    if api "$state" | python3 -c 'import json, sys; sys.exit(0 if "rules" in json.load(sys.stdin) else 1)' 2>/dev/null; then
      up=1
      break
    fi
    sleep 1
  done
  if (( up == 0 )); then
    echo "  FEHL Automationsdienst antwortet nicht (nach 30 s)"
    FAILED=1
    return 0
  fi
  echo "  OK   Automationsdienst antwortet"

  # 2. Sensor mit Zahlenwert und Schalter, der uebernommen ist, sowie ein ignorierter Schalter.
  # Gruppen und Dienste werden uebergangen, weil ihre Entitaeten nicht zum Geraet gehoeren.
  local picks sensor taken ignored
  picks="$(api "$BASE/api/v1/homeassistant/devices" | python3 -c '
import json, sys
catalog = json.load(sys.stdin)["catalog"]
sensor = taken = ignored = ""
for device in catalog["devices"]:
    if device.get("group") or device.get("service"):
        continue
    for e in device.get("entities", []):
        if e.get("domain") == "sensor" and e.get("taken") and not sensor:
            try:
                float(e.get("value", ""))
            except ValueError:
                continue
            sensor = e["entity_id"]
        elif e.get("domain") == "switch":
            if e.get("taken") and not taken:
                taken = e["entity_id"]
            if not e.get("taken") and not ignored:
                ignored = e["entity_id"]
print(sensor, taken, ignored)
')"
  read -r sensor taken ignored <<<"$picks"
  if [[ -z "$sensor" || -z "$taken" || -z "$ignored" ]]; then
    echo "  FEHL Auswahl fuer die Regeln: Sensor, uebernommener und ignorierter Schalter fehlen ($picks)"
    FAILED=1
    return 0
  fi

  # 3. Regeldokument ueber die Konfigurationsroute schreiben. Der Dienst laedt es neu.
  rule_document "$sensor" "$taken" "$ignored" > "$WORK/ha-rules.json" || { FAILED=1; return 0; }
  local code
  code="$(curl -s "${CURL_INSECURE[@]}" -m 10 -o "$WORK/ha-rules-put.json" -w '%{http_code}' \
    -X PUT -b "$COOKIES" -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
    -H 'Content-Type: application/json' --data-binary "@$WORK/ha-rules.json" \
    "$BASE/api/v1/configurations/automation_rules")"
  if [[ "$code" != "200" ]]; then
    echo "  FEHL Regeldokument speichern (HTTP $code)"
    FAILED=1
    return 0
  fi
  echo "  OK   Regeldokument gespeichert"

  # 4. Der uebernommene Schalter bekommt turn_on, der ignorierte keinen Aufruf.
  poll_calls "Uebernommener Schalter bekommt turn_on" "$taken" 1 30
  local ignored_calls
  ignored_calls="$(calls_count "$ignored")"
  if [[ "$ignored_calls" == 0 ]]; then
    echo "  OK   Ignorierter Schalter bleibt ohne Aufruf"
  else
    echo "  FEHL Ignorierter Schalter hat $ignored_calls Aufrufe"
    FAILED=1
  fi

  # 5. Die Regel fuer den ignorierten Schalter nennt die Blockade.
  poll_check "Regel smoke_ha_ignoriert nennt ha_not_taken" \
    "any(a.get('reason') == 'ha_not_taken' for a in data['rules'].get('smoke_ha_ignoriert', {}).get('actions', []))" \
    "$state" 20

  # 6. Neustart der Verbindung: nach dem Wiederverbinden feuert die Regel erneut.
  local before
  before="$(calls_count "$taken")"
  code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST "$ha/control/restart?seconds=5")"
  if [[ "$code" != "204" ]]; then
    echo "  FEHL Neustart des Fake-HA (HTTP $code)"
    FAILED=1
    return 0
  fi
  poll_calls "Nach dem Neustart erneut turn_on" "$taken" $((before + 1)) 40
}
