"""Minimal polling integration used to exercise the runtime."""

from __future__ import annotations

import logging
from datetime import timedelta

from energy_node_common.ha.helpers.update_coordinator import DataUpdateCoordinator, UpdateFailed

log = logging.getLogger(__name__)

# Last coordinator created by async_setup_entry, for tests that drive updates.
LAST_COORDINATOR: DataUpdateCoordinator | None = None


async def async_setup_entry(hass, entry) -> bool:
    global LAST_COORDINATOR

    async def _update():
        if entry.data.get("fail"):
            raise UpdateFailed("down")
        return dict(entry.data["values"])

    coordinator = DataUpdateCoordinator(
        hass, log, config_entry=entry, name="fake",
        update_interval=timedelta(hours=1), update_method=_update)
    await coordinator.async_config_entry_first_refresh()
    entry.runtime_data = coordinator
    LAST_COORDINATOR = coordinator
    await hass.config_entries.async_forward_entry_setups(
        entry, entry.data.get("platforms", ["sensor", "binary_sensor"]))
    return True
