from __future__ import annotations

import asyncio
import logging
import sys
from pathlib import Path
from types import ModuleType

sys.path.insert(0, str(Path(__file__).parent))

from fakes import FakeClient  # noqa: E402
from energy_node_common.ha.config_entries import ConfigEntry, ConfigEntryState  # noqa: E402
from energy_node_common.ha.const import EVENT_CORE_CONFIG_UPDATE  # noqa: E402
from energy_node_common.ha.core import HomeAssistant  # noqa: E402
from energy_node_common.ha.helpers import entity_registry as er  # noqa: E402
from energy_node_common.ha.helpers.debounce import Debouncer  # noqa: E402
from energy_node_common.ha.runtime import run_integration  # noqa: E402


def test_entry_state_defaults_to_not_loaded():
    entry = ConfigEntry(entry_id="e", domain="d", title="t", data={})
    assert entry.state is ConfigEntryState.NOT_LOADED


def test_bus_listen_filter_and_remove():
    async def main():
        hass = HomeAssistant(loop=asyncio.get_running_loop())
        seen = []
        remove = hass.bus.async_listen(EVENT_CORE_CONFIG_UPDATE, seen.append,
                                       event_filter=lambda data: data.get("ok"))
        hass.bus.async_fire(EVENT_CORE_CONFIG_UPDATE, {"ok": False})
        hass.bus.async_fire(EVENT_CORE_CONFIG_UPDATE, {"ok": True})
        remove()
        hass.bus.async_fire(EVENT_CORE_CONFIG_UPDATE, {"ok": True})
        return seen

    seen = asyncio.run(main())
    assert len(seen) == 1
    assert seen[0].data == {"ok": True}


def test_entity_registry_finds_nothing():
    assert er.async_get(None).async_get("sensor.x") is None


def test_debouncer_immediate_then_once_after_cooldown():
    async def main():
        hass = HomeAssistant(loop=asyncio.get_running_loop())
        calls = []

        async def func():
            calls.append(1)

        debouncer = Debouncer(hass, logging.getLogger("t"), cooldown=0.05, immediate=True, function=func)
        await debouncer.async_call()
        await debouncer.async_call()
        await debouncer.async_call()
        assert calls == [1]
        await asyncio.sleep(0.12)
        debouncer.async_shutdown()
        return calls

    assert asyncio.run(main()) == [1, 1]


def test_debouncer_shutdown_drops_pending_call():
    async def main():
        hass = HomeAssistant(loop=asyncio.get_running_loop())
        calls = []
        debouncer = Debouncer(hass, logging.getLogger("t"), cooldown=0.05, immediate=False,
                              function=lambda: calls.append(1))
        await debouncer.async_call()
        debouncer.async_shutdown()
        await asyncio.sleep(0.1)
        return calls

    assert asyncio.run(main()) == []


def _integration(result, tmp_path):
    module = ModuleType("none_port")
    module.__file__ = str(tmp_path / "none_port" / "__init__.py")

    async def async_setup_entry(hass, entry):
        await hass.config_entries.async_unload_platforms_or_raise(entry, [])
        return result

    module.async_setup_entry = async_setup_entry
    return module


def test_setup_entry_returning_none_counts_as_success(tmp_path):
    sys.modules["none_port"] = _integration(None, tmp_path)
    ready = asyncio.Event()

    async def main():
        task = asyncio.create_task(run_integration(
            "none_port", "none_port", {"id": "n1", "name": "N"}, FakeClient(), "x/n1", ready=ready))
        await asyncio.wait_for(ready.wait(), 2)
        task.cancel()
        try:
            await task
        except asyncio.CancelledError:
            pass

    try:
        asyncio.run(main())
    finally:
        del sys.modules["none_port"]
    assert ready.is_set()


def test_attr_id_value():
    from energy_node_common.ha.const import ATTR_ID

    assert ATTR_ID == "id"


def test_attr_id_import_is_not_missing(tmp_path):
    from energy_node_common.ha import surface

    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "from energy_node_common.ha.const import ATTR_ID\n", encoding="utf-8"
    )
    assert surface.missing_names_in_dir(folder) == []


def test_sensor_device_class_has_enum():
    from energy_node_common.ha.components.sensor import SensorDeviceClass

    assert SensorDeviceClass.ENUM.value == "enum"


def test_sensor_device_class_has_date():
    from energy_node_common.ha.components.sensor import SensorDeviceClass

    assert SensorDeviceClass.DATE.value == "date"
