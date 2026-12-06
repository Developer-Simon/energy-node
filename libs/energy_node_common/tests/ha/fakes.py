"""Test doubles for the HA compat layer runtime."""

from __future__ import annotations


class FakeClient:
    """Records MQTT publishes as (topic, payload, retain) and ignores the rest."""

    def __init__(self) -> None:
        self.published: list[tuple[str, str, bool]] = []

    def publish(self, topic, payload=None, qos=0, retain=False, properties=None):
        self.published.append((topic, payload, retain))

    def loop_start(self) -> None:
        pass

    def loop_stop(self) -> None:
        pass

    def will_set(self, *args, **kwargs) -> None:
        pass

    def username_pw_set(self, *args, **kwargs) -> None:
        pass

    def connect(self, *args, **kwargs) -> None:
        pass
