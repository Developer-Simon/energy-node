# shellcheck shell=bash
# shellcheck disable=SC2154,SC2034 # Globals kommen vom Aufrufer, FAILED wird dort gelesen
# Gemeinsame Pruefhelfer fuer die Smoke-Gruppen: check (JSON-Probe),
# check_status (HTTP-Code), html_lacks (Praesenz im HTML) und create_smoke_user.
# Die Gruppen setzen bei einem Fehler FAILED=1 und brechen nicht ab.
# Globals wie BASE, COOKIES, CURL_INSECURE, SECURE_HEADER kommen vom Aufrufer.

# Kennwort aller Konten, die die Gruppen anlegen.
SMOKE_PASSWORD="smoke-user-pass-1"

# Legt ein Konto an und meldet es an. ADMIN_CSRF kommt aus env_login.
create_smoke_user() { # Name, Rollen (JSON), Cookie-Datei
  curl -sf "${CURL_INSECURE[@]}" -m 5 -o /dev/null -H "$SECURE_HEADER" -H "X-CSRF-Token: $ADMIN_CSRF" \
    -H 'Content-Type: application/json' -X POST "$BASE/api/v1/users" \
    -b "$COOKIES" -d "{\"username\":\"$1\",\"password\":\"$SMOKE_PASSWORD\",\"roles\":$2}" || FAILED=1
  curl -sf "${CURL_INSECURE[@]}" -m 5 -c "$3" -H "$SECURE_HEADER" -H 'Content-Type: application/json' \
    -X POST "$BASE/api/v1/auth/login" -d "{\"username\":\"$1\",\"password\":\"$SMOKE_PASSWORD\"}" > /dev/null || FAILED=1
}

check() { # name, bedingung-als-python-ausdruck ueber `data`
  local name="$1" expression="$2" source="$3"
  if api "$source" | python3 -c "
import json, sys
data = json.load(sys.stdin)
sys.exit(0 if ($expression) else 1)
"; then
    echo "  OK   $name"
  else
    echo "  FEHL $name"
    FAILED=1
  fi
}

# Erwarteter HTTP-Code: eine Zahl oder "!403" fuer "nicht verboten".
check_status() { # Name, erwarteter Code, Cookie-Datei, URL
  local code
  code=$(curl -s "${CURL_INSECURE[@]}" -m 5 -o /dev/null -w '%{http_code}' -b "$3" -H "$SECURE_HEADER" "$4")
  if [[ "$2" == "!403" && "$code" != "403" ]] || [[ "$2" != "!403" && "$code" == "$2" ]]; then
    echo "  OK   $1 (HTTP $code)"
  else
    echo "  FEHL $1 (HTTP $code, erwartet $2)"; FAILED=1
  fi
}

html_has() { # name, erwarteter-string, url
  local name="$1" erwartet="$2" url="$3" html
  # Erst einlesen, dann suchen: grep -q beendet die Pipe frueh, curl bekommt
  # SIGPIPE und pipefail macht daraus einen Fehlschlag.
  html="$(api "$url")" || html=""
  if grep -qF -- "$erwartet" <<<"$html"; then
    echo "  OK   $name"
  else
    echo "  FEHL $name (\"$erwartet\" fehlt im HTML)"; FAILED=1
  fi
}

html_lacks() { # name, verbotener-string, url
  local name="$1" verboten="$2" url="$3"
  if api "$url" | grep -qF -- "$verboten"; then
    echo "  FEHL $name (\"$verboten\" steht trotzdem im HTML)"; FAILED=1
  else
    echo "  OK   $name"
  fi
}
