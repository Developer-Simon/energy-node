import json
from types import SimpleNamespace

import pytest

from console_form import FORMS, SOURCES, FormTab
from fake_console import Log


@pytest.fixture
def paths(tmp_path):
    return SimpleNamespace(dir=tmp_path, current=tmp_path / "form-current",
                           request=tmp_path / "form-request",
                           source_current=tmp_path / "source-state",
                           source_request=tmp_path / "source-request")


@pytest.fixture
def log():
    return Log()


@pytest.fixture
def tab(paths, log):
    return FormTab(log, paths.current, paths.request)


@pytest.fixture
def source_tab(paths, log):
    return FormTab(log, paths.current, paths.request, paths.source_current, paths.source_request)


def entries(log):
    return [(e["source"], e["text"], e["level"]) for e in log.since(0)[1]]


def test_forms_are_the_three_node_forms():
    assert FORMS == ("pi", "addon", "compose")


def test_tab_registration_fields():
    assert FormTab.name == "form"
    assert FormTab.title == "Container"
    assert FormTab.sources == ("form",)
    assert SOURCES == ("mqtt", "ha")


def test_missing_current_file_is_unbekannt(tab):
    state = tab.state()

    assert state["current"] == "unbekannt"
    assert state["pending"] is None
    assert state["forms"] == ["pi", "addon", "compose"]


def test_valid_current_file_is_read(tab, paths):
    paths.current.write_text("addon\n", encoding="utf-8")

    assert tab.state()["current"] == "addon"


def test_invalid_current_file_is_unbekannt(tab, paths):
    paths.current.write_text("kaputt", encoding="utf-8")

    assert tab.state()["current"] == "unbekannt"


def test_pending_comes_from_request_file(tab, paths):
    paths.request.write_text("compose", encoding="utf-8")

    assert tab.state()["pending"] == "compose"


def test_invalid_request_file_is_no_pending(tab, paths):
    paths.request.write_text("kaputt", encoding="utf-8")

    assert tab.state()["pending"] is None


def test_set_writes_request_atomically_and_logs(tab, paths, log):
    paths.current.write_text("pi", encoding="utf-8")

    state = tab.act("set", {"form": "addon"})

    assert paths.request.read_text(encoding="utf-8") == "addon"
    assert list(paths.dir.glob("*.tmp")) == []
    assert state["pending"] == "addon"
    assert state["current"] == "pi"
    assert entries(log) == [("form", "Form pi -> addon angefordert", "info")]


def test_set_current_form_still_requests_restart(tab, paths):
    paths.current.write_text("pi", encoding="utf-8")

    tab.act("set", {"form": "pi"})

    assert paths.request.read_text(encoding="utf-8") == "pi"


@pytest.mark.parametrize("body", [{"form": "docker"}, {"form": ""}, {"form": None}, {}])
def test_invalid_form_raises_and_writes_nothing(tab, paths, log, body):
    with pytest.raises(ValueError, match="unbekannte Form"):
        tab.act("set", body)

    assert not paths.request.exists()
    assert entries(log) == []


def test_unknown_action_raises(tab):
    with pytest.raises(ValueError):
        tab.act("restart", {"form": "pi"})


def test_summary_ok_with_current_form(tab, paths):
    paths.current.write_text("compose", encoding="utf-8")

    assert tab.summary() == {"level": "ok", "text": "compose"}


def test_summary_changed_while_pending(tab, paths):
    paths.current.write_text("pi", encoding="utf-8")
    paths.request.write_text("addon", encoding="utf-8")

    assert tab.summary() == {"level": "changed", "text": "pi"}


def test_reset_leaves_files_alone(tab, paths):
    paths.current.write_text("addon", encoding="utf-8")
    paths.request.write_text("pi", encoding="utf-8")

    tab.reset()

    assert paths.current.read_text(encoding="utf-8") == "addon"
    assert paths.request.read_text(encoding="utf-8") == "pi"


def test_state_is_json_serialisable(tab, paths):
    paths.current.write_text("pi", encoding="utf-8")

    json.dumps(tab.state())


def test_state_without_source_files_is_unbekannt(source_tab):
    state = source_tab.state()

    assert state["source"] == "unbekannt"
    assert state["sources"] == ["mqtt", "ha"]
    assert state["pending_source"] is None


