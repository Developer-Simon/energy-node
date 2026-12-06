from __future__ import annotations

from enum import StrEnum
from typing import TypedDict


class DeviceEntryType(StrEnum):
    SERVICE = "service"


class DeviceInfo(TypedDict, total=False):
    configuration_url: str
    entry_type: DeviceEntryType
    identifiers: set[tuple[str, str]]
    manufacturer: str
    model: str
    name: str
    sw_version: str
    hw_version: str
    serial_number: str
    via_device: tuple[str, str]


class _DeviceRegistry:
    def async_remove_device(self, device_id: str) -> None:
        pass


def async_get(hass) -> _DeviceRegistry:
    return _DeviceRegistry()


def async_entries_for_config_entry(registry, config_entry_id: str) -> list:
    # No persistent device registry: nothing to clean up.
    return []
