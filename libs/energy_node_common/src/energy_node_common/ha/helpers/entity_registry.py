"""Entity registry stand-in. energy-node keeps no registry, so lookups find nothing."""

from __future__ import annotations

from typing import Any

EVENT_ENTITY_REGISTRY_UPDATED = "entity_registry_updated"

EventEntityRegistryUpdatedData = dict[str, Any]


class EntityRegistry:
    def async_get(self, entity_id: str) -> None:
        return None

    def async_get_entity_id(self, domain: str, platform: str, unique_id: str) -> None:
        return None


_REGISTRY = EntityRegistry()


def async_get(hass) -> EntityRegistry:
    return _REGISTRY
