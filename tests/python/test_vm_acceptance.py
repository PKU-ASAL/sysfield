from pathlib import Path
import importlib.util
import os

import pytest

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("vm_acceptance", ROOT / "scripts/vm_acceptance.py")
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader
SPEC.loader.exec_module(MODULE)


def base_env(tmp_path):
    binary = tmp_path / "firecracker"
    binary.write_text("#!/bin/sh\n")
    binary.chmod(0o700)
    artifacts = tmp_path / "artifacts"
    artifacts.mkdir()
    (artifacts / "l1-firecracker-web.ext4").write_bytes(b"rootfs")
    return {
        "CYBERFIELD_VM_ENABLED": "true",
        "CYBERFIELD_VM_ROOT": str(tmp_path),
        "VM_VALIDATION_RUN_DIR": str(tmp_path / "run"),
        "SYSBOX_FIRECRACKER_BINARY": str(binary),
        "SYSBOX_VM_ARTIFACT_DIR": str(artifacts),
    }


def test_vm_preflight_accepts_complete_opt_in_environment(tmp_path):
    assert MODULE.preflight(base_env(tmp_path)) == [str(MODULE.LIVE)]


def test_vm_env_file_is_loaded_by_launcher(tmp_path):
    env = base_env(tmp_path)
    config = tmp_path / ".env.vm"
    config.write_text("\n".join(f"{key}={value}" for key, value in env.items()))
    assert MODULE.read_env_file(config)["CYBERFIELD_VM_ENABLED"] == "true"


@pytest.mark.parametrize("key", ["CYBERFIELD_VM_ENABLED", "SYSBOX_FIRECRACKER_BINARY", "SYSBOX_VM_ARTIFACT_DIR"])
def test_vm_preflight_fails_closed_when_required_setting_missing(tmp_path, key):
    env = base_env(tmp_path)
    env.pop(key)
    with pytest.raises(ValueError, match=key):
        MODULE.preflight(env)


def test_vm_preflight_requires_rootfs_artifact(tmp_path):
    env = base_env(tmp_path)
    (Path(env["SYSBOX_VM_ARTIFACT_DIR"]) / "l1-firecracker-web.ext4").unlink()
    with pytest.raises(ValueError, match="rootfs"):
        MODULE.preflight(env)
