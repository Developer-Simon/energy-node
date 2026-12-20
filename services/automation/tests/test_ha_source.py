"""Tests fuer die Geraeteschicht Home Assistant (ha_source).

Die Verbindung ist eine nachgebaute HAConnection, die ueber connect= hereingereicht
wird. Ereignisse werden von Hand eingespeist. Wartezeiten sind klein, globale
Zeitfunktionen werden nicht ersetzt.
"""

import logging
import sys
import threading
import time
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from ha_conn import HAAuthError, HAClosed, HARestarting  # noqa: E402
from ha_source import (  # noqa: E402
    REASON_NOT_CONNECTED,
    REASON_NOT_TAKEN,
    HAPublishError,
    HASource,
)


class FakeConn:
    """Nachgebaute HAConnection. Zeichnet Abos, Abbestellungen und Aufrufe auf."""

    def __init__(self):
        self._lock = threading.Lock()
        self.closed = False
        self.subs: dict[int, tuple[dict, object]] = {}
        self.subscribed: list[dict] = []
        self.unsubscribed: list[int] = []
        self.calls: list[dict] = []
        self.subscribe_errors: list[Exception] = []
        self._next_id = 0

    def subscribe(self, msg, handler, timeout=30.0):
        with self._lock:
            if self.subscribe_errors:
                raise self.subscribe_errors.pop(0)
            self._next_id += 1
            sub_id = self._next_id
            self.subs[sub_id] = (msg, handler)
            self.subscribed.append(msg)
            return sub_id

    def unsubscribe(self, sub_id, timeout=10.0):
        with self._lock:
            self.subs.pop(sub_id, None)
            self.unsubscribed.append(sub_id)

    def call(self, msg, timeout=10.0):
        with self._lock:
            self.calls.append(msg)
        return None

    def close(self):
        self.closed = True

    def drop(self):
        """Simuliert eine Trennung durch Home Assistant."""
        self.closed = True

    def emit(self, sub_id, event):
        _, handler = self.subs[sub_id]
        handler(event)


class FakeConnector:
    """Ersatz fuer ha_conn.connect. errors werden der Reihe nach geworfen, danach gelingt jeder Aufruf."""

    def __init__(self):
        self.errors: list[Exception] = []
        self.conns: list[FakeConn] = []
        self.times: list[float] = []

    def __call__(self, url, token):
        self.times.append(time.monotonic())
        if self.errors:
            raise self.errors.pop(0)
        conn = FakeConn()
        self.conns.append(conn)
        return conn


