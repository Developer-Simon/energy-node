"""Hosts one ported integration: builds config entries from a devices file,
forwards platform setup and turns entities into MQTT discovery and state."""

from __future__ import annotations

import asyncio
import importlib
import json
import logging
from enum import Enum
from pathlib import Path
from types import MappingProxyType, ModuleType
from typing import Any

from .. import mqtt as common_mqtt
from ..discovery import availability_entity_config, entity_config, publish_discovery
from .config_entries import ConfigEntry, ConfigEntryState, ConfigSubentry
from .core import Config, HomeAssistant
from .helpers.update_coordinator import DataUpdateCoordinator
from .util import slugify

log = logging.getLogger("energy_node_common.ha")

# HA platform -> MQTT discovery component (same names today, kept explicit).
_COMPONENT = {"sensor": "sensor", "binary_sensor": "binary_sensor"}


class UnsupportedPlatformError(Exception):
    """A platform the runtime cannot map to MQTT discovery."""


def _format_state(value) -> str:
    if isinstance(value, Enum):
        value = value.value
    if isinstance(value, (dict, list)):
        return json.dumps(value, default=str)
    return str(value)


def _translations(integration: ModuleType, language: str) -> dict:
    base = Path(integration.__file__).parent
    for candidate in (base / "translations" / f"{language}.json",
                      base / "translations" / "en.json", base / "strings.json"):
        if candidate.exists():
            return json.loads(candidate.read_text(encoding="utf-8"))
    return {}


class MqttWriter:
    """Maps entities to discovery + state topics.

    One HA device (first ``identifiers`` entry of ``device_info``) becomes one
    discovery device ``<domain>_<identifier>``. State topics live below
    ``base_topic/<object_id>`` with ``object_id`` = slugified ``unique_id``.

    Availability has two levels: ``base_topic/status/online`` says whether the
    source of the record can be read, ``<state topic>/availability`` whether
    the single entity has a value. An entity needs both.
    """

    def __init__(self, client, domain: str, fallback_id: str, base_topic: str, translations: dict,
                 polling=None):
        self.client = client
        self.domain = domain
        self.fallback_id = fallback_id
        self.base_topic = base_topic
        self.translations = translations
        self.polling = polling
        self._devices: set[str] = set()
        self._object_ids: set[str] = set()
        self._sources: dict[int, bool] = {}

    def _object_id(self, entity) -> str:
        if entity.unique_id:
            return slugify(str(entity.unique_id))
        return slugify(entity.entity_description.key)

    def _name(self, entity) -> str:
        name = None
        key = entity.translation_key
        if key:
            names = self.translations.get("entity", {}).get(entity.platform_domain, {})
            name = names.get(key, {}).get("name")
        if not name or str(name).startswith("[%key:"):
            # "[%key:...]" is a strings.json reference, not a usable name.
            name = entity.name or entity.entity_description.key
        try:
            return name.format(**entity.translation_placeholders)
        except (KeyError, IndexError):
            return name

    def _device(self, entity) -> tuple[str, dict]:
        info = dict(entity.device_info or {})
        idents = sorted(f"{d}_{i}" for d, i in info.get("identifiers", set()))
        device_id = slugify(idents[0]) if idents else self.fallback_id
        block = {"identifiers": [device_id], "name": info.get("name", device_id)}
        for key in ("manufacturer", "model", "sw_version", "hw_version",
                    "serial_number", "configuration_url"):
            if info.get(key):
                block[key] = str(info[key])
        return device_id, block

    def add(self, entity) -> None:
        component = _COMPONENT[entity.platform_domain]
        object_id = self._object_id(entity)
        if object_id in self._object_ids:
            raise ValueError(f"duplicate object_id {object_id} (unique_id {entity.unique_id})")
        self._object_ids.add(object_id)
        device_id, device = self._device(entity)
        if device_id not in self._devices:
            self._devices.add(device_id)
            publish_discovery(self.client, device_id, "binary_sensor", "online",
                              availability_entity_config(device_id, self.base_topic, device))
        extra: dict[str, Any] = {}
        for attr, key in (("device_class", "device_class"), ("state_class", "state_class"),
                          ("native_unit_of_measurement", "unit_of_measurement"),
                          ("suggested_display_precision", "suggested_display_precision"),
                          ("entity_category", "entity_category"), ("icon", "icon")):
            value = getattr(entity, attr, None)
            if value is not None:
                extra[key] = value if isinstance(value, int) else str(value)
        if not entity.entity_registry_enabled_default:
            extra["enabled_by_default"] = False
        state_topic = f"{self.base_topic}/{object_id}"
        extra["json_attributes_topic"] = f"{state_topic}/attributes"
        config = entity_config(device_id, self.base_topic, object_id, self._name(entity),
                               device, state_topic=state_topic,
                               use_availability_topic=False, **extra)
        config["availability"] = [
            {"topic": topic, "payload_available": "1", "payload_not_available": "0"}
            for topic in (f"{self.base_topic}/status/online", f"{state_topic}/availability")
        ]
        config["availability_mode"] = "all"
        config["object_id"] = object_id
        coordinator = getattr(entity, "coordinator", None)
        if self.polling is not None and coordinator is not None and self.polling.is_diagnostic(coordinator):
            config["energy_node_cadence"] = "diagnostic"
        publish_discovery(self.client, device_id, component, object_id, config)

    def _source_online(self, entity) -> bool:
        """False only when every coordinator of this record failed its last
        update. One entity without a value says nothing about the source."""
        coordinator = getattr(entity, "coordinator", None)
        if coordinator is not None:
            self._sources[id(coordinator)] = coordinator.last_update_success
        return not self._sources or any(self._sources.values())

    def write_state(self, entity) -> None:
        online = self._source_online(entity)
        common_mqtt.publish_online_status(
            self.client, self.base_topic, online,
            reason="" if online else "update failed")
        topic = f"{self.base_topic}/{self._object_id(entity)}"
        common_mqtt.publish(self.client, f"{topic}/availability",
                            "1" if entity.available else "0")
        if not entity.available:
            return
        common_mqtt.publish(self.client, topic, _format_state(entity.state))
        attrs = entity.extra_state_attributes
        if attrs:
            common_mqtt.publish(self.client, f"{topic}/attributes",
                                json.dumps(attrs, default=str))


