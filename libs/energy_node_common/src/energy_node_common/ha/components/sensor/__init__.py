from __future__ import annotations

from dataclasses import dataclass
from datetime import date, datetime
from enum import StrEnum
from typing import Any

from ...helpers.entity import Entity, EntityDescription

DOMAIN = "sensor"


class SensorDeviceClass(StrEnum):
    ENERGY = "energy"
    POWER = "power"
    TIMESTAMP = "timestamp"
    TEMPERATURE = "temperature"
    VOLTAGE = "voltage"
    CURRENT = "current"
    BATTERY = "battery"
    IRRADIANCE = "irradiance"
    ENUM = "enum"
    DATE = "date"


class SensorStateClass(StrEnum):
    MEASUREMENT = "measurement"
    TOTAL = "total"
    TOTAL_INCREASING = "total_increasing"


@dataclass(frozen=True, kw_only=True)
class SensorEntityDescription(EntityDescription):
    last_reset: datetime | None = None
    native_unit_of_measurement: str | None = None
    options: list[str] | None = None
    state_class: str | None = None
    suggested_display_precision: int | None = None
    suggested_unit_of_measurement: str | None = None


class SensorEntity(Entity):
    platform_domain = DOMAIN

    @property
    def native_value(self) -> Any:
        return self._attr("native_value")

    @property
    def native_unit_of_measurement(self):
        return self._attr("native_unit_of_measurement")

    @property
    def state_class(self):
        return self._attr("state_class")

    @property
    def suggested_display_precision(self):
        return self._attr("suggested_display_precision")

    @property
    def state(self) -> Any:
        value = self.native_value
        if isinstance(value, (datetime, date)):
            return value.isoformat()
        return value


from ...const import EntityCategory  # noqa: E402,F401  (HA re-exports it here)
