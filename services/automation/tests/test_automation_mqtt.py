"""Tests fuer automation_mqtt.py.

Muster wie services/battery_soc/tests/: das Modul wird direkt importiert.
Ausfuehren mit `.venv/bin/pytest services/automation/tests` (Projekt-venv).
"""

import datetime
import json
import re
import sys
import time
from pathlib import Path

import pytest
from energy_node_common.config import ReloadableConfig
from energy_node_common.settings import SlaveStatus

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import automation_mqtt as automation


def test_module_has_no_environment_constants():
    for name in ("MQTT_HOST", "MQTT_PORT", "SERVICE_DEVICE_ID", "BASE_TOPIC",
                 "AUTOMATION_RULES_CONFIG", "TEST_COMMAND_TOPIC", "TEST_RESULT_TOPIC",
                 "AUTOMATION_HISTORY_FILE"):
        assert not hasattr(automation, name), f"{name} steht noch auf Modulebene"


def test_rules_config_path_follows_convention(app_config):
    config = app_config()
    assert config.rules_config().name == "automation_rules.json"


def test_history_file_path_follows_convention(app_config):
    config = app_config()
    assert config.history_file().name == "automation_history.json"


def test_service_topics_follow_service_id(app_config, tmp_path):
    config = app_config(services={"automation": {"service_id": "automation-x"}})
    rules_path = tmp_path / "automation_rules.json"
    rules_path.write_text(json.dumps({"version": 1, "settings": {}, "rules": []}))
    config_store = ReloadableConfig(str(rules_path), automation.load_and_validate)

    service = automation.AutomationService(config.service("automation"), config.mqtt, config_store)

    assert service.base_topic == "outstation/automation-x"
    assert service.test_command_topic == "outstation/automation-x/test/set"
    assert service.test_result_topic == "outstation/automation-x/test/result"


def test_validate_publish_topic_rejects_plus_wildcard():
    assert automation.validate_publish_topic("werkstatt/+/set") is not None


def test_validate_publish_topic_rejects_hash_wildcard():
    assert automation.validate_publish_topic("werkstatt/#") is not None


def test_validate_publish_topic_rejects_single_segment():
    assert automation.validate_publish_topic("wallbox") is not None


def test_validate_publish_topic_rejects_empty_segment():
    assert automation.validate_publish_topic("werkstatt//set") is not None


def test_validate_publish_topic_rejects_leading_slash():
    assert automation.validate_publish_topic("/werkstatt/set") is not None


def test_validate_publish_topic_rejects_trailing_slash():
    assert automation.validate_publish_topic("werkstatt/set/") is not None


def test_validate_publish_topic_rejects_homeassistant_prefix():
    assert automation.validate_publish_topic("homeassistant/switch/foo/config") is not None


def test_validate_publish_topic_rejects_sys_prefix():
    assert automation.validate_publish_topic("$SYS/broker/uptime") is not None


def test_validate_publish_topic_rejects_energy_node_balance_topic():
    assert automation.validate_publish_topic("outstation/energy_node/energy/balance") is not None


def test_validate_publish_topic_accepts_a_normal_command_topic():
    assert automation.validate_publish_topic("werkstatt/wallbox/set") is None


def minimal_settings():
    return {
        "tick_interval_s": 10, "settling_seconds": 60,
        "balance_max_age_s": 30, "publish_allowed_prefixes": [],
    }


def balance_condition(**overrides):
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above",
            "threshold": 800, "hysteresis": 100, "hold_seconds": 300}
    cond.update(overrides)
    return cond


def notification_action(**overrides):
    action = {"type": "notification", "severity": "info", "title": "t", "message": "m"}
    action.update(overrides)
    return action


def publish_action(**overrides):
    action = {"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
              "payload_source": "constant", "payload": "1"}
    action.update(overrides)
    return action


def rule(**overrides):
    r = {"id": "r1", "name": "Rule 1", "enabled": True, "cooldown_seconds": 300,
         "conditions": [balance_condition()], "actions": [notification_action()]}
    r.update(overrides)
    return r


def document(rules=None, settings=None):
    return {"version": 1, "settings": settings or minimal_settings(), "rules": rules or [rule()]}


def write_doc(tmp_path, doc):
    path = tmp_path / "automation_rules.json"
    path.write_text(json.dumps(doc))
    return str(path)


def test_load_and_validate_accepts_the_minimal_valid_document(tmp_path):
    result = automation.load_and_validate(write_doc(tmp_path, document()))
    assert result.version == 1
    assert result.rules[0]["id"] == "r1"


def test_load_and_validate_rejects_duplicate_ids(tmp_path):
    doc = document(rules=[rule(id="dup"), rule(id="dup")])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_unknown_condition_type(tmp_path):
    doc = document(rules=[rule(conditions=[{"type": "nonsense"}])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_bad_weekday(tmp_path):
    doc = document(rules=[rule(conditions=[{"type": "time_window", "start": "08:00", "end": "18:00", "weekdays": [7]}])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_bad_time_format(tmp_path):
    doc = document(rules=[rule(conditions=[{"type": "time_window", "start": "25:00", "end": "18:00"}])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_short_hold_seconds_on_publishing_rule(tmp_path):
    doc = document(rules=[rule(conditions=[balance_condition(hold_seconds=10)], actions=[publish_action()])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_short_cooldown_on_publishing_rule(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=10, actions=[publish_action()])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_wildcard_publish_topic(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(topic="werkstatt/#")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_homeassistant_publish_topic(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(topic="homeassistant/switch/x/config")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_energy_node_balance_publish_topic(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(topic="outstation/energy_node/energy/balance")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_publish_guard_blocks_balance_and_availability_allows_settings():
    assert automation.validate_publish_topic(automation.BALANCE_TOPIC) is not None
    assert automation.validate_publish_topic("outstation/energy_node/status/online") is not None
    assert automation.validate_publish_topic("outstation/energy_node/settings/simulation_active/set") is None
    assert automation.validate_publish_topic("outstation/apsystems/settings/simulation_active/set") is None


def test_validate_publish_topic_rejects_ha_selection_topic():
    assert automation.validate_publish_topic(automation.HA_SELECTION_TOPIC) is not None


def test_publish_guard_blocks_node_state_and_diagnostics_topics():
    # The dashboard is the sole publisher of retained node telemetry; a rule
    # must not be able to forge outstation/energy_node/state or .../diagnostics.
    assert automation.validate_publish_topic("outstation/energy_node/state") is not None
    assert automation.validate_publish_topic("outstation/energy_node/diagnostics") is not None


def test_load_and_validate_rejects_too_many_rules(tmp_path):
    doc = document(rules=[rule(id=f"r{i}") for i in range(17)])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_too_many_conditions(tmp_path):
    doc = document(rules=[rule(conditions=[balance_condition() for _ in range(9)])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_fills_in_defaults(tmp_path):
    doc = document(settings={})
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.settings.tick_interval_s == 10
    assert result.settings.balance_max_age_s == 30
    assert result.settings.publish_allowed_prefixes == []


def test_load_and_validate_fills_in_history_defaults(tmp_path):
    doc = document(rules=[rule()])
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.settings.history_limit == 10
    assert result.settings.history_persist is True
    assert result.rules[0]["history_enabled"] is False


def test_load_and_validate_keeps_explicit_history_settings(tmp_path):
    doc = document(rules=[rule(history_enabled=True)],
                    settings={**minimal_settings(), "history_limit": 25, "history_persist": False})
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.settings.history_limit == 25
    assert result.settings.history_persist is False
    assert result.rules[0]["history_enabled"] is True


def test_load_and_validate_rejects_non_numeric_history_limit(tmp_path):
    doc = document(rules=[rule()], settings={**minimal_settings(), "history_limit": "abc"})
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_out_of_range_history_limit(tmp_path):
    doc = document(rules=[rule()], settings={**minimal_settings(), "history_limit": 0})
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_invalid_balance_field_in_condition(tmp_path):
    doc = document(rules=[rule(conditions=[balance_condition(field="invalid_field")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_invalid_balance_field_in_publish_action(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(payload_source="balance", field="invalid_field")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_accepts_a_custom_category_field(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(field="custom:sauna", hold_seconds=300)],
                                actions=[publish_action(payload_source="balance", field="custom:sauna")])])
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.rules[0]["conditions"][0]["field"] == "custom:sauna"


@pytest.mark.parametrize("field", ["custom:", "custom:Sauna", "custom:a/b", "custom", "custom:x y"])
def test_load_and_validate_rejects_a_malformed_custom_category_field(tmp_path, field):
    doc = document(rules=[rule(conditions=[balance_condition(field=field)])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_accepts_a_toggle_publish_action(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(payload_source="toggle", source_topic="werkstatt/wallbox/state",
                                                         payload_on="ON", payload_off="OFF")])])
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.rules[0]["actions"][0]["payload_source"] == "toggle"


def test_load_and_validate_rejects_toggle_without_payload_on_off(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(payload_source="toggle", source_topic="werkstatt/wallbox/state")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_load_and_validate_rejects_toggle_with_an_invalid_source_topic(tmp_path):
    doc = document(rules=[rule(cooldown_seconds=300,
                                conditions=[balance_condition(hold_seconds=300)],
                                actions=[publish_action(payload_source="toggle", source_topic="werkstatt/#",
                                                         payload_on="ON", payload_off="OFF")])])
    with pytest.raises(automation.RuleValidationError):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_extract_json_value_reads_bare_number():
    assert automation.extract_json_value("42.5", "") == 42.5


def test_extract_json_value_reads_a_key():
    assert automation.extract_json_value('{"apower": 12.5}', "apower") == 12.5


def test_extract_json_value_returns_none_for_missing_key():
    assert automation.extract_json_value('{"apower": 12.5}', "power") is None


def test_extract_json_value_returns_none_for_invalid_json_with_key():
    assert automation.extract_json_value("not json", "apower") is None


def test_evaluate_condition_raw_balance_threshold_above():
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800, "hysteresis": 0}
    met, reason = automation.evaluate_condition_raw(cond, balance={"grid_export": 900}, topic_values={}, now_ts=0)
    assert met is True and reason == ""
    met, _ = automation.evaluate_condition_raw(cond, balance={"grid_export": 700}, topic_values={}, now_ts=0)
    assert met is False


def test_evaluate_condition_raw_balance_threshold_below():
    cond = {"type": "balance_threshold", "field": "autarkie", "comparison": "below", "threshold": 0.5, "hysteresis": 0}
    met, _ = automation.evaluate_condition_raw(cond, balance={"autarkie": 0.3}, topic_values={}, now_ts=0)
    assert met is True


def test_evaluate_condition_raw_reads_a_custom_category_from_the_balance():
    cond = balance_condition(field="custom:sauna", threshold=1000, hysteresis=0)
    balance = {"grid_export": 0, "categories": {"sauna": 1500}}
    met, reason = automation.evaluate_condition_raw(cond, balance=balance, topic_values={}, now_ts=0)
    assert met is True and reason == ""


def test_evaluate_condition_raw_reports_a_removed_custom_category_as_missing():
    cond = balance_condition(field="custom:sauna", threshold=1000, hysteresis=0)
    for balance in ({"categories": {}}, {"categories": None}, {}):
        met, reason = automation.evaluate_condition_raw(cond, balance=balance, topic_values={}, now_ts=0)
        assert met is False and reason == "field_missing"


def test_custom_category_hysteresis_and_live_value_use_the_category():
    cond = balance_condition(field="custom:sauna", threshold=1000, hysteresis=200)
    balance = {"categories": {"sauna": 1500}}
    assert automation.condition_value(cond, balance=balance, topic_values={}, now_ts=0) == (1500, 1000)


def test_resolve_publish_value_reads_a_custom_category():
    action = publish_action(payload_source="balance", field="custom:sauna", scale=2)
    assert automation.resolve_publish_value(action, balance={"categories": {"sauna": 100}}, topic_values={}) == ("200", None)
    assert automation.resolve_publish_value(action, balance={"categories": {}}, topic_values={}) == (None, "field_missing")


def test_evaluate_condition_raw_reports_balance_stale_when_no_balance():
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800, "hysteresis": 0}
    met, reason = automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=0)
    assert met is False and reason == "balance_stale"


def test_evaluate_condition_raw_topic_value_equals_text():
    cond = {"type": "topic_value", "topic": "werkstatt/mode", "json_key": "", "comparison": "equals", "text": "eco"}
    met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={"werkstatt/mode": "eco"}, now_ts=0)
    assert met is True
    met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={"werkstatt/mode": "boost"}, now_ts=0)
    assert met is False


def test_evaluate_condition_raw_topic_value_not_equals():
    cond = {"type": "topic_value", "topic": "werkstatt/mode", "json_key": "", "comparison": "not_equals", "text": "eco"}
    met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={"werkstatt/mode": "boost"}, now_ts=0)
    assert met is True


def test_evaluate_condition_raw_missing_topic_is_not_met():
    cond = {"type": "topic_value", "topic": "werkstatt/mode", "json_key": "", "comparison": "equals", "text": "eco"}
    met, reason = automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=0)
    assert met is False and reason == "topic_unknown"


def test_evaluate_condition_raw_time_window_within_same_day():
    cond = {"type": "time_window", "start": "08:00", "end": "18:00", "weekdays": []}
    noon = _timestamp_at(hour=12, minute=0, weekday=2)
    met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=noon)
    assert met is True


def test_evaluate_condition_raw_time_window_crosses_midnight():
    cond = {"type": "time_window", "start": "22:00", "end": "06:00", "weekdays": []}
    late = _timestamp_at(hour=23, minute=0, weekday=5)
    early = _timestamp_at(hour=5, minute=0, weekday=6)
    outside = _timestamp_at(hour=12, minute=0, weekday=5)
    assert automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=late)[0] is True
    assert automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=early)[0] is True
    assert automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=outside)[0] is False


def test_evaluate_condition_raw_time_window_respects_weekdays():
    cond = {"type": "time_window", "start": "08:00", "end": "18:00", "weekdays": [5, 6]}
    monday_noon = _timestamp_at(hour=12, minute=0, weekday=0)
    met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=monday_noon)
    assert met is False


def test_equal_start_and_end_is_a_whole_day():
    import datetime
    cond = {"type": "time_window", "start": "00:00", "end": "00:00", "weekdays": []}

    def at(day, hour, minute, second=0):
        return datetime.datetime(2026, 10, day, hour, minute, second).timestamp()

    for day in (23, 24):
        for hour, minute in ((0, 0), (12, 0), (23, 59)):
            met, _ = automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=at(day, hour, minute))
            assert met is True, (day, hour, minute)
    # Kein Loch zwischen zwei Tagen: 23:59:59 am ersten und 00:00:00 am zweiten Tag sind beide erfuellt.
    assert automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=at(23, 23, 59, 59))[0] is True
    assert automation.evaluate_condition_raw(cond, balance=None, topic_values={}, now_ts=at(24, 0, 0))[0] is True


def _timestamp_at(hour, minute, weekday):
    """Hilfsfunktion: liefert nur (hour, minute, weekday) an evaluate_condition_raw,
    das now_ts selbst wird von evaluate_condition_raw fuer time_window nicht als
    echter Unix-Zeitstempel interpretiert, sondern ueber time.localtime() - siehe
    Implementierungshinweis in Schritt 3. Fuer die Tests reicht ein konstruierter
    time.struct_time-kompatibler Timestamp; einfachster Weg: einen beliebigen
    Referenztag nehmen, dessen Wochentag zum gewuenschten weekday passt, und
    hour/minute darauf setzen."""
    import datetime
    # 2024-01-01 is a Monday (weekday 0); add `weekday` days to land on the target.
    base = datetime.datetime(2024, 1, 1, hour, minute, 0)
    base += datetime.timedelta(days=weekday)
    return base.timestamp()


def test_resolve_publish_value_constant():
    action = {"type": "publish", "payload_source": "constant", "payload": "1"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={})
    assert payload == "1" and blocked is None


def test_resolve_publish_value_from_balance_with_scale_offset_clamp():
    action = {"type": "publish", "payload_source": "balance", "field": "grid_export",
              "scale": 1, "offset": -200, "min": 1380, "max": 11000, "step": 1, "decimals": 0}
    payload, blocked = automation.resolve_publish_value(action, balance={"grid_export": 6700}, topic_values={})
    assert payload == "6500" and blocked is None


def test_resolve_publish_value_clamps_to_min():
    action = {"type": "publish", "payload_source": "balance", "field": "grid_export",
              "scale": 1, "offset": -200, "min": 1380, "max": 11000}
    payload, blocked = automation.resolve_publish_value(action, balance={"grid_export": 100}, topic_values={})
    assert payload == "1380"


def test_resolve_publish_value_rounds_to_step_and_decimals():
    action = {"type": "publish", "payload_source": "balance", "field": "pv",
              "scale": 0.001, "offset": 0, "step": 0.5, "decimals": 1}
    payload, blocked = automation.resolve_publish_value(action, balance={"pv": 3260}, topic_values={})
    assert payload == "3.0"


def test_resolve_publish_value_blocked_when_balance_missing():
    action = {"type": "publish", "payload_source": "balance", "field": "grid_export"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={})
    assert payload is None and blocked == "balance_stale"


def test_resolve_publish_value_from_topic():
    action = {"type": "publish", "payload_source": "topic", "source_topic": "sensor/x", "source_json_key": "value"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={"sensor/x": '{"value": 42}'})
    assert payload == "42.0" and blocked is None


def test_resolve_publish_value_toggle_switches_off_when_currently_on():
    action = {"type": "publish", "payload_source": "toggle", "source_topic": "werkstatt/wallbox/state",
              "value_template": "", "payload_on": "ON", "payload_off": "OFF"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={"werkstatt/wallbox/state": "ON"})
    assert payload == "OFF" and blocked is None


def test_resolve_publish_value_toggle_switches_on_when_currently_off():
    action = {"type": "publish", "payload_source": "toggle", "source_topic": "werkstatt/wallbox/state",
              "value_template": "", "payload_on": "ON", "payload_off": "OFF"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={"werkstatt/wallbox/state": "OFF"})
    assert payload == "ON" and blocked is None


def test_resolve_publish_value_toggle_reads_the_state_through_a_value_template():
    action = {"type": "publish", "payload_source": "toggle", "source_topic": "werkstatt/wallbox/state",
              "value_template": "{{ value_json.state }}", "payload_on": "ON", "payload_off": "OFF"}
    payload, blocked = automation.resolve_publish_value(
        action, balance=None, topic_values={"werkstatt/wallbox/state": '{"state": "ON"}'})
    assert payload == "OFF" and blocked is None


def test_resolve_publish_value_toggle_blocked_when_source_topic_unknown():
    action = {"type": "publish", "payload_source": "toggle", "source_topic": "werkstatt/wallbox/state",
              "value_template": "", "payload_on": "ON", "payload_off": "OFF"}
    payload, blocked = automation.resolve_publish_value(action, balance=None, topic_values={})
    assert payload is None and blocked == "source_topic_unknown"


def test_action_executor_preview_does_not_publish():
    published = []
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: published.append((t, p, r)),
                                          publish_allowed_prefixes=["werkstatt/"])
    action = {"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
              "payload_source": "constant", "payload": "6.5"}
    result = executor.preview(action, balance=None, topic_values={})
    assert result == {"topic": "werkstatt/wallbox/set", "payload": "6.5", "blocked": False, "reason": None}
    assert published == []


