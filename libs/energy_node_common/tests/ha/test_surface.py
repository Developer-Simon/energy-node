"""Tests fuer energy_node_common.ha.surface (fehlende Namen der Schicht).

Ausfuehren mit PYTHONPATH=libs/energy_node_common/src pytest libs/energy_node_common/tests/ha/test_surface.py
"""

from __future__ import annotations

import sys
import textwrap
from pathlib import Path

import pytest

from energy_node_common.ha import surface

PACKAGE = "energy_node_ha_surfacefake"


@pytest.fixture(autouse=True)
def clean_modules():
    def drop():
        for name in list(sys.modules):
            if name == PACKAGE or name.startswith(PACKAGE + "."):
                del sys.modules[name]

    drop()
    yield
    drop()


def make_package(root: Path, files: dict[str, str]) -> Path:
    package = root / PACKAGE
    package.mkdir(parents=True)
    (package / "__init__.py").write_text("", encoding="utf-8")
    for name, text in files.items():
        (package / name).write_text(textwrap.dedent(text), encoding="utf-8")
    return package


@pytest.fixture
def pkg(tmp_path, monkeypatch):
    monkeypatch.syspath_prepend(str(tmp_path))

    def install(files: dict[str, str]) -> Path:
        return make_package(tmp_path, files)

    return install


def test_missing_names_reports_absent_name(pkg):
    pkg({"sensor.py": "from energy_node_common.ha.const import NOT_THERE\n"})
    assert surface.missing_names(PACKAGE) == ["const.NOT_THERE"]


def test_missing_names_ignores_present(pkg):
    pkg({"sensor.py": "from energy_node_common.ha.const import CONF_NAME\n"})
    assert surface.missing_names(PACKAGE) == []


def test_missing_names_unknown_module(pkg):
    pkg({"sensor.py": "from energy_node_common.ha.nope import x, y\n"})
    assert surface.missing_names(PACKAGE) == ["nope.x", "nope.y"]


def test_missing_names_ignores_relative_imports(pkg):
    pkg({"sensor.py": "from .const import NOT_THERE\nfrom . import nothing\n"})
    assert surface.missing_names(PACKAGE) == []


def test_missing_names_sorted_and_unique(pkg):
    pkg(
        {
            "a.py": "from energy_node_common.ha.const import ZED, ALPHA\n",
            "b.py": "from energy_node_common.ha.const import ALPHA\n",
        }
    )
    assert surface.missing_names(PACKAGE) == ["const.ALPHA", "const.ZED"]


def test_missing_names_in_dir_reports_absent_name(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "from energy_node_common.ha.const import NOT_THERE\n", encoding="utf-8"
    )
    assert surface.missing_names_in_dir(folder) == ["const.NOT_THERE"]


def test_missing_names_in_dir_ignores_present(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "from energy_node_common.ha.const import CONF_NAME\n", encoding="utf-8"
    )
    assert surface.missing_names_in_dir(folder) == []


def test_missing_names_import_as_attribute(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "import energy_node_common.ha.util.dt as dt_util\n"
        "dt_util.NOT_THERE()\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == ["util.dt.NOT_THERE"]


def test_missing_names_from_package_import_module(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "from energy_node_common.ha import const\n"
        "print(const.NOT_THERE)\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == ["const.NOT_THERE"]


def test_missing_names_import_as_unknown_module(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "import energy_node_common.ha.nope as nope_mod\n"
        "nope_mod.x()\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == ["nope"]


def test_missing_names_import_as_present_attribute_ok(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "import energy_node_common.ha.const as c\n"
        "print(c.CONF_NAME)\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == []


def test_missing_names_import_layer_as_alias(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "import energy_node_common.ha as ha\n"
        "ha.NOT_THERE()\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == ["NOT_THERE"]


def test_missing_names_shadowed_alias_skipped(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "import energy_node_common.ha.const as c\n"
        "def run(c):\n"
        "    return c.NOT_THERE\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == []


def test_missing_names_store_context_ignored(tmp_path):
    folder = tmp_path / "port"
    folder.mkdir()
    (folder / "sensor.py").write_text(
        "from energy_node_common.ha import const\n"
        "const.NOT_THERE = 1\n",
        encoding="utf-8",
    )
    assert surface.missing_names_in_dir(folder) == []


def test_missing_names_reports_absent_enum_member(pkg):
    pkg({"sensor.py": """
        from energy_node_common.ha.components.sensor import SensorDeviceClass

        def pick():
            return SensorDeviceClass.NOT_THERE, SensorDeviceClass.POWER
        """})
    assert surface.missing_names(PACKAGE) == ["components.sensor.SensorDeviceClass.NOT_THERE"]


def test_missing_names_reports_enum_member_behind_alias(pkg):
    pkg({"sensor.py": """
        from energy_node_common.ha import const
        from energy_node_common.ha.const import UnitOfPower as Power

        def pick():
            return const.UnitOfPower.NOPE, Power.GONE, Power.WATT, Power.__members__
        """})
    assert surface.missing_names(PACKAGE) == [
        "const.UnitOfPower.GONE", "const.UnitOfPower.NOPE"]


def test_missing_names_ignores_attributes_of_other_classes(pkg):
    # Instance attributes of normal classes are not visible on the class.
    pkg({"sensor.py": """
        from energy_node_common.ha.config_entries import ConfigEntry

        def pick():
            return ConfigEntry.runtime_data_of_an_instance
        """})
    assert surface.missing_names(PACKAGE) == []
