import logging

import pytest

from energy_node_common.ha.polling import build_policy


def manifest(interval, diagnostic=None, floor=60, default_s=300, mult=12):
    polling = {"interval": {"default_s": default_s, "targets": interval}}
    if diagnostic:
        polling["diagnostic"] = {"default_multiplier": mult, "targets": diagnostic}
    return {"poll_floor_s": floor, "polling": polling}


class Live: pass
class Slow: pass
class Other: pass


def test_classes_follow_their_part():
    p = build_policy(manifest(["coordinator:Live"], ["coordinator:Slow"]), 120, 10)
    assert (p.seconds_for(Live()), p.seconds_for(Slow()), p.seconds_for(Other())) == (120, 1200, None)
    assert p.is_diagnostic(Slow()) and not p.is_diagnostic(Live())


def test_wildcard_covers_every_class():
    assert build_policy(manifest(["coordinator:*"]), 900, None).seconds_for(Other()) == 900


def test_defaults_and_floor():
    assert build_policy(manifest(["coordinator:*"]), None, None).interval_s == 300
    assert build_policy(manifest(["coordinator:*"]), 10, None).interval_s == 60


def test_keys_are_converted_and_win_over_the_devices_file():
    p = build_policy(manifest(["options:scan_interval:s"], ["data:firmware:min"]), 120, 10)
    record = {"id": "1", "options": {"scan_interval": 5, "x": 1}}
    out = p.apply_to_record(record)
    assert out["options"] == {"scan_interval": 120, "x": 1} and out["data"] == {"firmware": 20}
    assert record["options"]["scan_interval"] == 5


def test_whole_numbers_stay_int():
    p = build_policy(manifest(["options:a:min"]), 90, None)
    assert p.apply_to_record({"id": "1"})["options"] == {"a": 1.5}
    p = build_policy(manifest(["options:a:min"]), 120, None)
    assert isinstance(p.apply_to_record({"id": "1"})["options"]["a"], int)


@pytest.mark.parametrize("bad", [{}, {"polling": None}, {"polling": {"interval": 5}},
                                 {"poll_floor_s": 60, "polling": {"interval": {"default_s": 300, "targets": ["entity:x"]}}}])
def test_missing_or_broken_block_gives_no_policy(bad):
    assert build_policy(bad, 120, None) is None


def test_invalid_target_logs_a_warning(caplog):
    bad = {"poll_floor_s": 60, "polling": {"interval": {"default_s": 300, "targets": ["entity:x"]}}}
    with caplog.at_level(logging.WARNING, logger="energy_node_common.ha.polling"):
        assert build_policy(bad, 120, None) is None
    assert any(r.levelno == logging.WARNING and "entity:x" in r.getMessage() for r in caplog.records)


def test_missed_targets():
    p = build_policy(manifest(["coordinator:Live"], ["coordinator:Slow"]), 120, 10)
    p.seen(Live())
    assert p.missed() == ["coordinator:Slow"]
