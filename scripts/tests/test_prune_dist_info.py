"""Tests for scripts/bootstrap/lib/prune_dist_info.py."""
import importlib.util
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "bootstrap" / "lib" / "prune_dist_info.py"
spec = importlib.util.spec_from_file_location("prune_dist_info", SCRIPT)
prune_dist_info = importlib.util.module_from_spec(spec)
spec.loader.exec_module(prune_dist_info)

WHEEL = "/b/wheels/energy_node_common-0.6.1rc3-py3-none-any.whl"


def make(site, *names):
    for name in names:
        (site / name).mkdir(parents=True)
        (site / name / "METADATA").write_text("x", encoding="utf-8")


def names(site):
    return sorted(p.name for p in site.iterdir())


def test_removes_old_versions_of_own_package(tmp_path):
    make(tmp_path, "energy_node_common-0.6.0.dist-info", "energy_node_common-0.6.1rc3.dist-info",
         "energy_node_common", "requests-1.0.dist-info", "requests-2.0.dist-info")
    prune_dist_info.prune([WHEEL, "/b/wheels/requests-2.0-py3-none-any.whl"], [str(tmp_path)])
    assert names(tmp_path) == ["energy_node_common", "energy_node_common-0.6.1rc3.dist-info",
                               "requests-1.0.dist-info", "requests-2.0.dist-info"]


def test_keeps_everything_without_the_new_version(tmp_path):
    make(tmp_path, "energy_node_common-0.6.0.dist-info")
    prune_dist_info.prune([WHEEL], [str(tmp_path), str(tmp_path / "missing")])
    assert names(tmp_path) == ["energy_node_common-0.6.0.dist-info"]
