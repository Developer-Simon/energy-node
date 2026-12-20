"""Tests for scripts/ci/detect_changes.py (Regeltabelle der feineren CI-Erkennung)."""
import importlib.util
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "ci" / "detect_changes.py"
spec = importlib.util.spec_from_file_location("detect_changes", SCRIPT)
detect_changes = importlib.util.module_from_spec(spec)
spec.loader.exec_module(detect_changes)

AREAS = detect_changes.AREAS
detect = detect_changes.detect
areas_for = detect_changes.areas_for

CASES = [
    ("README.md", set()),
    ("dashboard/VERSION", set()),
    ("changelog/highlights/196.json", set()),
    ("docs/images/device-icons/battery.svg", {"vendored"}),
    ("docs/_data/nav.yml", {"docs_scripts"}),
    ("scripts/docs/build.py", {"docs_scripts"}),
    ("docs/images/ha/screenshot.png", set()),
    ("integrations/homeassistant/custom_components/battery_soc/battery_soc_core/tuning.py", {"vendored"}),
    ("integrations/homeassistant/custom_components/battery_soc/energy_node_messages.py", {"vendored"}),
    ("integrations/homeassistant/custom_components/battery_soc/www/battery-card-core.js", {"vendored"}),
    ("integrations/homeassistant/custom_components/energy_node_icons/www/energy-node-icons.js", {"vendored"}),
    ("integrations/homeassistant/icons.source.json", {"dashboard_go", "vendored"}),
    ("integrations/homeassistant/tests/test_sensor.py", {"ha"}),
    ("integrations/homeassistant/custom_components/battery_soc/sensor.py", {"ha", "vendored"}),
    ("dashboard/internal/appconfig/config.schema.json", {"dashboard_go", "container"}),
    ("dashboard/internal/webui/static/js-deps/alpine.min.js", {"dashboard_js", "dashboard_smoke", "container"}),
    ("dashboard/internal/webui/static/js/energy/battery-card-core.js", {"dashboard_js", "dashboard_smoke", "vendored", "container"}),
    ("dashboard/internal/webui/static/js/settings/config.page.js", {"dashboard_js", "dashboard_smoke", "container"}),
    ("dashboard/internal/webui/static/css/manager.css", {"dashboard_js", "dashboard_smoke", "container"}),
    ("dashboard/internal/schemaloc/catalogs/de.json", {"dashboard_go", "dashboard_js", "dashboard_smoke", "vendored", "ha", "container"}),
    ("dashboard/internal/webui/templates/base.html", {"dashboard_go", "dashboard_js", "dashboard_smoke", "container"}),
    ("dashboard/internal/webui/catalogs/en.json", {"dashboard_go", "dashboard_js", "dashboard_smoke", "container"}),
    ("dashboard/internal/webui/webui_test.go", {"dashboard_go", "container"}),
    ("dashboard/test/smoke/smoke.sh", {"dashboard_smoke", "python"}),
    ("dashboard/test/smoke/checks/core.sh", {"dashboard_smoke"}),
    ("demo/fakes/fake_shelly.py", {"dashboard_smoke"}),
    ("dashboard/test/browser/screenshot.mjs", set()),
    ("dashboard/test/config.page.test.mjs", {"dashboard_js"}),
    ("dashboard/package-lock.json", {"dashboard_js", "container"}),
    ("scripts/build/make_image_state.py", {"shell", "bootstrap", "container"}),
    ("dashboard/system/bin/energy-node-updater.sh", {"dashboard_go", "dashboard_js", "dashboard_smoke", "vendored", "shell", "bootstrap", "container"}),
    ("dashboard/system/energy-node-dashboard-system-action.sudoers", {"dashboard_go", "dashboard_js", "dashboard_smoke", "vendored", "shell", "bootstrap", "container"}),
    ("dashboard/system/bin/energy-node-network-watch", {"dashboard_go", "dashboard_js", "dashboard_smoke", "vendored", "container"}),
    ("dashboard/internal/httpapi/server.go", {"dashboard_go", "dashboard_smoke", "container"}),
    ("dashboard/go.sum", {"dashboard_go", "dashboard_smoke", "container"}),
    ("dashboard/system/Caddyfile", {"dashboard_go", "dashboard_js", "dashboard_smoke", "vendored", "container"}),
    ("services/battery_soc/battery_soc_devices.schema.json", {"dashboard_go", "dashboard_js", "dashboard_smoke", "python", "vendored"}),
    ("services/shelly/shelly.schema.json", {"dashboard_go", "dashboard_js", "dashboard_smoke", "python"}),
    ("libs/battery_soc_core/tests/test_tuning.py", {"python"}),
    ("services/shelly/tests/test_bridge.py", {"python"}),
    ("requirements-dev.txt", {"python"}),
    ("libs/battery_soc_core/src/battery_soc_core/tuning.py", {"python", "vendored", "ha"}),
    ("libs/energy_node_common/src/energy_node_common/messages.py", {"python", "vendored", "ha", "container", "dashboard_smoke"}),
    ("libs/energy_node_common/src/energy_node_common/mqtt.py", {"python", "container", "dashboard_smoke"}),
    ("services/automation/tests/test_rules.py", {"python", "container", "dashboard_smoke"}),
    ("services/shelly/shelly_bridge.py", {"python"}),
    ("installer/webui/test/api.test.mjs", {"installer_webui", "container"}),
    ("installer/webui/webui_test.go", {"installer_webui", "container"}),
    ("installer/webui/static/js-deps/alpine.min.js", {"installer_webui", "container"}),
    ("installer/webui/hostapi/backend.go", {"installer_webui", "installer_go", "installer_cross", "dashboard_go", "container"}),
    ("installer/webui/templates/steps.html", {"installer_webui", "installer_go", "dashboard_go", "container"}),
    ("installer/internal/shell/open_test.go", {"installer_go"}),
    ("installer/internal/shell/shell.go", {"installer_go", "installer_cross"}),
    ("installer/go.mod", {"installer_go", "installer_cross"}),
    ("installer/internal/assets/logo.png", {"installer_go"}),
    ("installer/internal/media/job.go", {"installer_go", "installer_cross", "installer_macos"}),
    ("installer/internal/media/drives_darwinparse_test.go", {"installer_go", "installer_macos"}),
    ("installer/internal/media/testdata/darwin/info-root.json", {"installer_go", "installer_macos"}),
    ("installer/internal/host/media_darwin.go", {"installer_go", "installer_cross", "installer_macos"}),
    ("installer/internal/host/media_darwin_e2e_test.go", {"installer_go", "installer_macos"}),
    ("installer/internal/host/media.go", {"installer_go", "installer_cross", "installer_macos"}),
    ("installer/internal/host/haports.go", {"installer_go", "installer_cross"}),
    ("installer/internal/host/expert_test.go", {"installer_go"}),
    ("scripts/bootstrap/steps/10_apt.sh", {"installer_go", "shell", "bootstrap"}),
    ("scripts/tests/test_highlight_i18n.py", {"python"}),
    ("scripts/tests/bootstrap_container.sh", {"shell", "bootstrap"}),
    ("scripts/tests/lib/fake_system_commands.sh", {"shell", "bootstrap"}),
    ("scripts/build/highlight_details.py", {"python"}),
    ("scripts/build/highlight_tours.py", {"python"}),
    ("scripts/build/tour_gate.py", {"python"}),
    ("scripts/release/release_highlights.py", {"python"}),
    ("scripts/build/make_bundle.sh", {"shell", "bootstrap"}),
    ("scripts/version/bump.py", {"python", "shell"}),
    ("scripts/release/generate_changelog.sh", {"python", "shell"}),
    ("scripts/ha/vendor_core.py", {"vendored"}),
    ("scripts/icons/flatten_icons.py", {"vendored"}),
    ("scripts/dev/create-pr.sh", {"shell"}),
    ("scripts/tests/test_updater.sh", {"shell"}),
    ("dashboard/internal/webui/cache-bust-history.csv", {"dashboard_js", "container"}),
    ("scripts/dev/cache_bust.py", {"python", "dashboard_js"}),
    ("scripts/tests/test_cache_bust.py", {"python", "dashboard_js"}),
    (".gitignore", set()),
]


