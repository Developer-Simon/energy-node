"""Haelt Pruefgruppen, Laeufe von smoke.sh und die CI-Matrix zusammen."""
import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
SMOKE = ROOT / "dashboard" / "test" / "smoke" / "smoke.sh"

TEILE = {
    "kern": ["topics", "battery_config", "shelly", "seed", "dataflow", "live_push"],
    "updates": ["update_offer", "package", "installed", "update_install"],
    "zugang": ["journal", "users", "onboarding", "companion", "history_exchange"],
    "system": ["backup", "storage", "network", "settings_subpages", "performance", "monitoring"],
}


def laeufe() -> dict[str, list[str]]:
    out = subprocess.run(["bash", str(SMOKE), "--list"], capture_output=True, text=True, check=True).stdout
    result = {}
    for line in out.splitlines():
        name, _, gruppen = line.partition(":")
        result[name] = gruppen.split()
    return result


def test_every_group_runs_exactly_where_expected():
    found = laeufe()
    assert {name: found.get(name) for name in TEILE} == TEILE
    assert set(found) == set(TEILE) | {"ohne-dienste", "bilanz", "seed", "falsches-passwort"}


def test_every_group_of_gruppe_is_in_a_run():
    text = SMOKE.read_text(encoding="utf-8")
    known = set(re.findall(r"^\s+(\w+)\) checks_\w+ ;;", text, re.MULTILINE))
    assert known, "keine Gruppen in gruppe() gefunden"
    listed = {g for gruppen in laeufe().values() for g in gruppen}
    assert known - listed == set()
    assert listed - known == set()


def test_no_group_is_in_two_haupt_parts():
    found = laeufe()
    gruppen = [g for name in TEILE for g in found[name]]
    assert len(gruppen) == len(set(gruppen))
