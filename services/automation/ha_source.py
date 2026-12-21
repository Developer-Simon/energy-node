"""Geraeteschicht Home Assistant (Python-Spiegel von dashboard/internal/hasource/source.go).

Ein Thread besitzt die Verbindung und alles, was zu einer Sitzung gehoert.
Ereignisse aus dem Lesethread landen nur in einer Liste und werden vom
Besitzer-Thread angewendet, damit on_value immer aus einem Thread kommt.

Abo-Menge: Entitaeten der gewuenschten ha/-Adressen, die in der Auswahl
stehen. Ist die Menge leer, wird nicht abonniert, sonst kaeme jede Entitaet.
"""

from __future__ import annotations

import logging
import threading
from typing import Callable, Iterable, Optional

import ha_conn
import ha_model
from ha_conn import HAAuthError

LOG = logging.getLogger(__name__)

REASON_NOT_CONNECTED = "ha_not_connected"
REASON_NOT_TAKEN = "ha_not_taken"

_POLL_SECONDS = 0.1
_AVAILABILITY = ha_model.AVAILABILITY_SUFFIX


class HAPublishError(Exception):
    """Ein Befehl kann nicht gesendet werden. reason ist REASON_*."""

    def __init__(self, reason: str):
        super().__init__(reason)
        self.reason = reason


def _entity(address: str) -> Optional[str]:
    return ha_model.command_entity(address) or ha_model.entity_of(address)