def test_action_executor_publishes_when_allowlisted():
    published = []
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: published.append((t, p, r)),
                                          publish_allowed_prefixes=["werkstatt/"])
    action = {"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
              "payload_source": "constant", "payload": "6.5"}
    result = executor.execute(action, balance=None, topic_values={}, event_sink=lambda msg: None)
    assert result["blocked"] is False
    assert published == [("werkstatt/wallbox/set", "6.5", False)]


def test_action_executor_blocks_when_prefix_not_allowed():
    published = []
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: published.append((t, p, r)),
                                          publish_allowed_prefixes=[])
    action = {"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
              "payload_source": "constant", "payload": "6.5"}
    result = executor.execute(action, balance=None, topic_values={}, event_sink=lambda msg: None)
    assert result["blocked"] is True
    assert published == []


def test_action_executor_blocks_on_non_matching_prefix():
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: None, publish_allowed_prefixes=["shelly/"])
    action = {"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
              "payload_source": "constant", "payload": "1"}
    result = executor.execute(action, balance=None, topic_values={}, event_sink=lambda msg: None)
    assert result["blocked"] is True


def test_action_executor_notification_always_fires():
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: None, publish_allowed_prefixes=[])
    action = {"type": "notification", "severity": "warning", "title": "t", "message": "m"}
    events = []
    result = executor.execute(action, balance=None, topic_values={}, event_sink=events.append)
    assert result["blocked"] is False
    assert events  # a German one-liner landed in the event sink


class FakeClock:
    def __init__(self, start=1_700_000_000.0):
        self.now = start

    def advance(self, seconds):
        self.now += seconds


def engine_with(rules, settings=None, started_at=0.0, history_sink=None):
    doc = automation.RulesDocument(version=1, settings=settings or automation.Settings(settling_seconds=0), rules=rules)
    published = []
    events = []
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: published.append((t, p, r)),
                                          publish_allowed_prefixes=["werkstatt/"])
    engine = automation.Engine(executor, started_at=started_at, event_sink=events.append, history_sink=history_sink)
    return doc, engine, published, events


def test_hold_seconds_fires_only_after_the_full_duration_and_once():
    rule = rule_with_hold(hold_seconds=300, cooldown_seconds=300)
    doc, engine, published, events = engine_with([rule])
    clock = FakeClock()

    balance = {"grid_export": 900}
    for elapsed in (0, 100, 200, 299):
        result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=clock.now)
        assert result["r1"]["result"] in ("hold_pending",), f"fired too early at +{elapsed}s"
        clock.advance(100 if elapsed == 0 else (100 if elapsed < 200 else 99))

    result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] == "fired"
    assert len(published) == 1

    # Still true one tick later: does not fire again (edge-triggered).
    clock.advance(1)
    result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] == "fired"
    assert len(published) == 1


def test_tick_reports_a_history_event_on_firing():
    rule_def = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    history_events = []
    doc, engine, published, events = engine_with(
        [rule_def], history_sink=lambda rule_id, event: history_events.append((rule_id, event)))
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert len(history_events) == 1
    rule_id, event = history_events[0]
    assert rule_id == "r1"
    assert event["result"] == "fired"
    assert event["test"] is False
    assert event["actions"] == [{"topic": "werkstatt/wallbox/set", "payload": "1",
                                  "blocked": False, "reason": None, "type": "publish"}]


def test_tick_records_history_only_once_per_firing_episode():
    rule_def = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    history_events = []
    doc, engine, published, events = engine_with(
        [rule_def], history_sink=lambda rule_id, event: history_events.append((rule_id, event)))
    balance = {"grid_export": 900}
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1001.0)
    assert len(history_events) == 1


def test_tick_reports_a_blocked_history_event():
    rule_def = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    history_events = []
    doc = automation.RulesDocument(version=1, settings=automation.Settings(settling_seconds=0), rules=[rule_def])
    # Keine erlaubten Praefixe -> die publish-Aktion wird blockiert.
    executor = automation.ActionExecutor(publish_fn=lambda *a: None, publish_allowed_prefixes=[])
    engine = automation.Engine(executor, started_at=0, event_sink=lambda m: None,
                               history_sink=lambda rule_id, event: history_events.append((rule_id, event)))
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert history_events[0][1]["result"] == "blocked"
    assert history_events[0][1]["actions"][0]["blocked"] is True


def test_tick_without_a_history_sink_does_not_crash():
    rule_def = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    doc, engine, published, events = engine_with([rule_def])  # history_sink=None (Default)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert result["r1"]["result"] == "fired"


def test_a_dip_below_threshold_resets_the_hold_timer():
    rule = rule_with_hold(hold_seconds=300, cooldown_seconds=300)
    doc, engine, published, events = engine_with([rule])
    clock = FakeClock()

    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=clock.now)
    clock.advance(250)
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=clock.now)
    clock.advance(1)
    # Dip: raw condition goes false, resetting the hold timer.
    engine.tick(doc, balance={"grid_export": 500}, balance_age=0, topic_values={}, now_ts=clock.now)
    clock.advance(250)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] == "hold_pending"
    assert len(published) == 0


