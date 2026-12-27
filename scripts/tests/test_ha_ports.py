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


def run_plan(tmp_path, ports_dir, selection=("demo",), installed=None, arch="arm64", out=None,
             expert=None):
    bundle = write_json(tmp_path / "bundle.json", {"arch": arch})
    sel_data = {"steps": []}
    if selection is not None:
        sel_data["ha_ports"] = list(selection)
    if expert is not None:
        sel_data["ha_ports_expert"] = list(expert)
    sel = write_json(tmp_path / "selection.json", sel_data)
    inst = write_json(tmp_path / "installed.json", installed or {"catalog_tag": "", "ports": {}})
    out = out or (tmp_path / "out")
    return ha_ports.main(["plan", str(ports_dir), str(bundle), str(sel), str(inst), str(out)]), out


def test_plan_install_new_port(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    code, out = run_plan(tmp_path, ports_dir)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\tdemo\t{PORT_WHEEL}\t1\t0\t0\tha"]
    manifest = json.loads((out / "manifests" / "ha_demo.json").read_text(encoding="utf-8"))
    assert manifest == {"domain": "demo", "name": "Demo", "unit": "energy-node-ha@demo.service"}
    schema = json.loads((out / "schemas" / "ha_demo_devices.schema.json").read_text(encoding="utf-8"))
    assert schema == {"type": "array", "title": "Demo devices"}


def test_plan_unchanged_port(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, _ = run_plan(tmp_path, ports_dir, installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\tdemo\t{PORT_WHEEL}\t0\t0\t0\tha"]


def test_plan_remove_deselected(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, _ = run_plan(tmp_path, ports_dir, selection=(), installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == ["remove\tdemo\tha"]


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
        "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES),
                           "unit": "energy-node-ha@demo.service"}},
    }


def edit_catalog(ports_dir, mutate):
    path = ports_dir / "catalog.json"
    catalog = json.loads(path.read_text(encoding="utf-8"))
    mutate(catalog)
    path.write_text(json.dumps(catalog), encoding="utf-8")


def assert_plan_error(tmp_path, capsys, expected, **kwargs):
    ports_dir = kwargs.pop("ports_dir")
    code, out = run_plan(tmp_path, ports_dir, **kwargs)
    captured = capsys.readouterr()
    assert code == 1, captured.err
    assert expected in captured.err
    assert "Traceback" not in captured.err
    assert not out.exists() or list(out.iterdir()) == []


@pytest.mark.parametrize("bad", ["Demo", "de-mo", "", "x" * 41, "a/b"])
def test_plan_rejects_bad_selected_domain(tmp_path, capsys, bad):
    ports_dir = make_catalog(tmp_path)
    assert_plan_error(tmp_path, capsys, f"FEHLER HA_PORT_UNKNOWN {bad}",
                      ports_dir=ports_dir, selection=(bad,))


def test_plan_rejects_bad_installed_domain(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    installed = {"catalog_tag": "", "ports": {"../evil": {"version": "1.0", "wheel_sha256": "x"}}}
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_UNKNOWN ../evil",
                      ports_dir=ports_dir, selection=(), installed=installed)


def test_plan_rejects_bad_catalog_domain(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    edit_catalog(ports_dir, lambda c: c["ports"][0].update(domain="Demo"))
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_UNKNOWN Demo", ports_dir=ports_dir)


@pytest.mark.parametrize("bad", [".", "..", "", "sub/wheel.whl", "sub\\wheel.whl"])
def test_plan_rejects_bad_wheel_filename(tmp_path, capsys, bad):
    ports_dir = make_catalog(tmp_path)
    edit_catalog(ports_dir, lambda c: c["ports"][0]["wheel"].update(filename=bad))
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_WHEEL_INVALID", ports_dir=ports_dir)


@pytest.mark.parametrize("mutate", [
    lambda p: p.pop("requires_python"),
    lambda p: p.update(requires_python=">>=bad"),
    lambda p: p.update(layer_min="not a version"),
    lambda p: p.pop("wheel"),
    lambda p: p.update(arches="arm64"),
])
def test_plan_reports_malformed_catalog(tmp_path, capsys, mutate):
    ports_dir = make_catalog(tmp_path)
    edit_catalog(ports_dir, lambda c: mutate(c["ports"][0]))
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORTS_CATALOG_INVALID", ports_dir=ports_dir)


@pytest.mark.parametrize("value", ["demo", [1], [None], None])
def test_plan_selection_must_be_list_of_strings(tmp_path, capsys, value):
    ports_dir = make_catalog(tmp_path)
    write_json(tmp_path / "selection.json", {"ha_ports": value})
    bundle = write_json(tmp_path / "bundle.json", {"arch": "arm64"})
    inst = write_json(tmp_path / "installed.json", {"catalog_tag": "", "ports": {}})
    out = tmp_path / "out"
    code = ha_ports.main(["plan", str(ports_dir), str(bundle), str(tmp_path / "selection.json"),
                          str(inst), str(out)])
    captured = capsys.readouterr()
    assert code == 1
    assert "FEHLER HA_PORT_UNKNOWN" in captured.err
    assert not out.exists()


def test_plan_compares_sha_case_insensitively(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    edit_catalog(ports_dir, lambda c: c["ports"][0]["wheel"].update(sha256=sha(PORT_BYTES).upper()))
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, _ = run_plan(tmp_path, ports_dir, installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\tdemo\t{PORT_WHEEL}\t0\t0\t0\tha"]


def test_config_null_services_becomes_object(tmp_path):
    src = write_json(tmp_path / "config.json", {"services": None})
    dst = tmp_path / "out.json"
    assert ha_ports.main(["config", str(src), str(dst), "demo"]) == 0
    result = json.loads(dst.read_text(encoding="utf-8"))
    assert result["services"] == {"ha_demo": {"service_id": "ha_demo"}}


@pytest.mark.parametrize("services", ["text", [1], 3])
def test_config_rejects_non_object_services(tmp_path, capsys, services):
    src = write_json(tmp_path / "config.json", {"services": services})
    dst = tmp_path / "out.json"
    assert ha_ports.main(["config", str(src), str(dst), "demo"]) == 1
    assert "FEHLER HA_PORTS_CONFIG_INVALID" in capsys.readouterr().err
    assert not dst.exists()


def test_config_rejects_bad_domain(tmp_path, capsys):
    src = write_json(tmp_path / "config.json", {"services": {}})
    dst = tmp_path / "out.json"
    assert ha_ports.main(["config", str(src), str(dst), "Bad-Name"]) == 1
    assert "FEHLER HA_PORT_UNKNOWN Bad-Name" in capsys.readouterr().err
    assert not dst.exists()


def test_plan_remove_without_catalog(tmp_path, capsys):
    # Abwahl ohne ha-ports/-Ordner: nur remove-Zeilen aus dem installierten Stand.
    missing = tmp_path / "ha-ports"
    installed = {"catalog_tag": "ha-ports-test",
                 "ports": {"demo": {"version": "1.0", "wheel_sha256": sha(PORT_BYTES)}}}
    code, out = run_plan(tmp_path, missing, selection=(), installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == ["remove\tdemo\tha"]
    assert not out.exists()


def test_record_empty_without_catalog(tmp_path):
    # Keine Ports mehr: record schreibt den leeren Stand, auch ohne Katalog.
    missing = tmp_path / "ha-ports"
    installed = tmp_path / "ha-ports-installed.json"
    assert ha_ports.main(["record", str(installed), str(missing)]) == 0
    assert json.loads(installed.read_text(encoding="utf-8")) == {"catalog_tag": "", "ports": {}}


# Expertenports: ohne signierten Katalog, Ablage unter expert/<domain>/.
EXPERT_BYTES = b"expert wheel bytes"
EXPERT_DEP_BYTES = b"expert dependency bytes"
EXPERT_DEVICES = b'[{"name": "demo device"}]'


def make_expert(tmp_path, domain="xpert", source=None):
    ports_dir = tmp_path / "ha-ports"
    base = ports_dir / "expert" / domain
    base.mkdir(parents=True, exist_ok=True)
    wheel = f"energy_node_ha_{domain}-1.0-py3-none-any.whl"
    dep = f"{domain}_dep-1.0-py3-none-any.whl"
    (base / wheel).write_bytes(EXPERT_BYTES)
    (base / dep).write_bytes(EXPERT_DEP_BYTES)
    port = {
        "format": 1, "expert": True, "domain": domain, "version": "1.0", "ha_version": "1.0",
        "requires_python": ">=3.8", "layer_min": "0.0",
        "wheel": {"filename": wheel, "sha256": sha(EXPERT_BYTES)},
        "deps": [{"filename": dep, "sha256": sha(EXPERT_DEP_BYTES)}],
        "manifest": {"domain": domain, "name": "Xpert", "ha_port": {"expert": True}},
        "devices_sha256": sha(EXPERT_DEVICES),
        "built": {"python": "3.12.8", "builder": "test", "arch": "arm64"},
    }
    if source is not None:
        port["source"] = source
    (base / "port.json").write_text(json.dumps(port), encoding="utf-8")
    return ports_dir, wheel


def expert_installed(domain, devices_sha):
    entry = {"version": "1.0", "wheel_sha256": sha(EXPERT_BYTES), "expert": True,
             "smoke": "ok", "devices_sha256": devices_sha}
    return {"catalog_tag": "", "ports": {domain: entry}}


def test_plan_expert_only_needs_no_catalog(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path)
    code, out = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t1\t1\t1\tha"]
    manifest = json.loads((out / "manifests" / "ha_xpert.json").read_text(encoding="utf-8"))
    assert manifest["ha_port"] == {"expert": True}
    assert not (out / "schemas" / "ha_xpert_devices.schema.json").exists()


def test_plan_conflict_both_lists(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    make_expert(tmp_path, domain="demo")
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_CONFLICT demo",
                      ports_dir=ports_dir, selection=("demo",), expert=("demo",))


def test_plan_expert_bad_hash(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path)
    (ports_dir / "expert" / "xpert" / wheel).write_bytes(b"tampered")
    assert_plan_error(tmp_path, capsys, f"FEHLER HA_PORT_WHEEL_INVALID {wheel}",
                      ports_dir=ports_dir, selection=(), expert=("xpert",))


def test_plan_expert_devices_changed(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path)
    (ports_dir / "expert" / "xpert" / "devices.json").write_bytes(EXPERT_DEVICES)
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",),
                       installed=expert_installed("xpert", "0" * 64))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t0\t1\t1\tha"]


def test_plan_expert_devices_unchanged_keeps_node_file(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path)
    (ports_dir / "expert" / "xpert" / "devices.json").write_bytes(EXPERT_DEVICES)
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",),
                       installed=expert_installed("xpert", sha(EXPERT_DEVICES)))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t0\t1\t0\tha"]


def test_plan_expert_devices_missing_on_node(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path)
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",),
                       installed=expert_installed("xpert", sha(EXPERT_DEVICES)))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t0\t1\t1\tha"]


@pytest.mark.parametrize("mutate", [
    lambda p: p.update(format=2),
    lambda p: p.update(expert=False),
    lambda p: p.update(domain="other"),
    lambda p: p.pop("devices_sha256"),
    lambda p: p.pop("built"),
    lambda p: p["manifest"].pop("ha_port"),
])
def test_plan_expert_invalid_port_json(tmp_path, capsys, mutate):
    ports_dir, _ = make_expert(tmp_path)
    path = ports_dir / "expert" / "xpert" / "port.json"
    port = json.loads(path.read_text(encoding="utf-8"))
    mutate(port)
    path.write_text(json.dumps(port), encoding="utf-8")
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_EXPERT_INVALID xpert",
                      ports_dir=ports_dir, selection=(), expert=("xpert",))


def test_record_expert_fields(tmp_path):
    ports_dir, _ = make_expert(tmp_path)
    installed = tmp_path / "ha-ports-installed.json"
    assert ha_ports.main(["record", str(installed), str(ports_dir), "xpert",
                          "--smoke", "xpert=network"]) == 0
    data = json.loads(installed.read_text(encoding="utf-8"))
    assert data == {
        "catalog_tag": "",
        "ports": {"xpert": {"version": "1.0", "wheel_sha256": sha(EXPERT_BYTES), "expert": True,
                            "smoke": "network", "devices_sha256": sha(EXPERT_DEVICES),
                            "unit": "energy-node-ha@xpert.service", "deps_sha256": [sha(EXPERT_DEP_BYTES)]}},
    }


def test_record_expert_rejects_bad_smoke(tmp_path, capsys):
    ports_dir, _ = make_expert(tmp_path)
    installed = tmp_path / "ha-ports-installed.json"
    assert ha_ports.main(["record", str(installed), str(ports_dir), "xpert",
                          "--smoke", "xpert=maybe"]) == 1
    assert "FEHLER HA_PORTS_STATE_FAILED" in capsys.readouterr().err
    assert not installed.exists()


HACS_SOURCE = {"kind": "hacs", "repo": "owner/name", "listed": True, "ref": "v1.2.0",
               "commit": "a" * 40, "release": True, "archive_sha256": "b" * 64, "license": "MIT"}


def test_plan_hacs_source_valid(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path, source=HACS_SOURCE)
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t1\t1\t1\tha-hacs"]


@pytest.mark.parametrize("repo", ["owner", "owner/name/extra", "own er/name", "owner/na#me", ""])
def test_plan_hacs_source_bad_repo(tmp_path, capsys, repo):
    ports_dir, _ = make_expert(tmp_path, source={**HACS_SOURCE, "repo": repo})
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_EXPERT_INVALID xpert",
                      ports_dir=ports_dir, selection=(), expert=("xpert",))


@pytest.mark.parametrize("commit", ["a" * 39, "a" * 41, "g" * 40, "", None])
def test_plan_hacs_source_bad_commit(tmp_path, capsys, commit):
    ports_dir, _ = make_expert(tmp_path, source={**HACS_SOURCE, "commit": commit})
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_EXPERT_INVALID xpert",
                      ports_dir=ports_dir, selection=(), expert=("xpert",))


