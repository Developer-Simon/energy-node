#!/usr/bin/env python3
"""Planer und Zustand fuer die Home-Assistant-Ports (Schritt 87).

Laeuft mit dem System-python3, nur Standardbibliothek plus
pip._vendor.packaging. Unterbefehle:

  plan <ha-ports-dir> <bundle-manifest> <selection> <installed-json> <out-dir>
      Prueft die Auswahl gegen den Katalog und schreibt Manifeste und Schemas
      nach <out-dir>. Ausgabe je Zeile: install<TAB>domain<TAB>wheel<TAB>changed
      oder remove<TAB>domain. Fehler: eine Zeile FEHLER <CODE> <detail> auf
      stderr, Exit 1, und nichts wird nach <out-dir> geschrieben.

  config <config.json> <out-file> <domain>...
      Ergaenzt services.ha_<domain> = {"service_id": "ha_<domain>"}, falls der
      Abschnitt fehlt. Alles andere bleibt unveraendert.

  record <installed-json> <ha-ports-dir> <domain>...
      Schreibt den installierten Stand fuer genau diese Domains.
"""
import hashlib
import importlib.metadata
import json
import re
import sys
from pathlib import Path

LAYER_PACKAGE = "energy-node-common"
DOMAIN_RE = re.compile(r"[a-z0-9_]{1,40}")


_VERSION_RE = re.compile(r"\d+(\.\d+)*")
_CLAUSE_RE = re.compile(r"(>=|<=|==|!=|>|<)\s*(\d+(?:\.\d+)*)")


class InvalidVersion(ValueError):
    pass


class InvalidSpecifier(ValueError):
    pass


def Version(text):
    """Release tuple of a plain dotted version. The bootstrap has no pip or packaging."""
    if not isinstance(text, str) or not _VERSION_RE.fullmatch(text.strip()):
        raise InvalidVersion(f"ungueltige Version {text!r}")
    parts = [int(p) for p in text.strip().split(".")]
    while len(parts) > 1 and parts[-1] == 0:
        parts.pop()
    return tuple(parts)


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


def _resolve(ports_dir, catalog, arch, domain):
    port = _find_port(catalog, domain)
    if port is None or arch not in port["arches"]:
        raise PlanError("HA_PORT_UNKNOWN", domain)

    if not _satisfies(Version(_python_version_text()), SpecifierSet(port["requires_python"])):
        raise PlanError("HA_PORT_PYTHON_TOO_OLD", domain)

    if Version(installed_layer_version()) < Version(port["layer_min"]):
        raise PlanError("HA_PORT_LAYER_TOO_OLD", domain)

    _check_file(ports_dir, port["wheel"])
    for dep in port["arches"][arch]:
        _check_file(ports_dir, dep)
    return port


def _plan(ports_dir, bundle_manifest, selection_file, installed_file, out_dir):
    selected = sorted(set(_selection(_load_json(selection_file))))
    installed_ports = _installed_ports(installed_file)
    if not selected:
        # Ohne Auswahl braucht der Planer keinen Katalog: Abwahl geht auch,
        # wenn ha-ports/ fehlt.
        return [f"remove\t{domain}" for domain in sorted(installed_ports)]

    catalog = _load_catalog(ports_dir)
    arch = _load_json(bundle_manifest).get("arch", "")

    # Alles pruefen, bevor eine Datei entsteht.
    resolved = [(domain, _resolve(ports_dir, catalog, arch, domain)) for domain in selected]

    lines = []
    for domain, port in resolved:
        installed_sha = str((installed_ports.get(domain) or {}).get("wheel_sha256") or "")
        changed = 0 if installed_sha.lower() == port["wheel"]["sha256"].lower() else 1
        lines.append(f"install\t{domain}\t{port['wheel']['filename']}\t{changed}")
    for domain in sorted(installed_ports):
        if domain not in selected:
            lines.append(f"remove\t{domain}")

    out_dir = Path(out_dir)
    (out_dir / "manifests").mkdir(parents=True, exist_ok=True)
    (out_dir / "schemas").mkdir(parents=True, exist_ok=True)
    for domain, port in resolved:
        (out_dir / "manifests" / f"ha_{domain}.json").write_text(
            _dump_json(port["manifest"]), encoding="utf-8")
        (out_dir / "schemas" / f"ha_{domain}_devices.schema.json").write_text(
            _dump_json(port["schema"]), encoding="utf-8")
    return lines


def _config(src, dst, domains):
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
    for domain in domains:
        key = f"ha_{domain}"
        if key not in services:
            services[key] = {"service_id": key}
    Path(dst).write_text(_dump_json(data), encoding="utf-8")
    return 0


def _record(installed_file, ports_dir, domains):
    for domain in domains:
        _check_domain(domain)
    if not domains:
        # Keine Ports mehr: kein Katalog nötig, der Stand ist leer.
        state = {"catalog_tag": "", "ports": {}}
        Path(installed_file).write_text(_dump_json(state), encoding="utf-8")
        return 0
    catalog = _load_catalog(ports_dir)
    ports = {}
    for domain in sorted(set(domains)):
        port = _find_port(catalog, domain)
        if port is None:
            raise PlanError("HA_PORT_UNKNOWN", domain)
        ports[domain] = {"version": port["version"], "wheel_sha256": port["wheel"]["sha256"].lower()}
    state = {"catalog_tag": catalog["tag"], "ports": ports}
    Path(installed_file).write_text(_dump_json(state), encoding="utf-8")
    return 0


def main(argv):
    if not argv:
        print("Aufruf: ha_ports.py plan|config|record ...", file=sys.stderr)
        return 2
    cmd, args = argv[0], argv[1:]
    try:
        if cmd == "plan" and len(args) == 5:
            ports_dir, bundle, selection, installed, out = args
            for line in _plan(Path(ports_dir), bundle, selection, installed, out):
                print(line)
            return 0
        if cmd == "config" and len(args) >= 2:
            return _config(args[0], args[1], args[2:])
        if cmd == "record" and len(args) >= 2:
            return _record(args[0], args[1], args[2:])
    except PlanError as err:
        print(f"FEHLER {err.code} {err.detail}", file=sys.stderr)
        return 1
    print(f"Unbekannter Aufruf: {' '.join(argv)}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
