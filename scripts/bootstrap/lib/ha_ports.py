#!/usr/bin/env python3
"""Planer und Zustand fuer die Home-Assistant-Ports (Schritt 87).

Laeuft mit dem System-python3, nur Standardbibliothek plus
pip._vendor.packaging. Unterbefehle:

  plan <ha-ports-dir> <bundle-manifest> <selection> <installed-json> <out-dir> [<devices-dir>]
      Prueft die Auswahl gegen den Katalog (ha_ports) und die Expertenports
      (ha_ports_expert, Ablage <ha-ports-dir>/expert/<domain>/) und schreibt
      Manifeste nach <out-dir>. Ausgabe je Zeile:
      install<TAB>domain<TAB>wheel<TAB>changed<TAB>expert<TAB>devices<TAB>unit
      oder remove<TAB>domain<TAB>unit. Kuratierte Zeilen haben expert 0 und devices 0.
      unit ist ha oder ha-hacs (Art der Unit, aus port.json "source").
      Wechselt die Art eines installierten Ports, kommt vorher eine Zeile
      oldunit<TAB>domain<TAB>unit mit der alten Art. Fehlt das Feld im
      installierten Stand, gilt ha.
      devices-dir (Standard <ha-ports-dir>/expert) enthaelt <domain>/devices.json.
      Fehler: eine Zeile FEHLER <CODE> <detail> auf stderr, Exit 1, und nichts
      wird nach <out-dir> geschrieben.

  config [--manifests <dir>] <config.json> <out-file> <domain>...
      Ergaenzt services.ha_<domain> = {"service_id": "ha_<domain>"}, falls der
      Abschnitt fehlt. Alles andere bleibt unveraendert. Mit --manifests liest
      er <dir>/ha_<domain>.json und setzt die Vorgaben der Abrufraten:
      poll_interval_s und diagnostic_poll_multiplier, nur wenn sie fehlen.
      Fehlt der Block im Manifest, wird das Feld entfernt.
      Ausgabe: je geaendertem Abschnitt eine Domain, sortiert.

  record <installed-json> <ha-ports-dir> <domain>... [--smoke <domain>=<ok|network|failed>]...
      Schreibt den installierten Stand fuer genau diese Domains. Domains mit
      <ha-ports-dir>/expert/<domain>/port.json bekommen expert, smoke,
      devices_sha256 und deps_sha256. HACS-Ports bekommen zusaetzlich source.
      Jeder Port bekommt unit. Ohne --smoke gilt "failed".
"""
import copy
import hashlib
import importlib.metadata
import json
import re
import sys
from pathlib import Path

LAYER_PACKAGE = "energy-node-common"
DOMAIN_RE = re.compile(r"[a-z0-9_]{1,40}")


_VERSION_RE = re.compile(
    r"v?(?P<release>\d+(?:\.\d+)*)"
    r"(?:[-_.]?(?P<pre>alpha|a|beta|b|preview|pre|rc|c)[-_.]?(?P<pre_n>\d*))?"
    r"(?:[-_.]?post[-_.]?(?P<post>\d*))?"
    r"(?:[-_.]?dev[-_.]?(?P<dev>\d*))?"
    # Lokaler Teil, HACS-Ports sind "0.0.0+hacs.<commit>". Zaehlt beim Vergleich nicht.
    r"(?:\+[A-Za-z0-9]+(?:[-_.][A-Za-z0-9]+)*)?"
)
_PRE_RANK = {"a": 0, "alpha": 0, "b": 1, "beta": 1, "c": 2, "pre": 2, "preview": 2, "rc": 2}
_CLAUSE_RE = re.compile(r"(>=|<=|==|!=|>|<)\s*(\d+(?:\.\d+)*)")


class InvalidVersion(ValueError):
    pass


class InvalidSpecifier(ValueError):
    pass


