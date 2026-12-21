"""Python-Spiegel von dashboard/internal/hasource (Payload, ServiceCall, Merge).

Die Regeln müssen dieselben bleiben wie in Go. Gemeinsame Fälle liegen in
libs/ha-source-cases. Ändert sich eine Regel, ändern sich beide Seiten im
selben PR.
"""

from __future__ import annotations

from typing import Optional

PREFIX = "ha/"
AVAILABILITY_SUFFIX = "/availability"
COMMAND_SUFFIX = "/set"


def payload(state: str) -> tuple[Optional[str], bool, bool]:
    """Liest den Zustandstext als (value, available, has_value).

    unavailable heißt: Entität ist weg. unknown heißt: Entität ist da, hat
    aber noch keinen Wert.
    """
    if state == "unavailable":
        return None, False, False
    if state == "unknown":
        return None, True, False
    return state, True, True


def service_call(entity_id: str, payload: str) -> tuple[str, str, dict]:
    """Übersetzt einen Befehl in (domain, service, data).

    Nicht unterstützte Befehle und keine Zahl bei number werfen ValueError.
    """
    domain = entity_id.partition(".")[0]
    if domain in ("switch", "input_boolean", "light"):
        if payload == "on":
            return domain, "turn_on", {}
        if payload == "off":
            return domain, "turn_off", {}
    elif domain in ("number", "input_number"):
        value = _parse_number(payload)
        if value is None:
            raise ValueError(f"{entity_id}: payload {payload!r} is not a number")
        return domain, "set_value", {"value": value}
    elif domain in ("select", "input_select"):
        return domain, "select_option", {"option": payload}
    elif domain == "button" and payload == "PRESS":
        return domain, "press", {}
    raise ValueError(f"{entity_id}: payload {payload!r} is not supported")


def _parse_number(text: str) -> Optional[float]:
    # Go's ParseFloat kennt weder Leerraum noch Unterstriche, Python schon.
    if text != text.strip() or "_" in text:
        return None
    try:
        return float(text)
    except ValueError:
        return None


def merge(states: dict[str, str], event: dict) -> tuple[list[str], list[str]]:
    """Wendet ein subscribe_entities-Ereignis auf states an, in place.

    Reihenfolge wie in Go: erst a, dann c, dann r. Änderungen für unbekannte
    Entitäten werden übergangen. Attribute braucht dieser Teil nicht.
    Rückgabe: (changed, removed), beide sortiert.
    """
    changed: set[str] = set()
    for entity_id, add in (event.get("a") or {}).items():
        states[entity_id] = add.get("s") or ""
        changed.add(entity_id)
    for entity_id, change in (event.get("c") or {}).items():
        if entity_id not in states:
            continue
        plus = change.get("+") or {}
        if plus.get("s") is not None:
            states[entity_id] = plus["s"]
        changed.add(entity_id)
    removed: list[str] = []
    for entity_id in event.get("r") or []:
        if entity_id in states:
            del states[entity_id]
            removed.append(entity_id)
        changed.discard(entity_id)
    return sorted(changed), sorted(removed)


def entity_of(address: str) -> Optional[str]:
    """Gibt die entity_id für ha/<id> und ha/<id>/availability, sonst None."""
    if not address.startswith(PREFIX):
        return None
    rest = address[len(PREFIX):]
    if rest.endswith(AVAILABILITY_SUFFIX):
        rest = rest[: -len(AVAILABILITY_SUFFIX)]
    return rest if rest and "/" not in rest else None


def command_entity(address: str) -> Optional[str]:
    """Gibt die entity_id für ha/<id>/set, sonst None."""
    if not address.startswith(PREFIX) or not address.endswith(COMMAND_SUFFIX):
        return None
    rest = address[len(PREFIX): -len(COMMAND_SUFFIX)]
    return rest if rest and "/" not in rest else None
