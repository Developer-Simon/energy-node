"""Tests fuer energy_node_common.ha.smoke (Rauchtest eines installierten Ports).

Ausfuehren mit PYTHONPATH=libs/energy_node_common/src pytest libs/energy_node_common/tests/ha/test_smoke.py
"""

from __future__ import annotations

import json
import sys
import textwrap
from urllib.parse import parse_qs, urlsplit

import pytest

from energy_node_common.ha.smoke import main

PACKAGE = "energy_node_ha_smokefake"

PORT_JSON = {
    "domain": "smokefake",
    "revision": 1,
    "requires_python": ">=3.13",
    "extra_requirements": [],
    "smoke_record": {"id": "smoke", "name": "Smoke", "data": {}, "options": {}},
}


@pytest.fixture(autouse=True)
def clean_modules():
    def drop():
        for name in list(sys.modules):
            if name == PACKAGE or name.startswith(PACKAGE + "."):
                del sys.modules[name]

    drop()
    yield
    drop()


def make_package(root, init_text, extra=None):
    package = root / PACKAGE
    package.mkdir(parents=True)
    (package / "__init__.py").write_text(textwrap.dedent(init_text), encoding="utf-8")
    (package / "port.json").write_text(json.dumps(PORT_JSON), encoding="utf-8")
    for name, text in (extra or {}).items():
        (package / name).write_text(textwrap.dedent(text), encoding="utf-8")


@pytest.fixture
def pkg(tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(tmp_path))

    def install(init_text, extra=None):
        make_package(tmp_path, init_text, extra)

    return install


OK_SETUP = """
    import json

    async def async_setup_entry(hass, entry):
        client = hass.config_entries.writer.client
        client.publish(
            "homeassistant/sensor/smokefake/x/config",
            payload=json.dumps({"state_topic": "smoke/smokefake/x"}),
        )
        client.publish("smoke/smokefake/x", payload="1")
        return True
"""

FILE_RECORD_SETUP = """
    import json

    async def async_setup_entry(hass, entry):
        if entry.entry_id != "from-file":
            raise RuntimeError(f"wrong record: {entry.entry_id}")
        client = hass.config_entries.writer.client
        client.publish(
            "homeassistant/sensor/smokefake/x/config",
            payload=json.dumps({"state_topic": "smoke/smokefake/x"}),
        )
        client.publish("smoke/smokefake/x", payload="1")
        return True
"""

FILE_RECORD = {"id": "from-file", "name": "From file", "data": {}, "options": {}}


def test_static_ok(pkg, capsys):
    pkg("x = 1\n")
    assert main(["smokefake", "--static-only", "--package", PACKAGE]) == 0


def test_static_import_error_names_module(pkg, capsys):
    pkg(
        "x = 1\n",
        extra={"broken.py": "from energy_node_common.ha.nope import x\n"},
    )
    assert main(["smokefake", "--static-only", "--package", PACKAGE]) == 1
    err = capsys.readouterr().err
    assert f"{PACKAGE}.broken" in err


