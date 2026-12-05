from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Callable

from energy_node_common.ha.components.binary_sensor import BinarySensorEntity
from energy_node_common.ha.components.sensor import SensorEntity, SensorEntityDescription
from energy_node_common.ha.helpers.entity import Entity, EntityDescription


def test_attr_prefers_instance_over_description():
    desc = EntityDescription(key="k", device_class="power")

    class WithAttr(Entity):
        entity_description = desc
        _attr_device_class = "energy"

    class WithoutAttr(Entity):
        entity_description = desc

    assert WithAttr().device_class == "energy"
    assert WithoutAttr().device_class == "power"


def test_sensor_state_datetime_isoformat():
    class Clock(SensorEntity):
        _attr_native_value = datetime(2026, 12, 6, 11, tzinfo=UTC)

    assert Clock().state == "2026-12-06T11:00:00+00:00"


def test_binary_sensor_state():
    class On(BinarySensorEntity):
        _attr_is_on = True

    class Off(BinarySensorEntity):
        _attr_is_on = False

    class Unknown(BinarySensorEntity):
        _attr_is_on = None

    assert On().state == "ON"
    assert Off().state == "OFF"
    assert Unknown().state is None


def test_frozen_subclass_description():
    @dataclass(frozen=True, kw_only=True)
    class PriceDescription(SensorEntityDescription):
        value_fn: Callable

    desc = PriceDescription(key="price", value_fn=lambda data: data * 2)

    class Price(SensorEntity):
        entity_description = desc

        def __init__(self, data):
            self._data = data

        @property
        def native_value(self):
            return self.entity_description.value_fn(self._data)

    assert desc.key == "price"
    assert Price(21).state == 42
