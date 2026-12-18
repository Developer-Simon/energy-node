"""Reiter Form der Fake-Konsole.

Zeigt die Form des Knotens (pi, addon, compose) und schaltet sie um. Die
Konsole liest die aktuelle Form aus der Datei form-current, die demo/demo.sh
schreibt. Ein Wechsel legt die Anfrage in form-request ab. Der Supervisor in
demo/demo.sh nimmt sie auf und startet das Dashboard mit der neuen Form neu.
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
UNKNOWN = "unbekannt"


class FormTab(Tab):
    name = "form"
    title = "Form"
    sources = ("form",)
    html = form_html(FORMS)

    def __init__(self, log: Log, current_path: Path, request_path: Path) -> None:
        self._log = log
        self._current_path = Path(current_path)
        self._request_path = Path(request_path)
        self._lock = threading.Lock()

    @staticmethod
    def _read_form(path: Path) -> str | None:
        """Form aus einer Datei mit einem Wort, None wenn fehlt oder ungueltig."""
        try:
            value = path.read_text(encoding="utf-8").strip()
        except (OSError, ValueError):
            return None
        return value if value in FORMS else None

    def _current(self) -> str:
        return self._read_form(self._current_path) or UNKNOWN

    def _pending(self) -> str | None:
        return self._read_form(self._request_path)

    def _write_request(self, form: str) -> None:
        """Schreibt atomar: temporaere Datei im selben Ordner, dann os.replace."""
        tmp = None
        try:
            handle, tmp = tempfile.mkstemp(dir=self._request_path.parent, prefix=".form-request-", suffix=".tmp")
            with os.fdopen(handle, "w", encoding="utf-8") as out:
                out.write(form)
            os.replace(tmp, self._request_path)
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
        form = body.get("form") if isinstance(body, dict) else None
        if form not in FORMS:
            raise ValueError("unbekannte Form")
        with self._lock:
            current = self._current()
            self._write_request(form)
            self._log.add("form", f"Form {current} -> {form} angefordert")
        return self.state()

    def state(self) -> dict:
        with self._lock:
            return {
                "current": self._current(),
                "pending": self._pending(),
                "forms": list(FORMS),
            }

    def summary(self) -> dict:
        with self._lock:
            current = self._current()
            changed = self._pending() is not None
        return {"level": "changed" if changed else "ok", "text": current}

    def reset(self) -> None:
        # Die Form bleibt beim Zuruecksetzen der Konsole, wie sie ist.
        pass
