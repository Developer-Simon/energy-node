from __future__ import annotations

import asyncio

from energy_node_common.ha.config_entries import ConfigEntry, ConfigSubentry
from energy_node_common.ha.core import HomeAssistant
from energy_node_common.ha.exceptions import ConfigEntryError
from energy_node_common.ha.helpers.aiohttp_client import async_get_clientsession
from energy_node_common.ha.util import slugify
from energy_node_common.ha.util.dt import get_time_zone, utcnow


def test_subentries_by_type():
    entry = ConfigEntry(
        entry_id="e1",
        domain="test",
        title="t",
        data={},
        options={},
        subentries={
            "s1": ConfigSubentry(data={}, subentry_type="plane", title="a", unique_id=None, subentry_id="s1"),
            "s2": ConfigSubentry(data={}, subentry_type="other", title="b", unique_id=None, subentry_id="s2"),
            "s3": ConfigSubentry(data={}, subentry_type="plane", title="c", unique_id=None, subentry_id="s3"),
        },
    )
    planes = entry.get_subentries_of_type("plane")
    assert [s.subentry_id for s in planes] == ["s1", "s3"]


def test_exception_message_falls_back_to_translation_key():
    assert str(ConfigEntryError(translation_domain="x", translation_key="no_plane")) == "no_plane"


def test_slugify():
    assert slugify("Peak (08-20) Ä") == "peak_08_20_a"
    assert slugify("") == ""
    assert slugify("---") == "unknown"


def test_utcnow_is_aware():
    assert utcnow().tzinfo is not None
    assert get_time_zone("Europe/Oslo") is not None
    assert get_time_zone("No/Such") is None


def test_clientsession_is_shared():
    async def scenario():
        hass = HomeAssistant(asyncio.get_running_loop())
        first = async_get_clientsession(hass)
        second = async_get_clientsession(hass)
        assert first is second
        await first.close()

    asyncio.run(scenario())


def test_executor_job():
    async def scenario():
        hass = HomeAssistant(asyncio.get_running_loop())
        return await hass.async_add_executor_job(sum, [1, 2])

    assert asyncio.run(scenario()) == 3