def test_plan_hacs_source_bad_kind(tmp_path, capsys):
    ports_dir, _ = make_expert(tmp_path, source={**HACS_SOURCE, "kind": "github"})
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_EXPERT_INVALID xpert",
                      ports_dir=ports_dir, selection=(), expert=("xpert",))


def test_plan_unit_column(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    _, xpert_wheel = make_expert(tmp_path, domain="xpert")
    _, hx_wheel = make_expert(tmp_path, domain="hx", source=HACS_SOURCE)
    code, _ = run_plan(tmp_path, ports_dir, selection=("demo",), expert=("hx", "xpert"))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [
        f"install\tdemo\t{PORT_WHEEL}\t1\t0\t0\tha",
        f"install\thx\texpert/hx/{hx_wheel}\t1\t1\t1\tha-hacs",
        f"install\txpert\texpert/xpert/{xpert_wheel}\t1\t1\t1\tha",
    ]


def test_plan_changed_on_dep_hash(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path, source=HACS_SOURCE)
    (ports_dir / "expert" / "xpert" / "devices.json").write_bytes(EXPERT_DEVICES)
    installed = expert_installed("xpert", sha(EXPERT_DEVICES))
    installed["ports"]["xpert"].update(unit="energy-node-ha-hacs@xpert.service", source=HACS_SOURCE,
                                       deps_sha256=["0" * 64])
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",), installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t1\t1\t0\tha-hacs"]

    installed["ports"]["xpert"]["deps_sha256"] = [sha(EXPERT_DEP_BYTES)]
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",), installed=installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [f"install\txpert\texpert/xpert/{wheel}\t0\t1\t0\tha-hacs"]


