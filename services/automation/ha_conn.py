"""Websocket-Verbindung zu Home Assistant (Python-Spiegel von dashboard/internal/hasource/conn.go).

Ablauf wie in conn.go: auth_required, auth senden, auth_ok oder Fehler. Danach
liest ein Thread alle Nachrichten. Antworten gehen über die id an den
wartenden Aufruf, Ereignisse an den Handler der Abo-id. Ein Ping-Thread hält
die Leitung offen. Jeder Lese- oder Ping-Fehler schließt die Verbindung und
weckt alle wartenden Aufrufe mit HAClosed.
"""

from __future__ import annotations

import json
import logging
import threading
from typing import Any, Callable, Optional

import websocket

log = logging.getLogger(__name__)

_RESTART_STATUS = (502, 503, 504)


class HAAuthError(Exception):
    """Home Assistant hat das Zugriffstoken abgelehnt (auth_invalid)."""


class HARestarting(Exception):
    """Home Assistant antwortet beim Verbinden mit 502, 503 oder 504, es startet neu."""

    def __init__(self, status: int):
        super().__init__(f"home assistant is restarting (HTTP {status})")
        self.status = status


class HAClosed(Exception):
    """Die Verbindung ist beendet. Offene Aufrufe enden damit."""


class HAResultError(Exception):
    """Ein Befehl kam mit success false zurück."""

    def __init__(self, code: str, message: str):
        super().__init__(f"{code}: {message}")
        self.code = code
        self.message = message


class _Pending:
    """Ein Aufruf, der auf sein Ergebnis wartet. handler ist nur bei Abos gesetzt."""

    def __init__(self, handler: Optional[Callable[[dict], None]]):
        self.handler = handler
        self.done = threading.Event()
        self.result: Any = None
        self.error: Optional[Exception] = None


def connect(
    url: str,
    token: str,
    *,
    timeout: float = 10.0,
    create=websocket.create_connection,
    ping_interval: float = 30.0,
    read_timeout: float = 60.0,
) -> "HAConnection":
    """Öffnet die Websocket-Verbindung und meldet sich mit token an."""
    try:
        ws = create(url, timeout=timeout)
    except websocket.WebSocketBadStatusException as err:
        if err.status_code in _RESTART_STATUS:
            raise HARestarting(err.status_code) from err
        raise

    try:
        _authenticate(ws, token)
    except BaseException:
        _close_quietly(ws)
        raise

    ws.settimeout(read_timeout)
    return HAConnection(ws, ping_interval=ping_interval)


def _authenticate(ws, token: str) -> None:
    try:
        hello = json.loads(ws.recv())
    except (websocket.WebSocketException, OSError, ValueError) as err:
        raise HAClosed(f"read greeting: {err}") from err
    if hello.get("type") != "auth_required":
        raise HAClosed(f"unexpected greeting {hello.get('type')!r}")

    try:
        ws.send(json.dumps({"type": "auth", "access_token": token}))
        answer = json.loads(ws.recv())
    except (websocket.WebSocketException, OSError, ValueError) as err:
        raise HAClosed(f"auth exchange: {err}") from err
    if answer.get("type") == "auth_ok":
        return
    if answer.get("type") == "auth_invalid":
        raise HAAuthError("authentication rejected")
    raise HAClosed(f"unexpected auth answer {answer.get('type')!r}")


def _close_quietly(ws) -> None:
    try:
        ws.close()
    except Exception:
        pass


