"""Tests fuer energy_node_common.ha.__main__ (Runner und systemd-Vorlage).

Ausfuehren mit PYTHONPATH=libs/energy_node_common/src pytest libs/energy_node_common/tests
"""

from __future__ import annotations

import asyncio
import json
import os
import signal
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).parent))

import fake_port  # noqa: E402
from fakes import FakeClient  # noqa: E402

sys.modules["energy_node_ha_fake"] = fake_port

from energy_node_common.ha import __main__ as runner  # noqa: E402

UNIT = Path(__file__).resolve().parents[2] / "systemd" / "energy-node-ha@.service"


def write_config(tmp_path: Path) -> Path:
    manifests = tmp_path / "manifests"
    manifests.mkdir()
    (manifests / "automation.json").write_text(json.dumps({
        "service_id": "automation", "unit": "automation.service",
        "schema": "config.schema.json", "required": ["service_id"],
    }), encoding="utf-8")
    document = {
        "schema_version": 2,
        "mqtt": {"host": "127.0.0.1", "port": 1883, "username": "", "password_file": ""},
        "paths": {"devices_dir": str(tmp_path), "data_dir": str(tmp_path)},
        "logging": {"level": "INFO"},
        "dashboard": {
            "node_device_id": "energy_node", "node_device_name": "Energy Node",
            "node_poll_interval_s": 60, "node_diagnostic_poll_multiplier": 10,
        },
        "services": {"automation": {"service_id": "automation"}},
    }
    path = tmp_path / "config.json"
    path.write_text(json.dumps(document), encoding="utf-8")
    return path


def write_devices(tmp_path: Path, data: dict) -> None:
    devices = {"devices": [{"id": "node1", "name": "Fake node", "data": data}]}
    (tmp_path / "ha_fake_devices.json").write_text(json.dumps(devices), encoding="utf-8")


def test_load_devices_top_level_array(tmp_path):
    path = tmp_path / "ha_fake_devices.json"
    path.write_text(json.dumps([{"id": "node1", "data": {}}]), encoding="utf-8")
    assert runner._load_devices(path) == [{"id": "node1", "data": {}}]


def test_load_devices_legacy_object_still_works(tmp_path):
    path = tmp_path / "ha_fake_devices.json"
    path.write_text(json.dumps({"devices": [{"id": "node1"}]}), encoding="utf-8")
    assert runner._load_devices(path) == [{"id": "node1"}]


def test_load_devices_rejects_scalar(tmp_path):
    path = tmp_path / "ha_fake_devices.json"
    path.write_text(json.dumps("x"), encoding="utf-8")
    with pytest.raises(ValueError, match="erwartet eine Liste"):
        runner._load_devices(path)


def test_run_exits_2_when_port_missing(tmp_path, capsys):
    config = write_config(tmp_path)
    args = runner.parse_args(["does_not_exist", "--config", str(config)])
    (tmp_path / "ha_does_not_exist_devices.json").write_text(
        json.dumps([{"id": "node1", "data": {}}]), encoding="utf-8")

    def no_client(**kwargs):
        raise AssertionError("MQTT client must not be built without the port")

    code = asyncio.run(runner.run(args, client_factory=no_client))
    assert code == 2
    assert "Port does_not_exist ist nicht installiert (Paket energy_node_ha_does_not_exist fehlt)" in capsys.readouterr().err


def _values(**extra) -> dict:
    data = {"values": {"energy": 12.5, "power": 1400, "alarm": True}}
    data.update(extra)
    return data


def _online_history(client) -> list[tuple[str, str]]:
    return [(t, p) for t, p, _ in client.published if t == "outstation/ha_fake/status/online"]


def test_parse_args_defaults():
    args = runner.parse_args(["nordpool"])
    assert args.domain == "nordpool"
    assert args.language == "de"


def test_names():
    assert runner.package_for("nordpool") == "energy_node_ha_nordpool"
    assert runner.service_name("nordpool") == "ha_nordpool"


def test_missing_devices_file_exit_2(tmp_path, capsys):
    config = write_config(tmp_path)
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()
    code = asyncio.run(runner.run(args, client_factory=lambda **kw: client))
    assert code == 2
    assert "keine Geräte konfiguriert" in capsys.readouterr().err


def test_invalid_devices_file_exit_2(tmp_path, capsys):
    config = write_config(tmp_path)
    (tmp_path / "ha_fake_devices.json").write_text("{", encoding="utf-8")
    args = runner.parse_args(["fake", "--config", str(config)])

    def no_client(**kwargs):
        raise AssertionError("MQTT client must not be built for an invalid devices file")

    code = asyncio.run(runner.run(args, client_factory=no_client))
    assert code == 2
    assert str(tmp_path / "ha_fake_devices.json") in capsys.readouterr().err


def test_setup_failure_exit_1_and_offline(tmp_path):
    config = write_config(tmp_path)
    write_devices(tmp_path, _values(fail=True))
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()
    code = asyncio.run(runner.run(args, client_factory=lambda **kw: client))
    assert code == 1
    history = _online_history(client)
    assert history[-1][1] == "0"
    attributes = [p for t, p, _ in client.published if t == "outstation/ha_fake/status/online/attributes"]
    assert json.loads(attributes[-1])["reason"]


def test_runs_and_stops_cleanly(tmp_path):
    config = write_config(tmp_path)
    write_devices(tmp_path, _values())
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()

    async def main():
        task = asyncio.create_task(runner.run(args, client_factory=lambda **kw: client))
        for _ in range(100):
            if any(t.startswith("ha_fake/") for t, _, _ in client.published):
                break
            await asyncio.sleep(0.02)
        else:
            raise AssertionError("no state topics published")
        os.kill(os.getpid(), signal.SIGTERM)
        return await asyncio.wait_for(task, timeout=5)

    code = asyncio.run(main())
    assert code == 0
    assert _online_history(client)[-1][1] == "0"
    attributes = [p for t, p, _ in client.published if t == "outstation/ha_fake/status/online/attributes"]
    assert json.loads(attributes[-1])["reason"] == "shutdown"


def test_unit_template():
    text = UNIT.read_text(encoding="utf-8")
    assert "ExecStart=/usr/bin/python3 -m energy_node_common.ha %i --config /etc/energy-node/config.json" in text
    assert "Restart=on-failure" in text


def test_runner_devices_arg_overrides_config(tmp_path, capsys):
    config = write_config(tmp_path)
    write_devices(tmp_path, _values())
    override = tmp_path / "override" / "ha_fake_devices.json"
    override.parent.mkdir()
    override.write_text("{", encoding="utf-8")
    args = runner.parse_args(["fake", "--config", str(config), "--devices", str(override)])

    def no_client(**kwargs):
        raise AssertionError("MQTT client must not be built for an invalid devices file")

    code = asyncio.run(runner.run(args, client_factory=no_client))
    assert code == 2
    assert str(override) in capsys.readouterr().err


def test_runner_password_file_arg_overrides_config(tmp_path, capsys):
    config = write_config(tmp_path)
    write_devices(tmp_path, _values())
    missing = tmp_path / "no-such-password"
    args = runner.parse_args(["fake", "--config", str(config),
                              "--mqtt-password-file", str(missing)])

    def no_client(**kwargs):
        raise AssertionError("MQTT client must not be built without a readable password")

    code = asyncio.run(runner.run(args, client_factory=no_client))
    assert code == 2
    assert str(missing) in capsys.readouterr().err
