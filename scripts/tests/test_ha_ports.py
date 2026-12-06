"""Tests for scripts/bootstrap/lib/ha_ports.py (plan, config, record)."""
import hashlib
import importlib.util
import json
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "bootstrap" / "lib" / "ha_ports.py"
spec = importlib.util.spec_from_file_location("ha_ports", SCRIPT)
ha_ports = importlib.util.module_from_spec(spec)
sys.modules["ha_ports"] = ha_ports
spec.loader.exec_module(ha_ports)

PORT_WHEEL = "energy_node_ha_demo-1.0-py3-none-any.whl"
DEP_WHEEL = "dep_lib-1.0-py3-none-any.whl"
PORT_BYTES = b"port wheel bytes"
DEP_BYTES = b"dependency bytes"


def sha(data):
    return hashlib.sha256(data).hexdigest()


@pytest.fixture(autouse=True)
def layer_version(monkeypatch):
    # Die installierte energy-node-common-Version ist in Tests fest.
    monkeypatch.setattr(ha_ports, "installed_layer_version", lambda: "1.0")


def make_catalog(tmp_path, arches=("arm64",), requires_python=">=3.8", layer_min="0.0"):
    """Katalog Format 2 mit einem Port demo, Wheels liegen im ha-ports-Ordner."""
    ports_dir = tmp_path / "ha-ports"
    ports_dir.mkdir(exist_ok=True)
    (ports_dir / PORT_WHEEL).write_bytes(PORT_BYTES)
    (ports_dir / DEP_WHEEL).write_bytes(DEP_BYTES)
    dep = {"name": "dep-lib", "version": "1.0", "filename": DEP_WHEEL,
           "url": "https://example.invalid/" + DEP_WHEEL, "sha256": sha(DEP_BYTES)}
    catalog = {
        "format": 2,
        "tag": "ha-ports-test",
        "ha_version": "1.0",
        "layer": {"ref": "main", "layer_min": "1.0"},
        "ports": [{
            "domain": "demo",
            "package": "energy_node_ha_demo",
            "version": "1.0",
            "requires_python": requires_python,
            "layer_min": layer_min,
            "manifest": {"domain": "demo", "name": "Demo"},
            "schema": {"type": "array", "title": "Demo devices"},
            "wheel": {"filename": PORT_WHEEL, "url": "https://example.invalid/" + PORT_WHEEL,
                      "sha256": sha(PORT_BYTES)},
            "arches": {arch: [dict(dep)] for arch in arches},
        }],
    }
    (ports_dir / "catalog.json").write_text(json.dumps(catalog), encoding="utf-8")
    return ports_dir


def write_json(path, data):
    path.write_text(json.dumps(data), encoding="utf-8")
    return path


def run_plan(tmp_path, ports_dir, selection=("demo",), installed=None, arch="arm64", out=None):
    bundle = write_json(tmp_path / "bundle.json", {"arch": arch})
    sel_data = {"steps": []}
    if selection is not None:
        sel_data["ha_ports"] = list(selection)
    sel = write_json(tmp_path / "selection.json", sel_data)
    inst = write_json(tmp_path / "installed.json", installed or {"catalog_tag": "", "ports": {}})
    out = out or (tmp_path / "out")
    return ha_ports.main(["plan", str(ports_dir), str(bundle), str(sel), str(inst), str(out)]), out


def test_plan_install_new_port(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    code, out = run_plan(tmp_path, ports_dir)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\tdemo\t{PORT_WHEEL}\t1"]
    manifest = json.loads((out / "manifests" / "ha_demo.json").read_text(encoding="utf-8"))
    assert manifest == {"domain": "demo", "name": "Demo"}
    schema = json.loads((out / "schemas" / "ha_demo_devices.schema.json").read_text(encoding="utf-8"))
    assert schema == {"type": "array", "title": "Demo devices"}


def test_plan_unchanged_port(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, _ = run_plan(tmp_path, ports_dir, installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\tdemo\t{PORT_WHEEL}\t0"]


def test_plan_remove_deselected(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, _ = run_plan(tmp_path, ports_dir, selection=(), installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == ["remove\tdemo"]


def test_plan_missing_selection_field_means_none(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    code, _ = run_plan(tmp_path, ports_dir, selection=None)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out == ""


def test_plan_wrong_hash(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    (ports_dir / PORT_WHEEL).write_bytes(b"tampered")
    code, out = run_plan(tmp_path, ports_dir)
    captured = capsys.readouterr()
    assert code == 1
    assert f"FEHLER HA_PORT_WHEEL_INVALID {PORT_WHEEL}" in captured.err
    assert not out.exists() or list(out.iterdir()) == []


def test_plan_unknown_arch(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path, arches=("amd64",))
    code, out = run_plan(tmp_path, ports_dir, arch="arm64")
    captured = capsys.readouterr()
    assert code == 1
    assert "FEHLER HA_PORT_UNKNOWN demo" in captured.err
    assert not out.exists() or list(out.iterdir()) == []


def test_plan_python_too_old(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path, requires_python=">=9.0")
    code, out = run_plan(tmp_path, ports_dir)
    captured = capsys.readouterr()
    assert code == 1
    assert "FEHLER HA_PORT_PYTHON_TOO_OLD demo" in captured.err
    assert not out.exists() or list(out.iterdir()) == []


def test_plan_layer_too_old(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path, layer_min="99.0")
    code, out = run_plan(tmp_path, ports_dir)
    captured = capsys.readouterr()
    assert code == 1
    assert "FEHLER HA_PORT_LAYER_TOO_OLD demo" in captured.err
    assert not out.exists() or list(out.iterdir()) == []


def test_config_adds_section_once(tmp_path):
    original = {
        "services": {"mqtt": {"host": "localhost"}},
        "theme": {"accent": "#0af", "name": "Grün"},
    }
    src = write_json(tmp_path / "config.json", original)
    dst = tmp_path / "out.json"
    assert ha_ports.main(["config", str(src), str(dst), "demo"]) == 0
    assert ha_ports.main(["config", str(dst), str(dst), "demo"]) == 0
    result = json.loads(dst.read_text(encoding="utf-8"))
    assert result["services"]["ha_demo"] == {"service_id": "ha_demo"}
    assert sum(1 for k in result["services"] if k == "ha_demo") == 1
    assert result["services"]["mqtt"] == original["services"]["mqtt"]
    assert result["theme"] == original["theme"]
    assert "Grün" in dst.read_text(encoding="utf-8")


def test_record_writes_contract_shape(tmp_path):
    ports_dir = make_catalog(tmp_path)
    installed = tmp_path / "ha-ports-installed.json"
    assert ha_ports.main(["record", str(installed), str(ports_dir), "demo"]) == 0
    data = json.loads(installed.read_text(encoding="utf-8"))
    assert data == {
        "catalog_tag": "ha-ports-test",
        "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}},
    }
