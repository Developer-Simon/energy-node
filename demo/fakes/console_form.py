"""Reiter Container der Fake-Konsole.

Zeigt die Form des Knotens (pi, addon, compose) und die Geraetequelle (mqtt, ha)
und schaltet beides um. Die Konsole liest die aktuelle Form aus der Datei
form-current und die Quelle aus source-state, die demo/demo.sh schreibt. Ein
Wechsel legt die Anfrage in form-request bzw. source-request ab. Der Supervisor
in demo/demo.sh nimmt sie auf und startet das Dashboard neu.
Die Oberflaeche steht in console_form_ui.py.

Ungueltige Eingaben werden als ValueError geworfen (400).
"""
import os
import tempfile
import threading
from pathlib import Path

from console_form_ui import form_html
from fake_console import Log, Tab

FORMS = ("pi", "addon", "compose")
SOURCES = ("mqtt", "ha")
UNKNOWN = "unbekannt"


class FormTab(Tab):
    name = "form"
    title = "Container"
    sources = ("form",)
    html = form_html(FORMS, SOURCES)

    def __init__(self, log: Log, current_path: Path, request_path: Path,
                 source_state_path: Path | None = None,
                 source_request_path: Path | None = None) -> None:
        self._log = log
        self._current_path = Path(current_path)
        self._request_path = Path(request_path)
        self._source_state_path = Path(source_state_path) if source_state_path else None
        self._source_request_path = Path(source_request_path) if source_request_path else None
        self._lock = threading.Lock()

    @staticmethod
    def _read_word(path: Path | None, allowed: tuple[str, ...]) -> str | None:
        """Wort aus einer Datei, None wenn der Pfad fehlt, die Datei fehlt oder das Wort ungueltig ist."""
        if path is None:
            return None
        try:
            value = path.read_text(encoding="utf-8").strip()
        except (OSError, ValueError):
            return None
        return value if value in allowed else None

    def _current(self) -> str:
        return self._read_word(self._current_path, FORMS) or UNKNOWN

    def _pending(self) -> str | None:
        return self._read_word(self._request_path, FORMS)

    def _source_current(self) -> str:
        return self._read_word(self._source_state_path, SOURCES) or UNKNOWN

    def _source_pending(self) -> str | None:
        return self._read_word(self._source_request_path, SOURCES)

    @staticmethod
    def _write_word(path: Path, value: str) -> None:
        """Schreibt atomar: temporaere Datei im selben Ordner, dann os.replace."""
        tmp = None
        try:
            handle, tmp = tempfile.mkstemp(dir=path.parent, prefix=f".{path.name}-", suffix=".tmp")
            with os.fdopen(handle, "w", encoding="utf-8") as out:
                out.write(value)
            os.replace(tmp, path)
        except OSError:
            if tmp is not None:
                try:
                    os.unlink(tmp)
                except OSError:
                    pass
            raise ValueError("Anfrage nicht schreibbar") from None

    def act(self, action: str, body: dict) -> dict:
        if action != "set":
            raise ValueError(f"unbekannte Aktion {action}")
        if not isinstance(body, dict):
            body = {}
        has_form = "form" in body
        has_source = "source" in body
        if not has_form and not has_source:
            raise ValueError("unbekannte Form")
        form = body.get("form")
        source = body.get("source")
        if has_form and form not in FORMS:
            raise ValueError("unbekannte Form")
        if has_source and source not in SOURCES:
            raise ValueError("unbekannte Quelle")

        with self._lock:
            current_form = self._current()
            effective_form = (self._pending() or current_form) if not has_form else form
            current_source = self._source_pending() or self._source_current()
            new_source = source if has_source else None
            if new_source is None and has_form and form != "addon" and current_source == "ha":
                # Ohne Add-on gibt es keine Quelle ha, die Quelle geht zurueck auf mqtt.
                new_source = "mqtt"
            if new_source == "ha" and effective_form != "addon":
                raise ValueError("Die Quelle ha gibt es nur in der Form addon")
            if new_source is not None and self._source_request_path is None:
                raise ValueError("Quelle nicht konfiguriert")

            if has_form:
                self._write_word(self._request_path, form)
                self._log.add("form", f"Form {current_form} -> {form} angefordert")
            if new_source is not None:
                self._write_word(self._source_request_path, new_source)
                self._log.add("form", f"Quelle {current_source} -> {new_source} angefordert")
        return self.state()

    def state(self) -> dict:
        with self._lock:
            return {
                "current": self._current(),
                "pending": self._pending(),
                "forms": list(FORMS),
                "source": self._source_current(),
                "sources": list(SOURCES),
                "pending_source": self._source_pending(),
            }

    def summary(self) -> dict:
        with self._lock:
            current = self._current()
            changed = self._pending() is not None or self._source_pending() is not None
        return {"level": "changed" if changed else "ok", "text": current}

    def reset(self) -> None:
        # Form und Quelle bleiben beim Zuruecksetzen der Konsole, wie sie sind.
        pass
