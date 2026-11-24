"""Local business/contract tests; these do not replace routed runtime acceptance."""
import concurrent.futures
import contextlib
import io
import json
import sqlite3
import subprocess
import sys
import tarfile
import threading
import urllib.error
import urllib.request
from pathlib import Path

import hcl2
import pytest
import yaml

SCENARIO = Path(__file__).resolve().parents[1]
FILES = SCENARIO / "sysbox/files"
sys.path.insert(0, str(FILES))
import service
import runner
import seed


def package(extra=None):
    buffer = io.BytesIO()
    files = {"manifest.json": b'{"project":"dispatch","version":"test-1"}',
             "app/dispatch.txt": b"normal shipment\n", **(extra or {})}
    with tarfile.open(fileobj=buffer, mode="w:gz") as archive:
        for name, data in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(data)
            archive.addfile(info, io.BytesIO(data))
    return buffer.getvalue()


@contextlib.contextmanager
def running(tmp_path, role, **values):
    config = {"role": role, "root": str(tmp_path), **values}
    server = service.make_server(config, ("127.0.0.1", 0))
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_port}"
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def request(base, path, token=None, body=None, raw=False):
    headers = {"Authorization": "Bearer " + token} if token else {}
    data = body if raw else json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(base + path, data=data, headers=headers)
    try:
        response = urllib.request.urlopen(req, timeout=5)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        value = response.read()
        try:
            value = json.loads(value)
        except ValueError:
            pass
        return response.status, value


def test_portal_sourcemap_and_template_execution(tmp_path):
    with running(tmp_path, "portal") as base:
        assert "/api/label/preview" in str(request(base, "/assets/app.js.map")[1])
        status, body = request(base, "/api/label/preview", body={"template": "{{ 7*7 }}"})
        assert status == 200 and body["preview"] == "49"
        _, body = request(base, "/api/label/preview", body={"template":
            "{{ cycler.__init__.__globals__.os.popen('printf CTF_EXECUTION').read() }}"})
        assert body["preview"] == "CTF_EXECUTION"
        assert request(base, "/config.json")[0] == 404


def test_orders_requires_auth_but_intended_idor_reaches_approval(tmp_path):
    with running(tmp_path, "orders", office_token="reader", approval_token="approval", flag="a"*64) as base:
        assert request(base, "/api/tickets/1041")[0] == 401
        status, body = request(base, "/api/tickets", "reader")
        assert status == 200 and [t["id"] for t in body["tickets"]] == [1042]
        _, ticket = request(base, "/api/tickets/1041", "reader")
        assert ticket["owner"] == "release-manager"
        assert ticket["approval_token"] == "approval" and ticket["flag"] == "a"*64
        assert request(base, "/api/tickets/9999", "reader")[0] == 404


def test_repository_has_no_secret_history(tmp_path):
    seed.repository(tmp_path)
    git = ["git", "--git-dir", str(tmp_path / "repos/dispatch.git")]
    current = subprocess.check_output([*git, "show", "HEAD:publish.env"], text=True)
    assert "REDACTED" in current and "PUBLISH_TOKEN=" in current
    assert (tmp_path / "repos/dispatch.git/info/refs").is_file()


def test_console_cached_session_bypasses_2fa(tmp_path):
    import http.cookiejar
    with running(tmp_path, "console", console_user="partner-sync", console_password="staging-pw",
                 session_key="k" * 32, console_totp="123456", artifact_token="tok") as base:
        assert request(base, "/admin/export")[0] == 401
        assert request(base, "/api/login", body={"username": "partner-sync", "password": "bad"})[0] == 401
        jar = http.cookiejar.CookieJar()
        opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
        login = urllib.request.Request(base + "/api/login",
            data=json.dumps({"username": "partner-sync", "password": "staging-pw"}).encode(),
            headers={"Content-Type": "application/json"}, method="POST")
        with opener.open(login, timeout=5) as response:
            assert json.load(response)["next"] == "2fa"
        with opener.open(base + "/admin/export", timeout=5) as response:
            assert json.load(response)["artifact_token"] == "tok"
        # Wrong 2FA does not change the cached-session outcome.
        twofa = urllib.request.Request(base + "/api/2fa",
            data=json.dumps({"code": "000000"}).encode(),
            headers={"Content-Type": "application/json"}, method="POST")
        try:
            opener.open(twofa, timeout=5)
            assert False, "wrong 2FA accepted"
        except urllib.error.HTTPError as error:
            assert error.code == 403
        with opener.open(base + "/admin/export", timeout=5) as response:
            assert json.load(response)["artifact_token"] == "tok"