def rule_with_hold(hold_seconds, cooldown_seconds, hysteresis=0):
    return {
        "id": "r1", "name": "Test", "enabled": True, "cooldown_seconds": cooldown_seconds,
        "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                         "threshold": 800, "hysteresis": hysteresis, "hold_seconds": hold_seconds}],
        "actions": [{"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
                     "payload_source": "constant", "payload": "1"}],
    }


def test_hysteresis_holds_until_below_threshold_minus_hysteresis():
    rule = rule_with_hold(hold_seconds=0, cooldown_seconds=30, hysteresis=150)
    doc, engine, published, events = engine_with([rule])
    clock = FakeClock()

    # Cross above 800 to latch active.
    engine.tick(doc, balance={"grid_export": 850}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert len(published) == 1
    clock.advance(60)  # clear cooldown so a state change would be visible

    # 780 W is below 800 but still above 800-150=650: stays latched active.
    result = engine.tick(doc, balance={"grid_export": 780}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] == "fired"  # still true, already fired this episode

    clock.advance(60)
    # 640 W is below 650: latch releases, condition goes raw-false.
    result = engine.tick(doc, balance={"grid_export": 640}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] == "conditions_not_met"


def test_no_refire_during_cooldown_even_if_still_true():
    rule = rule_with_hold(hold_seconds=0, cooldown_seconds=300)
    doc, engine, published, events = engine_with([rule])
    clock = FakeClock()
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert len(published) == 1
    clock.advance(299)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=clock.now)
    assert result["r1"]["result"] in ("cooldown", "fired")
    assert len(published) == 1


def test_fresh_engine_instance_starts_the_hold_timer_at_zero():
    rule = rule_with_hold(hold_seconds=300, cooldown_seconds=300)
    doc, engine, published, events = engine_with([rule])
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1_700_000_000.0)
    assert result["r1"]["conditions"][0]["since"] == 1_700_000_000.0
    assert result["r1"]["result"] == "hold_pending"


def test_settling_window_suppresses_firing_right_after_start():
    rule = rule_with_hold(hold_seconds=0, cooldown_seconds=30)
    settings = automation.Settings(settling_seconds=60)
    doc, engine, published, events = engine_with([rule], settings=settings, started_at=1_700_000_000.0)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1_700_000_030.0)
    assert result["r1"]["result"] == "settling"
    assert len(published) == 0
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1_700_000_061.0)
    assert result["r1"]["result"] == "fired"


def test_publish_failure_still_starts_the_cooldown():
    def failing_publish(topic, payload, retain):
        raise RuntimeError("broker unreachable")

    rule = rule_with_hold(hold_seconds=0, cooldown_seconds=300)
    doc = automation.RulesDocument(version=1, settings=automation.Settings(settling_seconds=0), rules=[rule])
    executor = automation.ActionExecutor(publish_fn=failing_publish, publish_allowed_prefixes=["werkstatt/"])
    events = []
    engine = automation.Engine(executor, started_at=0.0, event_sink=events.append)

    first = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert first["r1"]["result"] == "error"
    second = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1001.0)
    assert second["r1"]["cooldown_remaining"] > 0 or second["r1"]["result"] in ("cooldown", "error")


def test_balance_gate_forces_balance_threshold_false_when_stale():
    rule = rule_with_hold(hold_seconds=0, cooldown_seconds=30)
    doc, engine, published, events = engine_with([rule])
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=999, topic_values={}, now_ts=1000.0)
    assert result["r1"]["result"] == "balance_stale"
    assert len(published) == 0


def test_balance_gate_does_not_affect_time_window_rules():
    rule = {
        "id": "r2", "name": "Time", "enabled": True, "cooldown_seconds": 30,
        "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
        "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}],
    }
    doc, engine, published, events = engine_with([rule])
    result = engine.tick(doc, balance=None, balance_age=999, topic_values={}, now_ts=1000.0)
    assert result["r2"]["result"] == "fired"


def test_event_ring_keeps_only_the_last_ten_newest_first():
    ring = automation.EventRing(maxlen=10)
    for i in range(15):
        ring.push(f"event {i}", at=float(i))
    items = ring.as_list()
    assert len(items) == 10
    assert items[0]["message"] == "event 14"
    assert items[-1]["message"] == "event 5"


def test_rule_history_caps_entries_per_rule():
    history = automation.RuleHistory(None)
    for i in range(15):
        history.record("r1", {"at": float(i)}, limit=10)
    items = history.as_list("r1")
    assert len(items) == 10
    assert items[0]["at"] == 14.0
    assert items[-1]["at"] == 5.0


def test_rule_history_round_trips_through_a_restart(tmp_path):
    path = str(tmp_path / "automation_history.json")
    history = automation.RuleHistory(path)
    history.record("r1", {"at": 1.0, "result": "fired"}, limit=10)
    history.record("r2", {"at": 2.0, "result": "blocked"}, limit=10)

    restarted = automation.RuleHistory(path)
    assert restarted.as_list("r1") == [{"at": 1.0, "result": "fired"}]
    assert restarted.as_list("r2") == [{"at": 2.0, "result": "blocked"}]


def test_rule_history_starts_empty_on_missing_file(tmp_path):
    history = automation.RuleHistory(str(tmp_path / "does_not_exist.json"))
    assert history.as_list("r1") == []


def test_rule_history_starts_empty_on_corrupt_file(tmp_path):
    path = tmp_path / "automation_history.json"
    path.write_text("not json")
    history = automation.RuleHistory(str(path))
    assert history.as_list("r1") == []


def test_rule_history_write_is_atomic(tmp_path):
    path = tmp_path / "automation_history.json"
    history = automation.RuleHistory(str(path))
    history.record("r1", {"at": 1.0}, limit=10)
    leftovers = [p for p in tmp_path.iterdir() if p.name.startswith(".automation_history-")]
    assert leftovers == []
    assert path.exists()


def test_build_history_document_wraps_the_per_rule_history_with_a_count():
    doc = automation.build_history_document({"r1": [{"at": 1.0, "result": "fired"}]}, at=5.0)
    assert doc == {"at": 5.0, "rules": {"r1": [{"at": 1.0, "result": "fired"}]}, "rule_count": 1}


def test_build_history_document_is_empty_for_no_history_enabled_rules():
    doc = automation.build_history_document({}, at=5.0)
    assert doc == {"at": 5.0, "rules": {}, "rule_count": 0}


def test_build_state_document_shape():
    doc = automation.build_state_document({"r1": {"enabled": True, "fire_count": 0, "result": "fired"}},
                                           [{"at": 1.0, "message": "x"}], at=2.0, online=True)
    assert doc == {
        "at": 2.0, "online": True,
        "rules": {"r1": {"enabled": True, "fire_count": 0, "result": "fired"}},
        "events": [{"at": 1.0, "message": "x"}],
        "scenarios": {},
        "rules_total": 1, "rules_enabled": 1, "rules_fired_total": 0,
    }


def test_build_state_document_counts_enabled_rules_and_sums_fire_count():
    rule_results = {
        "r1": {"enabled": True, "fire_count": 3},
        "r2": {"enabled": False, "fire_count": 0},
        "r3": {"enabled": True, "fire_count": 2},
    }
    doc = automation.build_state_document(rule_results, [], at=1.0, online=True)
    assert doc["rules_total"] == 3
    assert doc["rules_enabled"] == 2
    assert doc["rules_fired_total"] == 5


def test_change_gated_publisher_publishes_on_first_call():
    calls = []
    publisher = automation.ChangeGatedPublisher(publish_fn=lambda t, p: calls.append((t, p)), heartbeat_seconds=60)
    published = publisher.maybe_publish("t", {"a": 1}, now_ts=0)
    assert published is True
    assert len(calls) == 1


def test_change_gated_publisher_skips_unchanged_payload():
    calls = []
    publisher = automation.ChangeGatedPublisher(publish_fn=lambda t, p: calls.append((t, p)), heartbeat_seconds=60)
    publisher.maybe_publish("t", {"a": 1}, now_ts=0)
    published = publisher.maybe_publish("t", {"a": 1}, now_ts=1)
    assert published is False
    assert len(calls) == 1


def test_change_gated_publisher_publishes_on_change():
    calls = []
    publisher = automation.ChangeGatedPublisher(publish_fn=lambda t, p: calls.append((t, p)), heartbeat_seconds=60)
    publisher.maybe_publish("t", {"a": 1}, now_ts=0)
    published = publisher.maybe_publish("t", {"a": 2}, now_ts=1)
    assert published is True
    assert len(calls) == 2


def test_change_gated_publisher_heartbeats_even_without_a_change():
    calls = []
    publisher = automation.ChangeGatedPublisher(publish_fn=lambda t, p: calls.append((t, p)), heartbeat_seconds=60)
    publisher.maybe_publish("t", {"a": 1}, now_ts=0)
    published = publisher.maybe_publish("t", {"a": 1}, now_ts=61)
    assert published is True
    assert len(calls) == 2


def test_discovery_object_ids_covers_state_and_last_event():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    object_ids = [object_id for _component, object_id, _config in entries]
    assert object_ids == ["state", "last_event", "status", "test_result", "history"]
    state_config = next(config for _c, object_id, config in entries if object_id == "state")
    assert state_config.get("entity_category") == "diagnostic"
    last_event_config = next(config for _c, object_id, config in entries if object_id == "last_event")
    assert "entity_category" not in last_event_config
    status_config = next(config for _c, object_id, config in entries if object_id == "status")
    assert status_config.get("entity_category") == "diagnostic"
    assert status_config.get("state_topic") == "outstation/automation/settings/status"


def test_discovery_includes_a_history_entity_scoped_to_diagnostics():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    history_config = next(config for _c, object_id, config in entries if object_id == "history")
    assert history_config.get("entity_category") == "diagnostic"
    assert history_config.get("state_topic") == "outstation/automation/history"
    assert history_config.get("json_attributes_topic") == "outstation/automation/history"


# Dieselbe Teilmenge, die dashboard/internal/registry/registry.go:1311 parst -
# Dashboard und Home Assistant muessen denselben Wert aus dem Template ziehen.
_DASHBOARD_VALUE_TEMPLATE_RE = re.compile(
    r"^\{\{\s*value_json\.([A-Za-z0-9_]+)"
    r"(?:\[['\"]([^'\"]+)['\"]\])?"
    r"(?:\s*\|\s*default\(0\))?(?:\s*\|\s*int)?(?:\s*\|\s*timestamp_local)?\s*\}\}$"
)


def test_discovery_entities_have_value_templates_matching_dashboard_subset():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    for _component, object_id, config in entries:
        assert _DASHBOARD_VALUE_TEMPLATE_RE.match(config.get("value_template", "")), object_id


def test_discovery_entities_expose_full_payload_via_json_attributes_topic():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    for _component, object_id, config in entries:
        assert config.get("json_attributes_topic") == config.get("state_topic"), object_id


def test_state_entity_carries_measurement_metadata():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    state_config = next(config for _c, object_id, config in entries if object_id == "state")
    assert state_config.get("unit_of_measurement") == "Regeln"
    assert state_config.get("state_class") == "measurement"


def test_discovery_value_template_keys_exist_in_their_own_payload():
    """Ein Tippfehler zwischen value_template und dem tatsaechlich publizierten
    Payload ist in Home Assistant sonst nur eine stille 'unbekannt'-Entity."""
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    payloads = {
        "state": automation.build_state_document({"r1": {"enabled": True, "fire_count": 1}}, [], at=1.0, online=True),
        "last_event": {"at": 1.0, "message": "x"},
        "status": SlaveStatus().to_dict(),
        "test_result": {"at": 1.0, "rule_id": "r1", "action_index": 0, "status": "published",
                         "topic": "werkstatt/x/set", "payload": "on", "reason": None},
        "history": automation.build_history_document({"r1": [{"at": 1.0, "result": "fired"}]}, at=1.0),
    }
    for _component, object_id, config in entries:
        referenced = re.findall(r"value_json\.(\w+)", config.get("value_template", ""))
        assert referenced, object_id
        assert set(referenced) <= set(payloads[object_id]), (object_id, referenced)


class FakeClient:
    def __init__(self):
        self.published = []
        self.subscribed = []
        self.unsubscribed = []

    def publish(self, topic, payload=None, qos=0, retain=False):
        self.published.append((topic, payload, retain))

    def subscribe(self, topic, qos=0):
        self.subscribed.append(topic)

    def unsubscribe(self, topic):
        self.unsubscribed.append(topic)

    def state_payload(self, suffix="/state"):
        for topic, payload, _retain in reversed(self.published):
            if topic.endswith(suffix):
                return json.loads(payload)
        raise AssertionError(f"no payload published on a topic ending in {suffix!r}")


