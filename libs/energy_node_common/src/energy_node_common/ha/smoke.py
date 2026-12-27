"""Smoke test for an installed port: static import check, then a live run.

Run as ``python3 -m energy_node_common.ha.smoke <domain>``.
Exit codes: 0 ok, 1 port error, 3 network error only.
"""

from __future__ import annotations

import argparse
import asyncio
import importlib
import importlib.resources
import json
import platform
import pkgutil
import socket
import sys
from pathlib import Path

import aiohttp
from energy_node_common.ha import surface
from energy_node_common.ha.exceptions import ConfigEntryNotReady
from energy_node_common.ha.polling import build_policy
from energy_node_common.ha.helpers.update_coordinator import UpdateFailed
from energy_node_common.ha.report import issue_url
from energy_node_common.ha.runtime import run_integration

EXIT_OK = 0
EXIT_PORT_ERROR = 1
EXIT_NETWORK = 3

NETWORK_ERRORS = (aiohttp.ClientConnectionError, TimeoutError, socket.gaierror, ConnectionError)


def _is_network(item: BaseException) -> bool:
    """DNS, connection, timeout and HTTP 5xx and 429 count as network. Other HTTP 4xx and other OSErrors do not."""
    if isinstance(item, aiohttp.ClientResponseError):
        return item.status >= 500 or item.status == 429
    return isinstance(item, NETWORK_ERRORS)
NOT_READY_ERRORS = (ConfigEntryNotReady, UpdateFailed)


class RecordingClient:
    """Stands in for the MQTT client and records what the port publishes."""

    def __init__(self) -> None:
        self.published: list[tuple[str, object]] = []
        self.state_topics: set[str] = set()
        self.state_published = False

    def publish(self, topic, payload=None, qos=0, retain=False, **_):
        self.published.append((topic, payload))
        if isinstance(payload, str) and topic.endswith("/config"):
            try:
                config = json.loads(payload)
            except ValueError:
                config = None
            if isinstance(config, dict) and "state_topic" in config:
                self.state_topics.add(config["state_topic"])
        if topic in self.state_topics:
            self.state_published = True

    def will_set(self, topic, payload=None, qos=0, retain=False, **_):
        pass

    def loop_start(self) -> None:
        pass

    def loop_stop(self) -> None:
        pass


def _static_check(package: str) -> str | None:
    """Import every module of the package. Returns an error message or None."""
    current = package
    try:
        root = importlib.import_module(package)
        pending = [(package, root.__path__)]
        while pending:
            name, path = pending.pop()
            for info in pkgutil.iter_modules(path):
                current = f"{name}.{info.name}"
                module = importlib.import_module(current)
                if info.ispkg:
                    pending.append((current, module.__path__))
    except Exception as exc:  # any import-time failure is a port error
        return f"{current}: {type(exc).__name__}: {exc}"
    return None


def _chain(exc: BaseException) -> list[BaseException]:
    seen: set[int] = set()
    found: list[BaseException] = []
    stack: list[BaseException | None] = [exc]
    while stack:
        item = stack.pop()
        if item is None or id(item) in seen:
            continue
        seen.add(id(item))
        found.append(item)
        stack.extend([item.__cause__, item.__context__])
    return found


def _classify(exc: BaseException) -> int:
    chain = _chain(exc)
    if not any(_is_network(item) for item in chain):
        return EXIT_PORT_ERROR
    if _is_network(exc):
        return EXIT_NETWORK
    if any(isinstance(item, NOT_READY_ERRORS) for item in chain):
        return EXIT_NETWORK
    return EXIT_PORT_ERROR


def _report(exc: BaseException, code: int) -> str:
    if code == EXIT_NETWORK:
        network = next(item for item in _chain(exc) if _is_network(item))
        text = f"network error: {network}"
    else:
        text = f"error: {type(exc).__name__}: {exc}"
    print(text, file=sys.stderr)
    return text


def _first_record(path: str) -> dict:
    """First device record of a devices file, as the runner reads it (array or {"devices": [...]})."""
    document = json.loads(Path(path).read_text(encoding="utf-8"))
    devices = document.get("devices", []) if isinstance(document, dict) else document
    if not isinstance(devices, list) or not devices:
        raise ValueError("no devices configured")
    if not isinstance(devices[0], dict) or "id" not in devices[0]:
        raise ValueError("first device has no 'id'")
    return devices[0]


