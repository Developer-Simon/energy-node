from __future__ import annotations

from dataclasses import dataclass
from typing import Any

_UNSET = object()


@dataclass(frozen=True, kw_only=True)
class EntityDescription:
    key: str
    device_class: str | None = None
    entity_category: str | None = None
    entity_registry_enabled_default: bool = True
    entity_registry_visible_default: bool = True
    has_entity_name: bool = False
    icon: str | None = None
    name: str | None = None
    translation_key: str | None = None
    translation_placeholders: dict | None = None
    unit_of_measurement: str | None = None


class Entity:
    """Attribute lookup like HA: ``_attr_<x>``, then entity_description."""

    entity_description: EntityDescription
    entity_id: str | None = None
    hass: Any = None
    platform_domain: str = ""
    _attr_has_entity_name: bool = False
    _writer: Any = None  # set by runtime when the entity is added

    def _attr(self, name: str, default: Any = None) -> Any:
        value = getattr(self, f"_attr_{name}", _UNSET)
        if value is not _UNSET:
            return value
        desc = getattr(self, "entity_description", None)
        if desc is not None and hasattr(desc, name):
            return getattr(desc, name)
        return default

    @property
    def unique_id(self) -> str | None:
        return self._attr("unique_id")

    @property
    def device_info(self):
        return self._attr("device_info")

    @property
    def has_entity_name(self) -> bool:
        return self._attr("has_entity_name", False)

    @property
    def name(self):
        return self._attr("name")

    @property
    def translation_key(self):
        return self._attr("translation_key")

    @property
    def translation_placeholders(self):
        return self._attr("translation_placeholders") or {}

    @property
    def device_class(self):
        return self._attr("device_class")

    @property
    def entity_category(self):
        return self._attr("entity_category")

    @property
    def entity_registry_enabled_default(self) -> bool:
        return self._attr("entity_registry_enabled_default", True)

    @property
    def icon(self):
        return self._attr("icon")

    @property
    def available(self) -> bool:
        return self._attr("available", True)

    @property
    def extra_state_attributes(self):
        return self._attr("extra_state_attributes")

    @property
    def state(self) -> Any:
        return self._attr("state")

    async def async_added_to_hass(self) -> None:
        pass

    def async_on_remove(self, func) -> None:
        pass

    def async_write_ha_state(self) -> None:
        if self._writer is not None:
            self._writer.write_state(self)

    def async_schedule_update_ha_state(self, force_refresh: bool = False) -> None:
        self.async_write_ha_state()
