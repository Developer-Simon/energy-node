"""Meldungen aus dem Dashboard in Home Assistant anlegen (Persistent Notification und Ereignis)."""
from homeassistant.components import persistent_notification
from pytest_homeassistant_custom_component.common import async_capture_events

from custom_components.energy_node_companion.const import EVENT_NOTIFICATION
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
