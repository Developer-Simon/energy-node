"""Verteilt Adressen auf den Austausch- und den Quell-Client.

Mit einem Quell-Client gehen Adressen mit SOURCE_PREFIX ohne Vorsatz an den
Quell-Client, alle anderen an den Austausch-Client. Ohne Quell-Client geht
alles unveraendert an den Austausch-Client.

Mit einer Home-Assistant-Geraeteschicht (ha) gehen Adressen mit HA_PREFIX
nicht an einen MQTT-Client. Abonnements und Abmeldungen dafuer macht die
Geraeteschicht selbst, Publish geht an ha.publish(address, payload).
"""

SOURCE_PREFIX = "mqtt/"
HA_PREFIX = "ha/"


class TopicRouter:
    """Routes subscribe, unsubscribe and publish by address. With source and ha
    None everything goes to exchange unchanged (one connection, no prefix)."""

    def __init__(self, exchange, source=None, ha=None):
        self._exchange = exchange
        self._source = source
        self._ha = ha

    def _is_ha(self, address):
        return self._ha is not None and address.startswith(HA_PREFIX)

    def _target(self, address):
        """Gibt (Client, Wire-Adresse) fuer eine Adresse zurueck."""
        if self._source is not None and address.startswith(SOURCE_PREFIX):
            return self._source, address[len(SOURCE_PREFIX):]
        return self._exchange, address

    def subscribe(self, address):
        if self._is_ha(address):
            return
        client, wire = self._target(address)
        client.subscribe(wire)

    def unsubscribe(self, address):
        if self._is_ha(address):
            return
        client, wire = self._target(address)
        client.unsubscribe(wire)

    def publish(self, address, payload, qos=0, retain=False):
        if self._is_ha(address):
            self._ha.publish(address, payload)
            return
        client, wire = self._target(address)
        client.publish(wire, payload, qos=qos, retain=retain)

    def source_address(self, wire_topic):
        return SOURCE_PREFIX + wire_topic
