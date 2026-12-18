"""Tests for translations."""
import json
import sys
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
BASE = Path(__file__).resolve().parents[1] / "custom_components/battery_soc"
sys.path.insert(0, str(REPO / "scripts" / "ha"))
import render_ha_descriptions  # noqa: E402

SCHEMA_DESCRIPTIONS = render_ha_descriptions.schema_descriptions(
    REPO / render_ha_descriptions.SCHEMA_REL)
CATALOG_DESCRIPTIONS = render_ha_descriptions.catalog_descriptions(
    REPO / render_ha_descriptions.CATALOG_REL)


def test_translation_keys_match_strings():
    """Test that all translation files have the same key structure as strings.json."""
    strings = json.loads((BASE / "strings.json").read_text())
    en = json.loads((BASE / "translations/en.json").read_text())
    de = json.loads((BASE / "translations/de.json").read_text())

    def keys(d, prefix=""):
        out = set()
        for k, v in d.items():
            p = f"{prefix}.{k}" if prefix else k
            out.add(p)
            if isinstance(v, dict):
                out |= keys(v, p)
        return out

    assert keys(strings) == keys(en)
    assert keys(strings) == keys(de)


def _load(name):
    """A strings file as the mirror ships it, with schema placeholders rendered."""
    texts = CATALOG_DESCRIPTIONS if name == render_ha_descriptions.GERMAN_FILE else SCHEMA_DESCRIPTIONS
    return render_ha_descriptions.render_value(
        json.loads((BASE / name).read_text()), texts)


def test_every_config_field_has_a_label():
    from custom_components.battery_soc import config_flow as cf

    CONFIG_FORMS = {
        "user": lambda: cf._user_schema(),
        "sources_ac": lambda: cf._sources_schema("ac_coupled", {}),
        "sources_dc": lambda: cf._sources_schema("dc_only", {}),
        "bank_b": lambda: cf._bank_b_schema("series", {}),
        "advanced": lambda: cf._advanced_schema_dict({}, "ac_coupled"),
    }
    strings = _load("strings.json")
    for step, build in CONFIG_FORMS.items():
        keys = {str(k) for k in build()}
        labels = set(strings["config"]["step"][step]["data"])
        assert keys <= labels, (step, keys - labels)


def test_described_steps_describe_every_field_except_the_name():
    from custom_components.battery_soc import config_flow as cf

    CONFIG_FORMS = {
        "user": lambda: cf._user_schema(),
        "sources_ac": lambda: cf._sources_schema("ac_coupled", {}),
        "sources_dc": lambda: cf._sources_schema("dc_only", {}),
        "bank_b": lambda: cf._bank_b_schema("series", {}),
        "advanced": lambda: cf._advanced_schema_dict({}, "ac_coupled"),
    }
    DESCRIBED = {"user", "sources_ac", "sources_dc", "bank_b", "advanced"}
    for name in ("strings.json", "translations/en.json", "translations/de.json"):
        strings = _load(name)
        for step in DESCRIBED:
            keys = {str(k) for k in CONFIG_FORMS[step]()} - {"name"}
            described = set(strings["config"]["step"][step].get("data_description", {}))
            assert keys <= described, (name, step, keys - described)


def test_promised_descriptions_carry_the_spec_texts():
    en = _load("strings.json")["config"]["step"]
    assert "capacities add up" in en["sources_ac"]["data_description"]["bank_layout"]
    assert "Cells in parallel count as one" in \
        en["sources_ac"]["data_description"]["bank_a_cell_count"]
    assert "enter the capacity of a single cell" in \
        en["sources_ac"]["data_description"]["bank_a_capacity_ah"]
    assert "Leave at 1.0" in en["sources_ac"]["data_description"]["bank_a_voltage_scale"]
    de = _load("translations/de.json")["config"]["step"]
    for step, fields in (("sources_ac", ("bank_layout", "bank_a_cell_count", "bank_a_capacity_ah", "bank_a_voltage_scale")),
                         ("sources_dc", ("bank_layout", "bank_a_cell_count", "bank_a_capacity_ah", "bank_a_voltage_scale")),
                         ("bank_b", ("bank_b_cell_count", "bank_b_capacity_ah", "bank_b_voltage_scale"))):
        for field in fields:
            assert de[step]["data_description"][field] != \
                en[step]["data_description"][field], (step, field)


def test_user_facing_texts_use_no_semicolons():
    """House style: a comma or a full stop, never a semicolon."""
    def texts(value):
        if isinstance(value, dict):
            for v in value.values():
                yield from texts(v)
        elif isinstance(value, str):
            yield value

    for name in ("strings.json", "translations/en.json", "translations/de.json"):
        data = _load(name)
        offending = [t for section in ("config", "options", "selector")
                     for t in texts(data[section]) if ";" in t]
        assert offending == [], (name, offending)


def test_error_codes_are_translated():
    codes = {"bank_a_voltage_required", "bank_b_voltage_required", "charge_source_required",
             "discharge_source_required", "current_only_on_dc", "ac_source_in_dc_system"}
    for name in ("strings.json", "translations/en.json", "translations/de.json"):
        assert codes <= set(_load(name)["config"]["error"]), name


def test_every_options_field_has_a_label_and_a_description():
    from custom_components.battery_soc import config_flow as cf

    CONFIG_FORMS = {
        "user": lambda: cf._user_schema(),
        "sources_ac": lambda: cf._sources_schema("ac_coupled", {}),
        "sources_dc": lambda: cf._sources_schema("dc_only", {}),
        "bank_b": lambda: cf._bank_b_schema("series", {}),
        "advanced": lambda: cf._advanced_schema_dict({}, "ac_coupled"),
    }
    OPTIONS_FORMS = {
        "init": lambda: cf._system_type_schema({}),
        "sources_ac": CONFIG_FORMS["sources_ac"],
        "sources_dc": CONFIG_FORMS["sources_dc"],
        "bank_b": CONFIG_FORMS["bank_b"],
        "tunables": CONFIG_FORMS["advanced"],
    }
    for name in ("strings.json", "translations/en.json", "translations/de.json"):
        steps = _load(name)["options"]["step"]
        for step, build in OPTIONS_FORMS.items():
            keys = {str(k) for k in build()}
            assert keys <= set(steps[step]["data"]), (name, step)
            assert keys <= set(steps[step]["data_description"]), (name, step)
