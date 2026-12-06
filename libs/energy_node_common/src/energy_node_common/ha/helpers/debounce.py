"""Debouncer: run a function at most once per cooldown."""

from __future__ import annotations

import asyncio
import inspect
import logging
from typing import Any, Callable


class Debouncer:
    def __init__(self, hass, logger: logging.Logger, *, cooldown: float, immediate: bool,
                 function: Callable[[], Any] | None = None, background: bool = False) -> None:
        self.hass = hass
        self.logger = logger
        self.cooldown = cooldown
        self.immediate = immediate
        self.function = function
        self._timer: asyncio.TimerHandle | None = None
        self._execute_at_end = False
        self._shutdown = False

    async def async_call(self) -> None:
        if self._shutdown:
            return
        if self._timer is not None or not self.immediate:
            self._execute_at_end = True
            if self._timer is None:
                self._schedule_timer()
            return
        await self._run()
        self._schedule_timer()

    def async_schedule_call(self) -> None:
        if not self._shutdown:
            self.hass.loop.create_task(self.async_call())

    def async_cancel(self) -> None:
        if self._timer is not None:
            self._timer.cancel()
            self._timer = None
        self._execute_at_end = False

    def async_shutdown(self) -> None:
        self._shutdown = True
        self.async_cancel()

    async def _run(self) -> None:
        if self.function is None:
            return
        try:
            result = self.function()
            if inspect.isawaitable(result):
                await result
        except Exception:  # noqa: BLE001 - a failing call must not kill the timer
            self.logger.exception("Error in debounced function")

    def _schedule_timer(self) -> None:
        self._timer = self.hass.loop.call_later(self.cooldown, self._on_timer)

    def _on_timer(self) -> None:
        self._timer = None
        if self._execute_at_end and not self._shutdown:
            self._execute_at_end = False
            self.hass.loop.create_task(self._run_and_reschedule())

    async def _run_and_reschedule(self) -> None:
        await self._run()
        self._schedule_timer()
