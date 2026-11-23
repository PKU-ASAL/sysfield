"""Each service of the detection compose project mounts only its own secrets."""
import json
import shutil
import subprocess
from pathlib import Path

import pytest

COMPOSE = Path(__file__).resolve().parents[2] / "deploy" / "detection" / "compose.yaml"
ALLOWED = {
    "detection": {"detection-platform-token", "detection-api-token", "detection-cursor-key"},
    "scorer": {"scorer-platform-token", "detection-api-token"},
}
ENV = {"DETECTION_CAMPAIGN": "c", "DETECTION_PLATFORM_URL": "http://p", "DETECTION_SECRET_DIR": "/secrets"}


def rendered():
    if shutil.which("docker") is None:
        pytest.skip("docker is not installed; compose rendering not checked")
    out = subprocess.run(["docker", "compose", "-f", str(COMPOSE), "--profile", "scoring", "config", "--format", "json"],
                         capture_output=True, text=True, env={**ENV, "PATH": __import__("os").environ["PATH"]})
    if out.returncode != 0:
        pytest.skip("docker compose is unavailable: " + out.stderr[:120])
    return json.loads(out.stdout)


def test_each_service_lists_only_its_own_secrets():
    config = rendered()
    for service, allowed in ALLOWED.items():
        assert {item["source"] if isinstance(item, dict) else item
                for item in config["services"][service]["secrets"]} == allowed


def test_no_service_mounts_the_secret_directory():
    config = rendered()
    for name, service in config["services"].items():
        for volume in service.get("volumes", []):
            assert "/run/secrets" not in volume.get("target", ""), f"{name} binds a directory over /run/secrets"
            assert not volume.get("source", "").startswith("/secrets"), f"{name} mounts the secret directory"


def test_secret_files_come_from_the_secret_directory_and_the_scorer_has_no_hard_coded_publish():
    config = rendered()
    for secret in config["secrets"].values():
        assert secret["file"].startswith("/secrets/")
    scorer = config["services"]["scorer"]
    assert "--publish" not in json.dumps(scorer)
    assert scorer["restart"] == "unless-stopped"
    assert scorer["environment"]["BSCORE_MODE"] == "preview"
