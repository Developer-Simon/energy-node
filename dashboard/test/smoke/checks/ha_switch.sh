# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe fuer den Wechsel von MQTT zu Home Assistant (Lauf ha-wechsel, Form addon, Quelle mqtt).
# Das Fake-Home-Assistant (fakeha) spiegelt vier MQTT-Demo-Geraete (fixtures/ha/mqtt-spiegel.json),
# eines davon in Home Assistant deaktiviert. Geprueft werden Angebot, Pruefung, Vorschau mit und
# ohne Abwahl und das Bleiben. Der Wechsel selbst (Neustart) laeuft hier nicht, das decken die Tests
# der Auftragsstrecke ab. Globals wie BASE, COOKIES, SECURE_HEADER, ADMIN_CSRF und CURL_INSECURE
# kommen vom Aufrufer, check aus checks/core.sh.

# check_datei NAME BEDINGUNG DATEI: Probe ueber eine lokal gespeicherte JSON-Antwort.
check_datei() {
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

# ha_switch_post URL BODY DATEI: POST mit Anmeldung und CSRF, gibt den HTTP-Code aus.
ha_switch_post() {
  curl -s "${CURL_INSECURE[@]}" -m 10 -o "$3" -w '%{http_code}' \
    -X POST -b "$COOKIES" -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
    -H 'Content-Type: application/json' -d "$2" "$1"
}

checks_ha_switch() {
  echo "==> Wechsel von MQTT zu Home Assistant: Angebot, Pruefung, Vorschau, Bleiben"
  local switch="$BASE/api/v1/homeassistant/switch"
  local code

  # 1. Das Angebot steht bei Quelle mqtt, der Broker ist eigenstaendig (Austausch-Broker da).
  check "Angebot bei Quelle mqtt, Broker vorhanden, Wechsel erlaubt" \
    "data['offered'] is True and data['source'] == 'mqtt' and data['broker_missing'] is False and data['dismissed'] is False and data['may_switch'] is True" \
    "$switch"

  # 2. Pruefung: drei der vier MQTT-Geraete sind in Home Assistant, eines ist dort deaktiviert.
  code="$(ha_switch_post "$BASE/api/v1/homeassistant/switch/check" '{}' "$WORK/ha-switch-check.json")"
  if [[ "$code" != "200" ]]; then
    echo "  FEHL Pruefung (HTTP $code)"
    FAILED=1
    return 0
  fi
  check_datei "Pruefung: 3 von 4 Geraeten gefunden, ein Grund disabled_in_ha" \
    "data['check']['found'] == 3 and data['check']['total'] == 4 and any(m['Reason'] == 'disabled_in_ha' for m in data['check']['missing'])" \
    "$WORK/ha-switch-check.json"

  # 3. Vorschau mit der Vorauswahl: die Regel auf dem gespiegelten Geraet ist OK, die Regel auf dem
  # rohen Topic nicht (no_discovery), die Energierolle ist OK.
  local selection
  selection="$(python3 -c '
import json, sys
print(json.dumps({"devices": json.load(open(sys.argv[1], encoding="utf-8"))["selection"]}))
' "$WORK/ha-switch-check.json")"
  code="$(ha_switch_post "$BASE/api/v1/homeassistant/switch/preview" "$selection" "$WORK/ha-switch-preview.json")"
  if [[ "$code" != "200" ]]; then
    echo "  FEHL Vorschau mit Vorauswahl (HTTP $code)"
    FAILED=1
  else
    check_datei "Vorschau: Regel auf gespiegeltem Geraet OK" \
      "any(l['area'] == 'rules' and l.get('rule_id') == 'smoke_wechsel_gespiegelt' and l['ok'] is True for l in data['lines'])" \
      "$WORK/ha-switch-preview.json"
    check_datei "Vorschau: Regel auf rohem Topic nicht OK, Grund no_discovery" \
      "any(l['area'] == 'rules' and l.get('rule_id') == 'smoke_wechsel_roh' and l['ok'] is False and l.get('reason') == 'no_discovery' for l in data['lines'])" \
      "$WORK/ha-switch-preview.json"
    check_datei "Vorschau: Energierolle OK" \
      "any(l['area'] == 'roles' and l['ok'] is True for l in data['lines'])" \
      "$WORK/ha-switch-preview.json"
  fi

  # 4. Abwahl: das Geraet der Rolle ist nicht mehr uebernommen. Die Rolle ist nicht OK, Grund deselected.
  local deselected
  deselected="$(python3 -c '
import json, sys
catalog = json.load(open(sys.argv[1], encoding="utf-8"))["catalog"]
selection = json.load(open(sys.argv[1], encoding="utf-8"))["selection"]
keys = [d["key"] for d in catalog["devices"] if d.get("name") == "Plug Balcony"]
selection.update({key: {"state": "ignored"} for key in keys})
print(json.dumps({"devices": selection}))
' "$WORK/ha-switch-check.json")"
  code="$(ha_switch_post "$BASE/api/v1/homeassistant/switch/preview" "$deselected" "$WORK/ha-switch-preview-deselect.json")"
  if [[ "$code" != "200" ]]; then
    echo "  FEHL Vorschau mit Abwahl (HTTP $code)"
    FAILED=1
  else
    check_datei "Vorschau mit Abwahl: Rolle nicht OK, Grund deselected" \
      "any(l['area'] == 'roles' and l['ok'] is False and l.get('reason') == 'deselected' for l in data['lines'])" \
      "$WORK/ha-switch-preview-deselect.json"
  fi

  # 5. Bleiben: die Geraete bleiben bei MQTT, das Angebot ruht.
  code="$(ha_switch_post "$switch/stay" '' "$WORK/ha-switch-stay.json")"
  if [[ "$code" != "204" ]]; then
    echo "  FEHL Bei MQTT bleiben (HTTP $code)"
    FAILED=1
  else
    check "Nach Bleiben: Angebot ruht (dismissed)" "data['dismissed'] is True and data['switched_at'] is None" "$switch"
  fi
}