def doc_with_topics(*, conditions=None, source_topic=None):
    """Baut ein minimal-gueltiges RulesDocument, dessen Regel genau die
    uebergebenen (Bedingungs-Topic, Aktions-Quelltopic)-Kombination nutzt,
    fuer die required_topics()-Tests."""
    conditions = conditions or []
    if not conditions and not source_topic:
        return automation.RulesDocument(version=1, settings=automation.Settings(), rules=[])
    actions = (
        [{"type": "publish", "topic": "werkstatt/x/set", "retain": False, "payload_source": "topic",
          "source_topic": source_topic, "source_json_key": ""}]
        if source_topic else
        [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]
    )
    rule_conditions = [
        {"type": "topic_value", "topic": t, "json_key": "", "comparison": "equals", "text": "x", "hold_seconds": 0}
        for t in conditions
    ] or [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}]
    return automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[{"id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 30,
                "conditions": rule_conditions, "actions": actions}],
    )


def test_required_topics_always_includes_the_balance_topic():
    doc = automation.RulesDocument(version=1, settings=automation.Settings(), rules=[])
    service = automation.AutomationService.__new__(automation.AutomationService)  # no MQTT needed for this pure method
    service.test_command_topic = "outstation/automation/test/set"
    assert automation.BALANCE_TOPIC in service.required_topics(doc)


def test_required_topics_collects_condition_and_action_source_topics():
    doc = doc_with_topics(conditions=["bms/state"])
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.test_command_topic = "outstation/automation/test/set"
    topics = service.required_topics(doc)
    assert "bms/state" in topics
    assert automation.BALANCE_TOPIC in topics


def test_required_topics_includes_the_toggle_source_topic():
    doc = automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[{"id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 30,
                "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
                "actions": [{"type": "publish", "topic": "werkstatt/wallbox/set", "retain": False,
                             "payload_source": "toggle", "source_topic": "werkstatt/wallbox/state",
                             "payload_on": "ON", "payload_off": "OFF"}]}],
    )
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.test_command_topic = "outstation/automation/test/set"
    assert "werkstatt/wallbox/state" in service.required_topics(doc)


def test_apply_subscriptions_diffs_against_the_previous_set():
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.subscribed_topics = {"old/topic", automation.BALANCE_TOPIC}
    service.client = FakeClient()
    service.test_command_topic = "outstation/automation/test/set"
    new_doc = doc_with_topics(conditions=["new/topic"])
    service.apply_subscriptions(new_doc)
    assert "new/topic" in service.client.subscribed
    assert "old/topic" in service.client.unsubscribed
    assert service.subscribed_topics == {"new/topic", automation.BALANCE_TOPIC, service.test_command_topic}


class FakeSlave:
    def start(self, client):
        pass

    def note_update(self, client):
        pass


def test_on_connect_resubscribes_after_a_reconnect_with_an_unchanged_document():
    """Nach einem MQTT-Broker-Neustart feuert paho on_connect erneut, aber
    (bei clean_session=True) ohne Erinnerung an frueher gesetzte
    Subscriptions. apply_subscriptions() darf sich beim zweiten on_connect
    also nicht auf den alten subscribed_topics-Cache verlassen, sonst bleibt
    der Dienst nach einem Broker-Neustart auf keinem Topic mehr abonniert."""
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.doc = doc_with_topics(conditions=["bms/state"])
    service.subscribed_topics = set()
    service.client = FakeClient()
    service.slave = FakeSlave()
    service.startup_error = None
    service.base_topic = "outstation/automation"
    service.test_command_topic = "outstation/automation/test/set"
    service.service_config = type('obj', (object,), {'service_id': 'automation'})()

    service.on_connect(service.client, None, {}, 0)
    service.client.subscribed.clear()  # nur den zweiten (Reconnect-)Aufruf pruefen

    service.on_connect(service.client, None, {}, 0)

    assert "bms/state" in service.client.subscribed
    assert automation.BALANCE_TOPIC in service.client.subscribed


def test_device_block_hangs_the_automation_device_under_the_node():
    block = automation.device_block("automation", "energy_node")
    assert block == {"identifiers": ["automation"], "name": "Energie-Automationen", "manufacturer": "Energy Node", "via_device": "energy_node"}


def test_on_connect_announces_via_device_from_the_app_config():
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.doc = doc_with_topics(conditions=[])
    service.subscribed_topics = set()
    service.client = FakeClient()
    service.slave = FakeSlave()
    service.startup_error = None
    service.base_topic = "outstation/automation"
    service.test_command_topic = "outstation/automation/test/set"
    service.service_config = type('obj', (object,), {'service_id': 'automation'})()
    service.app_config = type('cfg', (object,), {'dashboard': type('d', (object,), {'node_device_id': 'node-x'})()})()
    seen = []
    original = automation.publish_discovery
    automation.publish_discovery = lambda client, device_id, component, object_id, config: seen.append(config)
    try:
        service.on_connect(service.client, None, {}, 0)
    finally:
        automation.publish_discovery = original
    assert seen and all(config["device"]["via_device"] == "node-x" for config in seen)


def test_load_initial_document_returns_the_loaded_doc_when_valid(tmp_path):
    path = write_doc(tmp_path, document())
    config_store = automation.ReloadableConfig(path, automation.load_and_validate)
    doc, error = automation.load_initial_document(config_store)
    assert error is None
    assert doc.rules[0]["id"] == "r1"


def test_load_initial_document_falls_back_to_empty_rules_when_invalid(tmp_path):
    path = tmp_path / "automation_rules.json"
    path.write_text("{not valid json")
    config_store = automation.ReloadableConfig(str(path), automation.load_and_validate)
    doc, error = automation.load_initial_document(config_store)
    assert error is not None
    assert doc.rules == []


def test_an_invalid_rules_file_at_startup_is_reported_by_the_slave(tmp_path):
    path = tmp_path / "automation_rules.json"
    path.write_text("{not valid json")
    config_store = ReloadableConfig(str(path), automation.load_and_validate)
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.config_store = config_store
    service.doc, service.startup_error = automation.load_initial_document(config_store)
    service.service_config = type('obj', (object,), {'service_id': 'automation'})()
    service.poll_core = lambda: None
    slave = service._make_slave()
    client = FakeClient()
    slave.note_update(client, ts=1)
    payload = client.state_payload(suffix="/settings/status")
    assert payload["runtime_status"] == "rejected"
    assert "invalid JSON" in payload["error"]
    assert payload["config_revision"] != ""


def test_reload_config_swaps_the_document_on_success(tmp_path):
    path = write_doc(tmp_path, document())
    config_store = automation.ReloadableConfig(path, automation.load_and_validate)
    doc, _ = automation.load_initial_document(config_store)
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.config_store = config_store
    service.doc = doc
    service.client = FakeClient()
    service.subscribed_topics = set()
    service.executor = automation.ActionExecutor(publish_fn=lambda *a: None, publish_allowed_prefixes=[])
    service.base_topic = "outstation/automation"
    service.test_command_topic = "outstation/automation/test/set"
    service._history_path = None
    service.history = automation.RuleHistory(None)

    new_rules = document(rules=[rule(id="r2")])
    Path(path).write_text(json.dumps(new_rules))
    service.reload_config()
    assert service.doc.rules[0]["id"] == "r2"


def test_reload_config_leaves_old_rules_active_on_invalid_reload(tmp_path):
    path = write_doc(tmp_path, document())
    config_store = automation.ReloadableConfig(path, automation.load_and_validate)
    doc, _ = automation.load_initial_document(config_store)
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.config_store = config_store
    service.doc = doc
    service.client = FakeClient()
    service.subscribed_topics = set()
    service.executor = automation.ActionExecutor(publish_fn=lambda *a: None, publish_allowed_prefixes=[])
    service._history_path = None
    service.history = automation.RuleHistory(None)

    Path(path).write_text("{not valid json")
    with pytest.raises(Exception):
        service.reload_config()
    assert service.doc.rules[0]["id"] == "r1"  # unchanged


def test_condition_value_reads_the_balance_field_and_threshold():
    cond = balance_condition(threshold=800)
    value, target = automation.condition_value(
        cond, balance={"grid_export": 620}, topic_values={}, now_ts=0)
    assert value == 620
    assert target == 800


def test_condition_value_is_none_when_the_balance_is_stale():
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800}
    value, target = automation.condition_value(cond, balance=None, topic_values={}, now_ts=0)
    assert value is None
    assert target == 800


def test_condition_value_reads_a_text_topic_value():
    cond = {"type": "topic_value", "topic": "werkstatt/mode", "json_key": "",
            "comparison": "equals", "text": "auto"}
    value, target = automation.condition_value(
        cond, balance=None, topic_values={"werkstatt/mode": "auto"}, now_ts=0)
    assert value == "auto"
    assert target == "auto"


def test_condition_value_reports_the_local_time_for_a_time_window():
    cond = {"type": "time_window", "start": "08:00", "end": "18:00", "weekdays": []}
    value, target = automation.condition_value(
        cond, balance=None, topic_values={}, now_ts=_timestamp_at(hour=14, minute=5, weekday=2))
    assert value == "14:05"
    assert target is None


def test_tick_reports_value_target_and_raw_met_per_condition():
    executor = automation.ActionExecutor(publish_fn=lambda *args: None, publish_allowed_prefixes=[])
    engine = automation.Engine(executor, started_at=0, event_sink=lambda message: None)
    doc = automation.RulesDocument(
        version=1,
        settings=automation.Settings(settling_seconds=0, balance_max_age_s=30),
        rules=[{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
                "conditions": [{"type": "balance_threshold", "field": "grid_export",
                                "comparison": "above", "threshold": 500, "hysteresis": 0,
                                "hold_seconds": 50}],
                "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    results = engine.tick(doc, balance={"grid_export": 620}, balance_age=1,
                          topic_values={}, now_ts=1000)
    report = results["r1"]["conditions"][0]
    assert report["value"] == 620
    assert report["target"] == 500
    assert report["raw_met"] is True
    assert report["met"] is False  # Haltedauer laeuft noch
    assert report["hold_remaining"] == 50


def test_tick_keeps_the_existing_condition_report_fields():
    executor = automation.ActionExecutor(publish_fn=lambda *args: None, publish_allowed_prefixes=[])
    engine = automation.Engine(executor, started_at=0, event_sink=lambda message: None)
    doc = automation.RulesDocument(
        version=1,
        settings=automation.Settings(settling_seconds=0, balance_max_age_s=30),
        rules=[{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
                "conditions": [{"type": "balance_threshold", "field": "grid_export",
                                "comparison": "above", "threshold": 500, "hysteresis": 0,
                                "hold_seconds": 0}],
                "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    results = engine.tick(doc, balance={"grid_export": 620}, balance_age=1,
                          topic_values={}, now_ts=1000)
    report = results["r1"]["conditions"][0]
    assert set(report) == {"met", "raw_met", "value", "target", "since", "hold_remaining"}


def _service_with(rules, *, prefixes=None, published=None, history_path=None, history_persist=True):
    """Baut einen AutomationService ohne MQTT-Client. published sammelt
    (topic, payload, retain)-Tupel aus _publish_action. history_path=None
    (Default) haelt die Historie im RAM, ohne die Platte zu beruehren."""
    from unittest.mock import Mock

    doc = automation.RulesDocument(
        version=1,
        settings=automation.Settings(settling_seconds=0, balance_max_age_s=30,
                                      publish_allowed_prefixes=prefixes or [],
                                      history_persist=history_persist),
        rules=rules)

    # Mock config objects for testing
    service_config = Mock()
    service_config.service_id = "automation"
    mqtt_config = Mock()

    # Mock config_store that returns the test doc
    config_store = Mock()
    config_store.load.return_value = doc
    config_store.load_or.return_value = (doc, None)

    service = automation.AutomationService(service_config, mqtt_config, config_store, history_path=history_path, started_at=0.0)
    sink = published if published is not None else []
    service._publish_action = lambda topic, payload, retain: sink.append((topic, payload, retain))
    service.executor.publish_fn = service._publish_action
    return service


def test_run_test_action_publishes_the_addressed_action():
    published = []
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "balance_threshold", "field": "grid_export",
                          "comparison": "above", "threshold": 500, "hold_seconds": 30}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"},
                      {"type": "publish", "topic": "werkstatt/heizstab/set", "retain": False,
                       "payload_source": "constant", "payload": "on"}]}],
        prefixes=["werkstatt/"], published=published)
    result = service.run_test_action('{"rule_id": "r1", "action_index": 1}', now_ts=1000)
    assert result["status"] == "published"
    assert result["topic"] == "werkstatt/heizstab/set"
    assert result["payload"] == "on"
    assert published == [("werkstatt/heizstab/set", "on", False)]


