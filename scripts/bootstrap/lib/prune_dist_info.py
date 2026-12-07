#!/usr/bin/env python3
"""Entfernt Metadaten alter Versionen der eigenen Pakete (Schritt 50).

Schritt 50 installiert mit --ignore-installed, dabei bleibt das dist-info jeder
frueheren Version liegen. importlib.metadata meldet dann irgendeine davon.

Aufruf: prune_dist_info.py <wheel>...

Geloescht wird nur dort, wo das dist-info der eben installierten Version liegt.
"""
import shutil
import sys
from pathlib import Path

OWN_PACKAGES = ("energy_node_common", "battery_soc_core")


def prune(wheels, site_dirs):
    for wheel in wheels:
        name, _, rest = Path(wheel).name.partition("-")
        if name not in OWN_PACKAGES:
            continue
        current = f"{name}-{rest.partition('-')[0]}.dist-info"
        for site in map(Path, site_dirs):
            if not (site / current).is_dir():
                continue
            for old in site.glob(f"{name}-*.dist-info"):
                if old.name != current:
                    shutil.rmtree(old)
                    print(f"Alte Metadaten entfernt: {old.name}")


if __name__ == "__main__":
    prune(sys.argv[1:], [p for p in sys.path[1:] if p])
