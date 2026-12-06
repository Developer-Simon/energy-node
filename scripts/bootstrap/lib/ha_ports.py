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
import sys
from pathlib import Path

from pip._vendor.packaging.specifiers import SpecifierSet
from pip._vendor.packaging.version import Version

LAYER_PACKAGE = "energy-node-common"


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


def _check_file(ports_dir, entry):
    """Datei muss im Ordner liegen und die SHA-256 aus dem Katalog haben."""
    filename = str(entry.get("filename", ""))
    if not filename or Path(filename).name != filename:
        raise PlanError("HA_PORT_WHEEL_INVALID", filename)
    path = ports_dir / filename
    if not path.is_file() or _sha256_of(path) != entry.get("sha256"):
        raise PlanError("HA_PORT_WHEEL_INVALID", filename)


def _python_version_text():
    info = sys.version_info
    return f"{info.major}.{info.minor}.{info.micro}"


def _find_port(catalog, domain):
    for port in catalog.get("ports") or []:
        if port.get("domain") == domain:
            return port
    return None


def _resolve(ports_dir, catalog, arch, domain):
    port = _find_port(catalog, domain)
    if port is None or arch not in (port.get("arches") or {}):
        raise PlanError("HA_PORT_UNKNOWN", domain)

    if Version(_python_version_text()) not in SpecifierSet(port["requires_python"]):
        raise PlanError("HA_PORT_PYTHON_TOO_OLD", domain)

    if Version(installed_layer_version()) < Version(port["layer_min"]):
        raise PlanError("HA_PORT_LAYER_TOO_OLD", domain)

    _check_file(ports_dir, port["wheel"])
    for dep in port["arches"][arch]:
        _check_file(ports_dir, dep)
    return port


def _plan(ports_dir, bundle_manifest, selection_file, installed_file, out_dir):
    catalog = _load_json(ports_dir / "catalog.json")
    arch = _load_json(bundle_manifest).get("arch", "")
    selection = _load_json(selection_file).get("ha_ports") or []
    selected = sorted(set(selection))

    installed_ports = {}
    if Path(installed_file).is_file():
        installed_ports = _load_json(installed_file).get("ports") or {}

    # Alles pruefen, bevor eine Datei entsteht.
    resolved = [(domain, _resolve(ports_dir, catalog, arch, domain)) for domain in selected]

    lines = []
    for domain, port in resolved:
        installed_sha = (installed_ports.get(domain) or {}).get("wheel_sha256")
        changed = 0 if installed_sha == port["wheel"]["sha256"] else 1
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
    data = _load_json(src)
    services = data.setdefault("services", {})
    for domain in domains:
        key = f"ha_{domain}"
        if key not in services:
            services[key] = {"service_id": key}
    Path(dst).write_text(_dump_json(data), encoding="utf-8")
    return 0


def _record(installed_file, ports_dir, domains):
    catalog = _load_json(Path(ports_dir) / "catalog.json")
    ports = {}
    for domain in sorted(set(domains)):
        port = _find_port(catalog, domain)
        if port is None:
            raise PlanError("HA_PORT_UNKNOWN", domain)
        ports[domain] = {"version": port["version"], "wheel_sha256": port["wheel"]["sha256"]}
    state = {"catalog_tag": catalog.get("tag", ""), "ports": ports}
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
