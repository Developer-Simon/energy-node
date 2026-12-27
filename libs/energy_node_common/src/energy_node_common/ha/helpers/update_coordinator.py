from __future__ import annotations

import asyncio
import logging
from datetime import timedelta
from typing import Any, Awaitable, Callable, Generic, TypeVar

from ..exceptions import ConfigEntryAuthFailed, ConfigEntryError, ConfigEntryNotReady
from .entity import Entity

T = TypeVar("T")


class UpdateFailed(Exception):
    def __init__(self, *args, translation_domain=None, translation_key=None,
                 translation_placeholders=None, retry_after=None):
        super().__init__(*args or (translation_key or "",))


class DataUpdateCoordinator(Generic[T]):
    """Polls ``_async_update_data`` on an asyncio timer and notifies entities."""

    def __init__(self, hass, logger: logging.Logger, *, config_entry=None,
                 name: str, update_interval: timedelta | None = None,
                 update_method: Callable[[], Awaitable[T]] | None = None,
                 always_update: bool = True, **_: Any) -> None:
        self.hass = hass
        self.logger = logger
        self.config_entry = config_entry
        self.name = name
        self.update_interval = update_interval
        self.update_method = update_method
        self.data: T = None  # type: ignore[assignment]
        self.last_update_success = True
        self.last_exception: Exception | None = None
        self._listeners: list[Callable[[], None]] = []
        self._task: asyncio.Task | None = None
        policy = getattr(hass, "polling", None)
        if policy is not None:
            policy.seen(self)

    def _poll_seconds(self) -> float | None:
        """Seconds between two polls, None when the coordinator has no timer.

        The policy of config.json wins over ``update_interval``, which only
        decides whether the coordinator polls at all.
        """
        if self.update_interval is None:
            return None
        policy = getattr(self.hass, "polling", None)
        seconds = policy.seconds_for(self) if policy is not None else None
        return self.update_interval.total_seconds() if seconds is None else seconds

    async def _async_update_data(self) -> T:
        if self.update_method is None:
            raise NotImplementedError("Update method not implemented")
        return await self.update_method()

    async def _async_setup(self) -> None:
        pass

    def async_add_listener(self, update_callback, context=None) -> Callable[[], None]:
        self._listeners.append(update_callback)

        def _unsubscribe() -> None:
            if update_callback in self._listeners:
                self._listeners.remove(update_callback)

        return _unsubscribe

    def async_update_listeners(self) -> None:
        for listener in list(self._listeners):
            try:
                listener()
            except Exception:
                self.logger.exception("Error in %s listener", self.name)

    async def async_refresh(self) -> None:
        try:
            self.data = await self._async_update_data()
            if not self.last_update_success:
                self.logger.info("Fetching %s data recovered", self.name)
            self.last_update_success = True
            self.last_exception = None
        except (ConfigEntryError, ConfigEntryAuthFailed):
            raise
        except Exception as err:  # noqa: BLE001 - mirrors HA: any failure marks unavailable
            if self.last_update_success:
                self.logger.error("Error fetching %s data: %s", self.name, err)
            self.last_update_success = False
            self.last_exception = err
        self.async_update_listeners()

    async def async_request_refresh(self) -> None:
        await self.async_refresh()

    async def async_config_entry_first_refresh(self) -> None:
        await self._async_setup()
        await self.async_refresh()
        if not self.last_update_success:
            raise ConfigEntryNotReady(str(self.last_exception)) from self.last_exception
        self._start_timer()

    def _start_timer(self) -> None:
        if self._poll_seconds() is None or self._task is not None:
            return

        async def _loop() -> None:
            while True:
                await asyncio.sleep(self._poll_seconds())
                try:
                    await self.async_refresh()
                except (ConfigEntryError, ConfigEntryAuthFailed) as err:
                    self.logger.error("Error fetching %s data: %s", self.name, err)
                    self.last_update_success = False
                    self.last_exception = err
                    self.async_update_listeners()

        self._task = self.hass.async_create_task(_loop())

    def async_set_updated_data(self, data: T) -> None:
        self.data = data
        self.last_update_success = True
        self.async_update_listeners()

    async def async_shutdown(self) -> None:
        if self._task is not None:
            self._task.cancel()
            self._task = None


class CoordinatorEntity(Entity, Generic[T]):
    def __init__(self, coordinator, context: Any = None) -> None:
        self.coordinator = coordinator
        self.coordinator_context = context

    @property
    def available(self) -> bool:
        return self.coordinator.last_update_success

    async def async_added_to_hass(self) -> None:
        await super().async_added_to_hass()
        self.coordinator.async_add_listener(self._handle_coordinator_update)

    def _handle_coordinator_update(self) -> None:
        self.async_write_ha_state()

    async def async_update(self) -> None:
        await self.coordinator.async_request_refresh()
