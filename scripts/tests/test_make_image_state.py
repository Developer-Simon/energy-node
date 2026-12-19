"""make_image_state.py: der Installationsstand, den das Container-Image mitbringt."""
import json
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(REPO / "scripts" / "build"))

import make_image_state  # noqa: E402


def build(tmp_path):
    assert make_image_state.main(["--repo", str(REPO), "--out", str(tmp_path), "--installed", "automation"]) == 0
    return json.loads((tmp_path / "installed-manifest.json").read_text(encoding="utf-8"))


def test_manifest_names_the_bundle_version_and_the_dashboard(tmp_path):
    manifest = build(tmp_path)
    assert manifest["version"] == "v" + (REPO / "dashboard/VERSION").read_text(encoding="utf-8").strip().lstrip("v")
    assert manifest["components"]["dashboard"].startswith("v")


def test_only_the_bundled_service_is_selected(tmp_path):
    manifest = build(tmp_path)
    selection = json.loads((tmp_path / "selection.json").read_text(encoding="utf-8"))["steps"]
    by_dir = {step["dir"]: step for step in manifest["steps"]}
    assert by_dir["automation"]["version"].startswith("v")
    assert selection[by_dir["automation"]["id"]] is True
    assert selection[by_dir["shelly"]["id"]] is False
    assert all(step["optional"] for step in manifest["steps"])


def test_changelog_history_is_written(tmp_path):
    manifest = build(tmp_path)
    assert (tmp_path / "changelog" / f"{manifest['version']}.json").is_file()
    assert (tmp_path / "changelog.json").is_file()
