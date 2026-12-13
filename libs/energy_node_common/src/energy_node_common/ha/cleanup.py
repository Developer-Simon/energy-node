"""Deletes the retained MQTT topics of a port that is removed from the node.

Without this the broker keeps the discovery topics, and the entities stay
behind as ghosts. Run it after the service of the port is stopped:

    python3 -m energy_node_common.ha.cleanup <domain> --config <config.json>
"""

from __future__ import annotations

import argparse
import json
import sys
import threading
import time
from typing import Sequence

from .. import appconfig
from .. import mqtt as common_mqtt
from .__main__ import service_name

DISCOVERY = "homeassistant/+/+/+/config"

CONNECT_TIMEOUT_S = 10.0
# The broker replays retained messages right after the subscription. After this
# long without any message the replay is over.
QUIET_S = 2.0
COLLECT_TIMEOUT_S = 30.0


def is_port_topic(service: str, topic: str, payload: bytes) -> bool:
    """True for a topic that the port of ``service`` published."""
    states = f"{service}/"
    if topic.startswith((states, f"outstation/{service}/")):
        return True
    if not (topic.startswith("homeassistant/") and topic.endswith("/config")):
        return False
    try:
        config = json.loads(payload)
    except ValueError:
        return False
    return isinstance(config, dict) and str(config.get("state_topic", "")).startswith(states)


def clear_retained(client, service: str) -> int | None:
    """Publishes an empty retained payload on every retained topic of the port.
    Returns the number of topics, or None without a broker connection."""
    found: set[str] = set()
    connected = threading.Event()
    last = [time.monotonic()]

    def on_connect(client, _userdata, _flags, reason_code, _properties):
        if reason_code.is_failure:
            return
        for topic in (DISCOVERY, f"{service}/#", f"outstation/{service}/#"):
            client.subscribe(topic, qos=1)
        connected.set()

    def on_message(_client, _userdata, message):
        last[0] = time.monotonic()
        if message.payload and is_port_topic(service, message.topic, message.payload):
            found.add(message.topic)

    client.on_connect = on_connect
    client.on_message = on_message
    client.loop_start()
    try:
        if not connected.wait(CONNECT_TIMEOUT_S):
            return None
        start = last[0] = time.monotonic()
        while (now := time.monotonic()) - last[0] < QUIET_S and now - start < COLLECT_TIMEOUT_S:
            time.sleep(QUIET_S / 10)
        sent = [client.publish(topic, payload=None, qos=1, retain=True) for topic in sorted(found)]
        for info in sent:
            info.wait_for_publish(timeout=CONNECT_TIMEOUT_S)
        if not all(info.is_published() for info in sent):
            return None
        return len(sent)
    finally:
        client.disconnect()
        client.loop_stop()


def main(argv: Sequence[str] | None = None, client_factory=common_mqtt.build_client) -> int:
    parser = argparse.ArgumentParser(prog="python3 -m energy_node_common.ha.cleanup",
                                     description="Delete the retained topics of a removed port.")
    parser.add_argument("domain")
    parser.add_argument("--config", default=None, help="path to config.json")
    args = parser.parse_args(argv)

    service = service_name(args.domain)
    try:
        config = appconfig.load(args.config)
        password = config.mqtt.password()
        client = client_factory(client_id=f"{service}-cleanup", host=config.mqtt.host,
                                port=config.mqtt.port, user=config.mqtt.username,
                                password=password)
        count = clear_retained(client, service)
    except (appconfig.ConfigError, OSError, RuntimeError, ValueError) as exc:
        print(f"cleanup of {service} failed: {exc}", file=sys.stderr)
        return 1
    if count is None:
        print(f"cleanup of {service} failed: no MQTT connection to "
              f"{config.mqtt.host}:{config.mqtt.port}", file=sys.stderr)
        return 1
    print(f"{count} retained topics of {service} deleted")
    return 0


if __name__ == "__main__":
    sys.exit(main())
