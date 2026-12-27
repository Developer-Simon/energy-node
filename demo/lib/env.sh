# shellcheck shell=bash
# Gemeinsamer Unterbau fuer Smoke-Test und Demo: Pfade, Port-Pruefung,
# Konfigurationen, Daten, Zertifikat, Paket, Start der Dienste und Prozessverwaltung.
# Wird gesourct, setzt selbst keine Shell-Optionen.
#
# Der Aufrufer setzt vor den env_*-Funktionen WORK, HTTP_PORT, MQTT_PORT,
# UPDATES_API_PORT, COMPANION_PORT, CONSOLE_PORT, FIXTURE, SEED_DATA,
# DEVICE_SOURCES (Array, spaetere Quelle gewinnt), SIMULATE, HTTPS,
# SERVICES_OFF, JOURNAL, INSTALLED, PACKAGE, UPDATES und PORT_MANIFESTS (0 oder 1).
# BROKER_CONTROL_PORT ist optional: mit ihm hat der Broker einen Steuerport
# und die Konsole den Reiter MQTT.
# MQTT_USERNAME, MQTT_PASSWORD (Passwort des Dashboards) und MQTT_BROKER_PASSWORD
# (Passwort des Brokers, dessen Konto MQTT_USERNAME ist) sind optional, Standard leer.
# EXCHANGE_MQTT_PORT ist optional: mit ihm startet ein zweiter, leerer Broker und
# config.json bekommt den Abschnitt exchange (Konto und Passwortdatei wie mqtt).
# EXCHANGE_BROKER_CONTROL_PORT ist optional: Steuerport des zweiten Brokers (wie BROKER_CONTROL_PORT).
# FORM ist optional: mit ihm setzt das Dashboard ENERGY_NODE_FORM (pi, addon, compose).
# DEVICE_SOURCE ist optional: mit ihm schreibt config.json device_source (ha nur mit FORM addon).
# HA_FAKE_PORT ist optional: mit ihm startet das Fake-Home-Assistant (fakeha, Log: $WORK/fakeha.log).

_ENV_LIB_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEMO_DIR="$(cd "$_ENV_LIB_DIR/.." && pwd)"
REPO_DIR="$(cd "$DEMO_DIR/.." && pwd)"
DASHBOARD_DIR="$REPO_DIR/dashboard"
# Die Variablen des Kopfs werden von den Aufrufern (Smoke, Demo) genutzt.
# shellcheck disable=SC2034
FAKES="$DEMO_DIR/fakes"
FIXTURES="$DEMO_DIR/fixtures"
# shellcheck disable=SC2034
PASSWORD="smoketest1234"
# isSecureRequest() akzeptiert TLS oder diesen Header - ohne ihn antwortet der
# Login mit "secure_login_required".
# shellcheck disable=SC2034
SECURE_HEADER="X-Forwarded-Proto: https"
ENV_PIDS=()

# Merkt sich einen gestarteten Prozess fuer env_cleanup.
env_track() {
  ENV_PIDS+=("$1")
}

# Beendet alle gemerkten Prozesse: erst kill, bis 5 s warten, dann kill -9.
env_cleanup() {
  local pid alive
  for pid in "${ENV_PIDS[@]+"${ENV_PIDS[@]}"}"; do
    kill "$pid" 2>/dev/null || true
  done
  for _ in $(seq 1 50); do
    alive=0
    for pid in "${ENV_PIDS[@]+"${ENV_PIDS[@]}"}"; do
      kill -0 "$pid" 2>/dev/null && alive=1
    done
    [[ $alive -eq 0 ]] && break
    sleep 0.1
  done
  for pid in "${ENV_PIDS[@]+"${ENV_PIDS[@]}"}"; do
    kill -9 "$pid" 2>/dev/null || true
  done
  ENV_PIDS=()
  return 0
}

# Prueft, ob ein TCP-Port frei ist. Belegt: Meldung mit PID, return 1.
env_require_port() {
  local port="$1" line pid
  line="$(ss -lntpH "sport = :$port" 2>/dev/null)"
  if [[ -z "$line" ]]; then
    return 0
  fi
  pid="$(printf '%s\n' "$line" | grep -o 'pid=[0-9]*' | head -n 1 | cut -d= -f2)"
  echo "Port $port ist belegt (PID ${pid:-?})" >&2
  return 1
}

