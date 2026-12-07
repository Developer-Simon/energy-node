"""Builds the GitHub issue link that the smoke test prints for a failed expert port."""

from __future__ import annotations

from urllib.parse import urlencode

ISSUE_BASE = "https://github.com/Developer-Simon/energy-node-ha-ports/issues/new"
MAX_URL_LENGTH = 7500
MAX_ERROR_CHARS = 1500


def _body(domain: str, ha_version: str, python_version: str,
          names: list[str], error: str) -> str:
    lines = [
        "## Expert mode port failure",
        "",
        f"- Domain: `{domain}`",
        f"- Home Assistant: `{ha_version}`",
        f"- Python: `{python_version}`",
        "",
        "### Missing names",
    ]
    if names:
        lines.extend(f"- `{name}`" for name in names)
    else:
        lines.append("- none")
    lines.extend(["", "### Error", "", "```", error, "```", ""])
    return "\n".join(lines)


def _url(title: str, label: str, body: str) -> str:
    query = urlencode({"title": title, "labels": label, "body": body})
    return f"{ISSUE_BASE}?{query}"


def issue_url(domain: str, ha_version: str, python_version: str,
              missing: list[str], error: str, title: str | None = None,
              label: str = "expert-mode") -> str:
    """Return a prefilled issue link of at most MAX_URL_LENGTH characters.

    The error keeps its last 1500 characters. If the link is still too long,
    missing names are dropped from the end and replaced by "... und N weitere",
    then the error is shortened from the front.
    """
    if title is None:
        title = f"Expert mode: {domain} fails on HA {ha_version}"
    error = error[-MAX_ERROR_CHARS:]
    shown = len(missing)
    while True:
        names = list(missing[:shown])
        if shown < len(missing):
            names.append(f"... und {len(missing) - shown} weitere")
        url = _url(title, label, _body(domain, ha_version, python_version, names, error))
        if len(url) <= MAX_URL_LENGTH or (shown == 0 and not error):
            return url
        if shown > 0:
            shown -= 1
        else:
            error = error[len(error) // 2:]
