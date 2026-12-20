#!/usr/bin/env python3
"""Fake-Konsole fuer lokale Dashboard-Smoke-Tests.

Zweck: eine Bedienoberflaeche mit Reitern, ueber die man im Entwicklungs-
rechner Gegenstellen (Companion, Verlauf, Home Assistant) steuern und
beobachten kann, ohne Pi und ohne echte Dienste. Jeder Reiter ist eine Tab-
Klasse mit Zustand und Aktionen. Die Seite selbst ist ein eingebetteter
String, die Fragmente der Reiter kommen per /api/tabs.

Routen:
    GET  /                          Seite mit Reitern
    GET  /api/tabs                  [{"name", "title", "html", "sources"}]
    GET  /api/status                [{"name", "level", "text"}]
    POST /api/reset                 Alle Reiter auf Start, Antwort wie /api/status
    GET  /api/<tab>/state           Zustand des Reiters
    POST /api/<tab>/<action>        Aktion mit JSON-Body, Antwort = neuer Zustand
    GET  /api/log?since=<n>         {"last": n, "entries": [...]}

Ungueltige Eingaben (ValueError) antworten mit 400 und {"error": text}.
Unbekannte Tabs oder Pfade antworten mit 404 und JSON.

    python3 fake_console.py [--port PORT] [--dashboard URL] [--companion URL]
                            [--broker-control URL] [--updates URL]
                            [--installer-state DIR --installer-fixture DIR]
                            [--system-state FILE --system-events FILE --journal-epoch FILE]
                            [--storage-dir DIR] [--performance-state FILE]
                            [--automation-rules FILE] [--data-dir DIR]
                            [--highlights-repo DIR]
                            [--form-state FILE --form-request FILE]
                            [--source-state FILE --source-request FILE]

PORT       Standard aus DASHBOARD_SMOKE_CONSOLE_PORT, sonst 18102.
--storage-dir  Speicherordner der Demo (Reiter Speicher, plugged.json, mount/).
--performance-state  Zustandsdatei des Szenarios der Leistungsseite (Reiter Leistung).
--automation-rules  Regeldatei der Demo, in die der Reiter Auto-Lernfunktionen Beispielregeln einfügt.
--data-dir  Datenordner des Dashboards. Der Reiter Auto-Lernfunktionen legt dort Tagesprofile
             unter autolearn/days an und setzt die Quittung in settings.json zurück.
--dashboard  Basis-URL des Dashboards (wird in Reitern verwendet).
--companion  Basis-URL des Companions, z. B. https://127.0.0.1:8081.
--broker-control  Steuer-URL des Fake-Brokers (Reiter MQTT).
--updates    Basis-URL der Fake-GitHub-API (Reiter Updates).
--installer-state, --installer-fixture  Installer-Zustand und seine Vorlage
             (Reiter Updates, Installer-Teil nur mit beiden Argumenten).
--system-state, --system-events, --journal-epoch  Zustand, Ereignisse und
             Zeitbasis des System-Helpers (Reiter System, nur mit allen dreien).
--highlights-repo  Repo-Wurzel, aus deren changelog/ und docs/images der Reiter
             Highlights die Neuerungen rendert. Mit --installer-state schreibt er
             den Changelog auch dorthin (Seite Neu erkunden).
--form-state, --form-request  Datei der aktuellen Form und Anfragedatei des Supervisors
             (Reiter Container, nur mit beiden Argumenten).
--source-state, --source-request  Datei der aktuellen Geraetequelle und Anfragedatei
             (Reiter Container, optional, ohne sie gibt es keine Quellenwahl).
"""
import argparse
import errno
import http.server
import json
import os
import sys
import threading
import urllib.parse
from pathlib import Path

from console_page import PAGE_HTML
from fakelog import Log

DEFAULT_PORT = 18102
# Sekunden nach dem Start, bis die Konsole den Zustand der Automationen veröffentlicht.
AUTOLEARN_STATE_DELAY_S = 5.0