def test_state_shows_current_source_and_pending_source(source_tab, paths):
    paths.source_current.write_text("mqtt\n", encoding="utf-8")
    paths.source_request.write_text("ha", encoding="utf-8")

    state = source_tab.state()

    assert state["source"] == "mqtt"
    assert state["pending_source"] == "ha"


def test_valid_source_request_is_written_and_logged(source_tab, paths, log):
    paths.current.write_text("pi", encoding="utf-8")
    paths.source_current.write_text("ha", encoding="utf-8")

    state = source_tab.act("set", {"source": "mqtt"})

    assert paths.source_request.read_text(encoding="utf-8") == "mqtt"
    assert list(paths.dir.glob("*.tmp")) == []
    assert state["pending_source"] == "mqtt"
    assert entries(log) == [("form", "Quelle ha -> mqtt angefordert", "info")]


def test_ha_source_is_rejected_for_form_pi(source_tab, paths):
    paths.current.write_text("pi", encoding="utf-8")

    with pytest.raises(ValueError, match="Die Quelle ha gibt es nur in der Form addon"):
        source_tab.act("set", {"source": "ha"})

    assert not paths.source_request.exists()


def test_ha_source_is_accepted_with_form_addon(source_tab, paths, log):
    paths.current.write_text("addon", encoding="utf-8")
    paths.source_current.write_text("mqtt", encoding="utf-8")

    state = source_tab.act("set", {"source": "ha"})

    assert state["pending_source"] == "ha"
    assert paths.source_request.read_text(encoding="utf-8") == "ha"
    assert entries(log) == [("form", "Quelle mqtt -> ha angefordert", "info")]


def test_ha_source_follows_requested_form_addon(source_tab, paths):
    paths.current.write_text("pi", encoding="utf-8")

    source_tab.act("set", {"form": "addon", "source": "ha"})

    assert paths.request.read_text(encoding="utf-8") == "addon"
    assert paths.source_request.read_text(encoding="utf-8") == "ha"


def test_form_change_away_from_addon_also_requests_mqtt(source_tab, paths, log):
    paths.current.write_text("addon", encoding="utf-8")
    paths.source_current.write_text("ha", encoding="utf-8")

    state = source_tab.act("set", {"form": "pi"})

    assert paths.request.read_text(encoding="utf-8") == "pi"
    assert paths.source_request.read_text(encoding="utf-8") == "mqtt"
    assert state["pending_source"] == "mqtt"
    assert entries(log) == [
        ("form", "Form addon -> pi angefordert", "info"),
        ("form", "Quelle ha -> mqtt angefordert", "info"),
    ]


def test_form_change_away_from_addon_overrides_pending_ha_source(source_tab, paths):
    paths.current.write_text("addon", encoding="utf-8")
    paths.source_request.write_text("ha", encoding="utf-8")

    source_tab.act("set", {"form": "compose"})

    assert paths.source_request.read_text(encoding="utf-8") == "mqtt"


def test_form_change_to_addon_leaves_source_alone(source_tab, paths, log):
    paths.current.write_text("pi", encoding="utf-8")
    paths.source_current.write_text("mqtt", encoding="utf-8")

    source_tab.act("set", {"form": "addon"})

    assert not paths.source_request.exists()
    assert entries(log) == [("form", "Form pi -> addon angefordert", "info")]


@pytest.mark.parametrize("body", [{"source": "usb"}, {"source": ""}, {"source": None}])
def test_invalid_source_raises_and_writes_nothing(source_tab, paths, log, body):
    paths.current.write_text("addon", encoding="utf-8")

    with pytest.raises(ValueError, match="unbekannte Quelle"):
        source_tab.act("set", body)

    assert not paths.source_request.exists()
    assert entries(log) == []


def test_source_request_without_source_paths_is_rejected(tab, paths):
    paths.current.write_text("addon", encoding="utf-8")

    with pytest.raises(ValueError, match="Quelle nicht konfiguriert"):
        tab.act("set", {"source": "mqtt"})


def test_summary_changed_while_source_pending(source_tab, paths):
    paths.current.write_text("addon", encoding="utf-8")
    paths.source_request.write_text("ha", encoding="utf-8")

    assert source_tab.summary() == {"level": "changed", "text": "addon"}
