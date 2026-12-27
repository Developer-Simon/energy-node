from __future__ import annotations

import asyncio
import functools
from dataclasses import dataclass, field
from typing import Any, Callable


def callback(func):
    return func


CALLBACK_TYPE = Callable[[], None]


@dataclass
class Event:
    event_type: str
    data: dict[str, Any] = field(default_factory=dict)


class EventBus:
    """Local event bus. Nothing in energy-node fires HA core events, so listeners
    only run when a port fires its own events."""

    def __init__(self) -> None:
        self._listeners: dict[str, list[tuple[Callable, Callable | None]]] = {}

    def async_listen(self, event_type: str, listener: Callable, event_filter: Callable | None = None) -> CALLBACK_TYPE:
        item = (listener, event_filter)
        self._listeners.setdefault(event_type, []).append(item)

        def _remove() -> None:
            listeners = self._listeners.get(event_type, [])
            if item in listeners:
                listeners.remove(item)

        return _remove

    def async_fire(self, event_type: str, event_data: dict[str, Any] | None = None) -> None:
        event = Event(event_type, dict(event_data or {}))
        for listener, event_filter in list(self._listeners.get(event_type, [])):
            if event_filter is None or event_filter(event.data):
                listener(event)


@dataclass
class Config:
    latitude: float = 0.0
    longitude: float = 0.0
    time_zone: str = "UTC"
    language: str = "en"


@dataclass
class HomeAssistant:
    """Tiny stand-in for ``hass``: loop, data, config, config_entries."""

    loop: asyncio.AbstractEventLoop
    config: Config = field(default_factory=Config)
    data: dict[str, Any] = field(default_factory=dict)
    config_entries: Any = None  # set by runtime.ConfigEntries
    bus: EventBus = field(default_factory=EventBus)
    # PollingPolicy of the port (ha/polling.py) or None for the code rates.
    polling: Any = None

    async def async_add_executor_job(self, target: Callable, *args):
        return await self.loop.run_in_executor(None, functools.partial(target, *args))

    def async_create_task(self, coro, name=None, eager_start=True):
        return self.loop.create_task(coro, name=name)

    async_create_background_task = async_create_task
