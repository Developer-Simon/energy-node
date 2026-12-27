from __future__ import annotations

import asyncio
import contextlib
import json
import logging
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).parent))

import fake_port  # noqa: E402
from fakes import FakeClient  # noqa: E402
from energy_node_common.ha.config_entries import ConfigEntry, ConfigSubentry  # noqa: E402
from energy_node_common.ha.polling import build_policy  # noqa: E402
from energy_node_common.ha.runtime import (  # noqa: E402
    UnsupportedPlatformError,
    build_entry,
    run_integration,
)

BASE = "fake/node1"
PACKAGE = "fake_port"


def _record(**data):
    values = {"energy": 12.5, "power": 1400, "alarm": True}
    payload = {"values": values}
    payload.update(data)
    return {"id": "node1", "name": "Fake node", "data": payload}


@contextlib.asynccontextmanager
async def running(record, client, language="en", polling=None):
    """Runs the integration until setup is done, then cancels it."""
    ready = asyncio.Event()
    task = asyncio.create_task(
        run_integration(PACKAGE, "fake", record, client, BASE, language=language, ready=ready,
                        polling=polling))
    waiter = asyncio.ensure_future(ready.wait())
    await asyncio.wait({task, waiter}, return_when=asyncio.FIRST_COMPLETED)
    waiter.cancel()
    if task.done():
        task.result()  # surface setup errors
    try:
        yield
    finally:
        task.cancel()
        with contextlib.suppress(asyncio.CancelledError):
            await task


def _discovery(client):
    return {t: json.loads(p) for t, p, _ in client.published if t.startswith("homeassistant/")}


def _state(client):
    return {t: (p, r) for t, p, r in client.published if t.startswith(BASE + "/")}


def test_discovery_per_entity_and_device():
    client = FakeClient()

    async def main():
        async with running(_record(), client):
            pass

    asyncio.run(main())
    disc = _discovery(client)
    for topic in (
        "homeassistant/sensor/fake_a/a_energy/config",
        "homeassistant/sensor/fake_a/a_power/config",
        "homeassistant/sensor/fake_b/b_price/config",
        "homeassistant/sensor/fake_a/a_ref/config",
        "homeassistant/binary_sensor/fake_a/a_alarm/config",
    ):
        assert topic in disc
    assert disc["homeassistant/sensor/fake_b/b_price/config"]["device"]["identifiers"] == ["fake_b"]
    online = sorted(t for t in disc if t.endswith("/online/config"))
    assert online == [
        "homeassistant/binary_sensor/fake_a/online/config",
        "homeassistant/binary_sensor/fake_b/online/config",
    ]


def test_names_from_translation_with_placeholders():
    client = FakeClient()

    async def main():
        async with running(_record(), client, language="de"):
            pass

    asyncio.run(main())
    disc = _discovery(client)
    assert disc["homeassistant/sensor/fake_b/b_price/config"]["name"] == "Preis B"


def test_strings_reference_is_not_a_name():
    client = FakeClient()

    async def main():
        async with running(_record(), client, language="xx"):
            pass

    asyncio.run(main())
    name = _discovery(client)["homeassistant/sensor/fake_a/a_ref/config"]["name"]
    assert name == "ref"
    assert "[%key:" not in name


def test_state_payloads():
    client = FakeClient()

    async def main():
        async with running(_record(), client):
            pass

    asyncio.run(main())
    state = {t: p for t, (p, _) in _state(client).items()}
    assert state[f"{BASE}/b_price"] == "eur"
    assert state[f"{BASE}/a_ref"] == "None"
    assert state[f"{BASE}/a_alarm"] == "ON"
    assert state[f"{BASE}/a_energy"] == "12.5"
    assert _state(client)[f"{BASE}/b_price"][1] is True
    assert json.loads(state[f"{BASE}/b_price/attributes"]) == {"unit": "x"}


def test_disabled_by_default_flag():
    client = FakeClient()

    async def main():
        async with running(_record(), client):
            pass

    asyncio.run(main())
    disc = _discovery(client)
    assert disc["homeassistant/sensor/fake_a/a_ref/config"]["enabled_by_default"] is False
    assert "enabled_by_default" not in disc["homeassistant/sensor/fake_a/a_energy/config"]


def test_unavailable_publishes_offline_only():
    client = FakeClient()

    async def main():
        async with running(_record(), client):
            client.published.clear()
            coordinator = fake_port.LAST_COORDINATOR
            coordinator.last_update_success = False
            coordinator.async_update_listeners()

    asyncio.run(main())
    assert (f"{BASE}/status/online", "0", True) in client.published
    assert (f"{BASE}/a_energy/availability", "0", True) in client.published
    assert not [t for t in _state(client)
                if "/status/" not in t and not t.endswith("/availability")]


