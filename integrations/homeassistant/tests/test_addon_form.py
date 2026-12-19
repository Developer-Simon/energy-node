"""Add-on oder Pi: die Companion richtet das Panel nur fuer den Pi ein."""
from unittest.mock import AsyncMock, patch

import aiohttp
import pytest
from aiohttp import web
from aiohttp.test_utils import TestServer
from homeassistant.components.frontend import DATA_PANELS
from pytest_homeassistant_custom_component.common import MockConfigEntry

from custom_components.energy_node_companion.client import DashboardClient
from custom_components.energy_node_companion.const import (
    CONF_PANEL, CONF_PANEL_ICON, CONF_PANEL_TITLE, CONF_URL, CONF_VERIFY_SSL, DOMAIN, PANEL_ALL, panel_url_path,
)

pytestmark = pytest.mark.enable_socket

URL = "http://node.tail1234.ts.net:8080"
RUN = "custom_components.energy_node_companion.HistoryPeer.run"
REGISTER = "custom_components.energy_node_companion.panel_custom.async_register_panel"


@pytest.fixture(autouse=True)
def auto_enable_custom_integrations(recorder_mock, enable_custom_integrations):
    yield


async def _health_server(payload):
    async def health(request):
        return web.json_response(payload)

    app = web.Application()
    app.router.add_get("/api/v1/health", health)
    server = TestServer(app, host="127.0.0.1")
    await server.start_server()
    return server


@pytest.fixture
async def form_of():
    """Liefert eine Client-Sitzung zu einem Fake-Dashboard mit dem gegebenen Health-JSON."""
    servers = []

    async def make(payload):
        server = await _health_server(payload)
        servers.append(server)
        session = aiohttp.ClientSession()
        return DashboardClient(session, str(server.make_url("/"))), session

    yield make
    for server in servers:
        await server.close()


# Die Anfragen unten testen die echte Funktion. conftest.py ersetzt sie
# in jedem Test durch pi, das Original bleibt hier erreichbar.
REAL_FORM = DashboardClient.form


async def test_form_defaults_to_pi_without_field(form_of):
    client, session = await form_of({"status": "ok"})
    try:
        assert await REAL_FORM(client) == "pi"
    finally:
        await session.close()


async def test_form_reads_addon(form_of):
    client, session = await form_of({"status": "ok", "form": "addon"})
    try:
        assert await REAL_FORM(client) == "addon"
    finally:
        await session.close()


async def test_form_falls_back_to_pi_when_unreachable():
    session = aiohttp.ClientSession()
    try:
        client = DashboardClient(session, "http://127.0.0.1:1")
        assert await REAL_FORM(client) == "pi"
    finally:
        await session.close()


async def _setup(hass, form, options=None):
    entry = MockConfigEntry(
        domain=DOMAIN, unique_id=URL, options=options or {},
        data={CONF_URL: URL, CONF_VERIFY_SSL: True},
    )
    entry.add_to_hass(hass)
    with (
        patch(RUN, AsyncMock()),
        patch.object(DashboardClient, "form", AsyncMock(return_value=form)),
    ):
        assert await hass.config_entries.async_setup(entry.entry_id)
        await hass.async_block_till_done()
    return entry


def _panel(hass, entry):
    return hass.data.get(DATA_PANELS, {}).get(panel_url_path(entry.entry_id))


async def test_addon_never_registers_a_panel(hass):
    with patch(REGISTER, AsyncMock()) as register:
        entry = await _setup(hass, "addon", {CONF_PANEL: PANEL_ALL})
    register.assert_not_awaited()
    assert _panel(hass, entry) is None


async def test_addon_removes_an_existing_panel(hass):
    entry = await _setup(hass, "pi", {CONF_PANEL: PANEL_ALL})
    assert _panel(hass, entry) is not None
    with patch.object(DashboardClient, "form", AsyncMock(return_value="addon")):
        assert await hass.config_entries.async_reload(entry.entry_id)
        await hass.async_block_till_done()
    assert _panel(hass, entry) is None


async def test_pi_keeps_its_panel(hass):
    entry = await _setup(hass, "pi", {CONF_PANEL: PANEL_ALL})
    panel = _panel(hass, entry)
    assert panel is not None
    assert panel.config["entry_id"] == entry.entry_id


async def test_options_flow_shows_the_addon_note(hass):
    entry = await _setup(hass, "addon", {CONF_PANEL: PANEL_ALL})
    result = await hass.config_entries.options.async_init(entry.entry_id)
    assert result["type"] == "form"
    assert result["step_id"] == "init_addon"
    keys = {str(key) for key in result["data_schema"].schema}
    assert CONF_PANEL not in keys
    assert CONF_PANEL_TITLE in keys and CONF_PANEL_ICON in keys


async def test_options_flow_keeps_the_panel_choice_for_pi(hass):
    entry = await _setup(hass, "pi", {CONF_PANEL: PANEL_ALL})
    result = await hass.config_entries.options.async_init(entry.entry_id)
    assert result["step_id"] == "init"
    assert CONF_PANEL in {str(key) for key in result["data_schema"].schema}
