from __future__ import annotations

import aiohttp

_KEY = "energy_node_aiohttp_session"


def async_get_clientsession(hass, verify_ssl: bool = True) -> aiohttp.ClientSession:
    session = hass.data.get(_KEY)
    if session is None:
        session = aiohttp.ClientSession()
        hass.data[_KEY] = session
    return session
