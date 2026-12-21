"""Python-Seite der geteilten Home-Assistant-Fälle (libs/ha-source-cases).

Dieselben Dateien laufen in dashboard/internal/hasource/model_test.go und
sync_test.go gegen die Go-Implementierung. Geprüft werden nur die Felder,
die in "want" stehen.
"""

import json
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import ha_model

CASES = Path(__file__).resolve().parents[3] / "libs" / "ha-source-cases"


def _load(name):
    return json.loads((CASES / name).read_text(encoding="utf-8"))


@pytest.mark.parametrize("case", _load("payload.json"), ids=lambda c: c["name"])
def test_payload_matches_the_shared_cases(case):
    want = case["want"]
    value, available, has_value = ha_model.payload(case["state"])
    assert available == want["available"]
    assert has_value == want["has_value"]
    if want["has_value"]:
        assert value == want["value"]


@pytest.mark.parametrize("case", _load("service.json"), ids=lambda c: c["name"])
def test_service_call_matches_the_shared_cases(case):
    want = case["want"]
    if want.get("error"):
        with pytest.raises(ValueError):
            ha_model.service_call(case["entity_id"], case["payload"])
        return
    domain, service, data = ha_model.service_call(case["entity_id"], case["payload"])
    assert domain == want["domain"]
    assert service == want["service"]
    if "data" in want:
        assert data == want["data"]


@pytest.mark.parametrize("case", _load("merge.json"), ids=lambda c: c["name"])
def test_merge_matches_the_shared_cases(case):
    states = dict(case["states"])
    changed, removed = ha_model.merge(states, case["event"])
    want = case["want"]
    for entity_id, text in want["states"].items():
        if text is None:
            assert entity_id not in states, f"{entity_id} must be gone"
        else:
            assert states.get(entity_id) == text, f"{entity_id} = {states.get(entity_id)!r}"
    assert changed == want["changed"]
    assert removed == want["removed"]


def test_entity_of_and_command_entity():
    assert ha_model.entity_of("ha/sensor.a") == "sensor.a"
    assert ha_model.entity_of("ha/sensor.a/availability") == "sensor.a"
    assert ha_model.entity_of("ha/switch.a/set") is None
    assert ha_model.entity_of("mqtt/x") is None
    assert ha_model.entity_of("outstation/energy_node/energy/balance") is None
    assert ha_model.command_entity("ha/switch.a/set") == "switch.a"
    assert ha_model.command_entity("ha/sensor.a") is None
    assert ha_model.command_entity("ha/sensor.a/availability") is None
    assert ha_model.command_entity("mqtt/x") is None