class ConfigEntries:
    def __init__(self, hass: HomeAssistant, integration: ModuleType, writer: MqttWriter):
        self.hass = hass
        self.integration = integration
        self.writer = writer

    async def async_forward_entry_setups(self, entry: ConfigEntry, platforms) -> None:
        for platform in platforms:
            if platform not in _COMPONENT:
                raise UnsupportedPlatformError(f"unsupported platform '{platform}'")
        for platform in platforms:
            module = importlib.import_module(f"{self.integration.__name__}.{platform}")
            added: list = []
            await module.async_setup_entry(self.hass, entry, lambda ents, *_, **__: added.extend(ents))
            for entity in added:
                entity.hass = self.hass
                entity._writer = self.writer
                self.writer.add(entity)
                await entity.async_added_to_hass()
                entity.async_write_ha_state()

    async def async_unload_platforms(self, entry, platforms) -> bool:
        return True

    async def async_unload_platforms_or_raise(self, entry, platforms) -> None:
        await self.async_unload_platforms(entry, platforms)

    def async_schedule_reload(self, entry_id: str) -> None:
        log.info("Reload requested for %s, restart the service to apply", entry_id)


def build_entry(domain: str, record: dict) -> ConfigEntry:
    """``record`` mirrors a HA entry: id, name, data, options, subentries."""
    subentries = {
        f"{record['id']}_{n}": ConfigSubentry(
            data=MappingProxyType(sub.get("data", {})), subentry_type=sub["type"],
            title=sub.get("title", ""), subentry_id=f"{record['id']}_{n}")
        for n, sub in enumerate(record.get("subentries", []))
    }
    return ConfigEntry(entry_id=record["id"], domain=domain, title=record.get("name", record["id"]),
                       data=MappingProxyType(record.get("data", {})),
                       options=MappingProxyType(record.get("options", {})), subentries=subentries)


async def run_integration(integration_package: str, domain: str, record: dict, client,
                          base_topic: str, language: str = "en",
                          ready: asyncio.Event | None = None, polling=None) -> None:
    """Set up one config entry and keep the loop alive until cancelled.

    ``polling`` (a PollingPolicy) replaces the code rates of the coordinators
    and writes its rates into the record before the entry is built.
    """
    integration = importlib.import_module(integration_package)
    if polling is not None:
        record = polling.apply_to_record(record)
    hass = HomeAssistant(loop=asyncio.get_running_loop(), config=Config(language=language),
                         polling=polling)
    writer = MqttWriter(client, domain, record["id"], base_topic,
                        _translations(integration, language), polling=polling)
    hass.config_entries = ConfigEntries(hass, integration, writer)
    entry = build_entry(domain, record)
    try:
        # Since HA 2026.12 async_setup_entry may return None on success.
        if await integration.async_setup_entry(hass, entry) is False:
            entry.state = ConfigEntryState.SETUP_ERROR
            raise RuntimeError(f"async_setup_entry for {domain} returned False")
        if polling is not None and polling.missed():
            log.warning("%s: polling targets without a coordinator in this start: %s",
                        domain, ", ".join(polling.missed()))
        entry.state = ConfigEntryState.LOADED
        if ready is not None:
            ready.set()
        await asyncio.Event().wait()
    finally:
        coordinator = entry.runtime_data
        if isinstance(coordinator, DataUpdateCoordinator):
            await coordinator.async_shutdown()
        session = hass.data.get("energy_node_aiohttp_session")
        if session is not None:
            await session.close()
