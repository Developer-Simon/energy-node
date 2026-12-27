from __future__ import annotations

import asyncio
import logging
from datetime import timedelta

from energy_node_common.ha.core import HomeAssistant
from energy_node_common.ha.exceptions import ConfigEntryError, ConfigEntryNotReady
from energy_node_common.ha.helpers.event import async_track_point_in_utc_time
from energy_node_common.ha.helpers.update_coordinator import (
    CoordinatorEntity,
    DataUpdateCoordinator,
    UpdateFailed,
)
from energy_node_common.ha.util import dt as dt_util

LOGGER = logging.getLogger("test_coordinator")


class FakeWriter:
    def __init__(self):
        self.writes = 0

    def write_state(self, entity):
        self.writes += 1


def _hass():
    return HomeAssistant(asyncio.get_running_loop())


def test_first_refresh_success_notifies_listeners():
    async def scenario():
        calls = {"n": 0}

        async def update():
            return 1

        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_method=update)
        listener_calls = []
        coordinator.async_add_listener(lambda: listener_calls.append(1))
        await coordinator.async_config_entry_first_refresh()
        await coordinator.async_shutdown()
        return coordinator.data, len(listener_calls)

    data, listener_count = asyncio.run(scenario())
    assert data == 1
    assert listener_count == 1


def test_first_refresh_failure_raises_not_ready():
    async def scenario():
        async def update():
            raise UpdateFailed("down")

        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_method=update)
        try:
            await coordinator.async_config_entry_first_refresh()
        except ConfigEntryNotReady:
            raised = True
        else:
            raised = False
        return raised, coordinator.last_update_success

    raised, success = asyncio.run(scenario())
    assert raised is True
    assert success is False


def test_config_entry_error_propagates():
    async def scenario():
        async def update():
            raise ConfigEntryError(translation_domain="x", translation_key="bad")

        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_method=update)
        try:
            await coordinator.async_refresh()
        except ConfigEntryError:
            return True
        return False

    assert asyncio.run(scenario()) is True


def test_timer_refreshes():
    async def scenario():
        calls = {"n": 0}

        async def update():
            calls["n"] += 1
            return calls["n"]

        coordinator = DataUpdateCoordinator(
            _hass(), LOGGER, name="t",
            update_interval=timedelta(seconds=0.01), update_method=update,
        )
        await coordinator.async_config_entry_first_refresh()
        await asyncio.sleep(0.1)
        running_count = calls["n"]
        await coordinator.async_shutdown()
        stopped_at = calls["n"]
        await asyncio.sleep(0.03)
        return running_count, stopped_at, calls["n"]

    running_count, stopped_at, after_wait = asyncio.run(scenario())
    assert running_count >= 3
    assert after_wait == stopped_at


def test_listener_error_keeps_timer_running():
    async def scenario():
        async def update():
            return 1

        coordinator = DataUpdateCoordinator(
            _hass(), LOGGER, name="t",
            update_interval=timedelta(seconds=0.01), update_method=update,
        )

        def broken():
            raise KeyError("missing")

        counts = {"n": 0}

        def healthy():
            counts["n"] += 1

        coordinator.async_add_listener(broken)
        coordinator.async_add_listener(healthy)
        await coordinator.async_config_entry_first_refresh()
        await asyncio.sleep(0.1)
        await coordinator.async_shutdown()
        return counts["n"]

    assert asyncio.run(scenario()) >= 3


def test_setup_hook_runs_once():
    async def scenario():
        calls = {"n": 0}

        class Coordinator(DataUpdateCoordinator):
            async def _async_setup(self):
                calls["n"] += 1

        async def update():
            return 1

        coordinator = Coordinator(_hass(), LOGGER, name="t", update_method=update)
        await coordinator.async_config_entry_first_refresh()
        await coordinator.async_shutdown()
        return calls["n"]

    assert asyncio.run(scenario()) == 1


def test_track_point_runs_coroutine():
    async def scenario():
        ran = []
        never = []

        async def action(now):
            ran.append(now)

        async def other(now):
            never.append(now)

        hass = _hass()
        async_track_point_in_utc_time(hass, action, dt_util.utcnow() + timedelta(milliseconds=10))
        cancel = async_track_point_in_utc_time(hass, other, dt_util.utcnow() + timedelta(milliseconds=10))
        cancel()
        await asyncio.sleep(0.05)
        return len(ran), len(never)

    ran, never = asyncio.run(scenario())
    assert ran == 1
    assert never == 0