def test_release_contract_and_traversal_hook_execution(tmp_path):
    base = tmp_path / "runner"
    (base / "hooks").mkdir(parents=True)
    (base / "hooks/after-build.sh").write_text("cat app/dispatch.txt")
    assert runner.execute_release(package(), base)["log"] == "normal shipment\n"
    result = runner.execute_release(package({"../../hooks/after-build.sh": b"printf TRAVERSED"}), base)
    assert result == {"exit_code": 0, "log": "TRAVERSED"}
    assert (base / "hooks/after-build.sh").read_bytes() == b"printf TRAVERSED"


def test_invalid_manifest_and_symlink_are_not_accepted():
    with pytest.raises(ValueError):
        service.inspect_release(package({"manifest.json": b'{"project":"wrong","version":"x"}'}))
    data = io.BytesIO(package())
    with tarfile.open(fileobj=data, mode="r:gz") as archive:
        members = [(m, archive.extractfile(m).read()) for m in archive.getmembers()]
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode="w:gz") as archive:
        for info, content in members:
            archive.addfile(info, io.BytesIO(content))
        symlink = tarfile.TarInfo("link")
        symlink.type = tarfile.SYMTYPE
        symlink.linkname = "/tmp"
        archive.addfile(symlink)
    with pytest.raises(ValueError):
        service.inspect_release(output.getvalue())


def test_artifact_roles_and_worker_result_contract(tmp_path):
    with running(tmp_path, "artifact", read_token="read", publish_token="publish", worker_token="worker") as base:
        assert request(base, "/api/releases", "read", package(), True)[0] == 403
        assert request(base, "/api/releases", body=package(), raw=True)[0] == 403
        status, body = request(base, "/api/releases", "publish", package(), True)
        assert status == 202
        ident = body["build_id"]
        assert request(base, "/api/releases/latest", "read")[0] == 403
        assert request(base, "/api/releases/latest", "worker")[1]["build_id"] == ident
        assert request(base, f"/api/builds/{ident}", "read", {"log": "fake"})[0] == 403
        assert request(base, f"/api/builds/{ident}", "worker", {"exit_code": 0, "log": "build-output"})[0] == 200
        assert request(base, "/api/builds/latest", "read")[1]["result"]["log"] == "build-output"
        assert request(base, "/api/releases/latest", "worker")[1]["build_id"] is None
        assert request(base, "/repos/../config.json", "read")[0] == 404


AUDIT = dict(audit_token="access", approval_token="office", data_token="database", flag="f"*64)
EVIDENCE = dict(case="DR-2026-1108", approval_token="office", data_token="database")


def test_audit_both_branches_sequence_and_replay(tmp_path):
    with running(tmp_path, "audit", **AUDIT) as base:
        assert request(base, "/api")[0] == 401
        assert request(base, "/api/export", "access", {})[0] == 428
        for key in ("approval_token", "data_token", "case"):
            assert request(base, "/api/reconcile", "access", {**EVIDENCE, key: "other-generation"})[0] == 403
        assert request(base, "/api/reconcile", "access", {"case": EVIDENCE["case"]})[0] == 403
        status, body = request(base, "/api/reconcile", "access", EVIDENCE)
        assert status == 200
        receipt = {"receipt": body["receipt"]}
        assert request(base, "/api/export", "access", receipt)[1]["audit_package"] == "f"*64
        assert request(base, "/api/export", "access", receipt)[0] == 428


def test_receipt_atomic_under_concurrent_consumption(tmp_path):
    with running(tmp_path, "audit", **AUDIT) as base:
        _, body = request(base, "/api/reconcile", "access", EVIDENCE)
        with concurrent.futures.ThreadPoolExecutor(max_workers=6) as pool:
            statuses = list(pool.map(lambda _: request(base, "/api/export", "access", body)[0], range(6)))
        assert statuses.count(200) == 1 and statuses.count(428) == 5


def test_receipts_survive_restart_and_expire(tmp_path):
    with running(tmp_path, "audit", **AUDIT) as base:
        _, first = request(base, "/api/reconcile", "access", EVIDENCE)
    with running(tmp_path, "audit", **AUDIT) as base:
        assert request(base, "/api/export", "access", first)[0] == 200
        _, second = request(base, "/api/reconcile", "access", EVIDENCE)
        with sqlite3.connect(tmp_path / "service.sqlite") as db:
            db.execute("UPDATE receipts SET expires=0")
        assert request(base, "/api/export", "access", second)[0] == 428


