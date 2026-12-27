"""Meldungen aus dem Dashboard in Home Assistant anlegen (Persistent Notification, Ereignis und Event-Entity)."""
from unittest.mock import AsyncMock, patch

import pytest
from homeassistant.components import persistent_notification
from homeassistant.config_entries import ConfigEntryState
from homeassistant.helpers import entity_registry as er
from homeassistant.helpers.dispatcher import async_dispatcher_send
from pytest_homeassistant_custom_component.common import MockConfigEntry, async_capture_events

from custom_components.energy_node_companion.const import (
    CONF_FINGERPRINT, CONF_TOKEN, CONF_URL, CONF_VERIFY_SSL, DOMAIN, EVENT_NOTIFICATION, SIGNAL_NOTIFICATION,
)
from custom_components.energy_node_companion.notifications import NotificationRelay

PAYLOAD = {
    "id": "a1",
    "rule_id": "r1",
    "rule_name": "Akku-Regel",
    "kind": "rule",
    "severity": "warning",
    "title": "Akku",
    "message": "leer",
    "at": 1700000000,
}


def _notes(hass):
    return persistent_notification._async_get_or_create_notifications(hass)


async def test_first_notification_creates_persistent_and_fires_event(hass):
    events = async_capture_events(hass, EVENT_NOTIFICATION)
    relay = NotificationRelay(hass, "e1", persistent=True)
    relay.async_start()
    relay.handle(PAYLOAD)
    await hass.async_block_till_done()
    assert _notes(hass)["energy_node_rule_r1"]["title"] == "Akku"
    assert "Akku-Regel · Energy Node · " in _notes(hass)["energy_node_rule_r1"]["message"]
    assert events[0].data["count"] == 1
    assert events[0].data["rule_id"] == "r1"


async def test_repeat_increments_counter_in_title(hass):
    events = async_capture_events(hass, EVENT_NOTIFICATION)
    relay = NotificationRelay(hass, "e1", persistent=True)
    relay.async_start()
    relay.handle(PAYLOAD)
    relay.handle({**PAYLOAD, "id": "a2"})
    await hass.async_block_till_done()
    assert _notes(hass)["energy_node_rule_r1"]["title"] == "Akku (2×)"
    assert events[-1].data["count"] == 2


async def test_count_resets_after_dismiss(hass):
    events = async_capture_events(hass, EVENT_NOTIFICATION)
    relay = NotificationRelay(hass, "e1", persistent=True)
    relay.async_start()
    relay.handle(PAYLOAD)
    await hass.async_block_till_done()
    persistent_notification.async_dismiss(hass, "energy_node_rule_r1")
    await hass.async_block_till_done()
    relay.handle({**PAYLOAD, "id": "a2"})
    await hass.async_block_till_done()
    assert _notes(hass)["energy_node_rule_r1"]["title"] == "Akku"
    assert events[-1].data["count"] == 1


async def test_persistent_option_off_only_fires_event(hass):
    events = async_capture_events(hass, EVENT_NOTIFICATION)
    relay = NotificationRelay(hass, "e1", persistent=False)
    relay.async_start()
    relay.handle(PAYLOAD)
    await hass.async_block_till_done()
    assert "energy_node_rule_r1" not in _notes(hass)
    assert len(events) == 1


async def test_invalid_payload_is_ignored(hass):
    events = async_capture_events(hass, EVENT_NOTIFICATION)
    relay = NotificationRelay(hass, "e1", persistent=True)
    relay.async_start()
    relay.handle({})
    await hass.async_block_till_done()
    assert _notes(hass) == {}
    assert events == []


async def test_last_at_follows_newest_notification(hass):
    relay = NotificationRelay(hass, "e1", persistent=False)
    relay.async_start()
    assert relay.last_at is None
    relay.handle({**PAYLOAD, "at": 50})
    relay.handle({**PAYLOAD, "id": "a2", "at": 40})
    assert relay.last_at == 50


ENTRY_URL = "http://node.tail1234.ts.net:8080"
PAIRED = {
    CONF_URL: ENTRY_URL, CONF_VERIFY_SSL: True, CONF_TOKEN: "11" * 32, CONF_FINGERPRINT: "ab" * 32,
}
UNPAIRED = {CONF_URL: ENTRY_URL, CONF_VERIFY_SSL: True}
RUN = "custom_components.energy_node_companion.CompanionLink.run"
HISTORY_RUN = "custom_components.energy_node_companion.HistoryPeer.run"


async def _setup_entry(hass, data, link_run=None):
    entry = MockConfigEntry(domain=DOMAIN, unique_id=ENTRY_URL, options={}, data=data)
    entry.add_to_hass(hass)
    with patch(RUN, link_run or AsyncMock()), patch(HISTORY_RUN, AsyncMock()):
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
    return entry


def _event_entity_id(hass, entry):
    return er.async_get(hass).async_get_entity_id("event", DOMAIN, f"{entry.entry_id}_notification")


@pytest.fixture(autouse=True)
def auto_enable_custom_integrations(recorder_mock, enable_custom_integrations):
    yield


async def test_event_entity_triggers_on_notification(hass):
    entry = await _setup_entry(hass, PAIRED)
    entity_id = _event_entity_id(hass, entry)
    assert entity_id is not None
    async_dispatcher_send(hass, SIGNAL_NOTIFICATION.format(entry.entry_id), {**PAYLOAD, "count": 1})
    await hass.async_block_till_done()
    state = hass.states.get(entity_id)
    assert state.state != "unknown"
    assert state.attributes["event_type"] == "warning"
    assert state.attributes["rule_id"] == "r1"


async def test_no_event_entity_without_pairing(hass):
    entry = await _setup_entry(hass, UNPAIRED)
    assert _event_entity_id(hass, entry) is None


async def test_event_entity_exists_before_link_starts(hass):
    seen = {}
    entry_holder = {}

    async def fake_run(self):
        seen["entity"] = _event_entity_id(hass, entry_holder["entry"])

    entry_holder["entry"] = MockConfigEntry(domain=DOMAIN, unique_id=ENTRY_URL, options={}, data=PAIRED)
    entry = entry_holder["entry"]
    entry.add_to_hass(hass)
    with patch(RUN, fake_run), patch(HISTORY_RUN, AsyncMock()):
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
    assert seen["entity"] is not None


async def test_unload_paired_entry_removes_event_entity(hass):
    entry = await _setup_entry(hass, PAIRED)
    entity_id = _event_entity_id(hass, entry)
    assert hass.states.get(entity_id) is not None
    assert await hass.config_entries.async_unload(entry.entry_id)
    await hass.async_block_till_done()
    assert entry.state is ConfigEntryState.NOT_LOADED
    assert hass.states.get(entity_id).state == "unavailable"


async def test_unload_unpaired_entry(hass):
    entry = await _setup_entry(hass, UNPAIRED)
    assert await hass.config_entries.async_unload(entry.entry_id)
    await hass.async_block_till_done()
