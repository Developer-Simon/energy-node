import sys
from pathlib import Path
from unittest.mock import AsyncMock, patch

import pytest
import pytest_socket
from homeassistant.util import slugify
from pytest_homeassistant_custom_component.common import MockConfigEntry

from custom_components.battery_soc.const import DOMAIN

pytest_plugins = ["pytest_homeassistant_custom_component"]

# Power sensors must carry a unit: readings without one are discarded.
W = {"unit_of_measurement": "W"}


def pytest_configure(config):
    """Add custom_components to sys.path before any tests run."""
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


@pytest.fixture(autouse=True)
def enable_marked_sockets(request):
    """Let enable_socket tests open loopback sockets whatever the plugin order is.

    pytest-socket enables sockets for marked tests in its setup hook, the Home
    Assistant plugin disables them again in its own. Which of the two runs last
    depends on the plugin registration order, which differs between
    environments (it broke only on CI). A fixture runs after all setup hooks,
    so the marker wins everywhere.
    """
    if request.node.get_closest_marker("enable_socket"):
        pytest_socket.enable_socket()


@pytest.fixture(autouse=True)
def auto_enable_custom_integrations(enable_custom_integrations):
    yield


@pytest.fixture(autouse=True)
def energy_node_form_is_pi():
    """Die Companion fragt beim Start die Bauform ab. Ohne Dashboard gilt pi."""
    with patch("custom_components.energy_node_companion.client.DashboardClient.form", AsyncMock(return_value="pi")):
        yield


# Test data — stored-data shape for coordinator tests (with system_type)
USER_PARALLEL = {
    "name": "Werkstatt Akku",
    "system_type": "ac_coupled",
    "topology": "parallel",
    "charger_power_entity": "sensor.meanwell_power",
    "inverter_power_entity": "sensor.lumentree_power",
    "bank_a_voltage_entity": "sensor.bank_voltage",
    "bank_a_voltage_scale": 1.0,
    "bank_a_capacity_ah": 100,
    "bank_b_capacity_ah": 100,
    "bank_a_cell_count": 8,
    "bank_b_cell_count": 8,
    "bank_b_enabled": True,
    "battery_chemistry": "lifepo4",
    "soc_curve": "dyness_ar2.5",
}

ADVANCED_DEFAULTS = {
    "empty_v_per_cell": 2.7, "full_v_per_cell": 3.5,
    "charger_ac_dc_efficiency": 0.9, "inverter_dc_ac_efficiency": 0.9,
    "charge_efficiency": 0.98, "calibration_tolerance_v_per_cell": 0.08,
    "calibration_hold_s": 120, "voltage_soc_mismatch_warn_pct": 25,
    "voltage_mismatch_hold_s": 300, "imbalance_warn_v": 0.5,
    "stale_input_s": 120, "dc_max_age_s": 60, "require_fresh_inputs": False,
    "fallback_interval_s": 30,
}

USER_SERIES = dict(USER_PARALLEL, topology="series", bank_b_voltage_entity="sensor.bank_b_voltage")

# Config-flow step inputs (not stored data)
FLOW_USER_AC = {"name": "Werkstatt Akku", "system_type": "ac_coupled"}
FLOW_SOURCES_AC = {
    "bank_layout": "parallel",
    "charger_power_entity": "sensor.meanwell_power",
    "inverter_power_entity": "sensor.lumentree_power",
    "bank_a_voltage_entity": "sensor.bank_voltage",
    "bank_a_voltage_scale": 1.0, "bank_a_capacity_ah": 100, "bank_a_cell_count": 8,
    "battery_chemistry": "lifepo4", "soc_curve": "dyness_ar2.5",
}
FLOW_BANK_B_PARALLEL = {"bank_b_capacity_ah": 100, "bank_b_cell_count": 8}
FLOW_BANK_B_SERIES = {**FLOW_BANK_B_PARALLEL,
                      "bank_b_voltage_entity": "sensor.bank_b_voltage",
                      "bank_b_voltage_scale": 1.0}

# Issue scenario: MeshCore repeater, 5S LiFePO4, 3.6 Ah, one signed INA219.
FLOW_USER_DC = {"name": "MeshCore Repeater", "system_type": "dc_only"}
FLOW_SOURCES_DC = {
    "bank_layout": "single",
    "charger_dc_power_entity": "sensor.ina219_current",
    "inverter_dc_power_entity": "sensor.ina219_current",
    "inverter_dc_power_invert": True,
    "bank_a_voltage_entity": "sensor.ina219_voltage",
    "bank_a_voltage_scale": 1.0, "bank_a_capacity_ah": 3.6, "bank_a_cell_count": 5,
    "battery_chemistry": "lifepo4", "soc_curve": "generic_lifepo4",
}
AC_ONLY_TUNABLES = ("charger_ac_dc_efficiency", "inverter_dc_ac_efficiency", "dc_max_age_s")
ADVANCED_DC = {k: v for k, v in ADVANCED_DEFAULTS.items() if k not in AC_ONLY_TUNABLES}


def _mk_entry(hass, overrides=None):
    """Create and add a MockConfigEntry with merged data+options, return it.

    This is a sync helper that can be used in async tests directly (not awaited).
    Optionally merge overrides into the entry data dict.
    """
    data = {**USER_PARALLEL, **ADVANCED_DEFAULTS}
    if overrides:
        data.update(overrides)
    entry = MockConfigEntry(
        domain=DOMAIN,
        data=data,
        unique_id="werkstatt-akku",
        version=2
    )
    entry.add_to_hass(hass)
    return entry


def _mk_config_entry(user_data=None, advanced_data=None, options=None):
    """Create a MockConfigEntry without adding to hass.

    Returns an unattached entry; the test calls .add_to_hass(hass) itself.
    """
    if user_data is None:
        user_data = USER_PARALLEL
    if advanced_data is None:
        advanced_data = ADVANCED_DEFAULTS
    if options is None:
        options = {}

    return MockConfigEntry(
        domain=DOMAIN,
        data={**user_data, **advanced_data},
        options=options,
        unique_id=slugify(user_data["name"]),
        version=2
    )
