"""Reiter Companion der Fake-Konsole.

Verbindet den gekoppelten Fake-Companion (HA-Seite, Kopplung, Prüfstrom,
Benutzertabelle) und den Verlauf-Peer (FakeCompanion) mit der Konsole. Die
Oberflaeche kommt in einem spaeteren Schritt dazu, hier ist nur die Logik.

Jede Aktion ist eine Zeile in ACTIONS. Fehler werden als ValueError mit dem
Text der Meldung geworfen, Kopplungsfehler zusaetzlich ins Protokoll
geschrieben.
"""
import json
import secrets
import time

from console_companion_ui import COMPANION_HTML
from console_remote import RemoteFake
from fake_companion import ROLES, FakeCompanion, session_for
from fake_console import Log, Tab
from fake_ha_companion import HACompanion, HAUser, PairError

ACTIONS = (
    "pair", "pair_wrong", "unpair", "drop_stream", "open_stream",
    "user_save", "user_remove", "manual", "resolve", "notify_test",
    "history_start", "history_stop", "history_scale", "history_offer", "history_faults",
)
NOTIFY_TOPIC = "outstation/automation/notification"  # wie der Automations-Dienst
NOTIFY_SEVERITIES = ("info", "warning", "critical")
UNREACHABLE_BROKER = "MQTT-Broker nicht erreichbar"
MIN_DAYS = 1
MAX_DAYS = 800
MAX_FACTOR = 100.0
MAX_DELAY_MS = 60000
DEFAULT_DAYS = 400  # wie der CLI-Weg von fake_companion.py


def _number(body, key, kind, default=None):
    if key not in body:
        if default is None:
            raise ValueError(f"{key} fehlt")
        return default
    try:
        return kind(body[key])
    except (TypeError, ValueError):
        raise ValueError(f"{key} ist ungültig") from None


def _days(value):
    if not MIN_DAYS <= value <= MAX_DAYS:
        raise ValueError(f"Tage müssen zwischen {MIN_DAYS} und {MAX_DAYS} liegen")
    return value