def test_record_unit_and_source(tmp_path):
    ports_dir, _ = make_expert(tmp_path, source=HACS_SOURCE)
    installed = tmp_path / "ha-ports-installed.json"
    assert ha_ports.main(["record", str(installed), str(ports_dir), "xpert",
                          "--smoke", "xpert=ok"]) == 0
    entry = json.loads(installed.read_text(encoding="utf-8"))["ports"]["xpert"]
    assert entry["unit"] == "energy-node-ha-hacs@xpert.service"
    assert entry["source"] == HACS_SOURCE
    assert entry["deps_sha256"] == [sha(EXPERT_DEP_BYTES)]


def test_plan_manifest_carries_unit(tmp_path, capsys):
    ports_dir = make_catalog(tmp_path)
    _, hx_wheel = make_expert(tmp_path, domain="hx", source=HACS_SOURCE)
    _, core_wheel = make_expert(tmp_path, domain="core")
    code, out = run_plan(tmp_path, ports_dir, selection=("demo",), expert=("hx", "core"))
    captured = capsys.readouterr()
    assert code == 0, captured.err
    units = {}
    for domain in ("demo", "hx", "core"):
        manifest = json.loads((out / "manifests" / f"ha_{domain}.json").read_text(encoding="utf-8"))
        units[domain] = manifest["unit"]
    assert units == {
        "demo": "energy-node-ha@demo.service",
        "hx": "energy-node-ha-hacs@hx.service",
        "core": "energy-node-ha@core.service",
    }