def test_run_test_action_does_not_touch_the_rule_state_machine():
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "balance_threshold", "field": "grid_export",
                          "comparison": "above", "threshold": 500, "hold_seconds": 30}],
          "actions": [{"type": "publish", "topic": "werkstatt/heizstab/set", "retain": False,
                       "payload_source": "constant", "payload": "on"}]}],
        prefixes=["werkstatt/"])
    service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000)
    runtime = service.engine._runtime.get("r1")
    assert runtime is None or (runtime.fire_count == 0
                               and runtime.last_fired_at is None
                               and runtime.fired_this_episode is False)


def test_run_test_action_works_on_a_disabled_rule():
    published = []
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": False, "cooldown_seconds": 300,
          "conditions": [{"type": "balance_threshold", "field": "grid_export",
                          "comparison": "above", "threshold": 500, "hold_seconds": 30}],
          "actions": [{"type": "publish", "topic": "werkstatt/heizstab/set", "retain": False,
                       "payload_source": "constant", "payload": "on"}]}],
        prefixes=["werkstatt/"], published=published)
    result = service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000)
    assert result["status"] == "published"
    assert len(published) == 1


def test_run_test_action_respects_publish_allowed_prefixes():
    published = []
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "balance_threshold", "field": "grid_export",
                          "comparison": "above", "threshold": 500, "hold_seconds": 30}],
          "actions": [{"type": "publish", "topic": "fremd/topic/set", "retain": False,
                       "payload_source": "constant", "payload": "on"}]}],
        prefixes=["werkstatt/"], published=published)
    result = service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000)
    assert result["status"] == "blocked"
    assert result["reason"] == "topic does not match any allowed prefix"
    assert published == []


def test_run_test_action_rejects_an_unknown_rule_id():
    service = _service_with([])
    result = service.run_test_action('{"rule_id": "gibtsnicht", "action_index": 0}', now_ts=1000)
    assert result["status"] == "error"
    assert "gibtsnicht" in result["reason"]


def test_run_test_action_rejects_an_out_of_range_action_index():
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    result = service.run_test_action('{"rule_id": "r1", "action_index": 7}', now_ts=1000)
    assert result["status"] == "error"
    assert "out of range" in result["reason"]


def test_run_test_action_rejects_a_malformed_payload():
    service = _service_with([])
    assert service.run_test_action("kein json", now_ts=1000)["status"] == "error"
    assert service.run_test_action('{"rule_id": 5, "action_index": "x"}', now_ts=1000)["status"] == "error"
    assert service.run_test_action('[]', now_ts=1000)["status"] == "error"


def test_run_test_action_records_an_event_marked_as_test():
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
          "actions": [{"type": "notification", "severity": "info", "title": "Titel", "message": "Text"}]}])
    service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000)
    messages = [entry["message"] for entry in service.events.as_list()]
    assert any(message.startswith("Test: ") for message in messages)


def test_engine_tick_records_history_for_a_history_enabled_rule(tmp_path):
    history_path = str(tmp_path / "automation_history.json")
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 0, "history_enabled": True,
          "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                          "threshold": 500, "hysteresis": 0, "hold_seconds": 0}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}],
        history_path=history_path)
    service.engine.tick(service.doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    events = service.history.as_list("r1")
    assert len(events) == 1
    assert events[0]["result"] == "fired"

    # ueberlebt einen Neustart: eine frische RuleHistory liest dieselbe Datei.
    restarted_history = automation.RuleHistory(history_path)
    assert restarted_history.as_list("r1")[0]["result"] == "fired"


def test_engine_tick_does_not_record_history_when_disabled():
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 30,
          "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    service.engine.tick(service.doc, balance=None, balance_age=None, topic_values={}, now_ts=1000.0)
    assert service.history.as_list("r1") == []


def test_run_test_action_records_history_marked_as_test(tmp_path):
    history_path = str(tmp_path / "automation_history.json")
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300, "history_enabled": True,
          "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
          "actions": [{"type": "notification", "severity": "info", "title": "Titel", "message": "Text"}]}],
        history_path=history_path)
    service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000.0)
    events = service.history.as_list("r1")
    assert len(events) == 1
    assert events[0]["test"] is True
    action = events[0]["actions"][0]
    assert action["type"] == "notification"
    assert action["severity"] == "info"
    assert action["title"] == "Titel"
    assert action["message"] == "Text"


def test_run_test_action_does_not_record_history_when_disabled():
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300,
          "conditions": [{"type": "time_window", "start": "00:00", "end": "23:59", "weekdays": []}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    service.run_test_action('{"rule_id": "r1", "action_index": 0}', now_ts=1000.0)
    assert service.history.as_list("r1") == []


def test_history_persist_false_keeps_events_in_ram_without_touching_disk(tmp_path):
    """settings.history_persist=False: die Regel zeichnet weiter auf (im RAM
    fuer die Oberflaeche), aber es entsteht keine Datei - selbst wenn ein
    history_path uebergeben wurde (der Fall im echten Dienst, wo der Pfad
    aus AppConfig.history_file() kommt und die persist-Entscheidung erst
    aus settings.history_persist folgt)."""
    history_path = str(tmp_path / "automation_history.json")
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 0, "history_enabled": True,
          "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                          "threshold": 500, "hysteresis": 0, "hold_seconds": 0}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}],
        history_path=history_path, history_persist=False)
    service.engine.tick(service.doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert service.history.as_list("r1")[0]["result"] == "fired"
    assert not Path(history_path).exists()


def test_poll_core_publishes_live_history_even_when_persist_is_off(tmp_path):
    """Der eigentliche gemeldete Bug: history_persist=False heisst nur 'keine
    Datei', nicht 'kein Verlauf im Dashboard'. poll_core() muss die
    RAM-Historie live ueber das history-Topic tragen, unabhaengig von der
    Datei."""
    history_path = str(tmp_path / "automation_history.json")
    service = _service_with(
        [{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 0, "history_enabled": True,
          "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                          "threshold": 500, "hysteresis": 0, "hold_seconds": 0}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]},
         {"id": "r2", "name": "Ohne Verlauf", "enabled": True, "cooldown_seconds": 0,
          "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                          "threshold": 500, "hysteresis": 0, "hold_seconds": 0}],
          "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}],
        history_path=history_path, history_persist=False)
    service.client = FakeClient()
    service.slave = FakeSlave()
    service.last_balance = {"grid_export": 900}
    service.last_balance_at = time.time()

    service.poll_core()

    payload = service.client.state_payload(suffix="/history")
    assert payload["rules"]["r1"][0]["result"] == "fired"
    assert payload["rule_count"] == 1
    assert "r2" not in payload["rules"]  # history_enabled=False -> nicht im Payload
    assert not Path(history_path).exists()  # history_persist=False -> weiterhin keine Datei


def test_reload_config_disables_disk_persistence_live_when_history_persist_turns_off(tmp_path):
    rules_path = write_doc(tmp_path, document(rules=[rule(history_enabled=True)]))
    history_path = str(tmp_path / "automation_history.json")
    config_store = automation.ReloadableConfig(rules_path, automation.load_and_validate)
    doc, _ = automation.load_initial_document(config_store)
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.config_store = config_store
    service.doc = doc
    service.client = FakeClient()
    service.subscribed_topics = set()
    service.executor = automation.ActionExecutor(publish_fn=lambda *a: None, publish_allowed_prefixes=[])
    service.base_topic = "outstation/automation"
    service.test_command_topic = "outstation/automation/test/set"
    service._history_path = history_path
    service.history = automation.RuleHistory(history_path)
    service.history.record("r1", {"at": 1.0, "result": "fired"}, limit=10)
    assert Path(history_path).exists()

    Path(rules_path).write_text(json.dumps(document(rules=[rule(history_enabled=True)],
                                                      settings={**minimal_settings(), "history_persist": False})))
    service.reload_config()
    assert service.history.path is None
    # bereits geschriebene Datei bleibt liegen (kein aktives Aufraeumen), aber
    # neue Eintraege landen nur noch im RAM.
    service.history.record("r1", {"at": 2.0, "result": "fired"}, limit=10)
    assert automation.RuleHistory(history_path).as_list("r1") == [{"at": 1.0, "result": "fired"}]
    assert service.history.as_list("r1")[0] == {"at": 2.0, "result": "fired"}


def test_required_topics_always_include_the_test_command_topic():
    service = _service_with([])
    assert service.test_command_topic in service.required_topics(service.doc)


def test_discovery_includes_a_test_result_entity():
    entries = automation.discovery_object_ids("automation", "outstation/automation", {"identifiers": ["automation"]})
    object_ids = [object_id for _component, object_id, _config in entries]
    assert "test_result" in object_ids


def test_balance_threshold_accepts_battery_soc():
    cond = {"type": "balance_threshold", "field": "battery_soc", "comparison": "below",
            "threshold": 20, "hysteresis": 0}
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert errors == []

    met, reason = automation.evaluate_condition_raw(
        cond, balance={"battery_soc": 18.5}, topic_values={}, now_ts=0)
    assert met is True and reason == ""

    met, reason = automation.evaluate_condition_raw(
        cond, balance={"battery_soc": 42.0}, topic_values={}, now_ts=0)
    assert met is False and reason == ""


def test_balance_threshold_accepts_battery_energy_kwh():
    cond = {"type": "balance_threshold", "field": "battery_energy_kwh", "comparison": "above",
            "threshold": 5, "hysteresis": 0}
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert errors == []

    met, _ = automation.evaluate_condition_raw(
        cond, balance={"battery_energy_kwh": 23.0}, topic_values={}, now_ts=0)
    assert met is True


def test_publish_action_accepts_battery_capacity_kwh_as_balance_field():
    action = {"type": "publish", "topic": "outstation/x/set", "payload_source": "balance",
              "field": "battery_capacity_kwh"}
    errors = []
    automation._validate_action(action, 0, errors)
    assert errors == []


def _entity_cond(**overrides):
    cond = {
        "type": "entity_value", "entity_id": "bank_a_soc",
        "topic": "outstation/battery_soc/state",
        "value_template": "{{ value_json.soc_a }}",
        "comparison": "below", "value": 20,
    }
    cond.update(overrides)
    return cond


def test_entity_value_validates_a_complete_condition():
    errors = []
    result = automation._validate_condition(_entity_cond(), 0, errors)
    assert errors == []
    assert result["hold_seconds"] == 0


def test_entity_value_rejects_a_wildcard_topic():
    errors = []
    automation._validate_condition(_entity_cond(topic="outstation/+/state"), 0, errors)
    assert any("topic" in e or "wildcard" in e for e in errors)


def test_entity_value_rejects_an_empty_entity_id():
    errors = []
    automation._validate_condition(_entity_cond(entity_id=""), 0, errors)
    assert any("entity_id" in e for e in errors)


def test_entity_value_rejects_an_unreadable_template():
    errors = []
    automation._validate_condition(_entity_cond(value_template="{{ value_json.a.b.c }}"), 0, errors)
    assert any("value_template" in e for e in errors)


def test_entity_value_accepts_an_empty_template():
    errors = []
    automation._validate_condition(_entity_cond(value_template=""), 0, errors)
    assert errors == []


def test_entity_value_rejects_a_bad_comparison():
    errors = []
    automation._validate_condition(_entity_cond(comparison="near"), 0, errors)
    assert any("comparison" in e for e in errors)


def test_entity_value_requires_a_number_for_above_below():
    errors = []
    automation._validate_condition(_entity_cond(comparison="above", value="viel"), 0, errors)
    assert any("number" in e for e in errors)


def test_entity_value_requires_text_or_value_for_equals():
    cond = _entity_cond(comparison="equals")
    del cond["value"]
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert any("text or value" in e for e in errors)


def test_entity_value_evaluates_below():
    cond = _entity_cond(comparison="below", value=20)
    payloads = {"outstation/battery_soc/state": '{"soc_a": 18.5}'}
    met, reason = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is True and reason == ""


def test_entity_value_evaluates_above():
    cond = _entity_cond(comparison="above", value=20)
    payloads = {"outstation/battery_soc/state": '{"soc_a": 18.5}'}
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is False


def test_entity_value_evaluates_equals_on_text():
    cond = _entity_cond(value_template="{{ value_json.mode }}", comparison="equals", text="ON")
    del cond["value"]
    payloads = {"outstation/battery_soc/state": '{"mode": "ON"}'}
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is True


def test_entity_value_equals_compares_against_gos_number_formatting():
    # Go gibt 80.0 als "80" aus, nicht als "80.0" - str(80.0) waere hier falsch.
    cond = _entity_cond(comparison="equals", text="80")
    del cond["value"]
    cond["value_template"] = "{{ value_json.soc_a }}"
    payloads = {"outstation/battery_soc/state": '{"soc_a": 80.0}'}
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is True


def test_entity_value_evaluates_not_equals():
    cond = _entity_cond(value_template="{{ value_json.mode }}", comparison="not_equals", text="ON")
    del cond["value"]
    payloads = {"outstation/battery_soc/state": '{"mode": "OFF"}'}
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is True


def test_entity_value_reports_topic_unknown():
    met, reason = automation.evaluate_condition_raw(
        _entity_cond(), balance={}, topic_values={}, now_ts=0)
    assert met is False and reason == "topic_unknown"


def test_entity_value_reports_value_unparseable_for_a_missing_key():
    payloads = {"outstation/battery_soc/state": '{"other": 1}'}
    met, reason = automation.evaluate_condition_raw(
        _entity_cond(), balance={}, topic_values=payloads, now_ts=0)
    assert met is False and reason == "value_unparseable"


def test_entity_value_reports_value_unparseable_for_a_non_numeric_value():
    cond = _entity_cond(value_template="{{ value_json.mode }}", comparison="below", value=20)
    payloads = {"outstation/battery_soc/state": '{"mode": "ON"}'}
    met, reason = automation.evaluate_condition_raw(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert met is False and reason == "value_unparseable"


def test_entity_value_condition_value_returns_value_and_target():
    payloads = {"outstation/battery_soc/state": '{"soc_a": 18.5}'}
    value, target = automation.condition_value(
        _entity_cond(), balance={}, topic_values=payloads, now_ts=0)
    assert value == 18.5
    assert target == 20


def test_entity_value_condition_value_returns_text_for_equals():
    cond = _entity_cond(value_template="{{ value_json.mode }}", comparison="equals", text="ON")
    del cond["value"]
    payloads = {"outstation/battery_soc/state": '{"mode": "OFF"}'}
    value, target = automation.condition_value(
        cond, balance={}, topic_values=payloads, now_ts=0)
    assert value == "OFF"
    assert target == "ON"


def test_entity_value_condition_value_is_none_without_a_payload():
    value, target = automation.condition_value(
        _entity_cond(), balance={}, topic_values={}, now_ts=0)
    assert value is None
    assert target == 20


def test_required_topics_includes_entity_value_topics():
    doc = automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[{
            "id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 60,
            "conditions": [_entity_cond()],
            "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}],
        }],
    )
    # Dasselbe Muster wie test_required_topics_collects_condition_and_action_source_topics
    # (Zeile 725): __new__ ohne __init__, weil required_topics eine reine
    # Funktion ist und kein MQTT braucht.
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.test_command_topic = "outstation/automation/test/set"
    assert "outstation/battery_soc/state" in service.required_topics(doc)


def test_entity_value_inherits_the_hold_seconds_guard_for_publish_rules():
    rule = {
        "id": "r1", "enabled": True, "cooldown_seconds": 60,
        "conditions": [_entity_cond(hold_seconds=5)],
        "actions": [{"type": "publish", "topic": "outstation/x/set",
                     "payload_source": "constant", "payload": "1"}],
    }
    errors = []
    automation._validate_rule(rule, 0, errors, set(), 30)
    assert any("hold_seconds must be >= 30" in e for e in errors)


def test_extract_value_returns_none_for_a_non_scalar_result():
    # Nicht in der geteilten Fixture: Go druckt hier seine eigene
    # Map-Darstellung, die Python bewusst nicht nachbaut.
    import ha_template
    assert ha_template.extract_value('{"a": {"b": 1}}', "{{ value_json.a }}") is None


def test_battery_soc_condition_type_is_rejected():
    cond = {"type": "battery_soc", "topic": "werkstatt/bms/state",
            "json_key": "soc_percent", "comparison": "above", "value": 80}
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert any("unknown type" in e for e in errors)


def test_publish_min_interval_defaults_to_30_and_regulator_interval_to_10(tmp_path):
    doc = automation.load_and_validate(write_doc(tmp_path, document()))
    assert doc.settings.publish_min_interval_s == 30
    assert doc.settings.regulator_interval_s == 10


def test_lower_publish_min_interval_allows_a_shorter_cooldown(tmp_path):
    settings = {**minimal_settings(), "publish_min_interval_s": 10}
    r = rule(cooldown_seconds=10, conditions=[balance_condition(hold_seconds=10)], actions=[publish_action()])
    automation.load_and_validate(write_doc(tmp_path, document([r], settings)))


def test_cooldown_below_the_configured_minimum_names_the_minimum(tmp_path):
    settings = {**minimal_settings(), "publish_min_interval_s": 60}
    r = rule(cooldown_seconds=30, conditions=[balance_condition(hold_seconds=60)], actions=[publish_action()])
    with pytest.raises(automation.RuleValidationError, match="cooldown_seconds must be >= 60"):
        automation.load_and_validate(write_doc(tmp_path, document([r], settings)))


@pytest.mark.parametrize("key", ["publish_min_interval_s", "regulator_interval_s"])
@pytest.mark.parametrize("value", [4, 3601, "10", True])
def test_interval_settings_reject_out_of_range_values(tmp_path, key, value):
    with pytest.raises(automation.RuleValidationError, match=f"settings.{key} must be a number between 5 and 3600"):
        automation.load_and_validate(write_doc(tmp_path, document(settings={**minimal_settings(), key: value})))


def test_repeat_fires_again_after_repeat_seconds_while_conditions_hold():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 60
    doc, engine, published, _ = engine_with([r])
    balance = {"grid_export": 900}
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1059.0)
    assert len(published) == 1
    result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1060.0)
    assert len(published) == 2
    assert result["r1"]["result"] == "fired"
    assert result["r1"]["fire_count"] == 2


def test_repeat_stops_when_the_episode_ends():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 60
    doc, engine, published, _ = engine_with([r])
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance={"grid_export": 0}, balance_age=0, topic_values={}, now_ts=1030.0)
    engine.tick(doc, balance={"grid_export": 0}, balance_age=0, topic_values={}, now_ts=1059.0)
    assert len(published) == 1
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1090.0)
    assert len(published) == 2
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1100.0)
    assert len(published) == 2


