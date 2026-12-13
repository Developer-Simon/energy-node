"""Finds names that a port imports from the energy_node_common.ha layer but the layer lacks.

This covers imported names, attributes of imported layer modules and members of
imported layer enums such as ``SensorDeviceClass.DATE``. Attributes of other
classes are not checked, instance attributes are not visible on the class.
"""

from __future__ import annotations

import ast
import importlib
import importlib.util
from collections import Counter
from enum import Enum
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
        found.update(_check_tree(tree))
    return sorted(found)


def _check_tree(tree: ast.AST) -> list[str]:
    missing: list[str] = []
    # alias -> (full module name, label prefix), only for modules of the layer
    aliases: dict[str, tuple[str, str]] = {}
    # alias -> (enum class of the layer, label prefix)
    enums: dict[str, tuple[type[Enum], str]] = {}
    shadowed = _shadowed_names(tree)
    for node in ast.walk(tree):
        if isinstance(node, ast.ImportFrom):
            if node.level or not node.module:
                continue
            if node.module != LAYER and not node.module.startswith(LAYER + "."):
                continue
            rel = node.module[len(LAYER) + 1:]
            missing.extend(_check(rel, [alias.name for alias in node.names]))
            for alias in node.names:
                key = alias.asname or alias.name
                if key in shadowed:
                    continue
                if _is_submodule(f"{_dotted(rel)}.{alias.name}"):
                    aliases[key] = (
                        f"{_dotted(rel)}.{alias.name}",
                        _label(rel, alias.name),
                    )
                    continue
                value = getattr(_module(_dotted(rel)), alias.name, None)
                if _is_enum(value):
                    enums[key] = (value, _label(rel, alias.name))
        elif isinstance(node, ast.Import):
            for alias in node.names:
                if alias.asname is None or (
                    alias.name != LAYER and not alias.name.startswith(LAYER + ".")
                ):
                    continue
                rel = alias.name[len(LAYER) + 1:]
                if _module(alias.name) is None:
                    missing.append(rel)
                elif alias.asname not in shadowed:
                    aliases[alias.asname] = (alias.name, rel)
    if aliases or enums:
        for node in ast.walk(tree):
            if not isinstance(node, ast.Attribute) or not isinstance(node.ctx, ast.Load):
                continue
            base = node.value
            if isinstance(base, ast.Name) and base.id in aliases:
                full, prefix = aliases[base.id]
                missing.extend(_check_attribute(full, prefix, node.attr))
            elif isinstance(base, ast.Name) and base.id in enums:
                missing.extend(_check_member(*enums[base.id], node.attr))
            elif (
                # module.EnumClass.MEMBER
                isinstance(base, ast.Attribute)
                and isinstance(base.value, ast.Name)
                and base.value.id in aliases
            ):
                full, prefix = aliases[base.value.id]
                value = getattr(_module(full), base.attr, None)
                if _is_enum(value):
                    label = f"{prefix}.{base.attr}" if prefix else base.attr
                    missing.extend(_check_member(value, label, node.attr))
    return missing


def _shadowed_names(tree: ast.AST) -> set[str]:
    """Names bound in the file by anything other than a single import of the alias."""
    bound: set[str] = set()
    imported: list[str] = []
    for node in ast.walk(tree):
        if isinstance(node, ast.Name) and isinstance(node.ctx, ast.Store):
            bound.add(node.id)
        elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef, ast.ClassDef)):
            bound.add(node.name)
        elif isinstance(node, ast.arg):
            bound.add(node.arg)
        elif isinstance(node, ast.ExceptHandler) and node.name:
            bound.add(node.name)
        elif isinstance(node, (ast.MatchAs, ast.MatchStar)) and node.name:
            bound.add(node.name)
        elif isinstance(node, ast.MatchMapping) and node.rest:
            bound.add(node.rest)
        elif isinstance(node, ast.Import):
            imported.extend(a.asname or a.name.split(".")[0] for a in node.names)
        elif isinstance(node, ast.ImportFrom):
            imported.extend(a.asname or a.name for a in node.names)
    counts = Counter(imported)
    return bound | {name for name, count in counts.items() if count > 1}


def _dotted(rel: str) -> str:
    return f"{LAYER}.{rel}" if rel else LAYER


def _check(rel: str, names: list[str]) -> list[str]:
    full = _dotted(rel)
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


def _check_attribute(full: str, prefix: str, attr: str) -> list[str]:
    label = f"{prefix}.{attr}" if prefix else attr
    module = _module(full)
    if module is None:
        return [prefix]
    if hasattr(module, attr) or _is_submodule(f"{full}.{attr}"):
        return []
    return [label]


def _is_enum(value) -> bool:
    return isinstance(value, type) and issubclass(value, Enum)


def _check_member(enum: type[Enum], prefix: str, attr: str) -> list[str]:
    return [] if hasattr(enum, attr) else [f"{prefix}.{attr}"]


def _module(full: str):
    try:
        return importlib.import_module(full)
    except Exception:  # the module is missing or fails to import
        return None


def _is_submodule(full: str) -> bool:
    try:
        return importlib.util.find_spec(full) is not None
    except ImportError:  # the parent is a plain module, not a package
        return False


def _label(rel: str, name: str) -> str:
    return f"{rel}.{name}" if rel else name
