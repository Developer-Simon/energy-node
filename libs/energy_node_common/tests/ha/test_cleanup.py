"""Tests for energy_node_common.ha.cleanup (retained topics of a removed port)."""

from __future__ import annotations

import json
import sys
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).parent))

from test_runner import write_config  # noqa: E402

from energy_node_common.ha import cleanup  # noqa: E402


def _config(state_topic):
    return json.dumps({"state_topic": state_topic})


RETAINED = {
    "homeassistant/sensor/nina_a/x/config": _config("ha_nina/berlin/x"),
    "homeassistant/binary_sensor/nina_a/online/config": _config("ha_nina/berlin/status/online"),
    "homeassistant/sensor/other/y/config": _config("ha_nina_two/berlin/y"),
    "homeassistant/sensor/broken/z/config": "not json",
    "ha_nina/berlin/x": "1",
    "ha_nina/berlin/x/availability": "1",
    "ha_nina_two/berlin/y": "1",
    "outstation/ha_nina/status/online": "0",
    "outstation/ha_nina/settings/status": "{}",
    "outstation/ha_nina_two/status/online": "1",
}

OWN = {
    "homeassistant/sensor/nina_a/x/config",
    "homeassistant/binary_sensor/nina_a/online/config",
    "ha_nina/berlin/x",
    "ha_nina/berlin/x/availability",
    "outstation/ha_nina/status/online",
    "outstation/ha_nina/settings/status",
}


class Broker:
    """A client that replays the retained messages matching each subscription."""

    def __init__(self, accept=True):
        self.accept = accept
        self.cleared: list[tuple[str, object, bool]] = []
        self.on_connect = self.on_message = None

    def subscribe(self, topic, qos=0):
        prefix = topic.removesuffix("#").split("+")[0]
        for name, payload in RETAINED.items():
            if name.startswith(prefix):
                self.on_message(self, None, SimpleNamespace(topic=name, payload=payload.encode()))

    def publish(self, topic, payload=None, qos=0, retain=False):
        self.cleared.append((topic, payload, retain))
        return SimpleNamespace(wait_for_publish=lambda timeout=None: None,
                               is_published=lambda: True)

    def loop_start(self):
        if self.accept:
            self.on_connect(self, None, {}, SimpleNamespace(is_failure=False), None)

    def loop_stop(self):
        pass

    def disconnect(self):
        pass


def _run(tmp_path, monkeypatch, broker):
    monkeypatch.setattr(cleanup, "QUIET_S", 0.05)
    monkeypatch.setattr(cleanup, "CONNECT_TIMEOUT_S", 0.2)
    config = write_config(tmp_path)
    return cleanup.main(["nina", "--config", str(config)], client_factory=lambda **_: broker)


def test_clears_only_the_retained_topics_of_the_port(tmp_path, monkeypatch, capsys):
    broker = Broker()
    assert _run(tmp_path, monkeypatch, broker) == 0
    assert {topic for topic, _, _ in broker.cleared} == OWN
    assert all(payload is None and retain for _, payload, retain in broker.cleared)
    assert "6" in capsys.readouterr().out


def test_no_connection_is_an_error(tmp_path, monkeypatch, capsys):
    broker = Broker(accept=False)
    assert _run(tmp_path, monkeypatch, broker) == 1
    assert broker.cleared == []
    assert "MQTT" in capsys.readouterr().err
