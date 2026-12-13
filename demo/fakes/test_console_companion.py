import http.server
import json
import threading
import time
import urllib.request

import pytest

from conftest import STUB_CODE
from console_companion import ACTIONS, CompanionTab
from fake_console import Log, make_server
from fake_companion import ROLES


def wait_until(predicate, timeout=5.0):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.02)
    raise AssertionError("Bedingung nicht erreicht")


@pytest.fixture
def make_tab(stub_dashboard, stub_exchange):
    created = []

    def make():
        log = Log()
        tab = CompanionTab(log, stub_dashboard.url, stub_exchange.url)
        created.append(tab)
        return tab, log

    yield make
    for tab in created:
        try:
            tab.act("unpair", {})
        except ValueError:
            pass
        tab.act("history_stop", {})


def texts(log):
    return [entry["text"] for entry in log.since(0)[1]]


def test_state_has_ha_and_history_sections(make_tab):
    tab, _ = make_tab()

    state = tab.state()

    assert set(state) == {"ha", "history"}
    assert state["ha"]["paired"] is False
    assert state["history"]["running"] is False


def test_pair_action_pairs_and_reports_state(make_tab):
    tab, _ = make_tab()

    state = tab.act("pair", {"code": STUB_CODE})

    assert state["ha"]["paired"] is True
    assert state["ha"]["users"]


def test_pair_error_becomes_value_error_and_log_entry(make_tab):
    tab, log = make_tab()

    with pytest.raises(ValueError) as caught:
        tab.act("pair", {"code": "AAAA-BBBB-CCCC"})

    assert "HTTP 403" in str(caught.value)
    assert any("HTTP 403" in text for text in texts(log))
    assert tab.state()["ha"]["paired"] is False


def test_user_save_generates_id_and_requires_username(make_tab):
    tab, _ = make_tab()

    state = tab.act("user_save", {
        "ha_user_id": "", "username": "lena", "password": "lena-pass-1",
        "name": "", "admin": False, "active": True})

    lena = [user for user in state["ha"]["users"] if user["username"] == "lena"]
    assert lena == [{
        "ha_user_id": "ha-lena", "username": "lena", "password": "lena-pass-1",
        "name": "lena", "admin": False, "active": True}]

    with pytest.raises(ValueError, match="Benutzername fehlt"):
        tab.act("user_save", {"ha_user_id": "", "username": "", "password": "x",
                              "name": "", "admin": False, "active": True})


def test_history_actions_validate_ranges(make_tab):
    tab, _ = make_tab()

    with pytest.raises(ValueError):
        tab.act("history_start", {"days": 0})
    with pytest.raises(ValueError):
        tab.act("history_start", {"days": 801})
    with pytest.raises(ValueError):
        tab.act("history_scale", {"role": "pv", "factor": -1})
    with pytest.raises(ValueError):
        tab.act("history_scale", {"role": "pv", "factor": 101})
    with pytest.raises(ValueError):
        tab.act("history_scale", {"role": "unbekannt", "factor": 1})
    with pytest.raises(ValueError):
        tab.act("history_faults", {"delay_ms": 60001, "silent": False, "partial": False})
    assert tab.state()["history"]["running"] is False


def test_history_scale_and_faults_reach_the_peer(make_tab, stub_exchange):
    tab, _ = make_tab()
    tab.act("history_start", {"days": 3})
    wait_until(lambda: stub_exchange.offers)

    state = tab.act("history_scale", {"role": "pv", "factor": 2.5})
    assert state["history"]["scale"]["pv"] == 2.5
    assert set(state["history"]["scale"]) == set(ROLES)

    faults = {"delay_ms": 250, "silent": True, "partial": False}
    state = tab.act("history_faults", faults)
    assert state["history"]["faults"] == faults

    tab.act("history_faults", {"delay_ms": 0, "silent": False, "partial": False})
    tab.act("history_stop", {})
    assert tab.state()["history"]["running"] is False


def test_concurrent_user_saves_keep_table_consistent(make_tab):
    tab, _ = make_tab()
    errors = []

    def save(index):
        try:
            tab.act("user_save", {"ha_user_id": "", "username": f"gast{index}",
                                  "password": "x", "name": "", "admin": False, "active": True})
        except Exception as error:  # noqa: BLE001
            errors.append(error)

    threads = [threading.Thread(target=save, args=(index,)) for index in range(20)]
    for thread in threads:
        thread.start()
    for thread in threads:
        thread.join(5)

    assert errors == []
    usernames = {user["username"] for user in tab.state()["ha"]["users"]}
    assert usernames >= {"maria", "tom"} | {f"gast{index}" for index in range(20)}


def test_unknown_action_is_value_error(make_tab):
    tab, _ = make_tab()

    with pytest.raises(ValueError):
        tab.act("gibt_es_nicht", {})
    assert "pair" in ACTIONS
    assert "history_faults" in ACTIONS


def test_history_offer_without_running_peer_is_value_error(make_tab, stub_exchange):
    tab, _ = make_tab()

    with pytest.raises(ValueError, match="Der Peer ist nicht angemeldet"):
        tab.act("history_offer", {})
    time.sleep(0.2)
    assert stub_exchange.offers == []


def test_html_fragment_mentions_all_actions():
    html = CompanionTab.html
    for action in ACTIONS:
        assert action in html, action


def test_summary_reports_pairing_and_history(make_tab):
    tab, _ = make_tab()
    assert tab.summary() == {"level": "ok", "text": "nicht gekoppelt"}

    tab.act("pair", {"code": STUB_CODE})
    tab.act("history_start", {"days": 3})
    wait_until(lambda: tab.state()["history"]["running"])
    wait_until(lambda: tab.state()["ha"]["connected"])

    assert tab.summary() == {"level": "ok", "text": "gekoppelt, Verlauf an"}


