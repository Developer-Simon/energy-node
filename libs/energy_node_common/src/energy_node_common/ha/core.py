from __future__ import annotations

import asyncio
import functools
from dataclasses import dataclass, field
from typing import Any, Callable


def callback(func):
    return func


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

    async def async_add_executor_job(self, target: Callable, *args):
        return await self.loop.run_in_executor(None, functools.partial(target, *args))

    def async_create_task(self, coro, name=None, eager_start=True):
        return self.loop.create_task(coro, name=name)

    async_create_background_task = async_create_task
