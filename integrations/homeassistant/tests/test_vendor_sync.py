import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(REPO / "scripts" / "ha"))
import vendor_core


def test_vendored_core_matches_source():
    src = REPO / "libs/battery_soc_core/src/battery_soc_core"
    dst = REPO / "integrations/homeassistant/custom_components/battery_soc/battery_soc_core"
    to_write, to_delete = vendor_core.plan(src, dst)
    assert (to_write, to_delete) == ([], []), (
        f"vendored core is stale — run `.venv/bin/python scripts/ha/vendor_core.py`. "
        f"write={to_write} delete={to_delete}")


def test_vendored_messages_match_source():
    src = REPO / "libs/energy_node_common/src/energy_node_common/messages.py"
    dst = REPO / "integrations/homeassistant/custom_components/battery_soc/energy_node_messages.py"
    assert dst.read_bytes() == src.read_bytes(), (
        "vendored messages.py is stale — run `.venv/bin/python scripts/ha/vendor_core.py`")