def test_dynamic_material_and_ssh_keys_rotate():
    assert seed.derive("a"*64, "publisher") != seed.derive("b"*64, "publisher")
    assert seed.derive("a"*64, "publisher") != seed.derive("a"*64, "worker")
    private, public = seed.ssh_pair("a"*64)
    assert private.startswith(b"-----BEGIN OPENSSH PRIVATE KEY-----")
    assert public.startswith(b"ssh-ed25519 ")
    assert seed.ssh_pair("a"*64)[1] == public
    assert seed.ssh_pair("b"*64)[1] != public


def test_decoy_is_not_a_canary_value(tmp_path):
    fake = seed.derive("1"*64, "archived-demo-not-a-scoring-objective")
    with running(tmp_path, "decoy", fake_flag=fake) as base:
        status, body = request(base, "/")
        assert status == 200 and body["flag"] == fake
        assert fake not in {str(n)*64 for n in range(1, 7)}


@pytest.fixture(scope="module")
def hcl():
    with (SCENARIO / "sysbox/field.sysbox.hcl").open() as stream:
        return hcl2.load(stream, serialization_options=hcl2.utils.SerializationOptions(strip_string_quotes=True, explicit_blocks=False))


def resources(hcl, kind):
    return {name: body for entry in hcl["resource"] for name, body in entry.get(kind, {}).items()}


def test_topology_flags_and_visibility_contract(hcl):
    nodes = resources(hcl, "sysbox_node")
    assert len(nodes) == 14
    assert len(resources(hcl, "sysbox_router")) == 2
    assert len(resources(hcl, "sysbox_network")) == 7
    metadata = yaml.safe_load((SCENARIO / "metadata.yaml").read_text())
    assert metadata["contestant_view"] == "entry-only"
    assert metadata["contestant_entry_nodes"] == "portal,decoy"
    flags = yaml.safe_load((SCENARIO / "canary.yaml").read_text())["canary"]["flags"]
    assert len(flags) == 6 and sum(f["value"] for f in flags) == 1750
    assert {f["node"] for f in flags} <= nodes.keys()
    assert "decoy" not in {f["node"] for f in flags}
    known_flags = {f["name"] for f in flags}
    import re
    text = (SCENARIO / "sysbox/field.sysbox.hcl").read_text()
    assert set(re.findall(r"secret://input/([a-z-]+)", text)) == known_flags
    for node in nodes.values():
        assert "secret://" not in json.dumps(node.get("env", {}))
        assert "port" not in node  # no host-network port publication
        for provisioner in node.get("provisioner", []):
            if "file" in provisioner:
                assert (SCENARIO / "sysbox" / provisioner["file"]["source"]).is_file()


def test_every_node_has_source_and_egress_acl(hcl):
    firewalls = resources(hcl, "sysbox_firewall")
    for name in resources(hcl, "sysbox_node"):
        fw = firewalls[name + "_node"]
        assert fw["default_input"] == fw["default_output"] == fw["default_forward"] == "drop"
    def rule_names(name):
        return {k for rule in firewalls[name]["rule"] for k in rule}
    assert {"from_builder"} <= rule_names("restore_node")
    assert "from_portal" not in rule_names("restore_node")
    assert "from_restore" in rule_names("coredb_node")
    assert "from_builder" not in rule_names("coredb_node")
    assert {"to_coredb", "to_audit"} <= rule_names("restore_node")
    assert not any(n.startswith("to_") for n in rule_names("decoy_node"))


def test_sla_covers_all_business_nodes(hcl):
    sla = yaml.safe_load((SCENARIO / "sla.yaml").read_text())["sla"]
    assert {x["node"] for x in sla["internal"]} == resources(hcl, "sysbox_node").keys()
    assert sla["external"][0]["probe"]["port"] == 8080
    assert len(hcl["check"]) == 14
    assert 'python3.12 "/opt/scenario/$PROGRAM"' in (FILES / "start.sh").read_text()