def test_live_network_error_exit_3(pkg, capsys):
    pkg(
        """
        import aiohttp
        from energy_node_common.ha.exceptions import ConfigEntryNotReady

        async def async_setup_entry(hass, entry):
            try:
                raise aiohttp.ClientConnectionError("no route to host")
            except aiohttp.ClientError as exc:
                raise ConfigEntryNotReady("forecast unavailable") from exc
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 3
    assert "network error" in capsys.readouterr().err


def test_live_network_error_in_first_refresh_exit_3(pkg, capsys):
    pkg(
        """
        import logging

        import aiohttp
        from energy_node_common.ha.helpers.update_coordinator import DataUpdateCoordinator, UpdateFailed

        async def async_setup_entry(hass, entry):
            async def update():
                try:
                    raise aiohttp.ClientConnectionError("no route to host")
                except aiohttp.ClientError as exc:
                    raise UpdateFailed("forecast unavailable") from exc

            coordinator = DataUpdateCoordinator(
                hass, logging.getLogger(__name__), name="x", update_method=update)
            await coordinator.async_config_entry_first_refresh()
            return True
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 3
    assert "network error: no route to host" in capsys.readouterr().err


def test_live_key_error_exit_1(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            return {}["missing"]
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 1


def test_live_ok(pkg, capsys):
    pkg(OK_SETUP)
    assert main(["smokefake", "--timeout", "5", "--package", PACKAGE]) == 0


def test_live_timeout_without_state_exit_1(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            return True
        """
    )
    assert main(["smokefake", "--timeout", "0.5", "--package", PACKAGE]) == 1
    assert "timed out" in capsys.readouterr().err


def test_live_file_not_found_is_port_error(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            raise FileNotFoundError("translations/en.json")
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 1


def test_live_http_404_is_port_error(pkg, capsys):
    pkg(
        """
        import types
        import aiohttp
        from energy_node_common.ha.exceptions import ConfigEntryNotReady

        async def async_setup_entry(hass, entry):
            try:
                raise aiohttp.ClientResponseError(request_info=types.SimpleNamespace(real_url="https://example.invalid/api"), history=(), status=404)
            except aiohttp.ClientError as exc:
                raise ConfigEntryNotReady("x") from exc
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 1


def test_live_http_503_is_network(pkg, capsys):
    pkg(
        """
        import types
        import aiohttp
        from energy_node_common.ha.exceptions import ConfigEntryNotReady

        async def async_setup_entry(hass, entry):
            try:
                raise aiohttp.ClientResponseError(request_info=types.SimpleNamespace(real_url="https://example.invalid/api"), history=(), status=503)
            except aiohttp.ClientError as exc:
                raise ConfigEntryNotReady("x") from exc
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 3


def test_smoke_devices_file_array(pkg, tmp_path, capsys):
    pkg(FILE_RECORD_SETUP)
    devices = tmp_path / "devices.json"
    devices.write_text(json.dumps([FILE_RECORD]), encoding="utf-8")
    code = main(["smokefake", "--timeout", "5", "--devices", str(devices), "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err


def test_smoke_devices_file_object(pkg, tmp_path, capsys):
    pkg(FILE_RECORD_SETUP)
    devices = tmp_path / "devices.json"
    devices.write_text(json.dumps({"devices": [FILE_RECORD]}), encoding="utf-8")
    code = main(["smokefake", "--timeout", "5", "--devices", str(devices), "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err


def test_smoke_devices_file_empty_exit1(pkg, tmp_path, capsys):
    pkg(OK_SETUP)
    devices = tmp_path / "devices.json"
    devices.write_text("[]", encoding="utf-8")
    code = main(["smokefake", "--timeout", "2", "--devices", str(devices), "--package", PACKAGE])
    assert code == 1
    assert str(devices) in capsys.readouterr().err


def test_issue_line_on_exit_1_with_ha_version(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            return {}["missing"]
        """
    )
    code = main(["smokefake", "--timeout", "2", "--package", PACKAGE, "--ha-version", "2026.12.0"])
    assert code == 1
    err = capsys.readouterr().err
    issue_lines = [line for line in err.splitlines() if line.startswith("issue: ")]
    assert len(issue_lines) == 1
    assert issue_lines[0].startswith("issue: https://github.com/Developer-Simon/energy-node-ha-ports/issues/new?")


def test_no_issue_line_without_ha_version(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            return {}["missing"]
        """
    )
    assert main(["smokefake", "--timeout", "2", "--package", PACKAGE]) == 1
    assert "issue:" not in capsys.readouterr().err


def test_issue_line_of_a_hacs_port_names_repo_and_label(pkg, capsys):
    pkg(
        """
        async def async_setup_entry(hass, entry):
            return {}["missing"]
        """
    )
    code = main(["smokefake", "--timeout", "2", "--package", PACKAGE,
                 "--ha-version", "2026.12.0", "--hacs-repo", "owner/name"])
    assert code == 1
    line = next(x for x in capsys.readouterr().err.splitlines() if x.startswith("issue: "))
    query = parse_qs(urlsplit(line.removeprefix("issue: ")).query)
    assert query["labels"] == ["hacs"]
    assert query["title"] == ["HACS: owner/name (smokefake) fails on layer for HA 2026.12.0"]


COORDINATOR_SETUP = """
    import json
    import logging

    from energy_node_common.ha.helpers.update_coordinator import DataUpdateCoordinator

    class LiveCoordinator(DataUpdateCoordinator):
        pass

    async def async_setup_entry(hass, entry):
        LiveCoordinator(hass, logging.getLogger(__name__), name="live")
        client = hass.config_entries.writer.client
        client.publish(
            "homeassistant/sensor/smokefake/x/config",
            payload=json.dumps({"state_topic": "smoke/smokefake/x"}),
        )
        client.publish("smoke/smokefake/x", payload="1")
        return True
"""


def write_manifest(tmp_path, targets):
    path = tmp_path / "ha_smokefake.json"
    manifest = {"poll_floor_s": 60, "polling": {"interval": {"default_s": 300, "targets": targets}}}
    path.write_text(json.dumps(manifest), encoding="utf-8")
    return str(path)


def test_manifest_missed_target_is_reported_and_exit_stays_ok(pkg, tmp_path, capsys):
    pkg(COORDINATOR_SETUP)
    manifest = write_manifest(tmp_path, ["coordinator:Gone"])
    code = main(["smokefake", "--timeout", "5", "--manifest", manifest, "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err
    assert "polling missed: coordinator:Gone" in capsys.readouterr().err.splitlines()


def test_manifest_hit_reports_no_missed_line(pkg, tmp_path, capsys):
    pkg(COORDINATOR_SETUP)
    manifest = write_manifest(tmp_path, ["coordinator:LiveCoordinator"])
    code = main(["smokefake", "--timeout", "5", "--manifest", manifest, "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err
    assert "polling missed" not in capsys.readouterr().err


@pytest.mark.parametrize("content", ["{not json", '{"polling": 5}', "[]"])
def test_broken_manifest_keeps_exit_and_reports_nothing(pkg, tmp_path, capsys, content):
    pkg(COORDINATOR_SETUP)
    path = tmp_path / "broken.json"
    path.write_text(content, encoding="utf-8")
    code = main(["smokefake", "--timeout", "5", "--manifest", str(path), "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err
    assert "polling missed" not in capsys.readouterr().err


def test_missing_manifest_keeps_exit_and_reports_nothing(pkg, tmp_path, capsys):
    pkg(COORDINATOR_SETUP)
    missing = str(tmp_path / "nope.json")
    code = main(["smokefake", "--timeout", "5", "--manifest", missing, "--package", PACKAGE])
    assert code == 0, capsys.readouterr().err
    assert "polling missed" not in capsys.readouterr().err