def wait_for(predicate, timeout=3.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return True
        time.sleep(0.01)
    return predicate()


@pytest.fixture
def harness():
    values: list[tuple[str, object]] = []
    connections: list[bool] = []
    connector = FakeConnector()
    sources: list[HASource] = []

    def make(**kwargs):
        opts = dict(
            on_value=lambda addr, value: values.append((addr, value)),
            on_connection=connections.append,
            connect=connector,
            retry_delay=0.01,
            auth_retry_delay=30.0,
            call_timeout=1.0,
        )
        opts.update(kwargs)
        src = HASource("ws://ha.invalid/api/websocket", "token", **opts)
        sources.append(src)
        return src

    yield make, values, connections, connector
    for src in sources:
        src.stop()


def sub_entities(conn):
    return [m["entity_ids"] for m in conn.subscribed if m.get("type") == "subscribe_entities"]


def test_no_subscription_without_selection(harness):
    make, _, _, connector = harness
    src = make()
    src.set_wanted(["ha/sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns)
    time.sleep(0.1)
    assert sub_entities(connector.conns[0]) == []


def test_no_subscription_for_empty_intersection(harness):
    make, _, _, connector = harness
    src = make()
    src.set_selection(["sensor.x"])
    src.set_wanted(["ha/sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns)
    time.sleep(0.1)
    assert sub_entities(connector.conns[0]) == []


def test_subscribes_wanted_and_taken_only(harness):
    make, _, _, connector = harness
    src = make()
    src.set_wanted(["ha/sensor.a", "ha/switch.b/set", "ha/sensor.c"])
    src.set_selection(["sensor.a", "switch.b", "sensor.x"])
    src.start()
    assert wait_for(lambda: connector.conns and sub_entities(connector.conns[0]))
    assert sub_entities(connector.conns[0]) == [["sensor.a", "switch.b"]]


def test_values_follow_payload_rules(harness):
    make, values, _, connector = harness
    src = make()
    src.set_wanted(["ha/sensor.a", "ha/sensor.a/availability"])
    src.set_selection(["sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns and sub_entities(connector.conns[0]))
    conn = connector.conns[0]
    sub_id = next(iter(conn.subs))

    conn.emit(sub_id, {"a": {"sensor.a": {"s": "12.5"}}})
    conn.emit(sub_id, {"c": {"sensor.a": {"+": {"s": "unavailable"}}}})
    conn.emit(sub_id, {"c": {"sensor.a": {"+": {"s": "unknown"}}}})

    expected = [
        ("ha/sensor.a", "12.5"),
        ("ha/sensor.a/availability", "online"),
        ("ha/sensor.a", None),
        ("ha/sensor.a/availability", "offline"),
        ("ha/sensor.a", None),
        ("ha/sensor.a/availability", "online"),
    ]
    assert wait_for(lambda: len(values) >= len(expected))
    assert values[: len(expected)] == expected


def test_resubscribes_when_selection_changes(harness):
    make, values, _, connector = harness
    src = make()
    src.set_wanted(["ha/sensor.a", "ha/sensor.a/availability", "ha/switch.b"])
    src.set_selection(["sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns and sub_entities(connector.conns[0]))
    conn = connector.conns[0]
    old_id = next(iter(conn.subs))
    conn.emit(old_id, {"a": {"sensor.a": {"s": "5"}}})
    assert wait_for(lambda: ("ha/sensor.a", "5") in values)

    src.set_selection(["switch.b"])
    assert wait_for(lambda: sub_entities(conn) == [["sensor.a"], ["switch.b"]])
    assert conn.unsubscribed == [old_id]
    assert ("ha/sensor.a", None) in values
    assert ("ha/sensor.a/availability", None) in values


def test_disconnect_reports_and_resubscribes(harness):
    make, values, connections, connector = harness
    src = make()
    src.set_wanted(["ha/sensor.a"])
    src.set_selection(["sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns and sub_entities(connector.conns[0]))
    first = connector.conns[0]
    first.emit(next(iter(first.subs)), {"a": {"sensor.a": {"s": "7"}}})
    assert wait_for(lambda: ("ha/sensor.a", "7") in values)

    first.drop()
    assert wait_for(lambda: len(connector.conns) == 2 and sub_entities(connector.conns[1]))
    second = connector.conns[1]
    assert sub_entities(second) == [["sensor.a"]]
    assert ("ha/sensor.a", None) in values
    assert wait_for(lambda: connections == [True, False, True])


def test_subscribe_timeout_closes_connection_and_retries(harness):
    make, _, connections, connector = harness
    src = make()
    src.set_selection(["sensor.a"])
    src.start()
    assert wait_for(lambda: connector.conns)
    # The first subscribe times out, so the connection must be closed and
    # the next attempt must open a fresh one that subscribes.
    first = connector.conns[0]
    first.subscribe_errors.append(TimeoutError("no answer"))
    src.set_wanted(["ha/sensor.a"])
    assert wait_for(lambda: first.closed)
    assert wait_for(lambda: len(connector.conns) == 2 and sub_entities(connector.conns[1]))
    assert sub_entities(connector.conns[1]) == [["sensor.a"]]
    assert wait_for(lambda: connections == [True, False, True])


def test_publish_not_taken(harness, caplog):
    make, _, _, connector = harness
    src = make()
    src.set_selection(["sensor.a"])
    src.set_wanted(["ha/switch.b/set"])
    src.start()
    assert wait_for(lambda: src.connected)
    with caplog.at_level(logging.WARNING):
        with pytest.raises(HAPublishError) as info:
            src.publish("ha/switch.b/set", "on")
    assert info.value.reason == REASON_NOT_TAKEN
    assert any(r.levelno == logging.WARNING for r in caplog.records)
    assert connector.conns[0].calls == []
    assert src.block_reason("ha/switch.b/set") == REASON_NOT_TAKEN


def test_publish_without_selection(harness):
    make, _, _, _ = harness
    src = make()
    src.set_wanted(["ha/switch.b/set"])
    src.start()
    assert wait_for(lambda: src.connected)
    with pytest.raises(HAPublishError) as info:
        src.publish("ha/switch.b/set", "on")
    assert info.value.reason == REASON_NOT_TAKEN


def test_publish_not_connected(harness):
    make, _, _, _ = harness
    src = make()
    src.set_selection(["switch.b"])
    with pytest.raises(HAPublishError) as info:
        src.publish("ha/switch.b/set", "on")
    assert info.value.reason == REASON_NOT_CONNECTED
    assert src.block_reason("ha/switch.b/set") == REASON_NOT_CONNECTED


def test_publish_rejects_non_command_address(harness):
    make, _, _, _ = harness
    src = make()
    with pytest.raises(ValueError):
        src.publish("ha/switch.b", "on")
    assert src.block_reason("ha/switch.b") is None


def test_publish_calls_service(harness):
    make, _, _, connector = harness
    src = make()
    src.set_selection(["switch.b"])
    src.set_wanted(["ha/switch.b/set"])
    src.start()
    assert wait_for(lambda: connector.conns and src.connected)
    assert src.block_reason("ha/switch.b/set") is None
    src.publish("ha/switch.b/set", "on")
    assert connector.conns[0].calls == [
        {
            "type": "call_service",
            "domain": "switch",
            "service": "turn_on",
            "target": {"entity_id": "switch.b"},
            "service_data": {},
        }
    ]


def test_publish_connection_lost_during_call(harness):
    make, _, _, connector = harness

    class LostConn(FakeConn):
        def call(self, msg, timeout=10.0):
            raise HAClosed("gone")

    src = make()
    src.set_selection(["switch.b"])
    src.set_wanted(["ha/switch.b/set"])
    src.start()
    assert wait_for(lambda: connector.conns and src.connected)
    connector.conns[0].__class__ = LostConn
    with pytest.raises(HAPublishError) as info:
        src.publish("ha/switch.b/set", "on")
    assert info.value.reason == REASON_NOT_CONNECTED


def test_auth_error_waits_auth_retry_delay(harness):
    make, _, _, connector = harness
    src = make(auth_retry_delay=5.0)
    connector.errors.append(HAAuthError("rejected"))
    src.start()
    assert wait_for(lambda: len(connector.times) >= 1)
    time.sleep(0.3)
    assert len(connector.times) == 1


def test_restart_error_retries_after_retry_delay(harness):
    make, _, _, connector = harness
    src = make()
    connector.errors.append(HARestarting(503))
    src.start()
    assert wait_for(lambda: len(connector.times) >= 2)
