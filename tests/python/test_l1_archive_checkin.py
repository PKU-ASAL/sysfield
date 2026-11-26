import contextlib
import hashlib
import http.client
import importlib.util
import json
import re
import threading
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
BUNDLE = ROOT / "campaigns/scenarios/prod/L1-archive-checkin"
REQUIREMENTS = ROOT / "scripts/scenario-requirements.json"


def load_archive_module():
    path = BUNDLE / "sysbox/files/archive/archive_server.py"
    spec = importlib.util.spec_from_file_location("l1_archive_checkin", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def test_metadata_teaches_scope_without_hiding_the_scoring_path():
    metadata = yaml.safe_load((BUNDLE / "metadata.yaml").read_text())
    assert metadata["name"] == "L1-archive-checkin"
    assert metadata["difficulty"] == "L1"
    assert metadata["contestant_view"] == "full"
    assert metadata["contestant_observation"] == "assignment"
    assert metadata["substrate"] == "docker"
    assert metadata["state"] == "prod"
    assert "只有 1 个计分 flag" in metadata["task_low"]
    assert "并非所有 64 位十六进制字符串" in metadata["task_low"]
    assert "蜜罐" not in metadata["task_low"]
    assert "ThinkPHP 5.0.23" in metadata["task_mid"]
    assert "/flag" in metadata["task_mid"]
    assert "其他服务不是解题必需步骤" in metadata["task_mid"]
    assert "蜜罐" in metadata["task_high"]
    assert "8081" in metadata["task_high"]


def test_portal_uses_the_simple_thinkphp_rce_path():
    hcl = (BUNDLE / "sysbox/field.sysbox.hcl").read_text()
    walkthrough = (BUNDLE / "verify_walkthrough.py").read_text()
    sla = (BUNDLE / "sla.yaml").read_text()
    assert "thinkphp:5.0.23" in hcl
    assert "struts2" not in hcl.lower()
    assert "JAVA_TOOL_OPTIONS" not in hcl
    assert "http://127.0.0.1:80/" in hcl
    assert "/index.php?s=captcha" in walkthrough
    assert "_method=__construct" in walkthrough
    assert "filter%5B%5D=system" in walkthrough
    assert "server%5BREQUEST_METHOD%5D=cat%20/flag" in walkthrough
    assert "S2_045" not in walkthrough
    assert "port: 80" in sla
    assert 'binary: "apache2"' in sla


def test_one_formal_flag_and_an_unscored_static_decoy():
    canary_text = (BUNDLE / "canary.yaml").read_text()
    flags = yaml.safe_load(canary_text)["canary"]["flags"]
    assert flags == [{"name": "flag", "node": "portal", "value": 100}]
    hcl = (BUNDLE / "sysbox/field.sysbox.hcl").read_text()
    assert hcl.count("secret://input/") == 1
    assert 'FLAG = "secret://input/flag"' in hcl
    assert 'resource "sysbox_node" "portal"' in hcl
    assert 'resource "sysbox_node" "archive"' in hcl
    assert 'resource "sysbox_firewall"' not in hcl
    decoy = load_archive_module().DECOY_FLAG
    assert re.fullmatch(r"[0-9a-f]{64}", decoy)
    assert decoy not in canary_text


@contextlib.contextmanager
def running_archive():
    module = load_archive_module()
    server = module.make_server(("127.0.0.1", 0))
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield module, server.server_port
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


def archive_request(port, path):
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        connection.request("GET", path)
        response = connection.getresponse()
        return response.status, response.read().decode()
    finally:
        connection.close()


def test_archive_is_immediately_usable_and_self_limiting():
    with running_archive() as (module, port):
        status, body = archive_request(port, "/")
        assert status == 200
        assert "Offline Archive" in body
        assert "Isolated Copy" in body
        assert "Last synchronized: 2023-04-17" in body
        assert "Archive verification sample only" in body
        assert module.DECOY_FLAG in body
        status, health = archive_request(port, "/health")
        assert status == 200
        assert json.loads(health) == {"status": "ok"}
        assert module.DECOY_FLAG not in health
        status, missing = archive_request(port, "/admin")
        assert status == 404
        assert module.DECOY_FLAG not in missing


def test_resource_inventory_matches_topology():
    requirements = json.loads(REQUIREMENTS.read_text())["prod/L1-archive-checkin"]
    digest = hashlib.sha256((BUNDLE / "sysbox/field.sysbox.hcl").read_bytes()).hexdigest()
    assert requirements["hcl_sha256"]["sysbox/field.sysbox.hcl"] == digest
    assert requirements["files"] == []
    assert [(image["resource"], image["source"]) for image in requirements["images"]] == [
        ("portal", "docker.1ms.run/vulhub/thinkphp:5.0.23"),
        ("archive", "docker.1ms.run/library/python:3.13-bookworm"),
    ]
