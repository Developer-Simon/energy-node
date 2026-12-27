"""Meldungen des Dashboards in Home Assistant anlegen.

Jede Meldung geht als Ereignis und Signal hinaus. Mit der Option
notify_persistent legt die Integration zusaetzlich eine Persistent Notification
an, die je Regel gezaehlt wird, bis jemand sie schliesst.
"""
from __future__ import annotations

import logging
from collections import OrderedDict
from collections.abc import Callable
from typing import Any

from homeassistant.components import persistent_notification
from homeassistant.components.persistent_notification import UpdateType
from homeassistant.core import HomeAssistant, callback
from homeassistant.helpers.dispatcher import async_dispatcher_send
from homeassistant.util import dt as dt_util

from .const import EVENT_NOTIFICATION, SIGNAL_NOTIFICATION

_LOGGER = logging.getLogger(__name__)
SEEN_LIMIT = 200
REQUIRED = ("id", "rule_id", "severity", "title")


class NotificationRelay:
    """Nimmt Meldungen entgegen, verwirft Doppelte und gibt sie an Home Assistant weiter."""

    def __init__(self, hass: HomeAssistant, entry_id: str, persistent: bool) -> None:
        self._hass = hass
        self._entry_id = entry_id
        self._persistent = persistent
        self._seen: OrderedDict[str, None] = OrderedDict()
        self._counts: dict[str, int] = {}
        self.last_at: float | None = None

    @callback
    def async_start(self) -> Callable[[], None]:
        """Meldet sich bei Persistent Notifications an und liefert die Abmeldung."""
        return persistent_notification.async_register_callback(self._hass, self._on_update)

    @callback
    def _on_update(self, update_type: UpdateType, notifications: dict[str, Any]) -> None:
        """Eine geschlossene Meldung beginnt ihre Zaehlung von vorn."""
        if update_type is UpdateType.REMOVED:
            for notification_id in notifications:
                self._counts.pop(notification_id, None)

    @callback
    def handle(self, payload: dict) -> None:
        if not all(payload.get(key) for key in REQUIRED):
            _LOGGER.debug("notification without %s ignored", REQUIRED)
            return
        notice_id = str(payload["id"])
        if notice_id in self._seen:
            return
        self._seen[notice_id] = None
        if len(self._seen) > SEEN_LIMIT:
            self._seen.popitem(last=False)

        rule_id = payload["rule_id"]
        kind = payload.get("kind", "rule")
        notification_id = f"energy_node_{kind}_{rule_id}"
        count = self._counts.get(notification_id, 0) + 1
        self._counts[notification_id] = count

        at = payload.get("at")
        if at is not None:
            self.last_at = at if self.last_at is None else max(self.last_at, at)

        if self._persistent:
            self._create_persistent(payload, notification_id, count)

        event_data = {key: value for key, value in payload.items() if key != "ha"}
        self._hass.bus.async_fire(EVENT_NOTIFICATION, {**event_data, "count": count})
        async_dispatcher_send(
            self._hass, SIGNAL_NOTIFICATION.format(self._entry_id), {**payload, "count": count}
        )

    def _create_persistent(self, payload: dict, notification_id: str, count: int) -> None:
        title = payload["title"] if count == 1 else f"{payload['title']} ({count}×)"
        when = payload.get("at")
        moment = dt_util.utc_from_timestamp(when) if when is not None else dt_util.utcnow()
        clock = dt_util.as_local(moment).strftime("%H:%M")
        message = f"{payload.get('message', '')}\n\n{payload.get('rule_name', '')} · Energy Node · {clock}"
        persistent_notification.async_create(
            self._hass, message=message, title=title, notification_id=notification_id
        )
