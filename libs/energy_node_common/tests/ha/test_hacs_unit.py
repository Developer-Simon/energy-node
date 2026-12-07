"""Tests fuer die gehaertete Unit der HACS-Ports und ihre Sandbox-Eigenschaften.

Ausfuehren mit PYTHONPATH=libs/energy_node_common/src pytest libs/energy_node_common/tests
"""

from __future__ import annotations

from pathlib import Path

SYSTEMD = Path(__file__).resolve().parents[2] / "systemd"
HACS_UNIT = SYSTEMD / "energy-node-ha-hacs@.service"
SANDBOX_CONF = SYSTEMD / "ha-hacs-sandbox.conf"

REQUIRED_SANDBOX = [
    "DynamicUser=yes",
    "NoNewPrivileges=yes",
    "ProtectSystem=strict",
    "ProtectHome=yes",
    "PrivateTmp=yes",
    "PrivateDevices=yes",
    "ProtectKernelTunables=yes",
    "ProtectKernelModules=yes",
    "ProtectControlGroups=yes",
    "RestrictSUIDSGID=yes",
    "LockPersonality=yes",
    "RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX",
    "CapabilityBoundingSet=",
    "StateDirectory=energy-node-ha-hacs/%i",
    "InaccessiblePaths=-@DEVICES_DIR@ -/etc/energy-node-dashboard -/var/lib/energy-node",
    "LoadCredential=mqtt-password:@PASSWORD_FILE@",
    "LoadCredential=devices:@DEVICES_DIR@/ha_%i_devices.json",
    "Environment=PYTHONPATH=/opt/energy-node-ha-hacs/%i",
]


def _settings(path: Path) -> list[str]:
    return [line.strip() for line in path.read_text(encoding="utf-8").splitlines()
            if line.strip() and not line.strip().startswith("#")]


def test_hacs_unit_has_no_user_and_sandbox_placeholder():
    lines = [line.strip() for line in HACS_UNIT.read_text(encoding="utf-8").splitlines()]
    assert not any(line.startswith("User=") for line in lines)
    assert lines.count("@SANDBOX@") == 1
    assert not any(line.startswith("Environment=PYTHONPATH") for line in lines)
    assert ("ExecStart=/usr/bin/python3 -m energy_node_common.ha %i "
            "--config /etc/energy-node/config.json "
            "--devices ${CREDENTIALS_DIRECTORY}/devices "
            "--mqtt-password-file ${CREDENTIALS_DIRECTORY}/mqtt-password") in lines
    assert "Restart=on-failure" in lines


def test_sandbox_conf_contains_required():
    settings = _settings(SANDBOX_CONF)
    for entry in REQUIRED_SANDBOX:
        assert entry in settings, f"fehlt in ha-hacs-sandbox.conf: {entry}"
    text = SANDBOX_CONF.read_text(encoding="utf-8")
    assert "PYTHONPATH" in text and "#" in text
