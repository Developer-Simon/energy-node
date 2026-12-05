"""Home-Assistant-compatible layer for porting simple polling integrations
to energy-node services.

Covers the subset of the Home Assistant API that simple cloud and local
polling integrations need. Ported integrations switch their
``from homeassistant.`` imports to ``from energy_node_common.ha.``.

Requires Python 3.11+ and the ``ha`` extra (aiohttp). See ``ha/README.md``.

The API surface follows the Home Assistant API surface, no code is copied.
"""
