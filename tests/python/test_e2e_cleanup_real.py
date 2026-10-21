# Real-daemon counterpart to test_e2e_cleanup.py.
#
# The shadow test proves which docker calls the script makes; this one proves
# what a real daemon does with them: a generated E2E project's resources are
# removed while a container and network named exactly like an ordinary
# competition's survive. That distinction is the whole point of the fix — the
# first implementation matched the sysbox-lab-cf-* prefix globally.
#
# It only ever touches resources it created itself, and it refuses to run unless
# asked to: the project review decided destructive commands are not exercised
# casually on a host that may be running something else.
import json
import os
import shutil
import subprocess
import sys
import uuid
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
RUN = uuid.uuid4().hex[:10]
PROJECT = "cyberfield-e2e-" + RUN
DECOY_CONTAINER = "sysbox-lab-cf-decoy-" + RUN
DECOY_NETWORK = "sysbox-nat-lab-cf-decoy-" + RUN
FIXTURE_IMAGE = "alpine:3.20"

COMPOSE = f"""
services:
  marker:
    image: {FIXTURE_IMAGE}
    command: ["sleep", "900"]
    volumes:
      - marker-data:/data
volumes:
  marker-data:
"""


def docker(*args: str, check: bool = True) -> subprocess.CompletedProcess[str]:
    return subprocess.run(["docker", *args], check=check, capture_output=True, text=True)


def _enabled() -> None:
    if os.environ.get("CYBERFIELD_E2E_CLEANUP_REAL") != "1":
        pytest.skip("set CYBERFIELD_E2E_CLEANUP_REAL=1 to run the destructive cleanup against a real daemon")
    if shutil.which("docker") is None or docker("info", check=False).returncode != 0:
        pytest.skip("docker daemon unavailable")


def _exists(kind: str, name: str) -> bool:
    args = {"container": ("inspect", name), "network": ("network", "inspect", name), "volume": ("volume", "inspect", name)}
    return docker(*args[kind], check=False).returncode == 0


@pytest.fixture
def fixtures(tmp_path: Path):
    """A generated E2E project plus decoys named like an ordinary competition."""
    _enabled()
    compose_file = tmp_path / "compose.yaml"
    compose_file.write_text(COMPOSE, encoding="utf-8")

    network_id = container_id = None
    compose_attempted = False
    try:
        network_id = docker("network", "create", DECOY_NETWORK).stdout.strip()
        container_id = docker("run", "-d", "--name", DECOY_CONTAINER, FIXTURE_IMAGE, "sleep", "900").stdout.strip()
        compose_attempted = True
        docker("compose", "-p", PROJECT, "-f", str(compose_file), "up", "-d", "--wait")
        yield
    finally:
        # Even partial setup failures release only exact IDs created by this run.
        if container_id:
            docker("rm", "-f", container_id, check=False)
        if network_id:
            docker("network", "rm", network_id, check=False)
        if compose_attempted:
            docker("compose", "-p", PROJECT, "-f", str(compose_file), "down", "--volumes", check=False)


def _projects() -> set[str]:
    listing = json.loads(docker("compose", "ls", "--all", "--format", "json").stdout)
    return {p["Name"] for p in listing}


def _run_cleanup() -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["make", "--no-print-directory", "e2e-clean", "PYTHON=" + sys.executable],
        cwd=ROOT, capture_output=True, text=True,
    )


def test_cleanup_removes_the_generated_project_and_keeps_ordinary_resources(fixtures) -> None:
    before = _projects()
    assert PROJECT in before, before
    assert _exists("container", DECOY_CONTAINER) and _exists("network", DECOY_NETWORK)

    result = _run_cleanup()
    assert result.returncode == 0, result.stderr

    # The generated project and everything labelled as its own are gone.
    assert PROJECT not in _projects()
    assert not _exists("container", f"{PROJECT}-marker-1")
    assert not _exists("network", f"{PROJECT}_default")
    assert not _exists("volume", f"{PROJECT}_marker-data")

    # Resources that merely look like a competition's are untouched — the shape
    # the first implementation deleted by prefix.
    assert _exists("container", DECOY_CONTAINER), "cleanup must not touch cf- named resources it does not own"
    assert _exists("network", DECOY_NETWORK)
    assert docker("inspect", "-f", "{{.State.Running}}", DECOY_CONTAINER).stdout.strip() == "true"

    # And no other compose project lost anything.
    assert _projects() == before - {PROJECT}


def test_cleanup_is_safe_to_repeat(fixtures) -> None:
    # The first run does real work; the second finds no matching project and must
    # still be a clean no-op. Neither may disturb the decoys.
    for attempt in range(2):
        result = _run_cleanup()
        assert result.returncode == 0, f"run {attempt}: {result.stderr}"
        assert _exists("container", DECOY_CONTAINER)
        assert _exists("network", DECOY_NETWORK)
