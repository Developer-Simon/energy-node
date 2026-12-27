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


def _run_idle_then_add(tmp_path, monkeypatch, first_content):
    """Start the runner without a device, then save one while it waits."""
    monkeypatch.setattr(runner, "IDLE_RECHECK_S", 0.01)
    config = write_config(tmp_path)
    if first_content is not None:
        (tmp_path / "ha_fake_devices.json").write_text(first_content, encoding="utf-8")
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()

    def states():
        return [t for t, _, _ in client.published if t.startswith("ha_fake/")]

    async def main():
        task = asyncio.create_task(runner.run(args, client_factory=lambda **kw: client))
        await asyncio.sleep(0.1)
        assert not task.done(), "runner must wait for the first device"
        assert _online_history(client)[-1][1] == "1"
        assert not states()
        # A half written file must not end the wait.
        (tmp_path / "ha_fake_devices.json").write_text("[{", encoding="utf-8")
        await asyncio.sleep(0.05)
        assert not task.done(), "runner must survive a half written devices file"
        write_devices(tmp_path, _values())
        for _ in range(100):
            if states():
                break
            await asyncio.sleep(0.02)
        else:
            raise AssertionError("the new device was not started")
        os.kill(os.getpid(), signal.SIGTERM)
        return await asyncio.wait_for(task, timeout=5)

    assert asyncio.run(main()) == 0


def test_missing_devices_file_waits_for_first_device(tmp_path, monkeypatch):
    _run_idle_then_add(tmp_path, monkeypatch, None)


def test_empty_devices_list_waits_for_first_device(tmp_path, monkeypatch):
    _run_idle_then_add(tmp_path, monkeypatch, "[]\n")


def test_stop_while_waiting_for_a_device(tmp_path):
    config = write_config(tmp_path)
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()

    async def main():
        task = asyncio.create_task(runner.run(args, client_factory=lambda **kw: client))
        await asyncio.sleep(0.1)
        # Without the runner's handler SIGTERM would kill pytest itself.
        assert not task.done(), "runner must still be waiting"
        os.kill(os.getpid(), signal.SIGTERM)
        return await asyncio.wait_for(task, timeout=5)

    assert asyncio.run(main()) == 0
    assert _online_history(client)[-1][1] == "0"


def test_empty_devices_override_exit_2(tmp_path, capsys):
    # --devices is a systemd credential: a copy made at start, which never
    # changes. Only a restart can pick up a new device.
    config = write_config(tmp_path)
    override = tmp_path / "credential"
    override.write_text("[]", encoding="utf-8")
    args = runner.parse_args(["fake", "--config", str(config), "--devices", str(override)])

    def no_client(**kwargs):
        raise AssertionError("MQTT client must not be built without a device")

    code = asyncio.run(runner.run(args, client_factory=no_client))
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


def _heartbeats(client) -> list[dict]:
    return [json.loads(p) for t, p, _ in client.published if t == "outstation/ha_fake/settings/status"]


def _run_until_heartbeat(tmp_path, client):
    config = write_config(tmp_path)
    args = runner.parse_args(["fake", "--config", str(config)])

    async def main():
        task = asyncio.create_task(runner.run(args, client_factory=lambda **kw: client))
        for _ in range(100):
            if len(_heartbeats(client)) >= 2:
                break
            await asyncio.sleep(0.02)
        assert not task.done(), "runner must still be running"
        os.kill(os.getpid(), signal.SIGTERM)
        return await asyncio.wait_for(task, timeout=5)

    assert asyncio.run(main()) == 0


@pytest.mark.parametrize("devices", [True, False], ids=["running", "waiting"])
def test_heartbeat_tells_the_dashboard_the_service_runs(tmp_path, monkeypatch, devices):
    # The dashboard counts a service as running only with a fresh last_update
    # on settings/status.
    monkeypatch.setattr(runner, "HEARTBEAT_S", 0.01)
    if devices:
        write_devices(tmp_path, _values())
    client = FakeClient()
    _run_until_heartbeat(tmp_path, client)
    beats = _heartbeats(client)
    assert len(beats) >= 2, "heartbeat must repeat"
    assert beats[0]["runtime_status"] == "ok"
    assert beats[0]["last_update"] > 0


def test_no_heartbeat_when_setup_fails(tmp_path):
    # A restart loop must not look like a running service.
    config = write_config(tmp_path)
    write_devices(tmp_path, _values(fail=True))
    args = runner.parse_args(["fake", "--config", str(config)])
    client = FakeClient()
    assert asyncio.run(runner.run(args, client_factory=lambda **kw: client)) == 1
    assert _heartbeats(client) == []


def _write_ha_polling(tmp_path: Path, manifest_polling: dict | None, poll_interval_s: float | None):
    config = write_config(tmp_path)
    document = json.loads(config.read_text(encoding="utf-8"))
    entry = {"service_id": "ha_fake"}
    if poll_interval_s is not None:
        entry["poll_interval_s"] = poll_interval_s
    document["services"]["ha_fake"] = entry
    config.write_text(json.dumps(document), encoding="utf-8")
    manifest = {"service_id": "ha_fake", "unit": "ha_fake.service", "schema": "config.schema.json",
                "required": ["service_id"]}
    if manifest_polling is not None:
        manifest["poll_floor_s"] = 60
        manifest["polling"] = manifest_polling
    (tmp_path / "manifests" / "ha_fake.json").write_text(json.dumps(manifest), encoding="utf-8")
    write_devices(tmp_path, _values())
    return config


def _capture_run(monkeypatch):
    captured = []

    async def fake_run_integration(package, domain, record, client, base_topic, language="en",
                                   ready=None, polling=None):
        captured.append(polling)
        ready.set()

    monkeypatch.setattr(runner, "run_integration", fake_run_integration)
    return captured


def test_config_rate_and_manifest_build_the_policy(tmp_path, monkeypatch):
    config = _write_ha_polling(tmp_path, {"interval": {"default_s": 300, "targets": ["coordinator:*"]}}, 120)
    captured = _capture_run(monkeypatch)
    args = runner.parse_args(["fake", "--config", str(config)])
    code = asyncio.run(runner.run(args, client_factory=lambda **kw: FakeClient()))
    assert code == 0
    assert len(captured) == 1
    assert captured[0] is not None
    assert captured[0].seconds_for(object()) == 120


def test_no_polling_block_gives_no_policy(tmp_path, monkeypatch):
    config = _write_ha_polling(tmp_path, None, 120)
    captured = _capture_run(monkeypatch)
    args = runner.parse_args(["fake", "--config", str(config)])
    assert asyncio.run(runner.run(args, client_factory=lambda **kw: FakeClient())) == 0
    assert captured == [None]