@pytest.mark.parametrize("path, expected", CASES)
def test_rule_table(path, expected):
    assert areas_for(path) == frozenset(expected)


def test_webui_go_runs_dashboard_js_for_cache_bust_marks():
    # Die ?v=-Marken stehen in webui.go-Templates; der Rückfall ^dashboard/ deckt das ab.
    assert "dashboard_js" in areas_for("dashboard/internal/webui/webui.go")


def test_container_area_adds_to_rule_areas():
    # Die Container-Regel ergänzt die Bereiche der ersten Regel, sie ersetzt sie nicht.
    assert areas_for("container/Dockerfile") == frozenset({"container"})
    assert areas_for("dashboard/internal/appconfig/appconfig.go") == frozenset(
        {"dashboard_go", "dashboard_smoke", "container"}
    )
    assert areas_for("services/automation/automation_mqtt.py") == frozenset({"python", "container", "dashboard_smoke"})
    assert areas_for("docs/foo.md") == frozenset()
    assert areas_for("dashboard/VERSION") == frozenset()
    assert areas_for("dashboard/README.md") == frozenset()
    assert areas_for("services/shelly/manifest.json") == frozenset({"python", "container"})


def test_container_area_is_last():
    assert AREAS[-1] == "container"


def test_empty_input_means_all():
    assert detect([]) == {area: True for area in AREAS}


