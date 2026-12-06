from __future__ import annotations

from datetime import UTC, datetime, tzinfo
from zoneinfo import ZoneInfo

DEFAULT_TIME_ZONE: tzinfo = UTC


def utcnow() -> datetime:
    return datetime.now(UTC)


def now(time_zone: tzinfo | None = None) -> datetime:
    return datetime.now(time_zone or DEFAULT_TIME_ZONE)


def get_time_zone(name: str) -> tzinfo | None:
    try:
        return ZoneInfo(name)
    except Exception:  # noqa: BLE001
        return None


def as_utc(value: datetime) -> datetime:
    return value.astimezone(UTC)


def as_local(value: datetime) -> datetime:
    return value.astimezone(DEFAULT_TIME_ZONE)


def parse_datetime(value: str) -> datetime | None:
    try:
        return datetime.fromisoformat(value)
    except ValueError:
        return None
