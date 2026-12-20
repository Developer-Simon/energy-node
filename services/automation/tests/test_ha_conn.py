"""Tests fuer die Home-Assistant-Websocket-Verbindung (ha_conn).

Die Gegenstelle ist ein FakeWS, der ueber create= hereingereicht wird. Keine
echten Sockets, keine globalen Zeitfunktionen.
"""

import json
import queue
import sys
import threading
import time
from pathlib import Path

import pytest
import websocket

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from ha_conn import (  # noqa: E402
    HAAuthError,
    HAClosed,
    HAResultError,
    HARestarting,
    connect,
)


class FakeWS:
    """Nachgebaute Gegenstelle. responder(msg) liefert Nachrichten, die zurueckkommen."""

    def __init__(self, responder=None, greeting=True):
        self.sent = []
        self.pings = 0
        self.timeouts = []
        self.closed = False
        self._responder = responder or (lambda msg: [])
        self._inbox = queue.Queue()
        if greeting:
            self._inbox.put({"type": "auth_required"})

    def send(self, data):
        msg = json.loads(data)
        self.sent.append(msg)
        for reply in self._responder(msg):
            self._inbox.put(reply)

    def recv(self):
        item = self._inbox.get()
        if isinstance(item, BaseException):
            raise item
        return json.dumps(item)

    def ping(self, payload=""):
        self.pings += 1

    def settimeout(self, timeout):
        self.timeouts.append(timeout)

    def fail(self, exc):
        self._inbox.put(exc)

    def close(self):
        self.closed = True
        self._inbox.put(websocket.WebSocketConnectionClosedException("closed"))


def auth_responder(msg, extra=None):
    """Beantwortet die Anmeldung mit auth_ok, danach ruft extra."""
    if msg.get("type") == "auth":
        return [{"type": "auth_ok"}]
    return extra(msg) if extra else []


def open_conn(ws, **kwargs):
    kwargs.setdefault("create", lambda url, **kw: ws)
    return connect("ws://ha.test/api/websocket", "t", **kwargs)


def result(msg_id, value=None):
    return {"id": msg_id, "type": "result", "success": True, "result": value}


def test_connect_authenticates():
    ws = FakeWS(responder=auth_responder)
    conn = open_conn(ws)
    try:
        assert ws.sent[0] == {"type": "auth", "access_token": "t"}
    finally:
        conn.close()


def test_auth_invalid_raises():
    ws = FakeWS(responder=lambda msg: [{"type": "auth_invalid"}] if msg.get("type") == "auth" else [])
    with pytest.raises(HAAuthError):
        open_conn(ws)
    assert ws.closed


def test_restarting_on_502():
    def create(url, **kwargs):
        raise websocket.WebSocketBadStatusException("bad gateway", 502)

    with pytest.raises(HARestarting) as info:
        connect("ws://ha.test/api/websocket", "t", create=create)
    assert info.value.status == 502


def test_call_returns_result():
    def extra(msg):
        if msg["type"] == "get_states":
            return [result(msg["id"], [1, 2])]
        return []

    ws = FakeWS(responder=lambda msg: auth_responder(msg, extra))
    conn = open_conn(ws)
    try:
        assert conn.call({"type": "get_states"}) == [1, 2]
        assert ws.sent[-1]["type"] == "get_states"
    finally:
        conn.close()


def test_call_raises_result_error():
    def extra(msg):
        return [
            {
                "id": msg["id"],
                "type": "result",
                "success": False,
                "error": {"code": "not_found", "message": "nope"},
            }
        ]

    ws = FakeWS(responder=lambda msg: auth_responder(msg, extra))
    conn = open_conn(ws)
    try:
        with pytest.raises(HAResultError) as info:
            conn.call({"type": "call_service"})
        assert info.value.code == "not_found"
        assert info.value.message == "nope"
    finally:
        conn.close()


def test_subscribe_delivers_events_by_id():
    def extra(msg):
        if msg["type"] == "subscribe_events":
            return [result(msg["id"])]
        if msg["type"] == "emit":
            return [
                {"id": msg["target"], "type": "event", "event": msg["event"]},
                result(msg["id"]),
            ]
        return []

    ws = FakeWS(responder=lambda msg: auth_responder(msg, extra))
    conn = open_conn(ws)
    got_a, got_b = [], []
    try:
        sub_a = conn.subscribe({"type": "subscribe_events"}, got_a.append)
        sub_b = conn.subscribe({"type": "subscribe_events"}, got_b.append)
        assert sub_a != sub_b

        # Der Lesethread arbeitet in Reihenfolge, das Ergebnis von emit kommt
        # erst nach den Ereignissen. Damit ist klar, dass alle verarbeitet sind.
        conn.call({"type": "emit", "target": sub_a, "event": {"n": 1}})
        conn.call({"type": "emit", "target": sub_b, "event": {"n": 2}})

        assert got_a == [{"n": 1}]
        assert got_b == [{"n": 2}]
    finally:
        conn.close()


def test_closed_connection_wakes_pending_call():
    ws = FakeWS(responder=auth_responder)
    conn = open_conn(ws)
    # Die Gegenstelle antwortet nie, dann bricht die Leitung ab.
    threading.Timer(0.05, ws.fail, [websocket.WebSocketConnectionClosedException("gone")]).start()
    try:
        with pytest.raises(HAClosed):
            conn.call({"type": "get_states"}, timeout=5.0)
        assert conn.closed
        assert conn.wait_closed(1.0) is True
    finally:
        conn.close()


def test_keepalive_pings_and_sets_read_timeout():
    ws = FakeWS(responder=auth_responder)
    conn = open_conn(ws, ping_interval=0.01, read_timeout=7.0)
    try:
        deadline = time.monotonic() + 1.0
        while ws.pings == 0 and time.monotonic() < deadline:
            time.sleep(0.01)
        assert ws.pings > 0
        assert 7.0 in ws.timeouts
    finally:
        conn.close()


def test_unsubscribe_sends_unsubscribe_events():
    def extra(msg):
        if msg["type"] in ("subscribe_events", "unsubscribe_events"):
            return [result(msg["id"])]
        return []

    ws = FakeWS(responder=lambda msg: auth_responder(msg, extra))
    conn = open_conn(ws)
    try:
        sub = conn.subscribe({"type": "subscribe_events"}, lambda event: None)
        conn.unsubscribe(sub)
        assert ws.sent[-1] == {"type": "unsubscribe_events", "subscription": sub, "id": ws.sent[-1]["id"]}
    finally:
        conn.close()