def test_force_all():
    everything = {area: True for area in AREAS}
    nothing = {area: False for area in AREAS}
    assert detect([".github/workflows/ci.yml"]) == everything
    assert detect(["scripts/ci/detect_changes.py"]) == everything
    assert detect([".github/workflows/pages.yml"]) == nothing
    assert detect([".github/workflows/pages.yml", ".github/workflows/ci.yml"]) == everything


def test_union_over_files():
    result = detect(["dashboard/test/config.page.test.mjs", "libs/battery_soc_core/tests/test_tuning.py"])
    assert {area for area, on in result.items() if on} == {"dashboard_js", "python"}


def test_source_plus_copy_still_runs_consumers():
    result = detect([
        "libs/battery_soc_core/src/battery_soc_core/tuning.py",
        "integrations/homeassistant/custom_components/battery_soc/battery_soc_core/tuning.py",
    ])
    assert {area for area, on in result.items() if on} == {"python", "vendored", "ha"}


def test_blank_and_whitespace_lines_ignored():
    proc = subprocess.run(
        [sys.executable, str(SCRIPT)],
        input="\n  \nREADME.md\r\n\n",
        capture_output=True,
        text=True,
    )
    assert proc.returncode == 0
    lines = proc.stdout.splitlines()
    assert lines
    assert all(line.endswith("=false") for line in lines)


def test_blank_only_input_means_all():
    proc = subprocess.run(
        [sys.executable, str(SCRIPT)],
        input="",
        capture_output=True,
        text=True,
    )
    assert proc.returncode == 0
    lines = proc.stdout.splitlines()
    assert lines
    assert all(line.endswith("=true") for line in lines)


def test_cli_output_format():
    proc = subprocess.run(
        [sys.executable, str(SCRIPT)],
        input="dashboard/test/x.test.mjs\n",
        capture_output=True,
        text=True,
    )
    assert proc.returncode == 0
    assert proc.stdout.splitlines() == [
        f"{a}={'true' if a == 'dashboard_js' else 'false'}" for a in AREAS
    ]


def test_workflow_wires_every_area():
    import re

    text = (ROOT / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")
    for a in AREAS:
        assert f"{a}: ${{{{ steps.filter.outputs.{a} }}}}" in text, a
        assert f"needs.changes.outputs.{a} == 'true'" in text, a
    # base_sha und lenient sind keine Bereiche, sondern Eingaben der Cache-Bust-Prüfung.
    assert set(re.findall(r"needs\.changes\.outputs\.(\w+)", text)) == set(AREAS) | {"base_sha", "lenient"}