def test_plan_reports_old_unit(tmp_path, capsys):
    ports_dir, wheel = make_expert(tmp_path, source=HACS_SOURCE)
    (ports_dir / "expert" / "xpert" / "devices.json").write_bytes(EXPERT_DEVICES)
    hacs_installed = expert_installed("xpert", sha(EXPERT_DEVICES))
    hacs_installed["ports"]["xpert"]["unit"] = "energy-node-ha-hacs@xpert.service"

    # Abwahl eines HACS-Ports: die alte Unit-Art steht in der remove-Zeile.
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=(), installed=hacs_installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == ["remove\txpert\tha-hacs"]

    # Ohne Unit-Feld im Stand gilt ha: Wechsel von Core-Expertenport zu HACS.
    core_installed = expert_installed("xpert", sha(EXPERT_DEVICES))
    code, _ = run_plan(tmp_path, ports_dir, selection=(), expert=("xpert",), installed=core_installed)
    captured = capsys.readouterr()
    assert code == 0, captured.err
    assert captured.out.splitlines() == [
        "oldunit\txpert\tha",
        f"install\txpert\texpert/xpert/{wheel}\t1\t1\t0\tha-hacs",
    ]

    # Wechsel von HACS zurueck zu Core-Expertenport.
    (ports_dir / "expert" / "xpert" / "port.json").write_text(
        json.dumps({**json.loads((ports_dir / "expert" / "xpert" / "port.json").read_text(encoding="utf-8")),
                    "source": None}), encoding="utf-8")
    assert_plan_error(tmp_path, capsys, "FEHLER HA_PORT_EXPERT_INVALID xpert",
                      ports_dir=ports_dir, selection=(), expert=("xpert",), installed=hacs_installed,
                      out=tmp_path / "out-bad")