def Version(text):
    """Sort key of a version like 0.6.1, 0.6.1-pre.3, 0.6.1rc3 or 2026.12.0.post1.

    Follows the PEP 440 order. The bootstrap has no pip or packaging.
    """
    match = _VERSION_RE.fullmatch(text.strip()) if isinstance(text, str) else None
    if not match:
        raise InvalidVersion(f"ungueltige Version {text!r}")
    parts = [int(p) for p in match["release"].split(".")]
    while len(parts) > 1 and parts[-1] == 0:
        parts.pop()
    if match["pre"]:
        pre = (_PRE_RANK[match["pre"]], int(match["pre_n"] or 0))
    elif match["dev"] is not None and match["post"] is None:
        pre = (-1, 0)
    else:
        pre = (3, 0)
    post = -1 if match["post"] is None else int(match["post"] or 0)
    dev = float("inf") if match["dev"] is None else int(match["dev"] or 0)
    return tuple(parts), pre, post, dev


def SpecifierSet(text):
    """Comma separated clauses like ">=3.8,<4" as (operator, version) pairs."""
    if not isinstance(text, str):
        raise InvalidSpecifier(f"ungueltige Angabe {text!r}")
    clauses = []
    for raw in text.split(","):
        match = _CLAUSE_RE.fullmatch(raw.strip())
        if not match:
            raise InvalidSpecifier(f"ungueltige Angabe {text!r}")
        clauses.append((match.group(1), Version(match.group(2))))
    return clauses


def _satisfies(version, clauses):
    checks = {
        ">=": lambda a, b: a >= b, "<=": lambda a, b: a <= b,
        "==": lambda a, b: a == b, "!=": lambda a, b: a != b,
        ">": lambda a, b: a > b, "<": lambda a, b: a < b,
    }
    return all(checks[op](version, bound) for op, bound in clauses)


class PlanError(Exception):
    def __init__(self, code, detail):
        super().__init__(code, detail)
        self.code = code
        self.detail = detail


def installed_layer_version():
    try:
        return importlib.metadata.version(LAYER_PACKAGE)
    except importlib.metadata.PackageNotFoundError:
        return "0"


def _load_json(path):
    return json.loads(Path(path).read_text(encoding="utf-8"))


def _dump_json(data):
    return json.dumps(data, indent=2, ensure_ascii=False) + "\n"