class CompanionTab(Tab):
    name = "companion"
    title = "Companion"
    html = COMPANION_HTML
    sources = ("ha", "verlauf")

    def __init__(self, log: Log, companion_url: str, dashboard_url: str, broker_control: str = "") -> None:
        self._log = log
        self._ha = HACompanion(companion_url, log=lambda text: log.add("ha", text))
        self._history = FakeCompanion(session_for(dashboard_url), DEFAULT_DAYS, log=lambda text: log.add("verlauf", text))
        self._broker = RemoteFake(broker_control, "mqtt", log) if broker_control else None

    def state(self) -> dict:
        return {"ha": self._ha.state(), "history": self._history.state()}

    def summary(self) -> dict:
        ha = self._ha.state()
        history = self._history.state()
        if ha["error"] or history["error"]:
            return {"level": "error", "text": ha["error"] or history["error"]}
        faults = history["faults"]
        faulty = faults["delay_ms"] > 0 or faults["silent"] or faults["partial"]
        scaled = any(factor != 1.0 for factor in history["scale"].values())
        unplugged = ha["paired"] and not ha["connected"]
        level = "changed" if ha["manual"] or faulty or scaled or unplugged else "ok"
        parts = ["gekoppelt" if ha["paired"] else "nicht gekoppelt"]
        if history["running"]:
            parts.append("Verlauf an")
        return {"level": level, "text": ", ".join(parts)}

    def reset(self) -> None:
        self._ha.set_manual(False)
        self._history.faults = {"delay_ms": 0, "silent": False, "partial": False}
        for role in ROLES:
            self._history.scale[role] = 1.0

    def act(self, action: str, body: dict) -> dict:
        if action not in ACTIONS:
            raise ValueError(f"unbekannte Aktion {action}")
        handler = getattr(self, "_" + action)
        try:
            handler(body)
        except PairError as error:
            self._log.add("ha", str(error))
            raise ValueError(str(error)) from None
        except OSError as error:
            text = f"Companion nicht erreichbar: {error}"
            self._log.add("ha", text)
            raise ValueError(text) from None
        return self.state()

    # HA-Companion

    def _pair(self, body):
        code = str(body.get("code") or "").strip()
        if not code:
            raise ValueError("Kopplungscode fehlt")
        self._ha.pair(code)

    def _pair_wrong(self, body):
        self._log.add("ha", self._ha.pair_wrong_code())

    def _unpair(self, body):
        self._ha.unpair()

    def _drop_stream(self, body):
        self._ha.drop_stream()

    def _open_stream(self, body):
        self._ha.open_stream()

    def _user_save(self, body):
        username = str(body.get("username") or "").strip()
        if not username:
            raise ValueError("Benutzername fehlt")
        ha_user_id = str(body.get("ha_user_id") or "").strip() or "ha-" + username
        name = str(body.get("name") or "").strip() or username
        self._ha.save_user(HAUser(
            ha_user_id, username, str(body.get("password") or ""), name,
            admin=bool(body.get("admin", False)), active=bool(body.get("active", True))))

    def _user_remove(self, body):
        ha_user_id = str(body.get("ha_user_id") or "")
        if not ha_user_id:
            raise ValueError("ha_user_id fehlt")
        self._ha.remove_user(ha_user_id)

    def _manual(self, body):
        self._ha.set_manual(bool(body.get("on", False)))

    def _notify_test(self, body):
        if self._broker is None:
            raise ValueError("MQTT-Broker nicht verfügbar")
        severity = str(body.get("severity") or "")
        if severity not in NOTIFY_SEVERITIES:
            raise ValueError(f"unbekannte Schwere {severity}")
        title = str(body.get("title") or "").strip()
        if not title:
            raise ValueError("Titel fehlt")
        event = {
            "id": secrets.token_hex(8),
            "rule_id": "konsole_test",
            "rule_name": "Konsole Test",
            "kind": "rule",
            "severity": severity,
            "title": title,
            "message": str(body.get("message") or ""),
            "at": time.time(),
            "ha": True,
        }
        try:
            self._broker.post("publish", {"topic": NOTIFY_TOPIC, "payload": json.dumps(event), "retain": False})
        except OSError:
            raise ValueError(UNREACHABLE_BROKER) from None

    def _resolve(self, body):
        request_id = str(body.get("id") or "")
        if not request_id:
            raise ValueError("id fehlt")
        self._ha.resolve(request_id, str(body.get("decision") or ""))

    # Verlauf-Peer

    def _history_start(self, body):
        self._history.days = _days(_number(body, "days", int))
        self._history.start()

    def _history_stop(self, body):
        self._history.stop()

    def _history_scale(self, body):
        role = str(body.get("role") or "")
        if role not in ROLES:
            raise ValueError(f"unbekannte Rolle {role}")
        factor = _number(body, "factor", float)
        if not 0 <= factor <= MAX_FACTOR:
            raise ValueError(f"Faktor muss zwischen 0 und {MAX_FACTOR:g} liegen")
        self._history.scale[role] = factor

    def _history_offer(self, body):
        if body.get("days") is not None:
            self._history.days = _days(_number(body, "days", int))
        if not self._history.running:
            raise ValueError("Der Peer ist nicht angemeldet")
        self._history.spawn(self._history.offer)

    def _history_faults(self, body):
        delay = _number(body, "delay_ms", int, default=0)
        if not 0 <= delay <= MAX_DELAY_MS:
            raise ValueError(f"Verzögerung muss zwischen 0 und {MAX_DELAY_MS} ms liegen")
        self._history.faults = {
            "delay_ms": delay,
            "silent": bool(body.get("silent", False)),
            "partial": bool(body.get("partial", False)),
        }