class HAConnection:
    """Authentifizierte Verbindung. Aufrufe und Abos dürfen aus mehreren Threads kommen."""

    def __init__(self, ws, *, ping_interval: float):
        self._ws = ws
        self._send_lock = threading.Lock()
        self._lock = threading.Lock()  # schützt _next_id, _pending, _closed
        self._next_id = 0
        self._pending: dict[int, _Pending] = {}
        self._closed = False
        self._closed_event = threading.Event()
        self._stop = threading.Event()

        threading.Thread(target=self._read_loop, name="ha-read", daemon=True).start()
        threading.Thread(
            target=self._ping_loop, args=(ping_interval,), name="ha-ping", daemon=True
        ).start()

    @property
    def closed(self) -> bool:
        return self._closed_event.is_set()

    def call(self, msg: dict, timeout: float = 10.0) -> Any:
        """Sendet msg, wartet auf das Ergebnis und gibt es zurück."""
        msg_id, pending = self._request(msg, None)
        return self._wait(msg_id, pending, timeout)

    def subscribe(
        self, msg: dict, handler: Callable[[dict], None], timeout: float = 30.0
    ) -> int:
        """Startet ein Abo. handler bekommt jedes Ereignis, gibt die Abo-id zurück."""
        msg_id, pending = self._request(msg, handler)
        self._wait(msg_id, pending, timeout)
        return msg_id

    def unsubscribe(self, sub_id: int, timeout: float = 10.0) -> None:
        """Beendet das Abo. Der Handler wird vor dem Senden entfernt."""
        with self._lock:
            self._pending.pop(sub_id, None)
        self.call({"type": "unsubscribe_events", "subscription": sub_id}, timeout)

    def wait_closed(self, timeout: Optional[float]) -> bool:
        """Wartet bis die Verbindung endet. Gibt True zurück, wenn sie geschlossen ist."""
        return self._closed_event.wait(timeout)

    def close(self) -> None:
        """Beendet die Verbindung. Mehrfacher Aufruf ist erlaubt."""
        self._fail(HAClosed("connection closed"))

    def _request(self, msg: dict, handler) -> tuple[int, _Pending]:
        with self._lock:
            if self._closed:
                raise HAClosed("connection closed")
            self._next_id += 1
            msg_id = self._next_id
            pending = _Pending(handler)
            self._pending[msg_id] = pending

        out = dict(msg)
        out["id"] = msg_id
        try:
            with self._send_lock:
                self._ws.send(json.dumps(out))
        except Exception as err:
            self._forget(msg_id)
            self._fail(HAClosed(f"write: {err}"))
            raise HAClosed(f"write: {err}") from err
        return msg_id, pending

    def _wait(self, msg_id: int, pending: _Pending, timeout: float) -> Any:
        if not pending.done.wait(timeout):
            self._forget(msg_id)
            raise TimeoutError(f"no answer to request {msg_id} within {timeout} s")
        if pending.error is not None:
            raise pending.error
        return pending.result

    def _forget(self, msg_id: int) -> None:
        with self._lock:
            self._pending.pop(msg_id, None)

    def _fail(self, err: Exception) -> None:
        """Merkt das Ende der Verbindung, weckt alle Wartenden und schließt den Socket."""
        with self._lock:
            if self._closed:
                return
            self._closed = True
            waiting = list(self._pending.values())
            self._pending.clear()
        self._stop.set()
        for pending in waiting:
            if not pending.done.is_set():
                pending.error = HAClosed(str(err))
                pending.done.set()
        self._closed_event.set()
        _close_quietly(self._ws)

    def _read_loop(self) -> None:
        while True:
            try:
                msg = json.loads(self._ws.recv())
            except Exception as err:
                self._fail(HAClosed(f"read: {err}"))
                return
            self._dispatch(msg)

    def _dispatch(self, msg: dict) -> None:
        kind = msg.get("type")
        if kind == "result":
            self._deliver_result(msg)
        elif kind == "event":
            self._deliver_event(msg)

    def _deliver_result(self, msg: dict) -> None:
        msg_id = msg.get("id")
        with self._lock:
            pending = self._pending.get(msg_id)
            if pending is None:
                return
            success = bool(msg.get("success"))
            # Ein Aufruf ist mit dem Ergebnis fertig. Ein Abo bleibt bis unsubscribe.
            if pending.handler is None or not success:
                del self._pending[msg_id]
        if success:
            pending.result = msg.get("result")
        else:
            error = msg.get("error") or {}
            pending.error = HAResultError(error.get("code", ""), error.get("message", ""))
        pending.done.set()

    def _deliver_event(self, msg: dict) -> None:
        with self._lock:
            pending = self._pending.get(msg.get("id"))
            handler = pending.handler if pending is not None else None
        if handler is None:
            return
        try:
            handler(msg.get("event"))
        except Exception:
            # Ein fehlerhafter Handler darf den Lesethread nicht beenden.
            log.exception("home assistant event handler failed")

    def _ping_loop(self, interval: float) -> None:
        while not self._stop.wait(interval):
            try:
                with self._send_lock:
                    self._ws.ping()
            except Exception as err:
                self._fail(HAClosed(f"ping: {err}"))
                return