def _sha256_of(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def _check_domain(domain):
    if not isinstance(domain, str) or not DOMAIN_RE.fullmatch(domain):
        raise PlanError("HA_PORT_UNKNOWN", str(domain))
    return domain


def _catalog_error(detail):
    return PlanError("HA_PORTS_CATALOG_INVALID", detail)


def _require(obj, key, kind, where):
    if not isinstance(obj, dict) or key not in obj:
        raise _catalog_error(f"{where} hat kein Feld {key}")
    value = obj[key]
    if not isinstance(value, kind):
        raise _catalog_error(f"{where}.{key} hat den falschen Typ")
    return value


def _load_catalog(ports_dir):
    try:
        catalog = _load_json(Path(ports_dir) / "catalog.json")
    except (OSError, ValueError) as err:
        raise _catalog_error(f"catalog.json nicht lesbar: {err}")
    if not isinstance(catalog, dict) or catalog.get("format") != 2:
        raise _catalog_error("catalog hat nicht format 2")
    _require(catalog, "tag", str, "catalog")
    ports = _require(catalog, "ports", list, "catalog")
    for index, port in enumerate(ports):
        where = f"ports[{index}]"
        if not isinstance(port, dict):
            raise _catalog_error(f"{where} ist kein Objekt")
        _check_domain(_require(port, "domain", str, where))
        version = _require(port, "version", str, where)
        requires_python = _require(port, "requires_python", str, where)
        layer_min = _require(port, "layer_min", str, where)
        _require(port, "manifest", dict, where)
        _require(port, "schema", dict, where)
        wheel = _require(port, "wheel", dict, where)
        _require(wheel, "filename", str, where + ".wheel")
        _require(wheel, "sha256", str, where + ".wheel")
        arches = _require(port, "arches", dict, where)
        for arch, deps in arches.items():
            if not isinstance(deps, list):
                raise _catalog_error(f"{where}.arches.{arch} ist keine Liste")
            for dep in deps:
                _require(dep, "filename", str, f"{where}.arches.{arch}")
                _require(dep, "sha256", str, f"{where}.arches.{arch}")
        try:
            Version(version)
            Version(layer_min)
            SpecifierSet(requires_python)
        except (InvalidVersion, InvalidSpecifier) as err:
            raise _catalog_error(f"{where} hat eine ungueltige Angabe: {err}")
    return catalog


def _selection(data):
    if not isinstance(data, dict):
        raise PlanError("HA_PORT_UNKNOWN", "auswahl")
    if "ha_ports" not in data:
        return []
    value = data["ha_ports"]
    if not isinstance(value, list):
        raise PlanError("HA_PORT_UNKNOWN", str(value))
    return [_check_domain(domain) for domain in value]


def _expert_selection(data):
    if not isinstance(data, dict):
        raise PlanError("HA_PORT_UNKNOWN", "auswahl")
    if "ha_ports_expert" not in data:
        return []
    value = data["ha_ports_expert"]
    if not isinstance(value, list):
        raise PlanError("HA_PORT_UNKNOWN", str(value))
    return [_check_domain(domain) for domain in value]


def _installed_ports(installed_file):
    if not Path(installed_file).is_file():
        return {}
    data = _load_json(installed_file)
    if not isinstance(data, dict):
        raise PlanError("HA_PORT_UNKNOWN", "installed-json")
    ports = data.get("ports") or {}
    if not isinstance(ports, dict):
        raise PlanError("HA_PORT_UNKNOWN", "installed-json")
    for domain, entry in ports.items():
        _check_domain(domain)
        if not isinstance(entry, dict):
            raise PlanError("HA_PORT_UNKNOWN", domain)
    return ports


EXPERT_DIR = "expert"
SMOKE_RESULTS = ("ok", "network", "failed")
HACS_REPO_RE = re.compile(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+")
COMMIT_RE = re.compile(r"[0-9a-fA-F]{40}")
HACS_UNIT_PREFIX = "energy-node-ha-hacs@"


def _unit_kind(port):
    """ha-hacs bei HACS-Ports (source in port.json), sonst ha."""
    return "ha-hacs" if "source" in port else "ha"


def _unit_name(kind, domain):
    prefix = HACS_UNIT_PREFIX if kind == "ha-hacs" else "energy-node-ha@"
    return f"{prefix}{domain}.service"


def _with_unit(manifest, unit):
    """Manifest mit dem Feld unit, das diagnose.sh liest (mit .service, wie im Stand)."""
    return {**manifest, "unit": unit}


def _installed_kind(entry):
    """Art der Unit aus dem installierten Stand. Fehlt das Feld, gilt ha."""
    unit = entry.get("unit")
    if isinstance(unit, str) and unit.startswith(HACS_UNIT_PREFIX):
        return "ha-hacs"
    return "ha"


def _deps_same(entry, port):
    """Vergleicht die Hashes der Abhaengigkeiten mit dem installierten Stand.
    Fehlt die Liste im Stand, gilt sie als geaendert."""
    installed = entry.get("deps_sha256")
    if not isinstance(installed, list):
        return False
    wanted = sorted(dep["sha256"].lower() for dep in port["deps"])
    return sorted(str(item).lower() for item in installed) == wanted


def _kind_lines(domain, kind, installed_ports):
    """oldunit-Zeile, wenn ein installierter Port die Art der Unit wechselt."""
    if domain in installed_ports:
        old = _installed_kind(installed_ports[domain])
        if old != kind:
            return [f"oldunit\t{domain}\t{old}"]
    return []


def _check_file(ports_dir, entry):
    """Datei muss im Ordner liegen und die SHA-256 aus dem Katalog haben."""
    filename = entry["filename"]
    if filename in ("", ".", "..") or "/" in filename or "\\" in filename:
        raise PlanError("HA_PORT_WHEEL_INVALID", filename)
    path = ports_dir / filename
    if not path.is_file() or _sha256_of(path) != entry["sha256"].lower():
        raise PlanError("HA_PORT_WHEEL_INVALID", filename)


def _python_version_text():
    info = sys.version_info
    return f"{info.major}.{info.minor}.{info.micro}"


def _find_port(catalog, domain):
    for port in catalog["ports"]:
        if port["domain"] == domain:
            return port
    return None


def _check_runtime(port, domain):
    if not _satisfies(Version(_python_version_text()), SpecifierSet(port["requires_python"])):
        raise PlanError("HA_PORT_PYTHON_TOO_OLD", domain)

    if Version(installed_layer_version()) < Version(port["layer_min"]):
        raise PlanError("HA_PORT_LAYER_TOO_OLD", domain)


def _resolve(ports_dir, catalog, arch, domain):
    port = _find_port(catalog, domain)
    if port is None or arch not in port["arches"]:
        raise PlanError("HA_PORT_UNKNOWN", domain)

    _check_runtime(port, domain)

    _check_file(ports_dir, port["wheel"])
    for dep in port["arches"][arch]:
        _check_file(ports_dir, dep)
    return port


def _load_expert(ports_dir, domain):
    """Liest expert/<domain>/port.json und prueft Wheel und Deps gegen ihre Hashes."""
    base = Path(ports_dir) / EXPERT_DIR / domain

    def invalid():
        return PlanError("HA_PORT_EXPERT_INVALID", domain)

    try:
        port = _load_json(base / "port.json")
    except (OSError, ValueError):
        raise invalid()
    if not isinstance(port, dict) or port.get("format") != 1:
        raise invalid()
    if port.get("expert") is not True or port.get("domain") != domain:
        raise invalid()
    try:
        for key in ("version", "ha_version", "requires_python", "layer_min", "devices_sha256"):
            _require(port, key, str, "port.json")
        wheel = _require(port, "wheel", dict, "port.json")
        _require(wheel, "filename", str, "port.json.wheel")
        _require(wheel, "sha256", str, "port.json.wheel")
        deps = _require(port, "deps", list, "port.json")
        for dep in deps:
            _require(dep, "filename", str, "port.json.deps")
            _require(dep, "sha256", str, "port.json.deps")
        manifest = _require(port, "manifest", dict, "port.json")
        if not isinstance(manifest.get("ha_port"), dict) or manifest["ha_port"].get("expert") is not True:
            raise invalid()
        built = _require(port, "built", dict, "port.json")
        _require(built, "arch", str, "port.json.built")
        if "source" in port:
            source = port["source"]
            if not isinstance(source, dict) or source.get("kind") != "hacs":
                raise invalid()
            if not isinstance(source.get("repo"), str) or not HACS_REPO_RE.fullmatch(source["repo"]):
                raise invalid()
            if not isinstance(source.get("commit"), str) or not COMMIT_RE.fullmatch(source["commit"]):
                raise invalid()
        Version(port["version"])
        Version(port["layer_min"])
        SpecifierSet(port["requires_python"])
    except (PlanError, InvalidVersion, InvalidSpecifier):
        raise invalid()

    _check_file(base, wheel)
    for dep in deps:
        _check_file(base, dep)
    return port


def _plan(ports_dir, bundle_manifest, selection_file, installed_file, out_dir, devices_dir=None):
    data = _load_json(selection_file)
    selected = sorted(set(_selection(data)))
    expert = sorted(set(_expert_selection(data)))
    both = sorted(set(selected) & set(expert))
    if both:
        raise PlanError("HA_PORT_CONFLICT", both[0])
    installed_ports = _installed_ports(installed_file)
    if not selected and not expert:
        # Ohne Auswahl braucht der Planer keinen Katalog: Abwahl geht auch,
        # wenn ha-ports/ fehlt.
        return [f"remove\t{domain}\t{_installed_kind(entry)}"
                for domain, entry in sorted(installed_ports.items())]

    arch = _load_json(bundle_manifest).get("arch", "")
    devices_root = Path(devices_dir) if devices_dir else Path(ports_dir) / EXPERT_DIR

    # Alles pruefen, bevor eine Datei entsteht. Der Katalog wird nur gebraucht,
    # wenn Katalogports gewaehlt sind.
    resolved = []
    if selected:
        catalog = _load_catalog(ports_dir)
        resolved = [(domain, _resolve(ports_dir, catalog, arch, domain)) for domain in selected]
    expert_resolved = []
    for domain in expert:
        port = _load_expert(ports_dir, domain)
        if port["built"]["arch"] != arch:
            raise PlanError("HA_PORT_UNKNOWN", domain)
        _check_runtime(port, domain)
        expert_resolved.append((domain, port))

    lines = []
    for domain, port in resolved:
        installed_sha = str((installed_ports.get(domain) or {}).get("wheel_sha256") or "")
        changed = 0 if installed_sha.lower() == port["wheel"]["sha256"].lower() else 1
        kind = _unit_kind(port)
        lines += _kind_lines(domain, kind, installed_ports)
        lines.append(f"install\t{domain}\t{port['wheel']['filename']}\t{changed}\t0\t0\t{kind}")
    for domain, port in expert_resolved:
        entry = installed_ports.get(domain) or {}
        installed_sha = str(entry.get("wheel_sha256") or "")
        changed = 0 if installed_sha.lower() == port["wheel"]["sha256"].lower() else 1
        kind = _unit_kind(port)
        if kind == "ha-hacs" and not _deps_same(entry, port):
            changed = 1
        installed_devices = str(entry.get("devices_sha256") or "")
        devices_file = devices_root / domain / "devices.json"
        devices_same = installed_devices.lower() == port["devices_sha256"].lower()
        devices = 0 if devices_same and devices_file.is_file() else 1
        wheel_rel = f"{EXPERT_DIR}/{domain}/{port['wheel']['filename']}"
        lines += _kind_lines(domain, kind, installed_ports)
        lines.append(f"install\t{domain}\t{wheel_rel}\t{changed}\t1\t{devices}\t{kind}")
    for domain in sorted(installed_ports):
        if domain not in selected and domain not in expert:
            lines.append(f"remove\t{domain}\t{_installed_kind(installed_ports[domain])}")

    out_dir = Path(out_dir)
    (out_dir / "manifests").mkdir(parents=True, exist_ok=True)
    (out_dir / "schemas").mkdir(parents=True, exist_ok=True)
    for domain, port in resolved:
        (out_dir / "manifests" / f"ha_{domain}.json").write_text(
            _dump_json(_with_unit(port["manifest"], _unit_name("ha", domain))), encoding="utf-8")
        (out_dir / "schemas" / f"ha_{domain}_devices.schema.json").write_text(
            _dump_json(port["schema"]), encoding="utf-8")
    for domain, port in expert_resolved:
        # Expertenports haben kein Schema: das Dashboard faellt auf den JSON-Editor zurueck.
        unit = _unit_name(_unit_kind(port), domain)
        (out_dir / "manifests" / f"ha_{domain}.json").write_text(
            _dump_json(_with_unit(port["manifest"], unit)), encoding="utf-8")
    return lines


POLL_FIELDS = ("poll_interval_s", "diagnostic_poll_multiplier")


def _polling_defaults(manifests_dir, domain):
    """Vorgaben der Abrufraten aus <dir>/ha_<domain>.json. Ein fehlender Block
    ergibt keine Vorgabe, das Feld wird dann entfernt."""
    try:
        manifest = _load_json(Path(manifests_dir) / f"ha_{domain}.json")
    except (OSError, ValueError):
        raise PlanError("HA_PORTS_CONFIG_INVALID", f"Manifest {domain} nicht lesbar")
    polling = manifest.get("polling") if isinstance(manifest, dict) else None
    if not isinstance(polling, dict):
        return {}
    defaults = {}
    interval = polling.get("interval")
    if isinstance(interval, dict) and "default_s" in interval:
        defaults["poll_interval_s"] = interval["default_s"]
    diagnostic = polling.get("diagnostic")
    if isinstance(diagnostic, dict) and "default_multiplier" in diagnostic:
        defaults["diagnostic_poll_multiplier"] = diagnostic["default_multiplier"]
    return defaults


def _apply_polling(section, defaults):
    """Setzt eine Vorgabe nur, wenn das Feld fehlt. Ohne Vorgabe fliegt das Feld raus."""
    for field in POLL_FIELDS:
        if field in defaults:
            section.setdefault(field, defaults[field])
        else:
            section.pop(field, None)


def _config(src, dst, domains, manifests_dir=None):
    """Schreibt die Konfiguration und liefert die sortierten Domains, deren
    services.ha_<domain> sich geaendert hat."""
    for domain in domains:
        _check_domain(domain)
    data = _load_json(src)
    if not isinstance(data, dict):
        raise PlanError("HA_PORTS_CONFIG_INVALID", "Wurzel ist kein Objekt")
    services = data.get("services")
    if services is None:
        services = data["services"] = {}
    if not isinstance(services, dict):
        raise PlanError("HA_PORTS_CONFIG_INVALID", "services ist kein Objekt")
    changed = []
    for domain in sorted(set(domains)):
        key = f"ha_{domain}"
        before = copy.deepcopy(services.get(key))
        if key not in services:
            services[key] = {"service_id": key}
        if manifests_dir is not None:
            section = services[key]
            if not isinstance(section, dict):
                raise PlanError("HA_PORTS_CONFIG_INVALID", f"services.{key} ist kein Objekt")
            _apply_polling(section, _polling_defaults(manifests_dir, domain))
        if services[key] != before:
            changed.append(domain)
    Path(dst).write_text(_dump_json(data), encoding="utf-8")
    return changed


def _split_smoke(args):
    """Trennt --smoke <domain>=<ergebnis> von den Domains ab."""
    smoke, rest = {}, []
    it = iter(args)
    for arg in it:
        if arg != "--smoke":
            rest.append(arg)
            continue
        value = next(it, "")
        domain, sep, result = value.partition("=")
        if not sep:
            raise PlanError("HA_PORTS_STATE_FAILED", value)
        smoke[_check_domain(domain)] = result
    return smoke, rest


def _record(installed_file, ports_dir, domains, smoke=None):
    smoke = smoke or {}
    for domain in domains:
        _check_domain(domain)
    for domain, result in smoke.items():
        if result not in SMOKE_RESULTS:
            raise PlanError("HA_PORTS_STATE_FAILED", f"{domain}={result}")
    if not domains:
        # Keine Ports mehr: kein Katalog nötig, der Stand ist leer.
        state = {"catalog_tag": "", "ports": {}}
        Path(installed_file).write_text(_dump_json(state), encoding="utf-8")
        return 0
    catalog = None
    ports = {}
    for domain in sorted(set(domains)):
        if (Path(ports_dir) / EXPERT_DIR / domain / "port.json").is_file():
            port = _load_expert(ports_dir, domain)
            ports[domain] = {
                "version": port["version"],
                "wheel_sha256": port["wheel"]["sha256"].lower(),
                "expert": True,
                "smoke": smoke.get(domain, "failed"),
                "devices_sha256": port["devices_sha256"].lower(),
                "deps_sha256": sorted(dep["sha256"].lower() for dep in port["deps"]),
                "unit": _unit_name(_unit_kind(port), domain),
            }
            if "source" in port:
                ports[domain]["source"] = port["source"]
            continue
        if catalog is None:
            catalog = _load_catalog(ports_dir)
        port = _find_port(catalog, domain)
        if port is None:
            raise PlanError("HA_PORT_UNKNOWN", domain)
        ports[domain] = {"version": port["version"], "wheel_sha256": port["wheel"]["sha256"].lower(),
                         "unit": _unit_name("ha", domain)}
    # catalog_tag nennt den Katalog; ohne Katalogports bleibt er leer.
    tag = catalog["tag"] if catalog is not None else ""
    state = {"catalog_tag": tag, "ports": ports}
    Path(installed_file).write_text(_dump_json(state), encoding="utf-8")
    return 0


def main(argv):
    if not argv:
        print("Aufruf: ha_ports.py plan|config|record ...", file=sys.stderr)
        return 2
    cmd, args = argv[0], argv[1:]
    try:
        if cmd == "plan" and len(args) in (5, 6):
            ports_dir, bundle, selection, installed, out = args[:5]
            devices_dir = args[5] if len(args) == 6 else None
            for line in _plan(Path(ports_dir), bundle, selection, installed, out, devices_dir):
                print(line)
            return 0
        if cmd == "config":
            manifests_dir = None
            if len(args) >= 2 and args[0] == "--manifests":
                manifests_dir, args = args[1], args[2:]
            if len(args) >= 2:
                for domain in _config(args[0], args[1], args[2:], manifests_dir):
                    print(domain)
                return 0
        if cmd == "record":
            smoke, rest = _split_smoke(args)
            if len(rest) >= 2:
                return _record(rest[0], rest[1], rest[2:], smoke)
    except PlanError as err:
        print(f"FEHLER {err.code} {err.detail}", file=sys.stderr)
        return 1
    print(f"Unbekannter Aufruf: {' '.join(argv)}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
