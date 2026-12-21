"""Tests fuer die Geraeteschicht Home Assistant im Automations-Dienst.

Der HASource ist ein Stub, der set_wanted, set_selection und publish aufzeichnet.
Die Fake-Clients kommen aus test_two_connections.py.
"""

import logging
import os
import sys
import time
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import automation_mqtt as automation  # noqa: E402
from test_two_connections import FakeClient, FakeSlave, _message, _service  # noqa: E402


class StubHA:
    """Zeichnet die Aufrufe der Geraeteschicht auf. block_reason ist steuerbar."""

    def __init__(self):
        self.wanted = None
        self.selections = []
        self.published = []
        self.block = None
        self.started = False
        self.stopped = False

    def set_wanted(self, addresses):
        self.wanted = set(addresses)

    def set_selection(self, entity_ids):
        self.selections.append(list(entity_ids))

    def publish(self, address, payload):
        self.published.append((address, payload))

    def block_reason(self, address):
        return self.block

    def start(self):
        self.started = True

    def stop(self):
        self.stopped = True


def _toggle_rule(condition_topic, target, source):
    return {"id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 30,
            "conditions": [{"type": "topic_value", "topic": condition_topic, "json_key": "", "comparison": "equals",
                            "text": "x", "hold_seconds": 0}],
            "actions": [{"type": "publish", "topic": target, "retain": False, "payload_source": "toggle",
                         "source_topic": source}]}


def _constant(topic):
    return {"type": "publish", "topic": topic, "retain": False, "payload_source": "constant", "payload": "1"}


def _ha_service(**kwargs):
    service = _service(**kwargs)
    service.ha_source = StubHA()
    return service


def test_ha_addresses_go_to_ha_source_not_mqtt():
    service = _ha_service()
    client = FakeClient()
    service.client = client
    service.doc = automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[_toggle_rule("ha/sensor.a", "ha/switch.b/set", "ha/switch.b")])

    service.apply_subscriptions(service.doc)

    assert service.ha_source.wanted == {"ha/sensor.a", "ha/switch.b"}
    assert not any(topic.startswith("ha/") for topic in client.subscribed)
    assert automation.HA_SELECTION_TOPIC in client.subscribed
    assert service.source_client is None


def test_selection_message_reaches_ha_source():
    service = _ha_service()
    service.client = FakeClient()

    service._process_message(service.client, automation.HA_SELECTION_TOPIC,
                             '{"entity_ids": ["switch.b", "sensor.a"]}')

    assert service.ha_source.selections == [["switch.b", "sensor.a"]]
    assert "outstation/energy_node/ha/selection" not in service.topic_values


@pytest.mark.parametrize("payload", [
    "kein json",
    '["switch.b", "sensor.a"]',
    '{"entities": ["switch.b"]}',
    '{"entity_ids": "switch.b"}',
    '{"entity_ids": ["switch.b", 3]}',
    '{"entity_ids": [1, 2]}',
])
def test_bad_selection_message_is_ignored(payload, caplog):
    service = _ha_service()
    service.client = FakeClient()

    with caplog.at_level(logging.WARNING):
        service._process_message(service.client, automation.HA_SELECTION_TOPIC, payload)

    assert service.ha_source.selections == []
    assert any(r.levelno == logging.WARNING for r in caplog.records)


def test_publish_goes_to_ha_source():
    service = _ha_service(prefixes=["ha/"])
    exchange = FakeClient()
    service.client = exchange

    outcome = service.executor.execute(_constant("ha/switch.b/set"), balance=None,
                                       topic_values={}, event_sink=lambda message: None)

    assert outcome["blocked"] is False
    assert service.ha_source.published == [("ha/switch.b/set", "1")]
    assert exchange.published == []


def test_blocked_preview_carries_ha_reason():
    service = _ha_service(prefixes=["ha/"])
    exchange = FakeClient()
    service.client = exchange
    service.ha_source.block = "ha_not_connected"

    outcome = service.executor.preview(_constant("ha/switch.b/set"), balance=None, topic_values={})
    executed = service.executor.execute(_constant("ha/switch.b/set"), balance=None,
                                        topic_values={}, event_sink=lambda message: None)

    assert outcome["blocked"] is True
    assert outcome["reason"] == "ha_not_connected"
    assert executed["blocked"] is True
    assert executed["reason"] == "ha_not_connected"
    assert service.ha_source.published == []
    assert exchange.published == []


