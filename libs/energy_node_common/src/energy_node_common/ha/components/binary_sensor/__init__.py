from __future__ import annotations

from dataclasses import dataclass
from enum import StrEnum

from ...helpers.entity import Entity, EntityDescription

DOMAIN = "binary_sensor"


class BinarySensorDeviceClass(StrEnum):
    CONNECTIVITY = "connectivity"
    PROBLEM = "problem"
    POWER = "power"
    RUNNING = "running"
    SAFETY = "safety"


@dataclass(frozen=True, kw_only=True)
class BinarySensorEntityDescription(EntityDescription):
    pass


class BinarySensorEntity(Entity):
    platform_domain = DOMAIN

    @property
    def is_on(self) -> bool | None:
        return self._attr("is_on")

    @property
    def state(self):
        value = self.is_on
        return None if value is None else ("ON" if value else "OFF")
