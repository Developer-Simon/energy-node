import json
import struct
import sys
import threading
import urllib.error
import urllib.request
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parent))
import minibroker  # noqa: E402
from minibroker import BrokerState  # noqa: E402
from test_minibroker import FakeConn as BaseFakeConn, FakeLock  # noqa: E402


class FakeConn(BaseFakeConn):
    def shutdown(self, how):
        pass


class BrokenConn(FakeConn):
    def shutdown(self, how):
        raise OSError("gebrochen")


FIXTURE = {
    "homeassistant/sensor/netz/power/config": json.dumps({"availability_topic": "zaehler/netz/online",
        "payload_available": "true", "payload_not_available": "false", "device": {"name": "Grid Meter"}}).encode(),
    "homeassistant/sensor/netz/energy/config": json.dumps({"availability_topic": "zaehler/netz/online",
        "payload_available": "true", "payload_not_available": "false", "device": {"name": "Grid Meter"}}).encode(),
    "zaehler/netz/online": b"true",
}


def make_state(messages=None, simulate=False, rejected=()):
    return BrokerState(dict(FIXTURE if messages is None else messages), 18883, simulate, set(rejected))


def scan(tmp_path, state, beat=False):
    minibroker.service_status_scan(str(tmp_path), state, beat)


def settings_status(state, service):
    return json.loads(state.messages[f"outstation/{service}/settings/status"])


def test_parse_client_id_reads_connect_payload():
    body = struct.pack("!H", 4) + b"MQTT" + b"\x04\x02\x00\x3c" + struct.pack("!H", 6) + b"client"
    assert minibroker.parse_client_id(body) == "client"
    assert minibroker.parse_client_id(b"\x00") == ""


def test_devices_are_unique_per_availability_topic():
    state = make_state()
    assert state.devices() == [{"topic": "zaehler/netz/online", "name": "Grid Meter", "online": True}]


def test_set_device_offline_sends_not_available_and_logs_warning():
    state = make_state()
    conn = FakeConn()
    state.connections[conn] = FakeLock()
    state.set_device("zaehler/netz/online", False)
    assert state.messages["zaehler/netz/online"] == b"false"
    assert minibroker.publish_packet("zaehler/netz/online", b"false", retain=False) in conn.sent
    entry = state.log.since(0)[1][-1]
    assert entry["level"] == "warn"
    assert entry["text"] == "Grid Meter offline gemeldet"
    assert state.devices()[0]["online"] is False


def test_unknown_device_and_mode_are_value_errors():
    state = make_state()
    with pytest.raises(ValueError, match="unbekanntes Gerät"):
        state.set_device("gibt/es/nicht", True)
    with pytest.raises(ValueError, match="unbekannter Modus"):
        state.set_service("shelly_devices", "kaputt")


def test_reset_restores_start_flags_and_devices():
    state = make_state(simulate=True, rejected={"shelly_devices"})
    state.set_simulate(False)
    state.set_service("shelly_devices", "accept")
    state.set_device("zaehler/netz/online", False)
    state.reset()
    assert state.simulate is True
    assert state.modes == {"shelly_devices": "reject"}
    assert state.devices()[0]["online"] is True
    assert state.log.since(0)[1][-1]["text"] == "Broker zurückgesetzt"


def test_simulate_tick_writes_no_log_entry():
    state = make_state({"zaehler/haus/status": b'{"apower": 0}'}, simulate=True)
    minibroker.simulate_tick(state, 1.0)
    assert json.loads(state.messages["zaehler/haus/status"])["apower"] != 0
    assert state.log.since(0)[1] == []


def test_simulate_off_skips_tick():
    state = make_state({"zaehler/haus/status": b'{"apower": 0}'}, simulate=True)
    state.set_simulate(False)
    before = dict(state.messages)
    minibroker.simulate_tick(state, 1.0)
    assert state.messages == before


def test_disconnect_all_survives_broken_sockets():
    state = make_state()
    state.connections[FakeConn()] = FakeLock()
    state.connections[BrokenConn()] = FakeLock()
    assert state.disconnect_all() == 2
    entry = state.log.since(0)[1][-1]
    assert entry["level"] == "warn"
    assert entry["text"] == "2 Verbindungen getrennt"


def test_silent_service_publishes_nothing(tmp_path):
    (tmp_path / "shelly_devices.json").write_text('{"devices": []}')
    state = make_state()
    state.set_service("shelly_devices", "silent")
    scan(tmp_path, state, beat=True)
    assert "outstation/shelly/settings/status" not in state.messages
    assert "outstation/shelly/status/online" not in state.messages