# Echte Angaben aus Katalog und Node: Post-Releases beim Port, Vorabversionen bei
# der Schicht, im Katalog "0.6.1-pre.3", installiert "0.6.1rc3".
@pytest.mark.parametrize("installed, layer_min, ok", [
    ("0.6.1rc3", "0.6.1-pre.3", True),
    ("0.6.1", "0.6.1-pre.3", True),
    ("0.6.1rc2", "0.6.1-pre.3", False),
    ("0.6.0", "0.6.1-pre.3", False),
    ("0.6.1.dev0", "0.6.1-pre.3", False),
    ("0.6.1.post1", "0.6.1", True),
])
def test_plan_real_world_versions(tmp_path, capsys, monkeypatch, installed, layer_min, ok):
    monkeypatch.setattr(ha_ports, "installed_layer_version", lambda: installed)
    ports_dir = make_catalog(tmp_path, layer_min=layer_min)
    catalog = json.loads((ports_dir / "catalog.json").read_text(encoding="utf-8"))
    catalog["ports"][0]["version"] = "2026.12.0.post1"
    write_json(ports_dir / "catalog.json", catalog)
    code, _ = run_plan(tmp_path, ports_dir)
    err = capsys.readouterr().err
    if ok:
        assert code == 0, err
    else:
        assert code == 1
        assert "HA_PORT_LAYER_TOO_OLD" in err


def test_version_accepts_the_local_part_of_hacs_ports():
    # Ein HACS-Port traegt seinen Commit als lokalen Teil der Version (PEP 440).
    assert ha_ports.Version("0.0.0+hacs.e91f107ee03b")
    with pytest.raises(ha_ports.InvalidVersion):
        ha_ports.Version("0.0.0+hacs;rm")


# --- Vorgaben der Abrufraten in services.ha_<domain> (config --manifests) ----

POLLING_BOTH = {
    "poll_floor_s": 60,
    "polling": {
        "interval": {"default_s": 300, "targets": ["coordinator:*"]},
        "diagnostic": {"default_multiplier": 12, "targets": ["coordinator:*"]},
    },
}
POLLING_INTERVAL_ONLY = {
    "poll_floor_s": 60,
    "polling": {"interval": {"default_s": 300, "targets": ["coordinator:*"]}},
}


def polling_setup(tmp_path, services, manifests, domains=("demo",)):
    """manifests: Dict domain -> Manifest. Liefert (src, dst, manifests_dir)."""
    manifests_dir = tmp_path / "manifests"
    manifests_dir.mkdir(exist_ok=True)
    for domain, manifest in manifests.items():
        write_json(manifests_dir / f"ha_{domain}.json", {"domain": domain, **manifest})
    src = write_json(tmp_path / "config.json", {"services": services})
    dst = tmp_path / "out.json"
    return src, dst, manifests_dir


def run_config_manifests(src, dst, manifests_dir, domains):
    return ha_ports.main(["config", "--manifests", str(manifests_dir), str(src), str(dst), *domains])


