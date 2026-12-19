#!/usr/bin/env python3
"""Baut den Installationsstand, den das Container-Image mitbringt.

Ein Pi bekommt installed-manifest.json, selection.json und den Changelog vom
Bootstrap. Im Container gibt es keinen Bootstrap, ohne diese Dateien bleiben
die Versionsseite und die Touren unter "Neu erkunden" leer.

    scripts/build/make_image_state.py --repo <repo> --out <verzeichnis> \\
        --installed <dienstverzeichnis> [--installed ...]

Ohne .git (Docker-Kontext) entsteht eine einzige Changelog-Datei mit allen
Releases bis zur Version des Dashboards.
"""
import argparse
import datetime
import json
import sys
from pathlib import Path

import make_changelog_json


def manifest_and_selection(repo, installed):
    table = json.loads((repo / "scripts/version/components.json").read_text(encoding="utf-8"))
    components, steps, selection = {}, [], {}
    for row in table["components"]:
        if not row["bundle"]:
            continue
        version = make_changelog_json.read_version(repo / row["version_file"])
        kind, _, directory = row["id"].partition(":")
        if kind != "service":
            components[row["id"]] = version
            continue
        step = {"id": f"image-{directory}", "optional": True, "dir": directory, "version": version}
        steps.append(step)
        selection[step["id"]] = directory in installed
    manifest = {
        "version": make_changelog_json.read_version(repo / "dashboard/VERSION"),
        "built_at": datetime.datetime.now().astimezone().isoformat(timespec="seconds"),
        "components": components,
        "steps": steps,
    }
    return manifest, {"steps": selection}


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--repo", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--installed", action="append", default=[], help="Dienstverzeichnis, das im Image steckt")
    args = parser.parse_args(argv)
    repo, out = Path(args.repo), Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    manifest, selection = manifest_and_selection(repo, set(args.installed))
    make_changelog_json.write_json(out / "installed-manifest.json", manifest)
    make_changelog_json.write_json(out / "selection.json", selection)
    return make_changelog_json.main([
        "--repo", str(repo), "--out", str(out / "changelog.json"), "--out-dir", str(out / "changelog"),
        "--bundle-version", manifest["version"], "--image-ref", manifest["version"],
    ])


if __name__ == "__main__":
    sys.exit(main())
