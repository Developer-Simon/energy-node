#!/usr/bin/env bash
# Shim fuer s6-svc im Entwicklungsrechner (nur fuer die E2E-Pruefung).
# Verb -r auf .../dashboard: die Anfrage fuer die Demo-Schleife ablegen, dann genau den
# Dashboard-Prozess der Demo (per PID aus /proc, Binary und --config) beenden.
# Alle anderen Verben und Dienste: Erfolg (0).
set -u
verb="${1:-}"
target="${2:-}"
WORK="${FAKE_S6_WORK:?FAKE_S6_WORK fehlt}"
if [[ "$verb" == "-r" && "$(basename "$target")" == "dashboard" ]]; then
  bin="$(readlink -f "$WORK/bin/dashboard")"
  pid=""
  for p in /proc/[0-9]*; do
    exe="$(readlink "$p/exe" 2>/dev/null)" || continue
    [[ "$exe" == "$bin" ]] || continue
    cmd="$(tr '\0' ' ' < "$p/cmdline" 2>/dev/null)"
    [[ "$cmd" == *"--config $WORK/config.json"* ]] || continue
    pid="${p#/proc/}"
    break
  done
  if [[ -z "$pid" ]]; then
    echo "fake s6-svc: kein Demo-Dashboard gefunden" >&2
    exit 1
  fi
  echo "fake s6-svc: restart dashboard, pid $pid" >> "$WORK/fake-s6.log"
  touch "$WORK/restart-request"
  kill -TERM "$pid"
fi
exit 0
