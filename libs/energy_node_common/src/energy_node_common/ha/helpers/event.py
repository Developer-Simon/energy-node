from __future__ import annotations

import inspect
from datetime import datetime
from typing import Callable

from ..util import dt as dt_util


def async_track_point_in_utc_time(hass, action: Callable, point_in_time: datetime) -> Callable[[], None]:
    """Run ``action(now)`` once at ``point_in_time``; returns a cancel callback."""
    delay = max(0.0, (point_in_time - dt_util.utcnow()).total_seconds())

    def _fire() -> None:
        result = action(dt_util.utcnow())
        if inspect.isawaitable(result):
            hass.loop.create_task(result)

    handle = hass.loop.call_later(delay, _fire)
    return handle.cancel


async_track_point_in_time = async_track_point_in_utc_time
