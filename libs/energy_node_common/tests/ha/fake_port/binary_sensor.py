"""Binary sensors of the fake integration."""

from __future__ import annotations

from energy_node_common.ha.components.binary_sensor import (
    BinarySensorDeviceClass,
    BinarySensorEntity,
    BinarySensorEntityDescription,
)
from energy_node_common.ha.helpers.update_coordinator import CoordinatorEntity


class FakeBinarySensor(CoordinatorEntity, BinarySensorEntity):
    def __init__(self, coordinator, description, device, unique_id):
        super().__init__(coordinator)
        self.entity_description = description
        self._attr_unique_id = unique_id
        self._attr_device_info = {"identifiers": {device}, "name": "Fake A", "manufacturer": "Fake"}

    @property
    def is_on(self):
        return bool(self.coordinator.data["alarm"])


async def async_setup_entry(hass, entry, async_add_entities) -> None:
    async_add_entities([
        FakeBinarySensor(
            entry.runtime_data,
            BinarySensorEntityDescription(key="alarm", device_class=BinarySensorDeviceClass.PROBLEM),
            ("fake", "a"), "a_alarm"),
    ], update_before_add=False)
