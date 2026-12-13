"""Sensors of the fake integration."""

from __future__ import annotations

from enum import StrEnum

from energy_node_common.ha.components.sensor import (
    SensorDeviceClass,
    SensorEntity,
    SensorEntityDescription,
    SensorStateClass,
)
from energy_node_common.ha.helpers.update_coordinator import CoordinatorEntity


class Currency(StrEnum):
    EUR = "eur"


class FakeSensor(CoordinatorEntity, SensorEntity):
    def __init__(self, coordinator, description, device, unique_id, value_fn, *, attributes=None):
        super().__init__(coordinator)
        self.entity_description = description
        self._attr_unique_id = unique_id
        self._attr_device_info = {
            "identifiers": {device},
            "name": f"Fake {device[1].upper()}",
            "manufacturer": "Fake",
        }
        if attributes is not None:
            self._attr_extra_state_attributes = attributes
        self._value_fn = value_fn

    @property
    def available(self):
        unavailable = self.coordinator.config_entry.data.get("unavailable", [])
        return super().available and self.unique_id not in unavailable

    @property
    def native_value(self):
        return self._value_fn(self.coordinator.data)


async def async_setup_entry(hass, entry, async_add_entities) -> None:
    coordinator = entry.runtime_data
    device_a = ("fake", "a")
    device_b = ("fake", "b")
    entities = [
        FakeSensor(
            coordinator,
            SensorEntityDescription(
                key="energy", device_class=SensorDeviceClass.ENERGY,
                native_unit_of_measurement="kWh", state_class=SensorStateClass.TOTAL_INCREASING),
            device_a, "a_energy", lambda d: d["energy"]),
        FakeSensor(
            coordinator,
            SensorEntityDescription(
                key="power", device_class=SensorDeviceClass.POWER,
                native_unit_of_measurement="W", state_class=SensorStateClass.MEASUREMENT),
            device_a, "a_power", lambda d: d["power"]),
        FakeSensor(
            coordinator,
            SensorEntityDescription(
                key="price", translation_key="price",
                translation_placeholders={"area": "B"}),
            device_b, "b_price", lambda d: Currency.EUR, attributes={"unit": "x"}),
        FakeSensor(
            coordinator,
            SensorEntityDescription(
                key="ref", translation_key="ref", entity_registry_enabled_default=False),
            device_a, "a_ref", lambda d: None),
    ]
    if entry.data.get("duplicate"):
        entities.append(FakeSensor(
            coordinator, SensorEntityDescription(key="dup"), device_a, "a_energy", lambda d: 0))
    async_add_entities(entities)
