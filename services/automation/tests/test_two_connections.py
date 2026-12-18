"""Tests fuer den Automations-Dienst mit zwei Verbindungen (Austausch und Quelle).

Fake-Clients zeichnen die Aufrufe auf, es gibt keine echte MQTT-Verbindung.
"""

import sys
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import automation_mqtt as automation  # noqa: E402


class FakeClient:
    def __init__(self):
        self.published = []
        self.subscribed = []
        self.unsubscribed = []

    def publish(self, topic, payload=None, qos=0, retain=False):
        self.published.append((topic, payload, retain))

    def subscribe(self, topic, qos=0):
        self.subscribed.append(topic)

    def unsubscribe(self, topic):
        self.unsubscribed.append(topic)


class FakeSlave:
    def handle_message(self, client, topic, payload):
        return False


def _message(topic, payload):
    return SimpleNamespace(topic=topic, payload=payload.encode())


def _service(*, prefixes=None, rules=None):
    doc = automation.RulesDocument(
        version=1,
        settings=automation.Settings(settling_seconds=0, balance_max_age_s=30,
                                      publish_allowed_prefixes=prefixes or []),
        rules=rules or [])
    service_config = Mock()
    service_config.service_id = "automation"
    config_store = Mock()
    config_store.load_or.return_value = (doc, None)
    service = automation.AutomationService(service_config, Mock(), config_store, history_path=None, started_at=0.0)
    service.slave = FakeSlave()
    return service


def _constant_publish(topic):
    return {"type": "publish", "topic": topic, "retain": False, "payload_source": "constant", "payload": "1"}


def _topic_rule(topic):
    return automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[{"id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 30,
                "conditions": [{"type": "topic_value", "topic": topic, "json_key": "", "comparison": "equals",
                                "text": "x", "hold_seconds": 0}],
                "actions": [_constant_publish("outstation/x/set")]}])


def test_source_message_is_seen_under_its_address():
    service = _service()
    exchange, source = FakeClient(), FakeClient()
    service.client, service.source_client = exchange, source
    service.on_source_message(source, None, _message("a/b", "42"))
    assert service.topic_values["mqtt/a/b"] == "42"
    assert "a/b" not in service.topic_values


def test_blocked_prefix_check_uses_the_full_address():
    service = _service(prefixes=["mqtt/shellies/"])
    exchange, source = FakeClient(), FakeClient()
    service.client, service.source_client = exchange, source

    outcome = service.executor.execute(_constant_publish("mqtt/other/set"), balance=None,
                                       topic_values={}, event_sink=lambda message: None)

    assert outcome["blocked"] is True
    assert source.published == []
    assert exchange.published == []


def test_allowed_prefix_is_routed_to_the_source_without_prefix():
    service = _service(prefixes=["mqtt/shellies/", "outstation/"])
    exchange, source = FakeClient(), FakeClient()
    service.client, service.source_client = exchange, source

    service.executor.execute(_constant_publish("mqtt/shellies/x/set"), balance=None,
                             topic_values={}, event_sink=lambda message: None)
    service.executor.execute(_constant_publish("outstation/x/set"), balance=None,
                             topic_values={}, event_sink=lambda message: None)

    assert source.published == [("shellies/x/set", "1", False)]
    assert exchange.published == [("outstation/x/set", "1", False)]


def test_without_exchange_mqtt_topic_is_subscribed_literally_on_the_single_client():
    service = _service()
    client = FakeClient()
    service.client = client
    service.source_client = None
    service.apply_subscriptions(_topic_rule("mqtt/a/b"))
    assert "mqtt/a/b" in client.subscribed
    assert client.unsubscribed == []


def test_source_reconnect_resets_only_the_source_part_of_the_cache():
    service = _service()
    exchange, source = FakeClient(), FakeClient()
    service.client, service.source_client = exchange, source
    doc = _topic_rule("mqtt/a/b")
    service.doc = doc
    service.apply_subscriptions(doc)
    assert source.subscribed == ["a/b"]
    assert automation.BALANCE_TOPIC in exchange.subscribed

    source.subscribed.clear()
    exchange.subscribed.clear()
    service.on_source_connect(source, None, {}, 0)

    # Nur der Quell-Teil des Caches wird verworfen: die Adresse kommt neu auf
    # den Quell-Client, der Austausch-Client bekommt nichts Neues.
    assert source.subscribed == ["a/b"]
    assert exchange.subscribed == []