def test_a_new_episode_inside_the_repeat_window_fires_as_a_new_firing():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 60
    history = []
    doc, engine, published, _ = engine_with([r], history_sink=lambda rid, entry: history.append((rid, entry)))
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance={"grid_export": 0}, balance_age=0, topic_values={}, now_ts=1030.0)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1040.0)
    assert len(published) == 2
    assert result["r1"]["result"] == "fired"
    assert result["r1"]["fire_count"] == 2
    assert len(history) == 2


def test_repeat_records_history_only_for_the_first_firing_of_an_episode():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 60
    history = []
    doc, engine, published, _ = engine_with([r], history_sink=lambda rid, entry: history.append((rid, entry)))
    balance = {"grid_export": 900}
    for now_ts in (1000.0, 1060.0, 1120.0):
        result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=now_ts)
        assert result["r1"]["result"] == "fired"
    assert len(published) == 3
    assert len(history) == 1


def test_trigger_count_counts_episodes_not_repeats():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 30
    doc, engine, published, _ = engine_with([r])
    balance = {"grid_export": 900}
    result = {}
    for now_ts in range(1000, 1101, 10):
        result = engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=float(now_ts))
    assert result["r1"]["fire_count"] > 1
    assert result["r1"]["trigger_count"] == 1


def test_trigger_count_increments_per_episode():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    doc, engine, published, _ = engine_with([r])
    engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance={"grid_export": 0}, balance_age=0, topic_values={}, now_ts=1010.0)
    result = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1020.0)
    assert len(published) == 2
    assert result["r1"]["trigger_count"] == 2


def test_repeat_zero_keeps_the_edge_triggered_behaviour():
    r = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    r["repeat_seconds"] = 0
    doc, engine, published, _ = engine_with([r])
    balance = {"grid_export": 900}
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=1000.0)
    engine.tick(doc, balance=balance, balance_age=0, topic_values={}, now_ts=2000.0)
    assert len(published) == 1


def test_repeat_with_a_toggle_action_is_rejected(tmp_path):
    toggle = publish_action(payload_source="toggle", source_topic="werkstatt/x/state",
                            payload_on="ON", payload_off="OFF")
    r = rule(cooldown_seconds=30, repeat_seconds=60, conditions=[balance_condition(hold_seconds=30)],
             actions=[notification_action(), toggle])
    with pytest.raises(automation.RuleValidationError, match=r"repeat_seconds is not allowed with toggle action\[1\]"):
        automation.load_and_validate(write_doc(tmp_path, document([r])))


def test_repeat_below_the_publish_minimum_is_rejected(tmp_path):
    r = rule(cooldown_seconds=30, repeat_seconds=20, conditions=[balance_condition(hold_seconds=30)],
             actions=[publish_action()])
    with pytest.raises(automation.RuleValidationError, match="repeat_seconds must be >= 30"):
        automation.load_and_validate(write_doc(tmp_path, document([r])))


def test_repeat_on_a_notification_only_rule_has_no_minimum(tmp_path):
    r = rule(repeat_seconds=5)
    automation.load_and_validate(write_doc(tmp_path, document([r])))  # no raise


def test_month_days_checked_on_start_day():
    # Fenster am 1. von 23:00 bis 01:00 - um 00:30 am 2. ist es noch der 1. als Starttag.
    cond = {"type": "time_window", "start": "23:00", "end": "01:00", "weekdays": [], "month_days": [1]}
    at_0030_on_2nd = datetime.datetime(2026, 3, 2, 0, 30).timestamp()
    met, reason = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={}, now_ts=at_0030_on_2nd)
    assert met is True and reason == ""

    # Am 2. um 23:00 startet das Fenster am 2., der ist nicht in month_days.
    at_2300_on_2nd = datetime.datetime(2026, 3, 2, 23, 0).timestamp()
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={}, now_ts=at_2300_on_2nd)
    assert met is False

    # Mit month_days [2] zaehlt der Starttag 1. nicht mehr, auch wenn der 2. die Nacht enthaelt.
    cond["month_days"] = [2]
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={}, now_ts=at_0030_on_2nd)
    assert met is False


def test_month_days_validation_rejects_32():
    errors = []
    result = automation._validate_condition(
        {"type": "time_window", "start": "08:00", "end": "18:00", "month_days": [32]}, 0, errors)
    assert any("month_days" in e for e in errors)
    assert result["month_days"] == [32]


def test_month_days_validation_rejects_zero_and_non_numbers_and_defaults_to_empty():
    for bad in ([0], [True], ["3"], 5):
        errors = []
        automation._validate_condition(
            {"type": "sun_window", "from": "sunrise", "to": "sunset", "month_days": bad}, 0, errors)
        assert any("month_days" in e for e in errors), bad
    errors = []
    result = automation._validate_condition(
        {"type": "sun_window", "from": "sunrise", "to": "sunset"}, 0, errors)
    assert errors == [] and result["month_days"] == []


def _stale_cond(**overrides):
    cond = {"type": "topic_value", "topic": "outstation/battery_soc/state",
            "comparison": "stale", "max_age_s": 900, "json_key": ""}
    cond.update(overrides)
    return cond