class Tab:
    """Basisklasse fuer einen Reiter. Unterklassen setzen name, title, html
    und bei Bedarf sources (Protokollquellen des Reiters)."""

    name: str = ""
    title: str = ""
    html: str = ""
    sources: tuple[str, ...] = ()

    def state(self) -> dict:
        return {}

    def act(self, action: str, body: dict) -> dict:
        raise ValueError(f"unbekannte Aktion {action}")

    def summary(self) -> dict:
        return {"level": "ok", "text": ""}

    def reset(self) -> None:
        pass

    def serve(self, path: str) -> tuple[str, bytes] | None:
        """Statische Antwort fuer einen Pfad ausserhalb von /api/, None wenn der Reiter ihn nicht kennt."""
        return None


def status_list(tabs: list[Tab]) -> list[dict]:
    """Zusammenfassung je Reiter. Ein Reiter, der nicht antwortet, gilt als Fehler."""
    result = []
    for tab in tabs:
        try:
            info = tab.summary()
        except Exception:
            info = {"level": "error", "text": "nicht erreichbar"}
        result.append({"name": tab.name, "level": info["level"], "text": info["text"]})
    return result


class _Handler(http.server.BaseHTTPRequestHandler):
    server: "_Server"

    def log_message(self, format, *args):  # Zugriffsprotokoll unterdruecken
        pass

    def _send(self, status: int, ctype: str, body: bytes) -> None:
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _json(self, status: int, data) -> None:
        self._send(status, "application/json; charset=utf-8",
                   json.dumps(data, ensure_ascii=False).encode())

    def _error(self, status: int, text: str) -> None:
        self._json(status, {"error": text})

    def _tab(self, name: str):
        for tab in self.server.tabs:
            if tab.name == name:
                return tab
        return None

    def _body(self) -> dict:
        length = int(self.headers.get("Content-Length") or 0)
        if length == 0:
            return {}
        return json.loads(self.rfile.read(length).decode("utf-8"))

    def do_GET(self) -> None:
        url = urllib.parse.urlsplit(self.path)
        segs = [p for p in url.path.split("/") if p]
        if not segs:
            self._send(200, "text/html; charset=utf-8", PAGE_HTML.encode())
            return
        if segs == ["api", "tabs"]:
            self._json(200, [{"name": t.name, "title": t.title, "html": t.html,
                              "sources": list(t.sources)}
                             for t in self.server.tabs])
            return
        if segs == ["api", "status"]:
            self._json(200, status_list(self.server.tabs))
            return
        if segs == ["api", "log"]:
            query = urllib.parse.parse_qs(url.query)
            try:
                since = int(query.get("since", ["0"])[0])
            except ValueError:
                since = 0
            last, entries = self.server.log.since(since)
            self._json(200, {"last": last, "entries": entries})
            return
        if len(segs) == 3 and segs[0] == "api" and segs[2] == "state":
            tab = self._tab(segs[1])
            if tab is None:
                self._error(404, "unbekannter Tab")
                return
            try:
                self._json(200, tab.state())
            except (ValueError, OSError) as exc:
                self._error(400, str(exc))
            return
        for tab in self.server.tabs:
            served = tab.serve(url.path)
            if served is not None:
                self._send(200, served[0], served[1])
                return
        self._error(404, "nicht gefunden")

    def _reset(self) -> None:
        for tab in self.server.tabs:
            try:
                tab.reset()
            except (ValueError, OSError) as exc:
                self.server.log.add("konsole", f"{tab.title}: {exc}", "error")
        self.server.log.add("konsole", "Alles auf Start zurückgesetzt")
        self._json(200, status_list(self.server.tabs))

    def do_POST(self) -> None:
        url = urllib.parse.urlsplit(self.path)
        segs = [p for p in url.path.split("/") if p]
        if segs == ["api", "reset"]:
            self._reset()
            return
        if len(segs) != 3 or segs[0] != "api":
            self._error(404, "nicht gefunden")
            return
        tab = self._tab(segs[1])
        if tab is None:
            self._error(404, "unbekannter Tab")
            return
        try:
            body = self._body()
        except (ValueError, UnicodeDecodeError):
            self._error(400, "ungültiger JSON-Body")
            return
        try:
            self._json(200, tab.act(segs[2], body))
        except ValueError as exc:
            self._error(400, str(exc))


class _Server(http.server.ThreadingHTTPServer):
    daemon_threads = True


