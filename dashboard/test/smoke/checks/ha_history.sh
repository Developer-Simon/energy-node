# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Pruefgruppe fuer den Verlauf und die Statistik aus Home Assistant (Lauf ha-quelle, Form addon,
# device_source ha). Das Fake-Home-Assistant spielt drei Tage Verlauf (smoke.sh, HISTORY_DAYS=3).
# Geprueft werden die Statistik des Vortags, das Angebot der Quelle im Austausch und der Status
# des Lernens. Globals wie BASE, COOKIES, SECURE_HEADER, CURL_INSECURE und WORK kommen vom Aufrufer,
# check und api aus core.sh und demo/lib/env.sh, poll_check aus checks/ha_source.sh.

# check_exchange_offer SEKUNDEN: liest den SSE-Strom des Austauschs und sucht ein Angebot der Quelle
# Home Assistant mit der Stufe 1m. Gibt 0 zurueck, sobald es da ist.
check_exchange_offer() {
  local seconds="$1" out="$WORK/ha-history-stream.txt"
  curl -sN "${CURL_INSECURE[@]}" -m "$seconds" -b "$COOKIES" -H "$SECURE_HEADER" \
    "$BASE/api/v1/history/exchange/stream" > "$out" 2>/dev/null || true
  if python3 -c '
import json, sys
for line in open(sys.argv[1], encoding="utf-8", errors="replace"):
    if not line.startswith("data:"):
        continue
    try:
        offer = json.loads(line[len("data:"):])
    except ValueError:
        continue
    if offer.get("label") == "Home Assistant" and "1m" in (offer.get("coverage") or {}):
        sys.exit(0)
sys.exit(1)
' "$out"; then
    echo "  OK   Angebot Home Assistant mit Stufe 1m im Austausch"
    return 0
  fi
  echo "  FEHL Angebot Home Assistant mit Stufe 1m im Austausch (nach ${seconds} s)"
  FAILED=1
}

checks_ha_history() {
  echo "==> Verlauf und Statistik aus Home Assistant: Vortag, Angebot, Lernstatus"
  local yesterday stats
  yesterday="$(date -d yesterday +%F)"
  stats="$BASE/api/v1/energy/stats?period=day&at=$yesterday"

  # 1. Die Statistik des Vortags kommt vollstaendig aus Home Assistant und zeigt Solarertrag.
  poll_check "Statistik des Vortags: 24 Stunden aus Home Assistant" \
    "data['total']['hours']['ha'] == 24" \
    "$stats" 30
  poll_check "Statistik des Vortags: PV-Ertrag ueber null" \
    "data['total']['kwh'].get('pv', 0) > 0" \
    "$stats" 30

  # 2. Die Quelle bietet ihren Verlauf im Austausch an, Stufe 1m.
  check_exchange_offer 30

  # 3. Das Lernen meldet die Companion-Auswertung.
  check "Lernstatus meldet minutes.companion" \
    "data['minutes']['companion'] is True" \
    "$BASE/api/v1/learning/status"
}