def test_stale_true_after_max_age():
    now = 1_700_000_000.0
    cond = _stale_cond()
    met, reason = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={"outstation/battery_soc/state": "{}"}, now_ts=now,
        topic_seen_at={"outstation/battery_soc/state": now - 901}, started_at=now - 5000)
    assert met is True and reason == ""

    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={"outstation/battery_soc/state": "{}"}, now_ts=now,
        topic_seen_at={"outstation/battery_soc/state": now - 899}, started_at=now - 5000)
    assert met is False


def test_stale_counts_from_start_when_never_seen():
    now = 1_700_000_000.0
    met, reason = automation.evaluate_condition_raw(
        _stale_cond(), balance={}, topic_values={}, now_ts=now,
        topic_seen_at={}, started_at=now - 100)
    assert met is False and reason == ""

    met, _ = automation.evaluate_condition_raw(
        _stale_cond(), balance={}, topic_values={}, now_ts=now,
        topic_seen_at={}, started_at=now - 1000)
    assert met is True


def test_stale_reports_topic_unknown_without_seen_data():
    met, reason = automation.evaluate_condition_raw(
        _stale_cond(), balance={}, topic_values={}, now_ts=1_700_000_000.0)
    assert met is False and reason == "topic_unknown"


def test_stale_requires_positive_max_age():
    for bad in (0, -5, "900", None, True):
        errors = []
        automation._validate_condition(_stale_cond(max_age_s=bad), 0, errors)
        assert any("max_age_s" in e for e in errors), bad

    errors = []
    automation._validate_condition(_stale_cond(), 0, errors)
    assert errors == []

    errors = []
    automation._validate_condition(_entity_cond(comparison="stale", max_age_s=0), 0, errors)
    assert any("max_age_s" in e for e in errors)


def test_stale_condition_value_returns_age_and_max_age():
    now = 1_700_000_000.0
    value, target = automation.condition_value(
        _stale_cond(), balance={}, topic_values={}, now_ts=now,
        topic_seen_at={"outstation/battery_soc/state": now - 120}, started_at=now - 5000)
    assert value == 120 and target == 900


def test_stale_on_entity_value_uses_the_same_clock():
    now = 1_700_000_000.0
    cond = _entity_cond(comparison="stale", max_age_s=60)
    met, _ = automation.evaluate_condition_raw(
        cond, balance={}, topic_values={}, now_ts=now,
        topic_seen_at={"outstation/battery_soc/state": now - 61}, started_at=now - 5000)
    assert met is True


def test_engine_passes_topic_seen_at_to_stale_conditions():
    now = 1_700_000_000.0
    rule_stale = rule(conditions=[_stale_cond()], cooldown_seconds=0)
    doc, engine, _published, _events = engine_with([rule_stale], started_at=now - 5000)
    result = engine.tick(doc, balance=None, balance_age=None, topic_values={}, now_ts=now,
                         topic_seen_at={"outstation/battery_soc/state": now - 901})
    assert result["r1"]["result"] == "fired"

    result = engine.tick(doc, balance=None, balance_age=None, topic_values={}, now_ts=now,
                         topic_seen_at={"outstation/battery_soc/state": now - 10})
    assert result["r1"]["result"] == "conditions_not_met"


def test_service_records_when_a_topic_last_arrived():
    from unittest.mock import Mock

    service = _service_with([rule(conditions=[_stale_cond()])])
    service.slave = Mock(handle_message=Mock(return_value=False))
    before = time.time()
    msg = Mock(topic="outstation/battery_soc/state", payload=b"{}")
    service.on_message(None, None, msg)
    assert "outstation/battery_soc/state" in service.topic_seen_at
    assert service.topic_seen_at["outstation/battery_soc/state"] >= before


def test_rule_history_survives_write_error(tmp_path):
    blocker = tmp_path / "datei"
    blocker.write_text("")  # the history directory can never be created
    history = automation.RuleHistory(str(blocker / "automation_history.json"))
    history.record("r1", {"at": 1.0}, limit=10)  # must not raise
    assert history.as_list("r1") == [{"at": 1.0}]


# --- Lernwerte in Bedingungen (Task 2 PR 3) ---------------------------------

LEARNED_GRID_LIMIT = "outstation/energy_node/learned/site/grid_limit"
LEARNED_DAY_START = "outstation/energy_node/learned/site/day_start"
LEARNED_HOLD = "outstation/energy_node/learned/site/hold_s"
LEARNED_HOUSE = "outstation/energy_node/learned/site/house_state"


def _learned_payload(value, at):
    return json.dumps({"value": value, "n": 3, "at": at})


def _grid_limit_ref(**overrides):
    ref = {"learned": "site/grid_limit", "min": 500, "max": 2000, "fallback": 800}
    ref.update(overrides)
    return ref


def _met(conditions, *, topic_values=None, now_ts=1000, balance=None, runtimes=None):
    runtimes = runtimes or [automation.ConditionRuntime() for _ in conditions]
    return automation.evaluate_conditions(conditions, runtimes, balance=balance,
                                          topic_values=topic_values or {}, now_ts=now_ts, location=None)