def test_disconnect_clears_ha_values():
    service = _ha_service()
    service.client = FakeClient()
    service.topic_values = {"ha/sensor.a": "1", "mqtt/x/y": "2", "outstation/z": "3"}
    service.topic_seen_at = {"ha/sensor.a": 1.0, "mqtt/x/y": 1.0, "outstation/z": 1.0}
    service._on_ha_value("ha/sensor.b", "4")

    service._on_ha_connection(False)

    assert "ha/sensor.a" not in service.topic_values
    assert "ha/sensor.b" not in service.topic_values
    assert "ha/sensor.a" not in service.topic_seen_at
    assert service.topic_values == {"mqtt/x/y": "2", "outstation/z": "3"}
    assert service.topic_seen_at == {"mqtt/x/y": 1.0, "outstation/z": 1.0}
    assert service.events.as_list()[0]["message"] == "Home Assistant getrennt"


def test_connect_writes_event_and_on_value_sets_and_removes():
    service = _ha_service()
    service._on_ha_connection(True)
    assert service.events.as_list()[0]["message"] == "Home Assistant verbunden"

    service._on_ha_value("ha/sensor.a", "21")
    assert service.topic_values["ha/sensor.a"] == "21"
    assert "ha/sensor.a" in service.topic_seen_at

    service._on_ha_value("ha/sensor.a", None)
    assert "ha/sensor.a" not in service.topic_values
    assert "ha/sensor.a" not in service.topic_seen_at


def test_mqtt_source_unchanged_without_ha_source():
    service = _service()
    client = FakeClient()
    service.client = client
    service.doc = automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[_toggle_rule("mqtt/a/b", "outstation/x/set", "mqtt/a/c")])

    service.apply_subscriptions(service.doc)

    assert automation.HA_SELECTION_TOPIC not in service.required_topics(service.doc)
    assert automation.HA_SELECTION_TOPIC not in client.subscribed
    assert service.ha_source is None


def test_reload_config_warns_on_device_source_change(monkeypatch, caplog):
    service = _service()
    service.client = FakeClient()
    old_app = Mock()
    old_app.source.return_value = "mqtt"
    old_app.path = "/tmp/config.json"
    service.app_config = old_app
    service.slave = None
    new_app = Mock()
    new_app.source.return_value = "ha"
    new_app.log_level = "INFO"
    new_app.mqtt = Mock()
    service.config_store.load_candidate.return_value = service.doc
    monkeypatch.setattr(automation.appconfig, "load", lambda path: new_app)

    with caplog.at_level(logging.WARNING):
        service.reload_config()

    assert any(r.levelno == logging.WARNING and "Neustart nötig" in r.getMessage() for r in caplog.records)
    assert service.ha_source is None


class _RunClient:
    def __init__(self):
        self.started = False

    def enable_logger(self, logger):
        pass

    def loop_start(self):
        self.started = True

    def loop_stop(self):
        pass

    def disconnect(self):
        pass

    def publish(self, *args, **kwargs):
        pass


def test_run_in_ha_mode_uses_one_client_and_a_lazy_ha_source(monkeypatch):
    built = []
    events = []

    def fake_build_client(**kwargs):
        built.append(kwargs)
        return _RunClient()

    class FakeHASource:
        def __init__(self, url, token, *, on_value, on_connection):
            events.append(("init", url, token))
            self.on_value = on_value
            self.on_connection = on_connection

        def start(self):
            events.append("start")

        def stop(self):
            events.append("stop")

    def stop_loop(seconds):
        raise KeyboardInterrupt

    fake_module = SimpleNamespace(HASource=FakeHASource)
    monkeypatch.setitem(sys.modules, "ha_source", fake_module)
    monkeypatch.setattr(automation, "build_client", fake_build_client)
    monkeypatch.setattr(automation, "time", SimpleNamespace(time=time.time, sleep=stop_loop))
    monkeypatch.setenv("ENERGY_NODE_HA_URL", "ws://ha.test/websocket")
    monkeypatch.setenv("SUPERVISOR_TOKEN", "token-x")

    service = _service()
    service.app_config = Mock()
    service.app_config.source.return_value = "ha"
    service.app_config.exchange = Mock(host="exchange", port=1883, username="u")
    service.app_config.exchange.password.return_value = "p"
    service.mqtt_config = Mock(host="mqtt", port=1883, username="m")
    service.mqtt_config.password.return_value = "q"
    service.service_config.service_id = "automation"
    service.slave = None
    class RunSlave(FakeSlave):
        def stop(self):
            pass

    service._make_slave = lambda: RunSlave()

    service.run()

    assert len(built) == 1
    assert built[0]["host"] == "exchange"
    assert service.source_client is None
    assert events == [("init", "ws://ha.test/websocket", "token-x"), "start", "stop"]
    assert isinstance(service.ha_source, FakeHASource)
    assert service.ha_source.on_value == service._on_ha_value
    assert service.ha_source.on_connection == service._on_ha_connection
