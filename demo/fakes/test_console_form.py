import json
from types import SimpleNamespace

import pytest

from console_form import FORMS, FormTab
from fake_console import Log


@pytest.fixture
def paths(tmp_path):
    return SimpleNamespace(dir=tmp_path, current=tmp_path / "form-current",
                           request=tmp_path / "form-request")


@pytest.fixture
def log():
    return Log()


@pytest.fixture
def tab(paths, log):
    return FormTab(log, paths.current, paths.request)


def entries(log):
    return [(e["source"], e["text"], e["level"]) for e in log.since(0)[1]]


def test_forms_are_the_three_node_forms():
    assert FORMS == ("pi", "addon", "compose")


def test_tab_registration_fields():
    assert FormTab.name == "form"
    assert FormTab.title == "Form"
    assert FormTab.sources == ("form",)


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
