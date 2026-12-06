"""Finds names that a port imports from the energy_node_common.ha layer but the layer lacks."""

from __future__ import annotations

import ast
import importlib
import importlib.util
from pathlib import Path

LAYER = "energy_node_common.ha"


def missing_names(package: str) -> list[str]:
    """Missing layer names imported by an installed port package, e.g. ``const.NOT_THERE``."""
    spec = importlib.util.find_spec(package)
    if spec is None or not spec.submodule_search_locations:
        return []
    folder = Path(next(iter(spec.submodule_search_locations)))
    return missing_names_in_dir(folder)


def missing_names_in_dir(path: Path) -> list[str]:
    """Same as missing_names, for an unpacked port folder that is not installed."""
    found: set[str] = set()
    for source in sorted(Path(path).rglob("*.py")):
        tree = ast.parse(source.read_text(encoding="utf-8"), filename=str(source))
        for node in ast.walk(tree):
            if not isinstance(node, ast.ImportFrom) or node.level or not node.module:
                continue
            if node.module != LAYER and not node.module.startswith(LAYER + "."):
                continue
            rel = node.module[len(LAYER) + 1:]
            found.update(_check(rel, [alias.name for alias in node.names]))
    return sorted(found)


def _check(rel: str, names: list[str]) -> list[str]:
    full = f"{LAYER}.{rel}" if rel else LAYER
    try:
        module = importlib.import_module(full)
    except Exception:  # any failure to import the layer module counts as missing
        return [_label(rel, name) for name in names]
    missing = []
    for name in names:
        if hasattr(module, name):
            continue
        if not _is_submodule(f"{full}.{name}"):
            missing.append(_label(rel, name))
    return missing


def _is_submodule(full: str) -> bool:
    try:
        return importlib.util.find_spec(full) is not None
    except ImportError:  # the parent is a plain module, not a package
        return False


def _label(rel: str, name: str) -> str:
    return f"{rel}.{name}" if rel else name