class HASource:
    def __init__(
        self,
        url: str,
        token: str,
        *,
        on_value: Callable[[str, Optional[str]], None],
        on_connection: Optional[Callable[[bool], None]] = None,
        connect=ha_conn.connect,
        retry_delay: float = 2.0,
        auth_retry_delay: float = 30.0,
        call_timeout: float = 10.0,
        logger: logging.Logger = LOG,
    ):
        self._url = url
        self._token = token
        self._on_value = on_value
        self._on_connection = on_connection
        self._connect = connect
        self._retry_delay = retry_delay
        self._auth_retry_delay = auth_retry_delay
        self._call_timeout = call_timeout
        self._logger = logger

        self._lock = threading.Lock()  # schuetzt die Felder bis hier und die Warteschlange
        self._selection: Optional[frozenset[str]] = None
        self._wanted: frozenset[str] = frozenset()
        self._conn: Optional[ha_conn.HAConnection] = None
        self._events: list[tuple[int, dict]] = []

        self._wake = threading.Event()
        self._stop = threading.Event()
        self._thread: Optional[threading.Thread] = None

        # Nur der Besitzer-Thread liest oder schreibt die folgenden Felder.
        self._gen = 0
        self._sub_id: Optional[int] = None
        self._sub_entities: list[str] = []
        self._states: dict[str, str] = {}
        self._synced: frozenset[str] = frozenset()

    @property
    def connected(self) -> bool:
        with self._lock:
            conn = self._conn
        return conn is not None and not conn.closed

    def start(self) -> None:
        if self._thread is not None:
            return
        self._thread = threading.Thread(target=self._run, name="ha-source", daemon=True)
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()
        self._wake.set()

    def set_selection(self, entity_ids: Iterable[str]) -> None:
        with self._lock:
            self._selection = frozenset(entity_ids)
        self._wake.set()

    def set_wanted(self, addresses: Iterable[str]) -> None:
        with self._lock:
            self._wanted = frozenset(addresses)
        self._wake.set()

    def block_reason(self, address: str) -> Optional[str]:
        entity = ha_model.command_entity(address)
        if entity is None:
            return None
        with self._lock:
            selection = self._selection
            conn = self._conn
        if selection is None or entity not in selection:
            return REASON_NOT_TAKEN
        if conn is None or conn.closed:
            return REASON_NOT_CONNECTED
        return None

    def publish(self, address: str, payload: str) -> None:
        entity = ha_model.command_entity(address)
        if entity is None:
            raise ValueError(f"{address}: not a Home Assistant command address")
        with self._lock:
            selection = self._selection
            conn = self._conn
        if selection is None or entity not in selection:
            self._logger.warning("%s: entity is not taken, command blocked", address)
            raise HAPublishError(REASON_NOT_TAKEN)
        if conn is None or conn.closed:
            raise HAPublishError(REASON_NOT_CONNECTED)
        domain, service, data = ha_model.service_call(entity, payload)
        try:
            conn.call(
                {
                    "type": "call_service",
                    "domain": domain,
                    "service": service,
                    "target": {"entity_id": entity},
                    "service_data": data,
                },
                timeout=self._call_timeout,
            )
        except ha_conn.HAClosed as err:
            raise HAPublishError(REASON_NOT_CONNECTED) from err

    # ------------------------------------------------------------------
    # Besitzer-Thread

    def _run(self) -> None:
        while not self._stop.is_set():
            delay = self._retry_delay
            try:
                conn = self._connect(self._url, self._token)
            except HAAuthError:
                self._logger.warning(
                    "home assistant rejected the token, retrying in %s s", self._auth_retry_delay
                )
                delay = self._auth_retry_delay
            except Exception as err:
                self._logger.warning("home assistant not reachable: %s, retrying in %s s", err, delay)
            else:
                self._serve(conn)
            if self._stop.wait(delay):
                break

    def _serve(self, conn: ha_conn.HAConnection) -> None:
        self._gen += 1
        self._sub_id = None
        self._sub_entities = []
        self._states = {}
        self._synced = frozenset()
        with self._lock:
            self._conn = conn
            self._events.clear()
        self._notify_connection(True)
        try:
            self._sync(conn)
            while not self._stop.is_set() and not conn.closed:
                self._wake.wait(_POLL_SECONDS)
                self._wake.clear()
                if self._stop.is_set() or conn.closed:
                    break
                self._sync(conn)
                self._apply_events()
            if conn.closed:
                self._logger.warning("home assistant connection ended, retrying")
        except Exception as err:
            self._logger.warning("home assistant session failed: %s, reconnecting", err)
            conn.close()
        finally:
            self._end(conn)

    def _end(self, conn: ha_conn.HAConnection) -> None:
        with self._lock:
            if self._conn is conn:
                self._conn = None
        conn.close()
        self._gen += 1
        self._sub_id = None
        self._sub_entities = []
        self._states = {}
        for addr in self._synced:
            self._emit(addr, None)
        self._synced = frozenset()
        self._notify_connection(False)

    def _sync(self, conn: ha_conn.HAConnection) -> None:
        """Gleicht Abo und Werte mit Auswahl und gewuenschten Adressen ab."""
        with self._lock:
            wanted = self._wanted
            selection = self._selection or frozenset()
        old = self._synced

        needed = {e for e in (_entity(a) for a in wanted) if e is not None}
        desired = sorted(needed & selection)
        dropped: set[str] = set()
        if desired != self._sub_entities:
            dropped = set(self._sub_entities) - set(desired)
            if self._sub_id is not None:
                conn.unsubscribe(self._sub_id)
                self._sub_id = None
            self._states = {}
            self._sub_entities = []
            if desired:
                self._gen += 1
                self._sub_id = conn.subscribe(
                    {"type": "subscribe_entities", "entity_ids": desired},
                    self._handler(self._gen),
                )
            self._sub_entities = desired

        self._synced = wanted
        for addr in old:
            if addr not in wanted or _entity(addr) in dropped:
                self._on_value(addr, None)

        added = wanted - old
        for entity, state in self._states.items():
            for addr, value in self._values(entity, state).items():
                if addr in added:
                    self._emit(addr, value)

    def _handler(self, gen: int) -> Callable[[dict], None]:
        def handle(event: dict) -> None:
            with self._lock:
                self._events.append((gen, event))
            self._wake.set()

        return handle

    def _apply_events(self) -> None:
        with self._lock:
            items = self._events
            self._events = []
        for gen, event in items:
            if gen != self._gen or self._sub_id is None:
                continue
            changed, removed = ha_model.merge(self._states, event)
            for entity in changed:
                if entity in self._states:
                    for addr, value in self._values(entity, self._states[entity]).items():
                        self._emit(addr, value)
            for entity in removed:
                self._emit(ha_model.PREFIX + entity, None)
                self._emit(ha_model.PREFIX + entity + _AVAILABILITY, "offline")

    def _values(self, entity: str, state: str) -> dict[str, Optional[str]]:
        value, available, has_value = ha_model.payload(state)
        return {
            ha_model.PREFIX + entity: value if has_value else None,
            ha_model.PREFIX + entity + _AVAILABILITY: "online" if available else "offline",
        }

    def _emit(self, addr: str, value: Optional[str]) -> None:
        if addr in self._synced:
            self._on_value(addr, value)

    def _notify_connection(self, connected: bool) -> None:
        if self._on_connection is not None:
            self._on_connection(connected)