def test_discovery_needs_device_and_entity_availability():
    client = FakeClient()

    async def main():
        async with running(_record(), client):
            pass

    asyncio.run(main())
    config = _discovery(client)["homeassistant/sensor/fake_a/a_energy/config"]
    assert config["availability_mode"] == "all"
    assert config["availability"] == [
        {"topic": f"{BASE}/{suffix}", "payload_available": "1", "payload_not_available": "0"}
        for suffix in ("status/online", "a_energy/availability")
    ]
    assert "availability_topic" not in config
    assert (f"{BASE}/a_energy/availability", "1", True) in client.published


def test_one_unavailable_entity_keeps_the_device_online():
    client = FakeClient()

    async def main():
        async with running(_record(unavailable=["a_power"]), client):
            pass

    asyncio.run(main())
    device = [p for t, p, _ in client.published if t == f"{BASE}/status/online"]
    assert set(device) == {"1"}
    assert (f"{BASE}/a_power/availability", "0", True) in client.published
    assert f"{BASE}/a_power" not in _state(client)
    assert _state(client)[f"{BASE}/a_energy"] == ("12.5", True)


def test_unsupported_platform():
    record = _record(platforms=["switch"])
    with pytest.raises(UnsupportedPlatformError, match="unsupported platform 'switch'"):
        asyncio.run(run_integration(PACKAGE, "fake", record, FakeClient(), BASE))


def test_duplicate_object_id():
    record = _record(duplicate=True)
    with pytest.raises(ValueError, match="a_energy"):
        asyncio.run(run_integration(PACKAGE, "fake", record, FakeClient(), BASE))


def test_build_entry_maps_record():
    record = {
        "id": "n1",
        "name": "Node",
        "data": {"a": 1},
        "options": {"o": 2},
        "subentries": [
            {"type": "meter", "title": "M1", "data": {"x": 1}},
            {"type": "meter", "title": "M2", "data": {}},
        ],
    }
    entry = build_entry("fake", record)
    assert isinstance(entry, ConfigEntry)
    assert entry.entry_id == "n1"
    assert entry.domain == "fake"
    assert entry.title == "Node"
    assert dict(entry.data) == {"a": 1}
    assert dict(entry.options) == {"o": 2}
    assert set(entry.subentries) == {"n1_0", "n1_1"}
    sub = entry.subentries["n1_1"]
    assert isinstance(sub, ConfigSubentry)
    assert sub.subentry_type == "meter"
    assert sub.title == "M2"
    assert sub.subentry_id == "n1_1"


def _polling(interval=(), diagnostic=None, options=None):
    polling = {"interval": {"default_s": 300, "targets": list(interval)}}
    if diagnostic is not None:
        polling["diagnostic"] = {"default_multiplier": 10, "targets": list(diagnostic)}
    return build_policy({"poll_floor_s": 60, "polling": polling}, 120, None)


def test_diagnostic_entities_get_the_cadence_flag():
    client = FakeClient()
    policy = _polling(interval=["coordinator:Other"], diagnostic=["coordinator:DataUpdateCoordinator"])

    async def main():
        async with running(_record(), client, polling=policy):
            pass

    asyncio.run(main())
    config = _discovery(client)["homeassistant/sensor/fake_a/a_energy/config"]
    assert config["energy_node_cadence"] == "diagnostic"


def test_normal_entities_and_entities_without_policy_have_no_cadence_flag():
    client = FakeClient()
    policy = _polling(interval=["coordinator:DataUpdateCoordinator"])

    async def main():
        async with running(_record(), client, polling=policy):
            pass

    asyncio.run(main())
    assert "energy_node_cadence" not in _discovery(client)["homeassistant/sensor/fake_a/a_energy/config"]

    client = FakeClient()

    async def without_policy():
        async with running(_record(), client):
            pass

    asyncio.run(without_policy())
    assert "energy_node_cadence" not in _discovery(client)["homeassistant/sensor/fake_a/a_energy/config"]


def test_policy_writes_the_rate_into_the_entry_options():
    client = FakeClient()
    manifest = {"poll_floor_s": 60, "polling": {
        "interval": {"default_s": 300, "targets": ["coordinator:DataUpdateCoordinator", "options:scan_interval:min"]}}}
    policy = build_policy(manifest, 120, None)
    record = _record()
    record["options"] = {"scan_interval": 5}

    async def main():
        async with running(record, client, polling=policy):
            return fake_port.LAST_COORDINATOR.config_entry.options["scan_interval"]

    assert asyncio.run(main()) == 2
    assert record["options"] == {"scan_interval": 5}


def test_unmatched_targets_warn_once_per_start(caplog):
    client = FakeClient()
    policy = _polling(interval=["coordinator:Missing"])

    async def main():
        async with running(_record(), client, polling=policy):
            pass

    with caplog.at_level(logging.WARNING, logger="energy_node_common.ha"):
        asyncio.run(main())
    hits = [r for r in caplog.records if "coordinator:Missing" in r.getMessage()]
    assert len(hits) == 1