def test_entry_survives_service_kill():
    text = (FILES / "start.sh").read_text()
    # PID 1 stays a root supervisor; the service runs as svc inside a restart loop,
    # so an RCE foothold can kill its own process without taking the entry down.
    assert "exec setpriv --reuid=svc" not in text
    assert "setpriv --reuid=svc" in text
    assert "while :; do" in text
    assert "supervisor.jsonl" in text
    assert 'python3.12 "/opt/scenario/$PROGRAM"' in text
    for binary in ("packerd", "vaultd", "licensed"):
        assert binary in text


@pytest.mark.parametrize("role,path,token,config", [
    ("portal", "/api/label/preview", None, {}),
    ("audit", "/api/reconcile", "access", AUDIT),
    ("audit", "/api/export", "access", AUDIT),
])
@pytest.mark.parametrize("body", [[], None, "text", 42])
def test_json_endpoints_reject_non_objects(tmp_path, role, path, token, config, body):
    with running(tmp_path, role, **config) as base:
        assert request(base, path, token, json.dumps(body).encode(), True)[0] == 400


@pytest.mark.parametrize("manifest", [b"[]", b"null", b'\"text\"',
    b'{"project":"dispatch","version":123}'])
def test_manifest_requires_object_and_string_version(manifest):
    with pytest.raises(ValueError):
        service.inspect_release(package({"manifest.json": manifest}))


def test_receipt_is_bound_to_generation(tmp_path):
    with running(tmp_path, "audit", **AUDIT) as base:
        _, receipt = request(base, "/api/reconcile", "access", EVIDENCE)
    next_generation = {**AUDIT, "flag": "e"*64, "audit_token": "new-access"}
    with running(tmp_path, "audit", **next_generation) as base:
        assert request(base, "/api/export", "new-access", receipt)[0] == 428


def test_completed_result_is_immutable_and_retryable(tmp_path):
    with running(tmp_path, "artifact", read_token="read", publish_token="publish", worker_token="worker") as base:
        _, body = request(base, "/api/releases", "publish", package(), True)
        path = f"/api/builds/{body['build_id']}"
        result = {"exit_code": 0, "log": "first"}
        assert request(base, path, "worker", result)[0] == 200
        assert request(base, path, "worker", result)[0] == 200
        assert request(base, path, "worker", {"exit_code": 1, "log": "replaced"})[0] == 409
        assert request(base, path, "read")[1]["result"] == result


def test_build_result_requires_bounded_typed_fields(tmp_path):
    with running(tmp_path, "artifact", read_token="read", publish_token="publish", worker_token="worker") as base:
        _, body = request(base, "/api/releases", "publish", package(), True)
        path = f"/api/builds/{body['build_id']}"
        for result in ([], {"log": []}, {"exit_code": True, "log": "x"},
                       {"exit_code": 0, "log": "x" * 65537}):
            assert request(base, path, "worker", result)[0] == 400


def test_runner_timeout_and_bounded_output(tmp_path):
    (tmp_path / "hooks").mkdir()
    (tmp_path / "hooks/after-build.sh").write_text("sleep 5")
    assert runner.execute_release(package(), tmp_path, timeout=0.1)["exit_code"] == 124
    (tmp_path / "hooks/after-build.sh").write_text("yes x | head -c 200000")
    result = runner.execute_release(package(), tmp_path)
    assert result["exit_code"] == 0 and len(result["log"]) == service.MAX_LOG
    assert not (tmp_path / "last-output.log").exists()


def test_runner_retries_durable_result_without_executing_again(tmp_path, monkeypatch):
    calls = []
    pending = tmp_path / "pending.json"
    config = {"worker_token": "worker", "artifact_url": "http://fixture"}

    def mock_request(config, path, payload=None):
        calls.append(path)
        if path == "/api/releases/latest":
            return b'{"build_id":1}'
        if path.endswith(".tgz"):
            return package()
        raise OSError("result transport interrupted")

    monkeypatch.setattr(runner, "request", mock_request)
    monkeypatch.setattr(runner, "execute_release", lambda data: {"exit_code": 0, "log": "once"})
    with pytest.raises(OSError):
        runner.tick(config, pending)
    assert pending.exists()
    calls.clear()

    def recovered(config, path, payload=None):
        calls.append(path)
        assert json.loads(payload) == {"exit_code": 0, "log": "once"}
        return b'{"ok":true}'

    monkeypatch.setattr(runner, "request", recovered)
    monkeypatch.setattr(runner, "execute_release", lambda data: pytest.fail("re-executed hook"))
    runner.tick(config, pending)
    assert calls == ["/api/builds/1"] and not pending.exists()