def make_server(tabs: list[Tab], log: Log, port: int) -> http.server.ThreadingHTTPServer:
    """Bindet an 127.0.0.1. Port 0 waehlt einen freien Port."""
    server = _Server(("127.0.0.1", port), _Handler)
    server.tabs = tabs
    server.log = log
    return server


def build_tabs(args: argparse.Namespace, log: Log) -> list[Tab]:
    tabs: list[Tab] = []
    # Die Reiter-Module importieren Tab und Log aus diesem Modul, deshalb
    # erst hier importieren.
    if args.companion and args.dashboard:
        from console_companion import CompanionTab
        tabs.append(CompanionTab(log, args.companion, args.dashboard, args.broker_control))
    if args.broker_control:
        from console_mqtt import MqttTab
        tabs.append(MqttTab(log, args.broker_control))
    if args.updates:
        from console_updates import InstallerState, UpdatesTab
        installer = None
        if args.installer_state and args.installer_fixture:
            installer = InstallerState(Path(args.installer_state), Path(args.installer_fixture))
        tabs.append(UpdatesTab(log, args.updates, installer))
    if args.system_state and args.system_events and args.journal_epoch:
        from console_system import SystemTab
        tabs.append(SystemTab(log, Path(args.system_state), Path(args.system_events),
                              Path(args.journal_epoch)))
    if args.storage_dir:
        from console_storage import StorageTab
        tabs.append(StorageTab(log, Path(args.storage_dir)))
    if args.performance_state:
        from console_performance import PerformanceTab
        tabs.append(PerformanceTab(log, Path(args.performance_state)))
    if args.form_state and args.form_request:
        from console_form import FormTab
        source_state = Path(args.source_state) if args.source_state else None
        source_request = Path(args.source_request) if args.source_request else None
        tabs.append(FormTab(log, Path(args.form_state), Path(args.form_request),
                            source_state, source_request))
    if args.automation_rules or args.data_dir:
        from console_autolearn import AutolearnTab
        autolearn = AutolearnTab(log, Path(args.automation_rules) if args.automation_rules else None,
                                 args.broker_control,
                                 Path(args.data_dir) if args.data_dir else None)
        tabs.append(autolearn)
        # Die Regelprüfung kennt die Regeln erst mit ihrem Zustand: einmal kurz nach dem Start.
        timer = threading.Timer(AUTOLEARN_STATE_DELAY_S, autolearn.publish_now)
        timer.daemon = True
        timer.start()
    if args.highlights_repo:
        from console_highlights import HighlightsTab
        installer = Path(args.installer_state) if args.installer_state else None
        tabs.append(HighlightsTab(log, Path(args.highlights_repo), installer, args.dashboard))
    return tabs


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description="Fake-Konsole fuer Smoke-Tests")
    parser.add_argument("--port", type=int,
                        default=int(os.environ.get("DASHBOARD_SMOKE_CONSOLE_PORT", DEFAULT_PORT)))
    parser.add_argument("--dashboard", default="")
    parser.add_argument("--companion", default="")
    parser.add_argument("--broker-control", default="")
    parser.add_argument("--updates", default="")
    parser.add_argument("--installer-state", default="")
    parser.add_argument("--installer-fixture", default="")
    parser.add_argument("--system-state", default="")
    parser.add_argument("--system-events", default="")
    parser.add_argument("--journal-epoch", default="")
    parser.add_argument("--storage-dir", default="")
    parser.add_argument("--performance-state", default="")
    parser.add_argument("--automation-rules", default="")
    parser.add_argument("--data-dir", default="")
    parser.add_argument("--highlights-repo", default="")
    parser.add_argument("--form-state", default="")
    parser.add_argument("--form-request", default="")
    parser.add_argument("--source-state", default="")
    parser.add_argument("--source-request", default="")
    args = parser.parse_args(argv)

    log = Log()
    try:
        server = make_server(build_tabs(args, log), log, args.port)
    except OSError as exc:
        if exc.errno != errno.EADDRINUSE:
            raise
        print(f"Port {args.port} ist belegt", file=sys.stderr)
        return 2

    print(f"Fake-Konsole: http://127.0.0.1:{server.server_address[1]}", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
