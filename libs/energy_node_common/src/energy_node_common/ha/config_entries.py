from __future__ import annotations

from dataclasses import dataclass, field
from enum import Enum
from types import MappingProxyType
from typing import Any, Callable, Generic, TypeVar

T = TypeVar("T")


class ConfigEntryState(Enum):
    """Lifecycle state of a config entry."""

    LOADED = "loaded"
    SETUP_ERROR = "setup_error"
    MIGRATION_ERROR = "migration_error"
    SETUP_RETRY = "setup_retry"
    NOT_LOADED = "not_loaded"
    FAILED_UNLOAD = "failed_unload"
    SETUP_IN_PROGRESS = "setup_in_progress"
    UNLOAD_IN_PROGRESS = "unload_in_progress"


@dataclass
class ConfigSubentry:
    data: MappingProxyType
    subentry_type: str
    title: str = ""
    unique_id: str | None = None
    subentry_id: str = ""


@dataclass
class ConfigEntry(Generic[T]):
    """Config entry built from one ``*_devices.json`` record."""

    entry_id: str
    domain: str
    title: str
    data: MappingProxyType
    options: MappingProxyType = field(default_factory=lambda: MappingProxyType({}))
    subentries: dict[str, ConfigSubentry] = field(default_factory=dict)
    version: int = 99
    runtime_data: Any = None
    state: ConfigEntryState = ConfigEntryState.NOT_LOADED
    _on_unload: list[Callable] = field(default_factory=list)

    def get_subentries_of_type(self, subentry_type: str) -> list[ConfigSubentry]:
        return [s for s in self.subentries.values() if s.subentry_type == subentry_type]

    def async_on_unload(self, func: Callable) -> None:
        self._on_unload.append(func)

    def add_update_listener(self, listener: Callable) -> Callable:
        # Config changes restart the service, so listeners never fire.
        return lambda: None
