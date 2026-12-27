# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe Leistung: die API liefert Budget und Messwerte, die Seite liefert
# die beiden Tour-Ziele. Der Lauf haupt setzt ENERGY_NODE_PERFORMANCE_FAKE=1, damit
# die Werte nicht vom Prozessverbrauch des Testrechners abhaengen. Jede Funktion
# setzt bei einem Fehler FAILED=1 und laeuft weiter.
# Globals wie BASE, COOKIES, CURL_INSECURE, SECURE_HEADER kommen vom Aufrufer.

checks_performance() {
  echo "==> Leistung: API mit Budget und Messwerten, Seite mit Tour-Zielen"

  check_status "Leistungs-API liefert HTTP 200" 200 "$COOKIES" "$BASE/api/v1/performance"
  check "Leistungs-API hat Zeilen, Einheiten, Ziel und Messdauer" \
    "all(k in data for k in ('rows', 'units', 'target_pct', 'measured_s'))" \
    "$BASE/api/v1/performance"

  check_status "Leistungs-Unterseite liefert HTTP 200" 200 "$COOKIES" \
    "$BASE/?fragment=settings-page&page=performance"
  html_has "Leistungs-Unterseite traegt das Tour-Ziel Budget" \
    'data-tour="performance-budget"' "$BASE/?fragment=settings-page&page=performance"
  html_has "Leistungs-Unterseite traegt das Tour-Ziel Messwerte" \
    'data-tour="performance-measure"' "$BASE/?fragment=settings-page&page=performance"
  html_has "Leistungs-Unterseite traegt das Tour-Ziel Abfrageraten" \
    'data-tour="performance-rates"' "$BASE/?fragment=settings-page&page=performance"

  # Abfragetakt eines Home-Assistant-Ports: 3600 s aus config.json. Die Übernahme selbst prüft der
  # Smoke nicht, config.json lässt sich hier nicht speichern (admin_password_file liegt außerhalb
  # der erlaubten Pfade). Den Schreibweg decken die Go-Tests ab, den Neustart prüft der Smoke.
  check "Leistungs-API zeigt den Port ha_forecast_solar mit 3600 s" \
    "any(r.get('id') == 'ha_forecast_solar' and r.get('current') == 3600 for r in data.get('rows', []))" \
    "$BASE/api/v1/performance"

  local code
  code=$(curl -s "${CURL_INSECURE[@]}" -m 5 -o "$WORK/performance-restart.json" -w '%{http_code}' -b "$COOKIES" \
    -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" -H 'Content-Type: application/json' \
    -X POST -d '{"service":"ha_forecast_solar"}' "$BASE/api/v1/system/services/restart")
  if [[ "$code" == 200 ]] && python3 -c '
import json, sys
sys.exit(0 if "ha_forecast_solar" not in json.load(open(sys.argv[1], encoding="utf-8")).get("restart_pending", []) else 1)
' "$WORK/performance-restart.json"; then
    echo "  OK   Neustart von ha_forecast_solar wird angenommen"
  else
    echo "  FEHL Neustart von ha_forecast_solar (HTTP $code)"; FAILED=1
  fi
  if python3 -c '
import json, sys
events = [json.loads(line) for line in open(sys.argv[1], encoding="utf-8") if line.strip()]
sys.exit(0 if any(e["action"] == "restart-service" and e["args"] == ["ha-forecast_solar"] and e["result"] == "ok" for e in events) else 1)
' "$WORK/fake-system-events.jsonl" 2>/dev/null; then
    echo "  OK   Helfer hat restart-service ha-forecast_solar ausgeführt"
  else
    echo "  FEHL Helfer hat restart-service ha-forecast_solar nicht ausgeführt"; FAILED=1
  fi
}