def test_switching_mode_republishes_without_file_change(tmp_path):
    (tmp_path / "battery_soc_devices.json").write_text('{"devices": []}')
    state = make_state()
    scan(tmp_path, state)
    assert settings_status(state, "battery_soc")["runtime_status"] == "ok"
    state.set_service("battery_soc_devices", "reject")
    scan(tmp_path, state, beat=False)
    assert settings_status(state, "battery_soc")["runtime_status"] == "rejected"


def test_without_control_rejected_flag_behaves_as_before(tmp_path):
    (tmp_path / "battery_soc_devices.json").write_text('{"devices": []}')
    state = make_state(rejected={"battery_soc_devices"})
    scan(tmp_path, state)
    status = settings_status(state, "battery_soc")
    assert status["runtime_status"] == "rejected"
    assert status["error"] == minibroker.REJECT_ERROR


@pytest.fixture
def control():
    state = make_state(simulate=True)
    server = minibroker.make_control_server(state, 0)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield f"http://127.0.0.1:{server.server_address[1]}", state
    server.shutdown()
    server.server_close()


def call(base, method, path, body=None):
    data = None if body is None else json.dumps(body).encode("utf-8")
    request = urllib.request.Request(base + path, data=data, method=method,
                                     headers={"Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=5) as response:
            return response.status, json.loads(response.read())
    except urllib.error.HTTPError as error:
        return error.code, json.loads(error.read())


def test_control_state_and_actions(control):
    base, state = control
    status, body = call(base, "GET", "/state")
    assert status == 200
    assert body["port"] == 18883
    assert body["simulate"] is True
    status, body = call(base, "POST", "/simulate", {"on": False})
    assert status == 200
    assert body["simulate"] is False
    assert state.simulate is False


def test_control_bad_input_is_400_with_error(control):
    base, _ = control
    status, body = call(base, "POST", "/service", {"config": "x", "mode": "kaputt"})
    assert status == 400
    assert body == {"error": "unbekannter Modus"}


def test_control_unknown_path_is_404(control):
    base, _ = control
    status, body = call(base, "GET", "/gibt-es-nicht")
    assert status == 404
    assert body == {"error": "nicht gefunden"}


def test_control_log_returns_entries_since(control):
    base, state = control
    state.log.add("mqtt", "eins")
    state.log.add("mqtt", "zwei")
    status, body = call(base, "GET", "/log?since=1")
    assert status == 200
    assert body["last"] == 2
    assert [entry["text"] for entry in body["entries"]] == ["zwei"]


def test_control_publish_with_non_text_topic_is_400_and_server_keeps_running(control):
    base, _ = control
    status, body = call(base, "POST", "/publish", {"topic": 5, "payload": "x"})
    assert status == 400
    assert body == {"error": "topic muss Text sein"}
    status, _ = call(base, "GET", "/state")
    assert status == 200


def test_control_publish_with_non_text_payload_is_400(control):
    base, _ = control
    status, body = call(base, "POST", "/publish", {"topic": "a/b", "payload": 5})
    assert status == 400
    assert body == {"error": "payload muss Text sein"}


def test_simulate_tick_survives_invalid_retained_payloads():
    state = make_state({"pv/wechselrichter/status": b"kein json",
                        "zaehler/netz/status": b"5"}, simulate=True)
    minibroker.simulate_tick(state, 1.0)
    assert state.messages["pv/wechselrichter/status"] == b"kein json"
    assert state.messages["zaehler/netz/status"] == b"5"


def test_simulate_tick_keeps_the_chain_points_below_their_upstream_point():
    state = make_state({
        "plug/speicher/status": b'{"apower": 0}',
        "umrichter/speicher/status": b'{"apower": 0}',
        "speicher/akku/status": b'{"apower": 0}',
    }, simulate=True)
    minibroker.simulate_tick(state, 1.0)
    plug = json.loads(state.messages["plug/speicher/status"])["apower"]
    inverter = json.loads(state.messages["umrichter/speicher/status"])["apower"]
    battery = json.loads(state.messages["speicher/akku/status"])["apower"]
    assert plug > inverter > battery > 0


def test_simulate_tick_moves_the_free_garage_pair_together_without_a_chain():
    state = make_state({
        "plug/garage/status": b'{"apower": 0}',
        "garage/status": b'{"apower": 0}',
    }, simulate=True)
    minibroker.simulate_tick(state, 1.0)
    plug = json.loads(state.messages["plug/garage/status"])["apower"]
    consumer = json.loads(state.messages["garage/status"])["apower"]
    assert 400 <= plug <= 1000
    assert consumer == round(plug * 0.97)



# 2026-11-22 12:00 CET, the demo roof over Munich near noon.
NOON_TS = 1795345200
# 2026-11-22 03:00 CET, the sun is below the horizon.
NIGHT_TS = NOON_TS - 9 * 3600


def test_sun_position_matches_the_dashboard_at_noon():
    az, el = minibroker.sun_position(NOON_TS, 48.1, 11.6)
    assert 179 < az < 181
    assert 21 < el < 22.5


def test_sun_pv_follows_the_day():
    assert minibroker.sun_pv_w(NIGHT_TS) == 0
    assert 1700 < minibroker.sun_pv_w(NOON_TS) < 1810


def test_sun_tick_splits_the_roof_and_sums_the_total():
    state = make_state({
        "pv/wechselrichter/status": b'{"apower": 0}',
        "outstation/apsystems_dach/pv1/power_w": b"0",
        "outstation/apsystems_dach/pv2/power_w": b"0",
        "outstation/apsystems_dach/total/power_w": b"0",
    }, simulate=True)
    minibroker.sun_tick(state, NOON_TS)
    roof = minibroker.sun_pv_w(NOON_TS)
    assert json.loads(state.messages["pv/wechselrichter/status"])["apower"] == round(roof * 0.5)
    pv1 = int(state.messages["outstation/apsystems_dach/pv1/power_w"])
    pv2 = int(state.messages["outstation/apsystems_dach/pv2/power_w"])
    assert pv1 == round(roof * 0.25)
    assert int(state.messages["outstation/apsystems_dach/total/power_w"]) == pv1 + pv2


def test_throttle_halves_the_pv_and_holds_grid_and_battery():
    state = make_state({
        "pv/wechselrichter/status": b'{"apower": 0}',
        "zaehler/netz/status": b'{"apower": -1250}',
        "batterie/wr/status": b'{"apower": 900}',
        "plug/speicher/status": b'{"apower": 320}',
    }, simulate=True)
    state.set_pv_throttle(True)
    minibroker.sun_tick(state, NOON_TS)
    assert json.loads(state.messages["pv/wechselrichter/status"])["apower"] == round(minibroker.sun_pv_w(NOON_TS) * 0.25)
    minibroker.simulate_tick(state, 1.0)
    assert json.loads(state.messages["zaehler/netz/status"])["apower"] == -20
    assert json.loads(state.messages["batterie/wr/status"])["apower"] == 0
    assert json.loads(state.messages["plug/speicher/status"])["apower"] == 0


def test_control_pv_throttle_and_reset(control):
    base, state = control
    status, body = call(base, "POST", "/pv_throttle", {"on": True})
    assert status == 200
    assert body["pv_throttle"] is True
    assert state.pv_throttle is True
    call(base, "POST", "/reset", {})
    assert state.pv_throttle is False


def test_alive_service_is_published(tmp_path):
    state = make_state()
    minibroker.service_status_scan(str(tmp_path), state, True, alive=["tuya"])
    assert state.messages["outstation/tuya/status/online"] == b"1"
    status = settings_status(state, "tuya")
    assert status["runtime_status"] == "ok"
    assert status["error"] == ""
    assert isinstance(status["last_update"], int)


ZWEIT_TOPICS = ("plug/ladeplug/status", "umrichter/zweit/status", "akku/zweit/status")


def test_zweit_cycle_has_charging_discharging_and_both_at_once():
    flows = [minibroker.zweit_flows(t) for t in range(0, 300)]
    assert any(p > 0 and i == 0 for p, i, _ in flows)
    assert any(p == 0 and i > 0 for p, i, _ in flows)
    assert any(p > 0 and i > 0 for p, i, _ in flows)
    assert all(bat > 0 for p, i, bat in flows if p > 0 and i == 0)
    assert all(bat < 0 for p, i, bat in flows if p == 0 and i > 0)


def test_zweit_balance_stays_between_0_and_15_percent():
    for t in range(0, 600):
        p, i, bat = minibroker.zweit_flows(t)
        if p + i == 0:
            continue
        assert 0 <= (p - i - bat) / (p + i) <= 0.15, (t, p, i, bat)


def test_simulate_tick_writes_the_zweit_battery_flows():
    state = make_state({topic: b'{"apower": 0}' for topic in ZWEIT_TOPICS}, simulate=True)
    minibroker.simulate_tick(state, 60.0)
    values = [json.loads(state.messages[topic])["apower"] for topic in ZWEIT_TOPICS]
    assert values == list(minibroker.zweit_flows(60.0))