# Kopiert die Konfigurationen aus DEVICE_SOURCES nach $WORK/devices.
# Schema-Dateien werden immer ueberschrieben. Andere *.json-Dateien, die schon
# vor diesem Aufruf im Ziel lagen, bleiben unberuehrt (gespeicherte Konfig).
# Innerhalb eines Aufrufs gewinnt die spaetere Quelle. Danach je Konfiguration
# ein Dienst-Manifest nach $WORK/manifests.
env_prepare_devices() {
  mkdir -p "$WORK/devices" || return 1
  local -A existed=()
  local f name src
  for f in "$WORK/devices"/*.json; do
    [[ -f "$f" ]] || continue
    existed["$(basename "$f")"]=1
  done
  for src in "${DEVICE_SOURCES[@]+"${DEVICE_SOURCES[@]}"}"; do
    for f in "$src"/*.json; do
      [[ -f "$f" ]] || continue
      name="$(basename "$f")"
      if [[ "$name" != *.schema.json && -n "${existed[$name]-}" ]]; then
        continue
      fi
      cp "$f" "$WORK/devices/$name" || return 1
    done
  done
  env_stamp_demo_learned || return 1
  echo "Konfigurationen: $(find "$WORK/devices" -maxdepth 1 -type f -printf '%f\n' | sort | tr '\n' ' ')"
  env_write_manifests || return 1
}

# Home-Assistant-Ports der Demo: Manifeste unter $WORK/port-manifests (wo der Installer
# sie unter /etc/energy-node/manifests ablegt) und der Stand ha-ports-installed.json.
# Der Expertenport nina steht im Stand mit smoke ok, forecast_solar ist kuratiert
# und dient zum Vergleich. Das Dashboard liest den Ordner ueber ENERGY_NODE_PORT_MANIFEST_DIR
# (env_start_dashboard, nur mit PORT_MANIFESTS=1).
env_seed_port_manifests() {
  rm -rf "$WORK/port-manifests" || return 1
  mkdir -p "$WORK/port-manifests" || return 1
  cp "$FIXTURES"/ha-ports/ha_*.json "$WORK/port-manifests/" || return 1
  cp "$FIXTURES/ha-ports/ha-ports-installed.json" "$WORK/ha-ports-installed.json" || return 1
}

# Setzt in der Arbeitskopie der Regeln learned_from.at von Tagen auf einen Zeitpunkt:
# die Fixture nennt die Zahl der Tage seit der Annahme (unter 1000), die Demo rechnet
# jede davon ab jetzt zurueck. Die Fixture bleibt unberuehrt.
env_stamp_demo_learned() {
  local f="$WORK/devices/automation_rules.json"
  [[ -f "$f" ]] || return 0
  python3 - "$f" <<'PY'
import json, pathlib, sys, time
path = pathlib.Path(sys.argv[1])
doc = json.loads(path.read_text(encoding="utf-8"))
now = int(time.time())
changed = False
for rule in doc.get("rules", []) + doc.get("scenarios", []):
    lf = rule.get("learned_from")
    if isinstance(lf, dict) and isinstance(lf.get("at"), int) and 0 <= lf["at"] < 1000:
        lf["at"] = now - lf["at"] * 86400
        changed = True
if changed:
    path.write_text(json.dumps(doc, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
PY
}

# Je Konfiguration ein Dienst-Manifest neben config.json, wie es der Installer
# unter manifests/ ablegt. Nur fuer die dort genannten Dienste beobachtet das
# Dashboard outstation/<id>/settings/status.
# Die Demo braucht fuer alle fuenf Messdienste eine Zeile auf der Leistungsseite,
# auch ohne Konfiguration. ENERGY_NODE_PERFORMANCE_FAKE=1 setzt nur demo/demo.sh.
env_write_manifests() {
  mkdir -p "$WORK/manifests" || return 1
  # Die Config der Dienste verlangt fuer jeden Abschnitt in config.json ein Manifest.
  # Der Modus example braucht deshalb dieselben Manifeste wie die Demo mit Leistungsfake.
  local fake="${ENERGY_NODE_PERFORMANCE_FAKE:-0}"
  [[ "${EXAMPLE_SERVICES:-0}" == "1" ]] && fake=1
  # Der Automationsdienst laedt config.json mit allen Abschnitten der Vorlage, also auch
  # trucki, apsystems und tuya. Ohne deren Manifest bricht er mit Konfigurationsfehler ab.
  [[ "${AUTOMATION:-0}" == "1" ]] && fake=1
  python3 - "$WORK/devices" "$WORK/manifests" "$REPO_DIR" "$fake" <<'PY' || return 1
import json, pathlib, sys
devices, manifests, repo = pathlib.Path(sys.argv[1]), pathlib.Path(sys.argv[2]), pathlib.Path(sys.argv[3])
fake = sys.argv[4] == "1"
ids = set()
for path in devices.glob("*.json"):
    name = path.stem
    if name.endswith(".schema"):
        continue
    # Spiegel von config.ServiceIDForConfig (internal/config/config.go).
    service_id = "automation" if name == "automation_rules" else (name[:-len("_devices")] if name.endswith("_devices") else "")
    if service_id:
        ids.add(service_id)
if fake:
    ids.update(["trucki", "apsystems", "tuya"])
# Verzeichnis unter services/, wo es nicht die Dienst-ID ist.
SERVICE_DIRS = {"apsystems": "apsystems_ez1", "tuya": "tuya_mqtt"}
for service_id in sorted(ids):
    entry = {"service_id": service_id}
    # unit und poll_floor_s aus dem echten Dienst-Manifest, damit die Demo dieselben Zahlen zeigt.
    real = repo / "services" / SERVICE_DIRS.get(service_id, service_id) / "manifest.json"
    if real.is_file():
        data = json.loads(real.read_text(encoding="utf-8"))
        # Die Datei heisst nach der service_id des Manifests selbst.
        entry["service_id"] = data.get("service_id", service_id)
        for key in ("unit", "poll_floor_s"):
            if key in data:
                entry[key] = data[key]
    (manifests / f"{service_id}.json").write_text(json.dumps(entry) + "\n", encoding="utf-8")
PY
  echo "Dienste: $(find "$WORK/manifests" -maxdepth 1 -type f -printf '%f\n' | sed 's/\.json$//' | sort | tr '\n' ' ')"
}

# Haengt das Beispiel-Set an die kopierten Konfigurationen an (example_apply.py apply)
# und erzeugt danach die Dienst-Manifeste neu, weil das Set auch Dienste einfuehrt,
# deren Konfiguration vorher fehlte (apsystems).
env_apply_example() {
  python3 "$REPO_DIR/scripts/bootstrap/lib/example_apply.py" apply \
    "$REPO_DIR/scripts/bootstrap/lib/example.json" "$WORK/devices" "$WORK/data" || {
    echo "FEHLER: Beispiel-Set konnte nicht angelegt werden" >&2
    return 1
  }
  env_write_manifests || return 1
  echo "Beispiel-Set: angelegt"
}

# Kopiert $SEED_DATA/*.json nach $WORK/data. Vorhandene Dateien bleiben. Ist SEED_ENERGY gesetzt,
# ersetzt diese Datei die energy.json aus SEED_DATA (Geraetequelle ha: andere Kennungen).
env_seed_data() {
  [[ -n "$SEED_DATA" ]] || return 0
  mkdir -p "$WORK/data" || return 1
  local f
  for f in "$SEED_DATA"/*.json; do
    [[ -f "$f" ]] || continue
    [[ -e "$WORK/data/$(basename "$f")" ]] || cp "$f" "$WORK/data/" || return 1
  done
  if [[ -n "${SEED_ENERGY:-}" ]]; then
    cp "$SEED_ENERGY" "$WORK/data/energy.json" || return 1
  fi
  echo "Seed-Daten: $(find "$WORK/data" -maxdepth 1 -type f -printf '%f\n' | sort | tr '\n' ' ')"
}

# Laufwerke fuer Demo und Smoke-Test: die Liste der Fixture statt lsblk, ein
# Verzeichnis statt /mnt. Der Speicherhelfer ist der Fake (JOURNAL=1), echte
# Datentraeger sieht die Node in diesen Laeufen nicht.
env_prepare_storage() {
  mkdir -p "$WORK/storage/mount" || return 1
  cp "$FIXTURES/storage-drives.json" "$WORK/storage/drives.json" || return 1
  # Jeder Start beginnt mit dem Demo-Stick sdb am Helfer, ohne Fehler im Reiter Speicher.
  rm -rf "$WORK/storage/plugged.json" "$WORK/storage/disks" || return 1
  # Die Einrichtung eines frueheren Laufs faellt mit weg. env_write_config schreibt die
  # config.json bei jedem Start neu, ohne paths.runtime_dir, und der Fake-Stick ist
  # zurueckgesetzt. Bliebe storage.json stehen, waehlt das Dashboard ein Laufwerk, das es
  # nicht ueberwachen kann, und der Reiter zeigt dauerhaft "Wird geprueft".
  rm -f "$WORK/data/storage.json" "$WORK/data/storage-pending.json" || return 1
  if [[ -L "$WORK/data/runtime" && "$(readlink "$WORK/data/runtime")" == "$WORK/storage/mount/"* ]]; then
    rm -f "$WORK/data/runtime" || return 1
  fi
}

# Installer-Zustand aus der Fixture, wenn INSTALLED=1 und noch keiner da ist.
env_installed_state() {
  [[ "${INSTALLED:-0}" == "1" ]] || return 0
  [[ -e "$WORK/installer-state" ]] && return 0
  cp -r "$FIXTURES/installed-state" "$WORK/installer-state" || return 1
}

# Baut das Fake-Update-Paket fuer die Architektur, auf der das Dashboard
# laeuft, und setzt PACKAGE_ARCHIVE. Nur bei PACKAGE=1 und fehlendem Archiv.
env_make_package() {
  [[ "${PACKAGE:-0}" == "1" ]] || return 0
  local arch
  case "$(cd "$DASHBOARD_DIR" && go env GOARCH)" in
    arm) arch="armv6" ;;
    *) arch="$(cd "$DASHBOARD_DIR" && go env GOARCH)" ;;
  esac
  # shellcheck disable=SC2034
  PACKAGE_ARCH="$arch"
  PACKAGE_ARCHIVE="$WORK/package/energy-node-v9.9.9-$arch.tar.gz"
  mkdir -p "$WORK/package" "$WORK/installer-state" || return 1
  [[ -f "$PACKAGE_ARCHIVE" ]] && return 0
  python3 "$DEMO_DIR/lib/make_package.py" "$PACKAGE_ARCHIVE" "$arch" || {
    echo "FEHLER: Paket $PACKAGE_ARCHIVE konnte nicht gebaut werden" >&2
    return 1
  }
}

# Selbstsigniertes Zertifikat fuer localhost bei HTTPS=1, falls keines da ist.
env_write_cert() {
  [[ "${HTTPS:-0}" == "1" ]] || return 0
  [[ -f "$WORK/tls.crt" ]] && return 0
  openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
    -keyout "$WORK/tls.key" -out "$WORK/tls.crt" \
    -subj "/CN=localhost" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
    2>"$WORK/openssl.log" || {
    echo "FEHLER: Zertifikat konnte nicht erzeugt werden:" >&2
    cat "$WORK/openssl.log" >&2
    return 1
  }
}

# Schreibt auth.pw und config.json (Vorlage dashboard/internal/appconfig/energy-node.config.json).
# MQTT_USERNAME setzt Konto und Passwortdatei (MQTT_PASSWORD) der MQTT-Verbindung.
# DEVICE_SOURCE setzt device_source, leer laesst die Vorlage unberuehrt.
env_write_config() {
  printf '%s' "$PASSWORD" > "$WORK/auth.pw" || return 1
  chmod 600 "$WORK/auth.pw" || return 1
  local mqtt_password_file=""
  if [[ -n "${MQTT_USERNAME:-}" ]]; then
    printf '%s' "${MQTT_PASSWORD:-}" > "$WORK/mqtt.pw" || return 1
    chmod 600 "$WORK/mqtt.pw" || return 1
    mqtt_password_file="$WORK/mqtt.pw"
  fi
  local journal_helper=""
  if [[ "${JOURNAL:-0}" == "1" ]]; then
    journal_helper="$FAKES/fake_journal_helper.py"
  fi
  # PORT_MANIFESTS: das Manifest des kuratierten Ports liegt neben config.json (dort liest es das
  # Dashboard fuer die Leistungsseite), config.json bekommt seinen Abfragetakt von 3600 s.
  if [[ "${PORT_MANIFESTS:-0}" == "1" ]]; then
    mkdir -p "$WORK/manifests" || return 1
    cp "$FIXTURES/ha-ports/ha_forecast_solar.json" "$WORK/manifests/" || return 1
  fi
  python3 - "$REPO_DIR/dashboard/internal/appconfig/energy-node.config.json" "$WORK/config.json" \
           "$HTTP_PORT" "$WORK/devices" "$WORK/data" "$MQTT_PORT" "$WORK/auth.pw" \
           "${SERVICES_OFF:-0}" "$WORK/tls.crt" "$WORK/tls.key" "${HTTPS:-0}" \
           "${JOURNAL:-0}" "$journal_helper" "${MQTT_USERNAME:-}" "$mqtt_password_file" \
           "${EXCHANGE_MQTT_PORT:-}" "${DEVICE_SOURCE:-}" "${PORT_MANIFESTS:-0}" <<'PY' || return 1
import json
import sys

(vorlage, ziel, http_port, devices_dir, data_dir, mqtt_port, admin_pw,
 services_off, tls_cert, tls_key, https, simulate_journal, journal_helper,
 mqtt_user, mqtt_pw_file, exchange_port, device_source, port_manifests) = sys.argv[1:19]
config = json.loads(open(vorlage, encoding="utf-8").read())
config["mqtt"]["host"] = "127.0.0.1"
config["mqtt"]["port"] = int(mqtt_port)
config["mqtt"]["username"] = mqtt_user
config["mqtt"]["password_file"] = mqtt_pw_file
# EXCHANGE_MQTT_PORT: Abschnitt exchange nur mit den Feldern des Schemas, Konto und Passwortdatei wie mqtt.
if exchange_port:
    config["exchange"] = {
        "host": "127.0.0.1",
        "port": int(exchange_port),
        "username": mqtt_user,
        "password_file": mqtt_pw_file,
    }
if device_source:
    config["device_source"] = device_source
if port_manifests == "1":
    config["services"]["ha_forecast_solar"] = {"service_id": "ha_forecast_solar", "poll_interval_s": 3600}
config["paths"]["devices_dir"] = devices_dir
config["paths"]["data_dir"] = data_dir
config["dashboard"]["port"] = int(http_port)
config["dashboard"]["bind_address"] = "127.0.0.1"
config["dashboard"]["admin_password_file"] = admin_pw
# JOURNAL: der Helper ist ein Skript im Repo, `sudo -n` wird ueber einen Shim
# im PATH (siehe env_start_dashboard) zum direkten Aufruf. Jede andere Aktion
# beantwortet der Fake mit Exit 64, Reboot und Poweroff bleiben wirkungslos.
if simulate_journal == "1":
    config["dashboard"]["system_action_helper"] = journal_helper
if https == "1":
    config["dashboard"]["tls"] = {"cert_file": tls_cert, "key_file": tls_key}
# SERVICES_OFF: alle sieben Dienste explizit aus, statt den Block wegzulassen.
if services_off == "1":
    config["installed_services"] = {
        key: False
        for key in (
            "apsystems",
            "automation",
            "battery_soc",
            "shelly",
            "tailscale",
            "trucki",
            "tuya",
        )
    }
open(ziel, "w", encoding="utf-8").write(json.dumps(config, indent=2) + "\n")
PY
}

# Baut das Dashboard nach OUT. Version aus dashboard/VERSION mit "-dev".
env_build_dashboard() {
  local out="$1" version
  version="$(tr -d '[:space:]' < "$DASHBOARD_DIR/VERSION")-dev"
  (
    cd "$DASHBOARD_DIR" && go build -ldflags "-X main.buildVersion=$version" -o "$out" ./cmd/dashboard
  )
}

# Startet den Fake-MQTT-Broker (Log: $WORK/broker.log).
env_start_broker() {
  local args=("$MQTT_PORT" "$FIXTURE" "--service-status" "$WORK/devices")
  args+=("--alive-service" apsystems "--alive-service" trucki "--alive-service" tuya)
  [[ "${SIMULATE:-0}" == "1" ]] && args+=("--simulate")
  [[ -n "${MQTT_BROKER_PASSWORD:-}" ]] && args+=("--login" "$MQTT_USERNAME" "$MQTT_BROKER_PASSWORD")
  [[ -n "${BROKER_CONTROL_PORT:-}" ]] && args+=("--control-port" "$BROKER_CONTROL_PORT")
  python3 "$FAKES/minibroker.py" "${args[@]}" > "$WORK/broker.log" 2>&1 &
  env_track $!
  sleep 1
  env_start_exchange_broker
}

# Startet bei EXCHANGE_MQTT_PORT einen zweiten, leeren Broker auf diesem Port
# (Log: $WORK/exchange-broker.log). Setzt EXCHANGE_BROKER_PID, env_cleanup beendet ihn.
env_start_exchange_broker() {
  [[ -n "${EXCHANGE_MQTT_PORT:-}" ]] || return 0
  local args=("$EXCHANGE_MQTT_PORT" "$FIXTURES/leer.json")
  [[ -n "${EXCHANGE_BROKER_CONTROL_PORT:-}" ]] && args+=("--control-port" "$EXCHANGE_BROKER_CONTROL_PORT")
  python3 "$FAKES/minibroker.py" "${args[@]}" > "$WORK/exchange-broker.log" 2>&1 &
  EXCHANGE_BROKER_PID=$!
  env_track "$EXCHANGE_BROKER_PID"
  sleep 1
}

# Baut das Fake-Home-Assistant nach OUT.
env_build_fakeha() {
  local out="$1"
  (
    cd "$DASHBOARD_DIR" && go build -o "$out" ./cmd/fakeha
  )
}

# Startet das Fake-Home-Assistant BIN mit FIXTURE auf PORT (Log: $WORK/fakeha.log).
# Lauscht nur auf 127.0.0.1. Weitere Argumente (z. B. --tick 2s) werden angehaengt.
env_start_fakeha() {
  local bin="$1" fixture="$2" port="$3"
  shift 3
  "$bin" --listen "127.0.0.1:$port" --fixture "$fixture" "$@" > "$WORK/fakeha.log" 2>&1 &
  env_track $!
  sleep 1
}

# Startet den gefaelschten GitHub-Releases-Server bei UPDATES=1 (Log: $WORK/updates-api.log).
env_start_fake_github() {
  [[ "${UPDATES:-0}" == "1" ]] || return 0
  local args=("$UPDATES_API_PORT" "v9.9.9")
  if [[ "${PACKAGE:-0}" == "1" && -n "${PACKAGE_ARCHIVE:-}" ]]; then
    args+=("$PACKAGE_ARCHIVE")
  fi
  python3 "$FAKES/fake_github_releases.py" "${args[@]}" > "$WORK/updates-api.log" 2>&1 &
  env_track $!
  sleep 1
}

# Startet das Dashboard-Binary BIN mit $WORK/config.json (Log: $WORK/dashboard.log).
# Setzt BASE, CURL_INSECURE, COMPANION_BASE.
env_start_dashboard() {
  local bin="$1"
  if [[ "${HTTPS:-0}" == "1" ]]; then
    BASE="https://localhost:$HTTP_PORT"
    CURL_INSECURE=(-k)
  else
    BASE="http://localhost:$HTTP_PORT"
    CURL_INSECURE=()
  fi
  COMPANION_BASE="https://127.0.0.1:$COMPANION_PORT"
  SECURE_HEADER="X-Forwarded-Proto: https"
  # Form addon: das Dashboard nimmt nur Anfragen des Ingress-Proxys an. Hier ist
  # das 127.0.0.1, deshalb auch die Adresse statt localhost (sonst ggf. ::1).
  if [[ "${FORM:-${ENERGY_NODE_FORM:-}}" == "addon" ]]; then
    BASE="${BASE/localhost/127.0.0.1}"
  fi
  (
    cd "$DASHBOARD_DIR" || exit 1
    export ENERGY_NODE_COMPANION_PORT="$COMPANION_PORT"
    if [[ -n "${FORM:-}" ]]; then
      export ENERGY_NODE_FORM="$FORM"
    fi
    export ENERGY_NODE_INGRESS_PEER="${ENERGY_NODE_INGRESS_PEER:-127.0.0.1}"
    if [[ "${UPDATES:-0}" == "1" ]]; then
      export ENERGY_NODE_UPDATES_API_BASE="http://127.0.0.1:$UPDATES_API_PORT"
    fi
    if [[ "${JOURNAL:-0}" == "1" ]]; then
      mkdir -p "$WORK/bin"
      cp "$FAKES/fake_sudo.sh" "$WORK/bin/sudo"
      # 15 Minuten Vorlauf, damit die erste Abfrage sofort Zeilen findet.
      python3 -c 'import time; print(time.time() - 900)' > "$WORK/journal-epoch"
      export FAKE_JOURNAL_EPOCH="$WORK/journal-epoch"
      # Jeder Demo-Start beginnt mit normalem Systemzustand.
      rm -f "$WORK/fake-system.json" "$WORK/fake-system-events.jsonl"
      export FAKE_SYSTEM_STATE="$WORK/fake-system.json"
      export FAKE_SYSTEM_EVENTS="$WORK/fake-system-events.jsonl"
      export PATH="$WORK/bin:$PATH"
    fi
    if [[ "${INSTALLED:-0}" == "1" || "${PACKAGE:-0}" == "1" ]]; then
      export ENERGY_NODE_INSTALLER_STATE_DIR="$WORK/installer-state"
    fi
    if [[ "${PORT_MANIFESTS:-0}" == "1" ]]; then
      export ENERGY_NODE_PORT_MANIFEST_DIR="$WORK/port-manifests"
    fi
    if [[ "${INSTALLED:-0}" == "1" ]]; then
      export ENERGY_NODE_DPKG_STATUS="$FIXTURES/system/dpkg-status"
      export ENERGY_NODE_OS_RELEASE="$FIXTURES/system/os-release"
      export ENERGY_NODE_DEBIAN_VERSION="$FIXTURES/system/debian_version"
      export ENERGY_NODE_KERNEL_RELEASE="$FIXTURES/system/kernel-release"
    fi
    # Laufwerke: Liste und Einhängepunkt im Demo-Verzeichnis, der Fake des Helfers
    # schreibt dorthin und legt die gestagte Konfiguration in die Konfigdatei.
    export ENERGY_NODE_STORAGE_DEMO="$WORK/storage"
    export FAKE_STORAGE_MOUNT="$WORK/storage/mount"
    export FAKE_STAGED_CONFIG="$WORK/data/energy-node.config.staged.json"
    export FAKE_APP_CONFIG_TARGET="$WORK/config.json"
    # Der Helfer legt bei einem Neustart diese Datei ab, demo/demo.sh startet dann das Dashboard neu.
    export FAKE_RESTART_REQUEST="$WORK/restart-request"
    # Leistung: erfundene Messwerte, wenn der Aufrufer PERFORMANCE_FAKE=1 setzt (Smoke-Lauf haupt).
    if [[ "${PERFORMANCE_FAKE:-0}" == "1" ]]; then
      export ENERGY_NODE_PERFORMANCE_FAKE=1
    fi
    exec "$bin" --config "$WORK/config.json"
  ) > "$WORK/dashboard.log" 2>&1 &
  DASHBOARD_PID=$!
  env_track "$DASHBOARD_PID"
}

# Wartet bis zu 60 s auf die Health-Antwort. Jede Antwort ausser 000 zaehlt.
env_wait_dashboard() {
  local code
  for _ in $(seq 1 60); do
    code="$(curl -s ${CURL_INSECURE[@]+"${CURL_INSECURE[@]}"} -m 2 -o /dev/null -w '%{http_code}' "$BASE/api/v1/health")"
    [[ "$code" != "000" ]] && return 0
    sleep 1
  done
  echo "Dashboard nicht erreichbar:" >&2
  cat "$WORK/dashboard.log" >&2
  return 1
}

# Admin-Login: setzt COOKIES und ADMIN_CSRF. In der Form addon gibt es keine
# lokale Anmeldung: SECURE_HEADER zeigt dann auf eine Datei mit den Kopfzeilen,
# die der Ingress-Proxy fuer einen HA-Admin setzt (curl -H @datei).
env_login() {
  COOKIES="$WORK/cookies.txt"
  if [[ "${FORM:-${ENERGY_NODE_FORM:-}}" == "addon" ]]; then
    printf '%s\n' "X-Forwarded-Proto: https" "X-Remote-User-Id: smoke-admin" \
      "X-Remote-User-Name: admin" "X-Remote-User-Groups: system-admin" > "$WORK/ingress-headers" || return 1
    SECURE_HEADER="@$WORK/ingress-headers"
    curl -sf ${CURL_INSECURE[@]+"${CURL_INSECURE[@]}"} -m 5 -c "$COOKIES" -H "$SECURE_HEADER" -o /dev/null "$BASE/api/v1/auth/session" || return 1
  else
    curl -sf ${CURL_INSECURE[@]+"${CURL_INSECURE[@]}"} -m 5 -c "$COOKIES" -H "$SECURE_HEADER" -H 'Content-Type: application/json' \
      -X POST "$BASE/api/v1/auth/login" \
      -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" > /dev/null || return 1
  fi
  # shellcheck disable=SC2034
  ADMIN_CSRF="$(api "$BASE/api/v1/auth/session" | python3 -c 'import json,sys; print(json.load(sys.stdin)["csrf_token"])')" || return 1
}

# API-Aufruf mit Admin-Cookie: api ARGS...
api() {
  curl -sf ${CURL_INSECURE[@]+"${CURL_INSECURE[@]}"} -m 5 -b "$COOKIES" -H "$SECURE_HEADER" "$@"
}

# Startet den Fake-Companion (Log: $WORK/fake-companion.log).
env_start_fake_companion() {
  python3 "$FAKES/fake_companion.py" "$BASE" > "$WORK/fake-companion.log" 2>&1 &
  env_track $!
}

# Startet die Fake-Konsole (Log: $WORK/fake-console.log). Warnt, wenn sie nicht laeuft.
env_start_console() {
  local args=(--port "$CONSOLE_PORT" --dashboard "$BASE" --companion "$COMPANION_BASE")
  if [[ -n "${BROKER_CONTROL_PORT:-}" ]]; then
    args+=(--broker-control "http://127.0.0.1:$BROKER_CONTROL_PORT")
  fi
  if [[ "${UPDATES:-0}" == "1" ]]; then
    args+=(--updates "http://127.0.0.1:$UPDATES_API_PORT")
  fi
  if [[ "${INSTALLED:-0}" == "1" ]]; then
    args+=(--installer-state "$WORK/installer-state" --installer-fixture "$FIXTURES/installed-state")
  fi
  if [[ "${JOURNAL:-0}" == "1" ]]; then
    args+=(--system-state "$WORK/fake-system.json" --system-events "$WORK/fake-system-events.jsonl"
           --journal-epoch "$WORK/journal-epoch")
  fi
  if [[ "${FORM_TAB:-0}" == "1" ]]; then
    args+=(--form-state "$WORK/form-current" --form-request "$WORK/form-request")
    args+=(--source-state "$WORK/source-current" --source-request "$WORK/source-request")
  fi
  args+=(--storage-dir "$WORK/storage" --performance-state "$WORK/fake-performance.json"
         --automation-rules "$WORK/devices/automation_rules.json" --data-dir "$WORK/data"
         --highlights-repo "$REPO_DIR")
  python3 "$FAKES/fake_console.py" "${args[@]}" \
    > "$WORK/fake-console.log" 2>&1 &
  local pid=$!
  env_track "$pid"
  sleep 1
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "Warnung: Fake-Konsole ist nicht gestartet (Log: $WORK/fake-console.log)" >&2
  fi
}

# Startet im Modus example die Dienste Shelly und AP Systems EZ1 gegen den Demo-Broker
# (Logs: $WORK/shelly.log, $WORK/apsystems.log). Sie veroeffentlichen Discovery und
# simulierte Werte fuer die Beispiel-Geraete, sobald das Dashboard die Simulation
# retained auf outstation/energy_node/settings/simulation_active/set legt.
# Setzt SHELLY_PID und APSYSTEMS_PID. Die venv liefert paho, requests und APsystemsEZ1.
env_start_example_services() {
  local py="$REPO_DIR/.venv/bin/python3"
  [[ -x "$py" ]] || py="python3"
  "$py" "$REPO_DIR/services/shelly/shelly_rpc_mqtt.py" --config "$WORK/config.json" \
    > "$WORK/shelly.log" 2>&1 &
  SHELLY_PID=$!
  env_track "$SHELLY_PID"
  "$py" "$REPO_DIR/services/apsystems_ez1/apsystems_ez1_mqtt.py" --config "$WORK/config.json" \
    > "$WORK/apsystems.log" 2>&1 &
  APSYSTEMS_PID=$!
  env_track "$APSYSTEMS_PID"
}

# Startet den Ingress-Proxy auf INGRESS_PORT vor dem Dashboard (Log: $WORK/ingress-proxy.log).
# Das Ziel ist immer 127.0.0.1: das Dashboard in der Form addon nimmt nur Anfragen von dort an.
env_start_ingress_proxy() {
  local scheme=http
  [[ "${HTTPS:-0}" == "1" ]] && scheme=https
  python3 "$DEMO_DIR/ingress_proxy.py" --listen "$INGRESS_PORT" \
    --upstream "$scheme://127.0.0.1:$HTTP_PORT" > "$WORK/ingress-proxy.log" 2>&1 &
  local pid=$!
  env_track "$pid"
  sleep 1
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "Warnung: Ingress-Proxy ist nicht gestartet (Log: $WORK/ingress-proxy.log)" >&2
  fi
}

# Startet den Automationsdienst (Logs: $WORK/automation.log). Er liest config.json wie die
# anderen Dienste, bei device_source ha den Home-Assistant-Zugang aus ENERGY_NODE_HA_URL und
# SUPERVISOR_TOKEN (vom Aufrufer exportiert). Setzt AUTOMATION_PID. Die venv liefert
# websocket-client und paho.
env_start_automation() {
  local py="$REPO_DIR/.venv/bin/python3"
  [[ -x "$py" ]] || py="python3"
  PYTHONPATH="$REPO_DIR/libs/energy_node_common/src" "$py" "$REPO_DIR/services/automation/automation_mqtt.py" \
    --config "$WORK/config.json" > "$WORK/automation.log" 2>&1 &
  AUTOMATION_PID=$!
  env_track "$AUTOMATION_PID"
}
