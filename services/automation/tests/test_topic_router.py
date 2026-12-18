"""Tests fuer den Topic-Router: Verteilung von Adressen auf zwei Verbindungen."""

from topic_router import TopicRouter


class FakeClient:
    """Zeichnet die Aufrufe auf, ohne echte MQTT-Verbindung."""

    def __init__(self):
        self.calls = []

    def subscribe(self, topic):
        self.calls.append(("subscribe", topic))

    def unsubscribe(self, topic):
        self.calls.append(("unsubscribe", topic))

    def publish(self, topic, payload, qos=0, retain=False):
        self.calls.append(("publish", topic, payload, qos, retain))


def test_without_source_everything_goes_to_exchange_verbatim():
    exchange = FakeClient()
    router = TopicRouter(exchange)
    router.subscribe("mqtt/a/b")
    assert exchange.calls == [("subscribe", "mqtt/a/b")]


def test_prefixed_addresses_go_to_source_without_prefix():
    exchange = FakeClient()
    source = FakeClient()
    router = TopicRouter(exchange, source=source)
    router.subscribe("mqtt/a/b")
    router.publish("mqtt/a/set", "1")
    assert source.calls == [
        ("subscribe", "a/b"),
        ("publish", "a/set", "1", 0, False),
    ]
    assert exchange.calls == []


def test_unprefixed_addresses_never_reach_source():
    exchange = FakeClient()
    source = FakeClient()
    router = TopicRouter(exchange, source=source)
    router.publish("outstation/x/state", "on")
    assert exchange.calls == [("publish", "outstation/x/state", "on", 0, False)]
    assert source.calls == []
