"""Verteilt Adressen auf den Austausch- und den Quell-Client.

Mit einem Quell-Client gehen Adressen mit SOURCE_PREFIX ohne Vorsatz an den
Quell-Client, alle anderen an den Austausch-Client. Ohne Quell-Client geht
alles unveraendert an den Austausch-Client.
"""

SOURCE_PREFIX = "mqtt/"


class TopicRouter:
    """Routes subscribe, unsubscribe and publish by address. With source None
    everything goes to exchange unchanged (one connection, no prefix)."""

    def __init__(self, exchange, source=None):
        self._exchange = exchange
        self._source = source

    def _target(self, address):
        """Gibt (Client, Wire-Adresse) fuer eine Adresse zurueck."""
        if self._source is not None and address.startswith(SOURCE_PREFIX):
            return self._source, address[len(SOURCE_PREFIX):]
        return self._exchange, address

    def subscribe(self, address):
        client, wire = self._target(address)
        client.subscribe(wire)

    def unsubscribe(self, address):
        client, wire = self._target(address)
        client.unsubscribe(wire)

    def publish(self, address, payload, qos=0, retain=False):
        client, wire = self._target(address)
        client.publish(wire, payload, qos=qos, retain=retain)

    def source_address(self, wire_topic):
        return SOURCE_PREFIX + wire_topic