def _tick_one(conditions, *, topic_values=None, now_ts=1000, balance=None):
    executor = automation.ActionExecutor(publish_fn=lambda *args: None, publish_allowed_prefixes=[])
    engine = automation.Engine(executor, started_at=0, event_sink=lambda message: None)
    doc = automation.RulesDocument(
        version=1, settings=automation.Settings(settling_seconds=0, balance_max_age_s=30),
        rules=[{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300, "conditions": conditions,
                "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
    return engine.tick(doc, balance=balance, balance_age=1, topic_values=topic_values or {}, now_ts=now_ts)["r1"]


def test_learned_threshold_compares_against_the_learned_value():
    cond = balance_condition(threshold=_grid_limit_ref(), hysteresis=0, hold_seconds=0)
    topics = {LEARNED_GRID_LIMIT: _learned_payload(1350, at=1000)}
    report = _tick_one([cond], topic_values=topics, balance={"grid_export": 1400})["conditions"][0]
    assert report["met"] is True
    assert report["target"] == 1350
    assert report["learned"] == {"threshold": "learned"}


def test_learned_threshold_without_payload_uses_the_fallback():
    cond = balance_condition(threshold=_grid_limit_ref(), hysteresis=0, hold_seconds=0)
    report = _tick_one([cond], balance={"grid_export": 1400})["conditions"][0]
    assert report["target"] == 800
    assert report["learned"] == {"threshold": "fallback"}


def test_learned_threshold_hysteresis_holds_like_a_fixed_one():
    def raw_series(threshold):
        cond = balance_condition(threshold=threshold, hysteresis=100, hold_seconds=0)
        executor = automation.ActionExecutor(publish_fn=lambda *args: None, publish_allowed_prefixes=[])
        engine = automation.Engine(executor, started_at=0, event_sink=lambda message: None)
        doc = automation.RulesDocument(
            version=1, settings=automation.Settings(settling_seconds=0, balance_max_age_s=30),
            rules=[{"id": "r1", "name": "R", "enabled": True, "cooldown_seconds": 300, "conditions": [cond],
                    "actions": [{"type": "notification", "severity": "info", "title": "t", "message": "m"}]}])
        topics = {LEARNED_GRID_LIMIT: _learned_payload(1350, at=1000)}
        series = []
        for balance, now in ((1400, 1000), (1300, 1001)):
            result = engine.tick(doc, balance={"grid_export": balance}, balance_age=1,
                                 topic_values=topics, now_ts=now)
            series.append(result["r1"]["conditions"][0]["raw_met"])
        return series

    assert raw_series(_grid_limit_ref()) == raw_series(1350) == [True, True]


def test_learned_time_window_end_follows_the_start_with_an_offset():
    start = {"learned": "site/day_start", "min": "06:00", "max": "10:00", "fallback": "08:00"}
    end = dict(start, offset=5)
    cond = {"type": "time_window", "start": start, "end": end, "weekdays": []}
    topics = {LEARNED_DAY_START: _learned_payload("08:00", at=1000)}

    def open_at(hour, minute):
        return _met([cond], topic_values=topics, now_ts=_timestamp_at(hour, minute, weekday=0)).all_raw

    assert open_at(7, 59) is False
    assert open_at(8, 0) is True
    assert open_at(8, 4) is True
    assert open_at(8, 5) is False


def test_learned_hold_seconds_waits_the_learned_time():
    hold = {"learned": "site/hold_s", "min": 60, "max": 600, "fallback": 300}
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above",
            "threshold": 800, "hysteresis": 0, "hold_seconds": hold}
    topics = {LEARNED_HOLD: _learned_payload(120, at=1000)}
    runtimes = [automation.ConditionRuntime()]

    def held_at(now_ts):
        return _met([cond], topic_values=topics, now_ts=now_ts, balance={"grid_export": 900},
                    runtimes=runtimes).all_held

    assert held_at(1000) is False
    assert held_at(1119) is False
    assert held_at(1120) is True


def test_learned_state_quiet_and_fresh_is_met():
    cond = {"type": "learned_state", "learned": "site/house_state", "equals": "quiet",
            "fallback": "active", "max_age_s": 7200, "hold_seconds": 0}
    topics = {LEARNED_HOUSE: _learned_payload("quiet", at=1000 - 60)}
    result = _met([cond], topic_values=topics, now_ts=1000)
    assert result.all_raw is True
    assert result.reports[0]["value"] == "quiet"
    assert result.reports[0]["target"] == "quiet"
    assert result.reports[0]["learned"] == {"learned": "learned"}


def test_learned_state_older_than_max_age_falls_back_and_is_not_met():
    cond = {"type": "learned_state", "learned": "site/house_state", "equals": "quiet",
            "fallback": "active", "max_age_s": 7200, "hold_seconds": 0}
    topics = {LEARNED_HOUSE: _learned_payload("quiet", at=1000 - 3 * 3600)}
    result = _met([cond], topic_values=topics, now_ts=1000)
    assert result.all_raw is False
    assert result.reports[0]["value"] == "active"
    assert result.reports[0]["learned"] == {"learned": "fallback"}


def test_validation_accepts_a_learned_threshold_and_rejects_a_learned_value_with_equals():
    errors = []
    automation._validate_condition(balance_condition(threshold=_grid_limit_ref()), 0, errors)
    assert errors == []

    equals_with_ref = {"type": "topic_value", "topic": "x/y", "comparison": "equals", "text": "a",
                       "value": _grid_limit_ref()}
    errors = []
    automation._validate_condition(equals_with_ref, 0, errors)
    assert errors

    above_with_ref = {"type": "topic_value", "topic": "x/y", "comparison": "above",
                      "value": _grid_limit_ref()}
    errors = []
    automation._validate_condition(above_with_ref, 0, errors)
    assert errors == []


def test_validation_rejects_a_learned_value_on_chain_value():
    cond = {"type": "chain_value", "chain_id": "wp", "field": "loss_w", "comparison": "above",
            "value": _grid_limit_ref()}
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert errors


def test_validation_requires_equals_fallback_and_a_positive_max_age_for_learned_state():
    base = {"type": "learned_state", "learned": "site/house_state", "equals": "quiet", "fallback": "active"}
    errors = []
    automation._validate_condition(dict(base), 0, errors)
    assert errors == []

    errors = []
    automation._validate_condition({**base, "equals": ""}, 0, errors)
    assert errors

    errors = []
    automation._validate_condition({**base, "max_age_s": 0}, 0, errors)
    assert errors


def test_validation_checks_the_minimum_interval_of_a_learned_hold_seconds():
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above", "threshold": 800,
            "hysteresis": 0, "hold_seconds": {"learned": "site/hold_s", "min": 10, "max": 600, "fallback": 300}}
    errors = []
    automation._validate_rule(rule(conditions=[cond], actions=[publish_action()]), 0, errors, set(), 30)
    assert any("hold_seconds" in error for error in errors)


def test_state_document_of_a_rule_with_learned_conditions_stays_under_4096_bytes():
    rules = []
    topics = {}
    for index in range(10):
        rules.append({"id": f"r{index}", "name": "R", "enabled": True, "cooldown_seconds": 300,
                      "conditions": [
                          balance_condition(threshold=_grid_limit_ref(), hysteresis=0, hold_seconds=0),
                          {"type": "learned_state", "learned": "site/house_state", "equals": "quiet",
                           "fallback": "active", "max_age_s": 7200, "hold_seconds": 0}],
                      "actions": [notification_action()]})
    topics[LEARNED_GRID_LIMIT] = _learned_payload(1350, at=1000)
    topics[LEARNED_HOUSE] = _learned_payload("quiet", at=1000)
    executor = automation.ActionExecutor(publish_fn=lambda *args: None, publish_allowed_prefixes=[])
    engine = automation.Engine(executor, started_at=0, event_sink=lambda message: None)
    doc = automation.RulesDocument(version=1, settings=automation.Settings(settling_seconds=0, balance_max_age_s=30),
                                   rules=rules)
    results = engine.tick(doc, balance={"grid_export": 1400}, balance_age=1, topic_values=topics, now_ts=1000)
    for rule_id, result in results.items():
        assert len(json.dumps(result).encode("utf-8")) < 4096, rule_id


def test_required_topics_includes_the_learned_topics_of_rules():
    cond = balance_condition(threshold=_grid_limit_ref())
    doc = automation.RulesDocument(
        version=1, settings=automation.Settings(),
        rules=[{"id": "r1", "name": "n", "enabled": True, "cooldown_seconds": 30,
                "conditions": [cond, {"type": "learned_state", "learned": "site/house_state", "equals": "quiet",
                                      "fallback": "active"}],
                "actions": [notification_action()]}])
    service = automation.AutomationService.__new__(automation.AutomationService)
    service.test_command_topic = "outstation/automation/test/set"
    topics = service.required_topics(doc)
    assert LEARNED_GRID_LIMIT in topics
    assert LEARNED_HOUSE in topics


def test_validation_accepts_learned_hold_seconds_on_windows_and_rejects_bad_learned_state_key():
    hold = {"learned": "site/hold_s", "min": 60, "max": 600, "fallback": 300}
    for cond in ({"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [], "hold_seconds": hold},
                 {"type": "sun_window", "from": "sunrise", "to": "sunset", "hold_seconds": hold}):
        errors = []
        automation._validate_condition(cond, 0, errors)
        assert errors == [], cond["type"]

    errors = []
    automation._validate_condition({"type": "learned_state", "learned": "../x", "equals": "quiet",
                                    "fallback": "active"}, 0, errors)
    assert errors


def test_learned_hold_seconds_on_time_window_waits_the_learned_time():
    hold = {"learned": "site/hold_s", "min": 60, "max": 600, "fallback": 300}
    cond = {"type": "time_window", "start": "08:00", "end": "09:00", "weekdays": [], "hold_seconds": hold}
    topics = {LEARNED_HOLD: _learned_payload(120, at=_timestamp_at(8, 0, weekday=0))}
    runtimes = [automation.ConditionRuntime()]

    def held_at(now_ts):
        return _met([cond], topic_values=topics, now_ts=now_ts, runtimes=runtimes).all_held

    start = _timestamp_at(8, 0, weekday=0)
    assert held_at(start) is False
    assert held_at(start + 119) is False
    assert held_at(start + 120) is True


@pytest.mark.parametrize("hold", ["60", {"min": 60}, [60], True])
def test_hold_seconds_that_is_neither_number_nor_reference_is_an_error(hold):
    cond = {"type": "balance_threshold", "field": "grid_export", "comparison": "above",
            "threshold": 5, "hold_seconds": hold}
    errors = []
    automation._validate_condition(cond, 0, errors)
    assert errors == ["condition[0]: hold_seconds must be a number or a learned value"]


@pytest.mark.parametrize("hold", ["60", {"min": 60}, [60]])
def test_malformed_hold_seconds_on_a_publish_rule_is_reported_not_raised(hold):
    rule = {
        "id": "r1", "enabled": True, "cooldown_seconds": 60,
        "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                        "threshold": 5, "hold_seconds": hold}],
        "actions": [{"type": "publish", "topic": "outstation/x/set",
                     "payload_source": "constant", "payload": "1"}],
    }
    errors = []
    automation._validate_rule(rule, 0, errors, set(), 30)
    assert "condition[0]: hold_seconds must be a number or a learned value" in errors[0]
    assert len(errors) == 1


LEARNED_FROM = {"suggestion": "Pumpe bei Export", "kind": "threshold", "at": 1700000000}


def test_learned_from_passes_validation_for_rule_and_scenario(tmp_path):
    scenario = {"id": "s1", "name": "S", "enabled": True, "learned_from": LEARNED_FROM,
                "when": {"conditions": [{"type": "sun_window", "from": "sunrise", "to": "sunset"}]}}
    doc = document(rules=[rule(learned_from=LEARNED_FROM)])
    doc["scenarios"] = [scenario]
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.rules[0]["learned_from"] == LEARNED_FROM
    assert result.scenarios[0]["learned_from"] == LEARNED_FROM


def test_learned_from_stays_out_of_state_and_history():
    rule_def = rule_with_hold(hold_seconds=0, cooldown_seconds=0)
    rule_def["learned_from"] = LEARNED_FROM
    history_events = []
    doc, engine, published, events = engine_with(
        [rule_def], history_sink=lambda rule_id, event: history_events.append((rule_id, event)))
    results = engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    assert results["r1"]["result"] == "fired"
    state_doc = automation.build_state_document(results, events, at=1000.0, online=True)
    assert "learned_from" not in json.dumps(state_doc)
    assert len(history_events) == 1
    assert "learned_from" not in json.dumps(history_events[0][1])


def test_settings_ha_forward_defaults(tmp_path):
    result = automation.load_and_validate(write_doc(tmp_path, document()))
    assert result.settings.ha_forward_enabled is True
    assert result.settings.ha_forward_min_severity == "info"


def test_settings_ha_forward_explicit_off_is_kept(tmp_path):
    doc = document(settings={**minimal_settings(), "ha_forward_enabled": False})
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.settings.ha_forward_enabled is False


def test_settings_ha_forward_explicit_values_are_kept(tmp_path):
    doc = document(settings={**minimal_settings(), "ha_forward_enabled": True, "ha_forward_min_severity": "critical"})
    result = automation.load_and_validate(write_doc(tmp_path, doc))
    assert result.settings.ha_forward_enabled is True
    assert result.settings.ha_forward_min_severity == "critical"


def test_settings_ha_forward_min_severity_must_be_known(tmp_path):
    doc = document(settings={**minimal_settings(), "ha_forward_min_severity": "loud"})
    with pytest.raises(automation.RuleValidationError, match="settings.ha_forward_min_severity must be info/warning/critical"):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_settings_ha_forward_enabled_must_be_bool(tmp_path):
    doc = document(settings={**minimal_settings(), "ha_forward_enabled": "yes"})
    with pytest.raises(automation.RuleValidationError, match="settings.ha_forward_enabled must be a boolean"):
        automation.load_and_validate(write_doc(tmp_path, doc))


def test_notification_forward_ha_must_be_bool(tmp_path):
    doc = document(rules=[rule(actions=[{**notification_action(), "forward_ha": "no"}])])
    with pytest.raises(automation.RuleValidationError, match="forward_ha must be a boolean"):
        automation.load_and_validate(write_doc(tmp_path, doc))


NOTIFY_ACTION = {"type": "notification", "severity": "warning", "title": "Akku", "message": "leer"}
NOTIFY_SRC = {"id": "r1", "name": "Akku leer", "kind": "rule"}


def test_notification_event_fields():
    s = automation.Settings(ha_forward_enabled=True, ha_forward_min_severity="warning")
    action = {"type": "notification", "severity": "critical", "title": "Akku", "message": "leer"}
    ev = automation.build_notification_event(action, NOTIFY_SRC, s, at=100.5, event_id="abc")
    assert ev == {"id": "abc", "rule_id": "r1", "rule_name": "Akku leer", "kind": "rule", "severity": "critical",
                  "title": "Akku", "message": "leer", "at": 100.5, "ha": True}


def test_notification_event_below_min_severity_not_forwarded():
    s = automation.Settings(ha_forward_enabled=True, ha_forward_min_severity="warning")
    ev = automation.build_notification_event({**NOTIFY_ACTION, "severity": "info"}, NOTIFY_SRC, s, at=1, event_id="x")
    assert ev["ha"] is False


def test_notification_event_global_off_not_forwarded():
    ev = automation.build_notification_event(NOTIFY_ACTION, NOTIFY_SRC, automation.Settings(ha_forward_enabled=False), at=1, event_id="x")
    assert ev["ha"] is False


def test_notification_event_forward_ha_false_not_forwarded():
    s = automation.Settings(ha_forward_enabled=True)
    ev = automation.build_notification_event({**NOTIFY_ACTION, "forward_ha": False}, NOTIFY_SRC, s, at=1, event_id="x")
    assert ev["ha"] is False


def test_notification_event_forward_ha_missing_means_on():
    s = automation.Settings(ha_forward_enabled=True)
    ev = automation.build_notification_event(NOTIFY_ACTION, NOTIFY_SRC, s, at=1, event_id="x")
    assert ev["ha"] is True


def test_notification_event_rule_without_name_uses_id():
    s = automation.Settings()
    src = {"id": "r9", "kind": "rule"}
    ev = automation.build_notification_event(NOTIFY_ACTION, src, s, at=1, event_id="x")
    assert ev["rule_name"] == "r9"


def test_executor_calls_notification_fn_with_source():
    calls = []
    ex = automation.ActionExecutor(publish_fn=None, publish_allowed_prefixes=[],
                                   notification_fn=lambda a, s: calls.append((a, s)))
    ex.execute(NOTIFY_ACTION, balance=None, topic_values={}, event_sink=lambda m: None, source=NOTIFY_SRC)
    assert calls == [(NOTIFY_ACTION, NOTIFY_SRC)]


def test_executor_without_source_does_not_notify():
    calls = []
    ex = automation.ActionExecutor(publish_fn=None, publish_allowed_prefixes=[],
                                   notification_fn=lambda a, s: calls.append(a))
    ex.execute(NOTIFY_ACTION, balance=None, topic_values={}, event_sink=lambda m: None)
    assert calls == []


def _notification_publishes(client):
    return [(t, p, r) for t, p, r in client.published if t == "outstation/automation/notification"]


def test_rule_fire_publishes_notification_event():
    service = _service_with(
        [{"id": "r1", "name": "Akku leer", "enabled": True, "cooldown_seconds": 0,
          "conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                          "threshold": 500, "hysteresis": 0, "hold_seconds": 0}],
          "actions": [{"type": "notification", "severity": "critical", "title": "Akku", "message": "leer"}]}])
    service.doc.settings.ha_forward_enabled = True
    service.client = FakeClient()
    service.engine.tick(service.doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    published = _notification_publishes(service.client)
    assert len(published) == 1
    _topic, payload, retain = published[0]
    assert retain is False
    ev = json.loads(payload)
    assert ev["kind"] == "rule"
    assert ev["rule_id"] == "r1"
    assert ev["ha"] is True


def test_scenario_on_start_notification_publishes_event():
    service = _service_with([])
    service.doc.settings.ha_forward_enabled = True
    service.client = FakeClient()
    scenario = automation._validate_scenario(
        {"id": "s1", "name": "Pumpe", "enabled": True,
         "when": {"conditions": [{"type": "balance_threshold", "field": "grid_export", "comparison": "above",
                                  "threshold": 500, "hysteresis": 0, "hold_seconds": 0}]},
         "until": None, "while": {}, "on_start": {"actions": [NOTIFY_ACTION]}},
        0, [], set(), 30)
    doc = automation.RulesDocument(version=1, settings=service.doc.settings, rules=[], scenarios=[scenario])
    service.scenario_engine.tick(doc, balance={"grid_export": 900}, balance_age=0, topic_values={}, now_ts=1000.0)
    published = _notification_publishes(service.client)
    assert len(published) == 1
    ev = json.loads(published[0][1])
    assert ev["kind"] == "scenario"
    assert ev["rule_id"] == "s1"


def test_blocked_preview_carries_block_reason_and_sends_nothing():
    published = []
    executor = automation.ActionExecutor(publish_fn=lambda t, p, r: published.append((t, p, r)),
                                          publish_allowed_prefixes=["ha/"],
                                          block_fn=lambda topic: "ha_not_connected" if topic.startswith("ha/") else None)
    action = {"type": "publish", "topic": "ha/switch.b/set", "retain": False,
              "payload_source": "constant", "payload": "on"}
    outcome = executor.preview(action, balance=None, topic_values={})
    assert outcome["blocked"] is True
    assert outcome["reason"] == "ha_not_connected"
    events = []
    executor.execute(action, balance=None, topic_values={}, event_sink=events.append)
    assert published == []
