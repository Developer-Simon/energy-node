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


class FakeHA:
    """Zeichnet die Publishes der Geraeteschicht auf."""

    def __init__(self):
        self.calls = []

    def publish(self, address, payload):
        self.calls.append((address, payload))


def test_ha_addresses_are_never_subscribed_on_an_mqtt_client():
    exchange = FakeClient()
    source = FakeClient()
    ha = FakeHA()
    router = TopicRouter(exchange, source=source, ha=ha)
    router.subscribe("ha/sensor.a")
    router.unsubscribe("ha/sensor.a")
    assert exchange.calls == []
    assert source.calls == []
    assert ha.calls == []


def test_ha_publish_goes_to_ha_source():
    exchange = FakeClient()
    ha = FakeHA()
    router = TopicRouter(exchange, ha=ha)
    router.publish("ha/switch.b/set", "toggle")
    assert ha.calls == [("ha/switch.b/set", "toggle")]
    assert exchange.calls == []


def test_ha_routing_leaves_mqtt_addresses_alone():
    exchange = FakeClient()
    source = FakeClient()
    ha = FakeHA()
    router = TopicRouter(exchange, source=source, ha=ha)
    router.subscribe("mqtt/a/b")
    router.publish("outstation/x/state", "on")
    assert source.calls == [("subscribe", "a/b")]
    assert exchange.calls == [("publish", "outstation/x/state", "on", 0, False)]
    assert ha.calls == []


def test_without_ha_ha_addresses_go_to_exchange_verbatim():
    exchange = FakeClient()
    router = TopicRouter(exchange)
    router.subscribe("ha/sensor.a")
    assert exchange.calls == [("subscribe", "ha/sensor.a")]
