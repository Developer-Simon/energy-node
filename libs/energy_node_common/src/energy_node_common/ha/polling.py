"""Polling rates of Home Assistant ports, read from the port manifest.

The manifest lives at ``<config-dir>/manifests/<service>.json`` and holds a
``polling`` block with an ``interval`` part (normal rate) and an optional
``diagnostic`` part (rate = interval * factor).

Targets:
- ``coordinator:*`` and ``coordinator:<Class>`` set the rate of coordinators
- ``options:<key>:<s|min|h>`` and ``data:<key>:<s|min|h>`` write the rate into
  a device record, converted to the given unit
"""

from __future__ import annotations

import json
import logging
import os
from dataclasses import dataclass, field
from typing import Any

_LOG = logging.getLogger(__name__)

_UNITS = {"s": 1, "min": 60, "h": 3600}
_SECTIONS = ("options", "data")


def _parse_target(target: Any) -> tuple[str, ...] | None:
    """Return the parsed target or None if the spelling is not allowed."""
    if not isinstance(target, str):
        return None
    parts = target.split(":")
    if len(parts) == 2 and parts[0] == "coordinator":
        if parts[1] == "*" or parts[1].isidentifier():
            return ("coordinator", parts[1])
        return None
    if len(parts) == 3 and parts[0] in _SECTIONS and parts[1] and parts[2] in _UNITS:
        return (parts[0], parts[1], parts[2])
    return None


def _number(value: Any) -> bool:
    return isinstance(value, (int, float)) and not isinstance(value, bool) and value > 0


def _whole(value: float) -> float | int:
    return int(value) if float(value).is_integer() else value


@dataclass
class PollingPolicy:
    interval_s: float
    diagnostic_s: float | None
    # Ordered (target, kind) pairs; kind is "interval" or "diagnostic".
    _coordinator_targets: list[tuple[str, str]] = field(default_factory=list)
    # (section, key, unit, kind) entries for device records.
    _key_targets: list[tuple[str, str, str, str]] = field(default_factory=list)
    _seen: set[str] = field(default_factory=set)

    def _kind_for(self, name: str) -> str | None:
        # Exact names beat wildcards, interval beats diagnostic.
        for target in (f"coordinator:{name}", "coordinator:*"):
            for kind in ("interval", "diagnostic"):
                if (target, kind) in self._coordinator_targets:
                    return kind
        return None

    def _seconds(self, kind: str) -> float | None:
        return self.diagnostic_s if kind == "diagnostic" else self.interval_s

    def seconds_for(self, coordinator) -> float | None:
        kind = self._kind_for(type(coordinator).__name__)
        return None if kind is None else self._seconds(kind)

    def is_diagnostic(self, coordinator) -> bool:
        return self._kind_for(type(coordinator).__name__) == "diagnostic"

    def apply_to_record(self, record: dict) -> dict:
        out = dict(record)
        copied: set[str] = set()
        for section, key, unit, kind in self._key_targets:
            if section not in copied:
                out[section] = dict(record.get(section) or {})
                copied.add(section)
            out[section][key] = _whole(self._seconds(kind) / _UNITS[unit])
        return out

    def seen(self, coordinator) -> None:
        self._seen.add(type(coordinator).__name__)

    def missed(self) -> list[str]:
        result = []
        for target, _ in self._coordinator_targets:
            name = target.split(":", 1)[1]
            if name == "*":
                hit = bool(self._seen)
            else:
                hit = name in self._seen
            if not hit and target not in result:
                result.append(target)
        return result


def build_policy(manifest: dict, poll_interval_s: float | None, multiplier: float | None) -> PollingPolicy | None:
    if not isinstance(manifest, dict) or "polling" not in manifest:
        return None
    try:
        return _build(manifest, poll_interval_s, multiplier)
    except _Invalid as exc:
        _LOG.warning("Polling block of the manifest is invalid (%s), using the code rates", exc)
        return None


class _Invalid(Exception):
    pass


def _build(manifest: dict, poll_interval_s: float | None, multiplier: float | None) -> PollingPolicy:
    polling = manifest["polling"]
    if not isinstance(polling, dict):
        raise _Invalid("polling is not an object")
    floor = manifest.get("poll_floor_s")
    if not _number(floor):
        raise _Invalid("poll_floor_s missing")

    interval = polling.get("interval")
    if not isinstance(interval, dict):
        raise _Invalid("interval missing")
    default_s = interval.get("default_s")
    if not _number(default_s):
        raise _Invalid("interval.default_s missing")
    interval_targets = interval.get("targets")
    if not isinstance(interval_targets, list):
        raise _Invalid("interval.targets missing")

    diagnostic = polling.get("diagnostic")
    diagnostic_targets: list = []
    factor = multiplier
    if diagnostic is not None:
        if not isinstance(diagnostic, dict):
            raise _Invalid("diagnostic is not an object")
        diagnostic_targets = diagnostic.get("targets")
        if not isinstance(diagnostic_targets, list):
            raise _Invalid("diagnostic.targets missing")
        if factor is None:
            factor = diagnostic.get("default_multiplier")
        if not _number(factor):
            raise _Invalid("diagnostic multiplier missing")

    if poll_interval_s is not None and not _number(poll_interval_s):
        raise _Invalid("poll_interval_s is not a positive number")

    raw = poll_interval_s if poll_interval_s is not None else default_s
    interval_s = float(raw)
    if interval_s < floor:
        _LOG.warning("Polling interval %ss is below the floor of %ss, raised to %ss",
                     _whole(interval_s), _whole(floor), _whole(floor))
        interval_s = float(floor)
    interval_s = _whole(interval_s)

    diagnostic_s = None
    if diagnostic is not None:
        diagnostic_s = _whole(interval_s * factor)

    coordinator_targets: list[tuple[str, str]] = []
    key_targets: list[tuple[str, str, str, str]] = []
    for kind, targets in (("interval", interval_targets), ("diagnostic", diagnostic_targets)):
        for target in targets:
            parsed = _parse_target(target)
            if parsed is None:
                raise _Invalid(f"unknown target {target!r}")
            if parsed[0] == "coordinator":
                coordinator_targets.append((target, kind))
            else:
                section, key, unit = parsed
                key_targets.append((section, key, unit, kind))

    return PollingPolicy(
        interval_s=interval_s,
        diagnostic_s=diagnostic_s,
        _coordinator_targets=coordinator_targets,
        _key_targets=key_targets,
    )


def load_manifest(config_path: str, service: str) -> dict:
    path = os.path.join(os.path.dirname(os.path.abspath(config_path)), "manifests", f"{service}.json")
    try:
        with open(path, encoding="utf-8") as handle:
            data = json.load(handle)
    except (OSError, ValueError):
        return {}
    return data if isinstance(data, dict) else {}
