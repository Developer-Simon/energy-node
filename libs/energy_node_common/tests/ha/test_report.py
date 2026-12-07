"""Tests fuer energy_node_common.ha.report (Issue-Link fuer Expertenports).

Ausfuehren mit PYTHONPATH=libs/energy_node_common/src pytest libs/energy_node_common/tests/ha/test_report.py
"""

from __future__ import annotations

from urllib.parse import parse_qs, urlsplit

from energy_node_common.ha.report import issue_url

BASE = "https://github.com/Developer-Simon/energy-node-ha-ports/issues/new"


def parse(url: str) -> dict[str, str]:
    assert url.startswith(BASE + "?")
    return {key: values[0] for key, values in parse_qs(urlsplit(url).query).items()}


def test_issue_url_fields():
    url = issue_url(
        "forecast_solar",
        "2026.12.0",
        "3.13.1",
        ["const.NOT_THERE"],
        "ImportError: cannot import name 'NOT_THERE'",
    )
    fields = parse(url)
    assert fields["title"] == "Expert mode: forecast_solar fails on HA 2026.12.0"
    assert fields["labels"] == "expert-mode"
    body = fields["body"]
    assert "forecast_solar" in body
    assert "2026.12.0" in body
    assert "3.13.1" in body
    assert "const.NOT_THERE" in body
    assert "cannot import name 'NOT_THERE'" in body


def test_issue_url_error_keeps_last_1500_chars():
    error = "HEAD-MARKER" + "a" * 2000 + "TAIL-MARKER"
    body = parse(issue_url("nordpool", "2026.12.0", "3.13.1", [], error))["body"]
    assert "TAIL-MARKER" in body
    assert "HEAD-MARKER" not in body


def test_issue_url_length_capped():
    missing = [f"module_{index}.name_{index}" for index in range(500)]
    url = issue_url("forecast_solar", "2026.12.0", "3.13.1", missing, "error text")
    assert len(url) <= 7500
    assert "und" in parse(url)["body"]


def test_issue_url_length_capped_with_long_error():
    error = "€" * 5000
    url = issue_url("forecast_solar", "2026.12.0", "3.13.1", [], error)
    assert len(url) <= 7500


def test_issue_url_custom_title_and_label():
    url = issue_url(
        "hacs_node",
        "2026.12.0",
        "3.13.1",
        [],
        "error text",
        title="HACS: hacs_node fails on HA 2026.12.0",
        label="hacs",
    )
    fields = parse(url)
    assert fields["title"] == "HACS: hacs_node fails on HA 2026.12.0"
    assert fields["labels"] == "hacs"
