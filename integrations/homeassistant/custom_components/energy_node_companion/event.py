"""Event-Entity: jede Meldung der Automationen als Ereignis, das Automationen auslösen kann."""
from __future__ import annotations

from homeassistant.components.event import EventEntity
from homeassistant.config_entries import ConfigEntry
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.dispatcher import async_dispatcher_connect
from homeassistant.helpers.entity_platform import AddEntitiesCallback

from .const import SIGNAL_NOTIFICATION

EVENT_FIELDS = ("rule_id", "rule_name", "kind", "title", "message", "at", "count")


async def async_setup_entry(hass: HomeAssistant, entry: ConfigEntry, async_add_entities: AddEntitiesCallback) -> None:
    async_add_entities([NotificationEventEntity(entry.entry_id)])


class NotificationEventEntity(EventEntity):
    """Meldet jede Meldung des Dashboards als Ereignis mit Schweregrad als Typ."""

    _attr_event_types = ["info", "warning", "critical"]
    _attr_has_entity_name = True
    _attr_translation_key = "notification"
    _attr_icon = "mdi:bell-ring-outline"

    def __init__(self, entry_id: str) -> None:
        self._entry_id = entry_id
        self._attr_unique_id = f"{entry_id}_notification"

    async def async_added_to_hass(self) -> None:
        await super().async_added_to_hass()
        self.async_on_remove(
            async_dispatcher_connect(self.hass, SIGNAL_NOTIFICATION.format(self._entry_id), self._handle)
        )

    @callback
    def _handle(self, payload: dict) -> None:
        self._trigger_event(payload["severity"], {key: payload.get(key) for key in EVENT_FIELDS})
        self.async_write_ha_state()
