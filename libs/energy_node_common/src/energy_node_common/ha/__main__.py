"""Runs one ported HA integration as an energy-node service.

Usage: ``python3 -m energy_node_common.ha <domain> [--config PATH] [--language de]``

The devices file ``<devices_dir>/ha_<domain>_devices.json`` holds a top-level
array with one record per device. Each record becomes one config entry of the
integration. The older ``{"devices": [...]}`` object is still read until no
node writes it any more. Follows the Home Assistant API surface.
"""

from __future__ import annotations

import argparse
import asyncio
import importlib.util
import json
import logging
import signal
import sys
import time
from dataclasses import replace
from pathlib import Path
from typing import Sequence

from .. import appconfig
from .. import mqtt as common_mqtt
from ..mqtt import publish_json, publish_online_status
from ..settings import SlaveStatus, settings_status_topic
from .polling import build_policy, load_manifest
from .runtime import run_integration

log = logging.getLogger("energy_node_common.ha")

# How often a runner without any device rereads the devices file.
IDLE_RECHECK_S = 30.0

# How often a running runner renews last_update on settings/status. The
# dashboard counts a service as running while that stamp is at most two minutes old.
HEARTBEAT_S = 30.0


def parse_args(argv: Sequence[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(prog="energy_node_common.ha",
                                     description="Run one ported HA integration.")
    parser.add_argument("domain", help="integration domain, e.g. nordpool")
    parser.add_argument("--config", default=appconfig.DEFAULT_CONFIG_PATH,
                        help="path to config.json")
    parser.add_argument("--language", default="de", help="translation language")
    parser.add_argument("--devices", default=None, metavar="FILE",
                        help="devices file, overrides the one from the config")
    parser.add_argument("--mqtt-password-file", default=None, metavar="FILE",
                        help="MQTT password file, overrides mqtt.password_file")
    return parser.parse_args(argv)


def package_for(domain: str) -> str:
    return f"energy_node_ha_{domain}"


def service_name(domain: str) -> str:
    return f"ha_{domain}"


def _load_devices(path: Path) -> list:
    """Return the device records; raise ValueError naming the problem.

    The file is a top-level array. The legacy format ``{"devices": [...]}`` is
    removed once no node has it any more.
    """
    if not path.exists():
        return []
    try:
        document = json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        raise ValueError(f"kein gueltiges JSON ({exc})") from exc
    if isinstance(document, dict):
        devices = document.get("devices", [])
        if not isinstance(devices, list):
            raise ValueError("'devices' ist keine Liste")
    elif isinstance(document, list):
        devices = document
    else:
        raise ValueError("erwartet eine Liste von Geräten (oder das Altformat mit 'devices')")
    for index, rec in enumerate(devices):
        if not isinstance(rec, dict) or "id" not in rec:
            raise ValueError(f"Gerät {index} ohne 'id'")
    return devices


async def _wait_for_devices(path: Path, stop: asyncio.Event) -> list:
    """Reread the devices file until it has a record. Empty list once stopped.

    A file that cannot be read right now (half written, wrong content) does not
    end the wait, the next save corrects it.
    """
    problem = None
    while not stop.is_set():
        try:
            await asyncio.wait_for(stop.wait(), IDLE_RECHECK_S)
            break
        except TimeoutError:
            pass
        try:
            devices = _load_devices(path)
        except (OSError, ValueError) as exc:
            if str(exc) != problem:
                problem = str(exc)
                log.warning("%s: %s", path, problem)
            continue
        if devices:
            return devices
    return []


async def _heartbeat(client, service: str, ready: Sequence[asyncio.Event]) -> None:
    """Publish settings/status once every record is set up, then keep it fresh.

    Nothing is published before that, so a restart loop does not look like a
    running service.
    """
    for event in ready:
        await event.wait()
    while True:
        status = SlaveStatus(last_update=int(time.time()))
        publish_json(client, settings_status_topic(service), status.to_dict())
        await asyncio.sleep(HEARTBEAT_S)


async def run(args: argparse.Namespace, client_factory=common_mqtt.build_client) -> int:
    try:
        config = appconfig.load(args.config)
        mqtt = config.mqtt
        if args.mqtt_password_file is not None:
            mqtt = replace(mqtt, password_file=args.mqtt_password_file)
        password = mqtt.password()
    except appconfig.ConfigError as exc:
        print(str(exc), file=sys.stderr)
        return 2

    logging.basicConfig(level=config.log_level,
                        format="%(asctime)s %(name)s %(levelname)s %(message)s")

    service = service_name(args.domain)
    devices_path = (Path(args.devices) if args.devices is not None
                    else config.devices_config(service))
    try:
        devices = _load_devices(devices_path)
    except ValueError as exc:
        print(f"{devices_path}: {exc}", file=sys.stderr)
        return 2
    # --devices is a systemd credential (HACS ports), a copy made at start. It
    # never changes, so only the restart by systemd can pick up a new device.
    if not devices and args.devices is not None:
        print(f"{devices_path}: keine Geräte konfiguriert", file=sys.stderr)
        return 2
    if importlib.util.find_spec(package_for(args.domain)) is None:
        print(f"Port {args.domain} ist nicht installiert "
              f"(Paket {package_for(args.domain)} fehlt)", file=sys.stderr)
        return 2
    service_config = config.services.get(service)
    polling = build_policy(
        load_manifest(args.config, service),
        service_config.poll_interval_s if service_config else None,
        service_config.diagnostic_poll_multiplier if service_config else None)

    outstation = f"outstation/{service}"
    client = client_factory(
        client_id=f"{service}-bridge",
        host=config.mqtt.host,
        port=config.mqtt.port,
        user=config.mqtt.username,
        password=password,
        will_topic=f"{outstation}/status/online",
        will_payload="0",
    )
    client.loop_start()
    publish_online_status(client, outstation, True, reason="connected")

    loop = asyncio.get_running_loop()
    stop = asyncio.Event()
    signals = (signal.SIGTERM, signal.SIGINT)
    for sig in signals:
        loop.add_signal_handler(sig, stop.set)

    tasks: list[asyncio.Task] = []
    exit_code = 0
    heartbeat: asyncio.Task | None = None
    try:
        if not devices:
            log.info("%s: no device in %s yet, waiting", service, devices_path)
            heartbeat = asyncio.ensure_future(_heartbeat(client, service, []))
            devices = await _wait_for_devices(devices_path, stop)
            heartbeat.cancel()
        ready = [asyncio.Event() for _ in devices]
        for rec, event in zip(devices, ready):
            tasks.append(asyncio.ensure_future(run_integration(
                package_for(args.domain), args.domain, rec, client,
                base_topic=f"{service}/{rec['id']}", language=args.language,
                ready=event, polling=polling)))
        if devices:
            heartbeat = asyncio.ensure_future(_heartbeat(client, service, ready))
        stop_wait = asyncio.ensure_future(stop.wait())
        await asyncio.wait([stop_wait, *tasks], return_when=asyncio.FIRST_COMPLETED)
        stop_wait.cancel()

        failed = [t for t in tasks if t.done() and not t.cancelled() and t.exception()]
        if failed:
            exc = failed[0].exception()
            reason = str(exc) or type(exc).__name__
            log.error("%s setup failed: %s", service, reason)
            publish_online_status(client, outstation, False, reason=reason)
            exit_code = 1
        else:
            log.info("%s stopping", service)
            publish_online_status(client, outstation, False, reason="shutdown")
    finally:
        for sig in signals:
            loop.remove_signal_handler(sig)
        running = tasks + ([heartbeat] if heartbeat is not None else [])
        for task in running:
            task.cancel()
        await asyncio.gather(*running, return_exceptions=True)
        client.loop_stop()
    return exit_code


def main(argv: Sequence[str] | None = None) -> int:
    return asyncio.run(run(parse_args(argv)))


if __name__ == "__main__":
    sys.exit(main())