def _finish(code: int, package: str, args: argparse.Namespace, message: str) -> int:
    """On a port error with --ha-version, print the issue link for the failure."""
    if code == EXIT_PORT_ERROR and args.ha_version:
        hacs = {}
        if args.hacs_repo:
            # Same title and label as the ports builder uses for HACS.
            hacs = {
                "title": f"HACS: {args.hacs_repo} ({args.domain}) fails on layer "
                         f"for HA {args.ha_version}",
                "label": "hacs",
            }
        url = issue_url(
            args.domain, args.ha_version, platform.python_version(),
            surface.missing_names(package), message, **hacs,
        )
        print(f"issue: {url}", file=sys.stderr)
    return code


def _manifest_policy(path: str | None):
    """Polling policy from the port manifest, None when unreadable or invalid."""
    if not path:
        return None
    try:
        data = json.loads(Path(path).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    return build_policy(data, None, None) if isinstance(data, dict) else None


async def _live(package: str, domain: str, record: dict, timeout: float,
                polling=None) -> tuple[int, str]:
    client = RecordingClient()
    ready = asyncio.Event()
    task = asyncio.create_task(
        run_integration(
            package, domain, record, client,
            base_topic=f"smoke/{domain}", ready=ready, polling=polling,
        )
    )
    loop = asyncio.get_running_loop()
    deadline = loop.time() + timeout
    try:
        while True:
            if task.done():
                exc = task.exception() if not task.cancelled() else None
                if exc is None:
                    text = "error: integration stopped without an error"
                    print(text, file=sys.stderr)
                    return EXIT_PORT_ERROR, text
                code = _classify(exc)
                return code, _report(exc, code)
            if ready.is_set() and client.state_published:
                print(f"ok: {len(client.published)} messages published")
                for target in (polling.missed() if polling is not None else []):
                    print(f"polling missed: {target}", file=sys.stderr)
                return EXIT_OK, ""
            if loop.time() >= deadline:
                text = f"error: timed out after {timeout}s waiting for a state topic"
                print(text, file=sys.stderr)
                return EXIT_PORT_ERROR, text
            await asyncio.sleep(0.05)
    finally:
        if not task.done():
            task.cancel()
        await asyncio.gather(task, return_exceptions=True)


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="python3 -m energy_node_common.ha.smoke")
    parser.add_argument("domain")
    parser.add_argument("--static-only", action="store_true")
    parser.add_argument("--timeout", type=float, default=60.0)
    parser.add_argument("--devices", metavar="FILE",
                        help="use the first record of this devices file instead of smoke_record")
    parser.add_argument("--package", help="port package (default energy_node_ha_<domain>)")
    parser.add_argument("--ha-version", default="",
                        help="HA version for the issue link printed on exit 1")
    parser.add_argument("--hacs-repo", default="", metavar="OWNER/NAME",
                        help="the port is a HACS integration, label the issue link so")
    parser.add_argument("--manifest", metavar="FILE",
                        help="port manifest with the polling block; reports targets the port does not use")
    args = parser.parse_args(argv)

    package = args.package or f"energy_node_ha_{args.domain}"
    error = _static_check(package)
    if error is not None:
        text = f"error: {error}"
        print(text, file=sys.stderr)
        return _finish(EXIT_PORT_ERROR, package, args, text)
    if args.static_only:
        print("ok: static import check passed")
        return EXIT_OK

    if args.devices:
        try:
            record = _first_record(args.devices)
        except (OSError, ValueError) as exc:
            text = f"error: cannot read devices from {args.devices}: {exc}"
            print(text, file=sys.stderr)
            return _finish(EXIT_PORT_ERROR, package, args, text)
    else:
        try:
            port = json.loads(
                importlib.resources.files(package).joinpath("port.json").read_text(encoding="utf-8")
            )
            record = port["smoke_record"]
        except (OSError, ValueError, KeyError) as exc:
            text = f"error: cannot read smoke_record from port.json: {exc}"
            print(text, file=sys.stderr)
            return _finish(EXIT_PORT_ERROR, package, args, text)
    polling = _manifest_policy(args.manifest)
    code, message = asyncio.run(_live(package, args.domain, record, args.timeout, polling))
    return _finish(code, package, args, message)


if __name__ == "__main__":
    sys.exit(main())