def test_summary_marks_faults_as_changed(make_tab):
    tab, _ = make_tab()

    tab.act("history_faults", {"delay_ms": 500})

    assert tab.summary()["level"] == "changed"


def test_reset_clears_faults_manual_and_factors_but_keeps_pairing(make_tab):
    tab, _ = make_tab()
    tab.act("pair", {"code": STUB_CODE})
    tab.act("manual", {"on": True})
    tab.act("history_scale", {"role": "pv", "factor": 2.0})
    tab.act("history_faults", {"delay_ms": 0, "silent": True, "partial": False})

    tab.reset()

    state = tab.state()
    assert state["ha"]["paired"] is True
    assert state["ha"]["manual"] is False
    assert state["history"]["scale"]["pv"] == 1.0
    assert state["history"]["faults"] == {"delay_ms": 0, "silent": False, "partial": False}


def test_html_fragment_uses_shared_building_blocks():
    for marker in ('id="tab-companion"', 'class="panel-head"', 'class="grp"', 'class="switch"',
                   "data-manual", "data-history", "window.konsole.post"):
        assert marker in CompanionTab.html


def test_html_fragment_has_german_labels():
    html = CompanionTab.html
    for label in [
        "Koppeln", "Entkoppeln", "Falscher Code", "Trennen", "Öffnen",
        "Prüfungen manuell beantworten", "Neu anbieten", "Nicht antworten",
        "Nur ersten Block liefern",
        "Ein Faktor wirkt nur auf Zeiträume, die das Dashboard noch nicht abgeholt hat.",
    ]:
        assert label in html, label


def test_page_and_fragment_are_served():
    tab = CompanionTab(Log(), "https://127.0.0.1:9", "http://127.0.0.1:9")
    server = make_server([tab], Log(), 0)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    base = f"http://127.0.0.1:{server.server_address[1]}"
    try:
        with urllib.request.urlopen(base + "/") as resp:
            page = resp.read().decode("utf-8")
            assert resp.status == 200
        assert 'id="log-list"' in page
        with urllib.request.urlopen(base + "/api/tabs") as resp:
            tabs = json.loads(resp.read().decode("utf-8"))
        assert tabs == [{"name": "companion", "title": "Companion", "html": CompanionTab.html, "sources": ["ha", "verlauf"]}]
    finally:
        server.shutdown()
        server.server_close()


NOTIFY_TOPIC = "outstation/automation/notification"


@pytest.fixture
def broker_control():
    """Stand-in for the control server of the fake broker: records every POST body."""
    posts = []

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            length = int(self.headers.get("Content-Length", 0))
            posts.append((self.path, json.loads(self.rfile.read(length).decode("utf-8"))))
            body = b"{}"
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{server.server_address[1]}", posts
    server.shutdown()


def test_notify_test_publishes_event_like_the_automation_service(stub_dashboard, stub_exchange, broker_control):
    url, posts = broker_control
    tab = CompanionTab(Log(), stub_dashboard.url, stub_exchange.url, url)

    tab.act("notify_test", {"severity": "warning", "title": "Heizung", "message": "Testtext"})

    assert len(posts) == 1
    path, body = posts[0]
    assert path == "/publish"
    assert body["topic"] == NOTIFY_TOPIC
    assert body["retain"] is False
    event = json.loads(body["payload"])
    assert set(event) == {"id", "rule_id", "rule_name", "kind", "severity", "title", "message", "at", "ha"}
    assert len(event["id"]) == 16
    assert event["rule_id"] == "konsole_test"
    assert event["rule_name"] == "Konsole Test"
    assert event["kind"] == "rule"
    assert event["severity"] == "warning"
    assert event["title"] == "Heizung"
    assert event["message"] == "Testtext"
    assert isinstance(event["at"], float)
    assert event["ha"] is True


def test_notify_test_without_broker_is_value_error(stub_dashboard, stub_exchange):
    tab = CompanionTab(Log(), stub_dashboard.url, stub_exchange.url, "")

    with pytest.raises(ValueError, match="MQTT-Broker nicht verfügbar"):
        tab.act("notify_test", {"severity": "info", "title": "Hallo", "message": ""})


def test_notify_test_unreachable_broker_is_value_error(stub_dashboard, stub_exchange):
    tab = CompanionTab(Log(), stub_dashboard.url, stub_exchange.url, "http://127.0.0.1:9")

    with pytest.raises(ValueError, match="MQTT-Broker nicht erreichbar"):
        tab.act("notify_test", {"severity": "info", "title": "Hallo", "message": ""})


def test_notify_test_rejects_empty_title_and_unknown_severity(stub_dashboard, stub_exchange, broker_control):
    url, posts = broker_control
    tab = CompanionTab(Log(), stub_dashboard.url, stub_exchange.url, url)

    with pytest.raises(ValueError, match="Titel fehlt"):
        tab.act("notify_test", {"severity": "info", "title": "  ", "message": "x"})
    with pytest.raises(ValueError):
        tab.act("notify_test", {"severity": "notfall", "title": "Hallo", "message": ""})
    assert posts == []


def test_notification_panel_has_german_labels_and_note():
    html = CompanionTab.html
    for label in [
        "Benachrichtigungen", "Noch keine Meldung empfangen.", "Testmeldung senden",
        "Die Testmeldung geht wie vom Automations-Dienst über MQTT ans Dashboard. "
        "Sie umgeht die Einstellungen der Automationen. Ankommen kann sie erst nach dem Koppeln.",
    ]:
        assert label in html, label