def read_services(path):
    return json.loads(Path(path).read_text(encoding="utf-8"))["services"]


def test_config_both_blocks_add_both_defaults(tmp_path, capsys):
    src, dst, mdir = polling_setup(tmp_path, {}, {"demo": POLLING_BOTH})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    assert read_services(dst)["ha_demo"] == {
        "service_id": "ha_demo", "poll_interval_s": 300, "diagnostic_poll_multiplier": 12}
    assert capsys.readouterr().out.splitlines() == ["demo"]


def test_config_interval_only_adds_interval_and_drops_multiplier(tmp_path, capsys):
    services = {"ha_demo": {"service_id": "ha_demo", "diagnostic_poll_multiplier": 5}}
    src, dst, mdir = polling_setup(tmp_path, services, {"demo": POLLING_INTERVAL_ONLY})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    section = read_services(dst)["ha_demo"]
    assert section == {"service_id": "ha_demo", "poll_interval_s": 300}
    assert capsys.readouterr().out.splitlines() == ["demo"]


def test_config_without_polling_drops_both_fields(tmp_path, capsys):
    services = {"ha_demo": {"service_id": "ha_demo", "poll_interval_s": 600,
                            "diagnostic_poll_multiplier": 3}}
    src, dst, mdir = polling_setup(tmp_path, services, {"demo": {"domain": "demo"}})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    assert read_services(dst)["ha_demo"] == {"service_id": "ha_demo"}
    assert capsys.readouterr().out.splitlines() == ["demo"]


def test_config_keeps_user_value_when_default_differs(tmp_path, capsys):
    services = {"ha_demo": {"service_id": "ha_demo", "poll_interval_s": 1800}}
    src, dst, mdir = polling_setup(tmp_path, services, {"demo": POLLING_BOTH})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    section = read_services(dst)["ha_demo"]
    assert section["poll_interval_s"] == 1800
    assert section["diagnostic_poll_multiplier"] == 12
    assert capsys.readouterr().out.splitlines() == ["demo"]


def test_config_user_values_with_matching_defaults_report_nothing(tmp_path, capsys):
    services = {"ha_demo": {"service_id": "ha_demo", "poll_interval_s": 1800,
                            "diagnostic_poll_multiplier": 6}}
    src, dst, mdir = polling_setup(tmp_path, services, {"demo": POLLING_BOTH})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    assert read_services(dst)["ha_demo"]["poll_interval_s"] == 1800
    assert read_services(dst)["ha_demo"]["diagnostic_poll_multiplier"] == 6
    assert capsys.readouterr().out == ""


def test_config_unchanged_section_is_not_reported(tmp_path, capsys):
    services = {
        "ha_demo": {"service_id": "ha_demo", "poll_interval_s": 300,
                    "diagnostic_poll_multiplier": 12},
        "ha_other": {"service_id": "ha_other"},
    }
    manifests = {"demo": POLLING_BOTH, "other": POLLING_BOTH}
    src, dst, mdir = polling_setup(tmp_path, services, manifests)
    assert run_config_manifests(src, dst, mdir, ["demo", "other"]) == 0
    assert capsys.readouterr().out.splitlines() == ["other"]


def test_config_second_run_reports_nothing(tmp_path, capsys):
    src, dst, mdir = polling_setup(tmp_path, {}, {"demo": POLLING_BOTH})
    assert run_config_manifests(src, dst, mdir, ["demo"]) == 0
    capsys.readouterr()
    assert run_config_manifests(dst, dst, mdir, ["demo"]) == 0
    assert capsys.readouterr().out == ""


def test_config_reports_sorted_domains(tmp_path, capsys):
    src, dst, mdir = polling_setup(
        tmp_path, {}, {"zeta": POLLING_BOTH, "alpha": POLLING_BOTH})
    assert run_config_manifests(src, dst, mdir, ["zeta", "alpha"]) == 0
    assert capsys.readouterr().out.splitlines() == ["alpha", "zeta"]


def test_config_without_manifests_keeps_old_output(tmp_path, capsys):
    src = write_json(tmp_path / "config.json", {"services": {"ha_demo": {"service_id": "ha_demo"}}})
    dst = tmp_path / "out.json"
    assert ha_ports.main(["config", str(src), str(dst), "demo"]) == 0
    assert capsys.readouterr().out == ""
    assert read_services(dst)["ha_demo"] == {"service_id": "ha_demo"}