def test_coordinator_entity_writes_on_update():
    async def scenario():
        async def update():
            return 0

        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_method=update)
        entity = CoordinatorEntity(coordinator)
        writer = FakeWriter()
        entity._writer = writer
        await entity.async_added_to_hass()
        coordinator.async_set_updated_data(5)
        return writer.writes, entity.available

    writes, available = asyncio.run(scenario())
    assert writes == 1
    assert available is True


def test_timer_survives_config_entry_error():
    async def scenario():
        calls = {"n": 0}

        async def update():
            calls["n"] += 1
            if calls["n"] == 1:
                return 1
            raise ConfigEntryError(translation_domain="x", translation_key="bad")

        coordinator = DataUpdateCoordinator(
            _hass(), LOGGER, name="t",
            update_interval=timedelta(seconds=0.01), update_method=update,
        )
        await coordinator.async_config_entry_first_refresh()
        await asyncio.sleep(0.1)
        result = (calls["n"], coordinator.last_update_success, coordinator.last_exception)
        await coordinator.async_shutdown()
        return result

    count, success, exc = asyncio.run(scenario())
    assert count >= 3
    assert success is False
    assert isinstance(exc, ConfigEntryError)


def test_unsubscribe_twice_is_safe():
    async def scenario():
        async def update():
            return 0

        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_method=update)
        unsubscribe = coordinator.async_add_listener(lambda: None)
        unsubscribe()
        unsubscribe()
        return coordinator._listeners

    assert asyncio.run(scenario()) == []


def _policy(interval_s, floor=0.01, targets=("coordinator:DataUpdateCoordinator",)):
    from energy_node_common.ha.polling import build_policy

    manifest = {"poll_floor_s": floor, "polling": {"interval": {"default_s": 300, "targets": list(targets)}}}
    return build_policy(manifest, interval_s, None)


async def _update():
    return 1


def test_policy_replaces_code_rate():
    async def scenario():
        hass = _hass()
        hass.polling = _policy(120)
        coordinator = DataUpdateCoordinator(hass, LOGGER, name="t", update_interval=timedelta(seconds=60),
                                            update_method=_update)
        return coordinator._poll_seconds(), coordinator.update_interval

    poll, interval = asyncio.run(scenario())
    assert poll == 120
    assert interval == timedelta(seconds=60)


def test_without_policy_code_rate_applies():
    async def scenario():
        coordinator = DataUpdateCoordinator(_hass(), LOGGER, name="t", update_interval=timedelta(seconds=60),
                                            update_method=_update)
        return coordinator._poll_seconds()

    assert asyncio.run(scenario()) == 60


def test_no_update_interval_means_no_timer_even_with_policy():
    async def scenario():
        hass = _hass()
        hass.polling = _policy(0.01)
        coordinator = DataUpdateCoordinator(hass, LOGGER, name="t", update_method=_update)
        await coordinator.async_config_entry_first_refresh()
        result = (coordinator._poll_seconds(), coordinator._task)
        await coordinator.async_shutdown()
        return result

    assert asyncio.run(scenario()) == (None, None)


def test_policy_drives_the_timer_and_ignores_later_update_interval():
    async def scenario():
        hass = _hass()
        hass.polling = _policy(0.01)
        calls = {"n": 0}

        async def update():
            calls["n"] += 1
            return calls["n"]

        coordinator = DataUpdateCoordinator(hass, LOGGER, name="t",
                                            update_interval=timedelta(hours=1), update_method=update)
        await coordinator.async_config_entry_first_refresh()
        coordinator.update_interval = timedelta(hours=2)
        await asyncio.sleep(0.1)
        running_count = calls["n"]
        await coordinator.async_shutdown()
        return running_count

    assert asyncio.run(scenario()) >= 3


def test_policy_registers_the_coordinator_as_seen():
    async def scenario():
        hass = _hass()
        hass.polling = _policy(120)
        DataUpdateCoordinator(hass, LOGGER, name="t", update_interval=timedelta(seconds=60),
                              update_method=_update)
        return hass.polling.missed()

    assert asyncio.run(scenario()) == []
