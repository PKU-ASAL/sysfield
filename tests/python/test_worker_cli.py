"""`sysfield worker`: the join record, the registry file, the managed block, adoption and the probe."""
import io
import json
import os
import stat
import sys
import tarfile
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from types import SimpleNamespace

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import worker_cli as cli  # noqa: E402
import worker_join as join  # noqa: E402
import worker_registry as reg  # noqa: E402

INIT = dict(advertise="10.0.0.2", endpoint="203.0.113.5", ingest_url="http://10.0.0.1:39882", sysbox_image="sb:1",
            backend_image="be:1", tetragon_image="tg:1", observation_volume_id="vol-1")


def made_record(tmp_path, name="worker-01", **over):
    messages = []
    record = join.init(name, env_path=tmp_path / f"{name}.env", join_path=tmp_path / f"{name}.join.json",
                       out=messages.append, **{**INIT, **over})
    return record, messages


def test_init_writes_private_files_and_never_prints_a_token(tmp_path):
    record, messages = made_record(tmp_path)
    for name in ("worker-01.env", "worker-01.join.json"):
        assert stat.S_IMODE((tmp_path / name).stat().st_mode) == 0o600
    tokens = [record["sysbox"]["token"], record["gateway"]["control_token"], record["observation"]["token"]]
    assert all(len(t) >= 32 for t in tokens) and len(set(tokens)) == 3
    assert not any(t in line for line in messages for t in tokens), "a token must never be printed"
    env = join.parse_env((tmp_path / "worker-01.env").read_text())
    assert env["SYSBOX_AGENT_ID"] == "worker-01" and env["SYSFIELD_NODE_ROLE"] == "worker"
    assert env["SYSFIELD_WG_ENDPOINT"] == "203.0.113.5:39820", "contestants reach the data plane on the endpoint address"
    assert env["SYSFIELD_WG_LISTEN_ADDR"] == "10.0.0.2:39881", "the control API stays on the management address"
    assert env["SYSFIELD_OBSERVATION_INGEST_URL"] == "http://10.0.0.1:39882/internal/observation-ingest"
    assert record["sysbox"]["url"] == "http://10.0.0.2:39876" and record["inventory_url"] == "http://10.0.0.2:39892/network-subnets"


def test_a_second_init_keeps_the_secrets_and_the_join_record(tmp_path):
    first, _ = made_record(tmp_path)
    env_before = (tmp_path / "worker-01.env").read_text()
    second, _ = made_record(tmp_path)
    assert second == first and (tmp_path / "worker-01.env").read_text() == env_before
    with pytest.raises(ValueError, match="belongs to worker"):
        join.init("worker-02", env_path=tmp_path / "worker-01.env", join_path=tmp_path / "x.json",
                  out=lambda *_: None, **INIT)
    assert not (tmp_path / "x.json").exists(), "a refused init writes nothing"


def test_without_observation_the_record_has_no_observation_section(tmp_path):
    record, _ = made_record(tmp_path, tetragon_image="", observation_volume_id="")
    assert "observation" not in record
    assert "SYSFIELD_OBSERVATION_LINK_TOKEN" not in join.parse_env((tmp_path / "worker-01.env").read_text())


def test_names_are_validated():
    for bad in ("", "a b", "../x", "-x", "w" * 64):
        with pytest.raises(ValueError):
            join.validate_name(bad)


def two_workers(tmp_path):
    registry = reg.empty()
    for index, name in enumerate(("worker-02", "worker-01"), 2):
        record, _ = made_record(tmp_path, name=name, advertise=f"10.0.0.{index}")
        reg.add(registry, record)
    return registry


def test_render_matches_what_an_operator_would_type(tmp_path):
    registry = two_workers(tmp_path)
    rendered = reg.render(registry)
    sysbox = json.loads(rendered["SYSFIELD_SYSBOX_WORKERS_JSON"])
    assert list(sysbox) == ["worker-01", "worker-02"] and set(sysbox["worker-01"]) == {"url", "token"}, \
        "capacity and cordoned are omitted at their defaults"
    assert json.loads(rendered["SYSFIELD_GATEWAYS_JSON"])["worker-01"]["id"] == "gateway-worker-01"
    assert json.loads(rendered["SYSFIELD_SUBNET_INVENTORY_URLS"]) == [
        "http://10.0.0.3:39892/network-subnets", "http://10.0.0.2:39892/network-subnets"]
    reg.set_capacity(registry, "worker-01", 2)
    reg.set_cordon(registry, "worker-02", True)
    sysbox = json.loads(reg.render(registry)["SYSFIELD_SYSBOX_WORKERS_JSON"])
    assert sysbox["worker-01"]["capacity"] == 2 and sysbox["worker-02"]["cordoned"] is True
    assert "\n" not in "".join(rendered.values()), "each variable must be one line"


def test_add_refuses_duplicates_and_bad_records(tmp_path):
    registry = two_workers(tmp_path)
    record, _ = made_record(tmp_path, name="worker-01", advertise="10.0.0.9")
    with pytest.raises(ValueError, match="already registered"):
        reg.add(registry, record)
    clone, _ = made_record(tmp_path, name="worker-09", advertise="10.0.0.2")
    with pytest.raises(ValueError, match="already registered as"):
        reg.add(registry, clone)
    for mutate in (lambda r: r.update(schema=9), lambda r: r["sysbox"].update(url="ftp://x"),
                   lambda r: r["sysbox"].update(token="a b"), lambda r: r.pop("inventory_url"),
                   lambda r: r["gateway"].pop("id")):
        bad = json.loads(json.dumps(clone)); bad["name"] = "worker-10"; mutate(bad)
        with pytest.raises(ValueError) as error:
            reg.add(registry, bad)
        assert clone["sysbox"]["token"] not in str(error.value), "an error must not quote a token"


def test_capacity_and_unknown_workers(tmp_path):
    registry = two_workers(tmp_path)
    for bad in (-1, 1.5, True, "2"):
        with pytest.raises(ValueError):
            reg.set_capacity(registry, "worker-01", bad)
    with pytest.raises(ValueError, match="not registered"):
        reg.set_cordon(registry, "worker-77", True)


def test_the_managed_block_is_replaced_in_place_and_keeps_everything_else(tmp_path):
    registry = two_workers(tmp_path)
    text = "A=1\n\nB=2\n"
    once = reg.apply_block(text, registry)
    assert once.startswith("A=1\n\nB=2\n") and once.count(reg.BEGIN) == 1
    reg.set_cordon(registry, "worker-01", True)
    twice = reg.apply_block(once + "C=3\n", registry)
    assert twice.count(reg.BEGIN) == 1 and twice.endswith("C=3\n") and '"cordoned":true' in twice
    assert reg.apply_block(twice, registry) == twice, "applying again changes nothing"


def test_hand_written_variables_are_never_duplicated(tmp_path):
    registry = two_workers(tmp_path)
    with pytest.raises(ValueError, match="adopt"):
        reg.apply_block("SYSFIELD_GATEWAYS_JSON={}\n", registry)
    reg.apply_block("# SYSFIELD_GATEWAYS_JSON={}\n", registry)  # a comment is fine


def test_write_env_is_atomic_keeps_the_mode_and_backs_up(tmp_path):
    registry = two_workers(tmp_path)
    env = tmp_path / ".env"
    env.write_text("A=1\n"); env.chmod(0o600)
    saved = reg.write_env(env, registry)
    assert stat.S_IMODE(env.stat().st_mode) == 0o600 and saved.read_text() == "A=1\n"
    assert not list(tmp_path.glob(".*.tmp"))


def variables_by_hand(registry):
    return "".join(f"{k}={v}\n" for k, v in reg.render(registry).items())


def test_adopt_reproduces_the_hand_written_registry_exactly(tmp_path):
    registry = two_workers(tmp_path)
    reg.set_capacity(registry, "worker-02", 4)
    text = "KEEP=1\n" + variables_by_hand(registry) + "AFTER=2\n"
    values = reg.parse_env_values(text)
    adopted = reg.from_variables(values)
    assert reg.same_meaning(values, adopted) and adopted["workers"].keys() == registry["workers"].keys()
    stripped = reg.strip_variables(text)
    assert stripped == "KEEP=1\nAFTER=2\n"
    final = reg.apply_block(stripped, adopted)
    after = reg.parse_env_values(final)
    assert after.keys() == values.keys()
    assert all(json.loads(after[k]) == json.loads(values[k]) for k in values), "adoption must not change what the control plane reads"


def test_adopt_refuses_what_it_cannot_reproduce(tmp_path):
    registry = two_workers(tmp_path)
    values = reg.parse_env_values(variables_by_hand(registry))
    broken = dict(values, SYSFIELD_SUBNET_INVENTORY_URLS=json.dumps(["http://10.9.9.9:39892/network-subnets"]))
    with pytest.raises(ValueError):
        reg.from_variables(broken)
    no_gateway = dict(values, SYSFIELD_GATEWAYS_JSON="{}")
    with pytest.raises(ValueError, match="no gateway"):
        reg.from_variables(no_gateway)
    with pytest.raises(ValueError, match="nothing to adopt"):
        reg.from_variables({})


class Agent(BaseHTTPRequestHandler):
    agents = ["worker-01"]

    def do_GET(self):
        if self.path == "/v1/agents" and self.headers.get("Authorization", "").startswith("Bearer "):
            body = json.dumps([{"id": a} for a in self.agents]).encode()
        elif self.path == "/network-subnets":
            body = b"[]"
        else:
            self.send_response(404); self.end_headers(); return
        self.send_response(200); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)

    def log_message(self, *_):
        pass


@pytest.fixture()
def worker_server():
    server = HTTPServer(("127.0.0.1", 0), Agent)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    yield server
    server.shutdown()


def entry_for(port):
    base = f"http://127.0.0.1:{port}"
    return {"sysbox": {"url": base, "token": "t"}, "gateway": {"id": "g", "url": base, "control_token": "c"},
            "inventory_url": base + "/network-subnets", "observation": {"url": base, "token": "o"}}


def test_probe_accepts_a_worker_that_answers_as_itself(worker_server):
    Agent.agents = ["worker-01"]
    assert reg.probe(entry_for(worker_server.server_port), "worker-01") == []


def test_probe_catches_a_wrong_name_and_an_unreachable_worker(worker_server):
    Agent.agents = ["someone-else"]
    problems = reg.probe(entry_for(worker_server.server_port), "worker-01")
    assert any("expected only" in p for p in problems)
    gone = reg.probe(entry_for(1), "worker-01", timeout=0.5)
    assert any("Sysbox API did not answer" in p for p in gone) and any("not reachable" in p for p in gone)


def ctx_for(tmp_path):
    env = tmp_path / ".env"
    env.write_text("A=1\n"); env.chmod(0o600)
    return SimpleNamespace(data_root=tmp_path / "data", env_file=env)


def args(**kw):
    return SimpleNamespace(**{"workers_file": None, "no_probe": True, "dry_run": False, **kw})


def test_the_control_plane_flow_end_to_end(tmp_path):
    ctx, out = ctx_for(tmp_path), []
    record, _ = made_record(tmp_path)
    (tmp_path / "w.json").write_text(json.dumps(record))
    cli.run_control(args(action="add", join_file=str(tmp_path / "w.json")), ctx, out=out.append)
    assert (ctx.data_root / "workers.json").exists() and reg.BEGIN in ctx.env_file.read_text()
    assert any("recreated" in line for line in out), "the operator is told a restart is needed, none is done"
    cli.run_control(args(action="cordon", name="worker-01"), ctx, out=out.append)
    assert '"cordoned":true' in ctx.env_file.read_text()
    cli.run_control(args(action="capacity", name="worker-01", value=2), ctx, out=out.append)
    cli.run_control(args(action="uncordon", name="worker-01"), ctx, out=out.append)
    block = ctx.env_file.read_text()
    assert '"capacity":2' in block and "cordoned" not in block
    listed = []
    cli.run_control(args(action="list"), ctx, out=listed.append)
    assert "worker-01" in listed[0] and record["sysbox"]["token"] not in "".join(listed)
    with pytest.raises(ValueError, match="already registered"):
        cli.run_control(args(action="add", join_file=str(tmp_path / "w.json")), ctx, out=out.append)


def test_a_failed_probe_registers_nothing(tmp_path, monkeypatch):
    ctx = ctx_for(tmp_path)
    record, _ = made_record(tmp_path)
    (tmp_path / "w.json").write_text(json.dumps(record))
    a = args(action="add", join_file=str(tmp_path / "w.json")); a.no_probe = False
    monkeypatch.setattr(reg, "probe", lambda *_a, **_k: ["its Sysbox API did not answer: OSError"])
    with pytest.raises(ValueError, match="stop the control plane from starting"):
        cli.run_control(a, ctx, out=lambda *_: None)
    assert not (ctx.data_root / "workers.json").exists() and ctx.env_file.read_text() == "A=1\n"


def test_adopt_moves_the_variables_and_keeps_the_original(tmp_path):
    ctx = ctx_for(tmp_path)
    source = two_workers(tmp_path)
    ctx.env_file.write_text("KEEP=1\n" + variables_by_hand(source))
    cli.run_control(args(action="adopt"), ctx, out=lambda *_: None)
    new_text = ctx.env_file.read_text()
    assert reg.defined_outside_block(new_text) == [] and "KEEP=1" in new_text and reg.BEGIN in new_text
    original = (ctx.env_file.parent / ".env.pre-adopt").read_text()
    assert all(json.loads(v) == json.loads(reg.parse_env_values(new_text)[k]) for k, v in reg.parse_env_values(original).items())
    assert stat.S_IMODE((ctx.env_file.parent / ".env.pre-adopt").stat().st_mode) == 0o600
    with pytest.raises(ValueError):
        cli.run_control(args(action="adopt"), ctx, out=lambda *_: None)  # nothing left to adopt


def test_adopt_dry_run_changes_nothing(tmp_path):
    ctx = ctx_for(tmp_path)
    ctx.env_file.write_text(variables_by_hand(two_workers(tmp_path)))
    before = ctx.env_file.read_text()
    cli.run_control(args(action="adopt", dry_run=True), ctx, out=lambda *_: None)
    assert ctx.env_file.read_text() == before and not (ctx.data_root / "workers.json").exists()


def test_adopt_refuses_when_it_would_drop_a_field_it_does_not_know(tmp_path):
    ctx = ctx_for(tmp_path)
    values = reg.parse_env_values(variables_by_hand(two_workers(tmp_path)))
    gateways = json.loads(values["SYSFIELD_GATEWAYS_JSON"])
    gateways["worker-01"]["region"] = "a field the registry does not model"
    values["SYSFIELD_GATEWAYS_JSON"] = json.dumps(gateways)
    assert not reg.same_meaning(values, reg.from_variables(values))
    ctx.env_file.write_text("".join(f"{k}={v}\n" for k, v in values.items()))
    before = ctx.env_file.read_text()
    with pytest.raises(ValueError, match="would not render"):
        cli.run_control(args(action="adopt"), ctx, out=lambda *_: None)
    assert ctx.env_file.read_text() == before and not (ctx.data_root / "workers.json").exists()


# ── database mode ──

def calls_recorder():
    calls = []

    def run(*argv):
        calls.append(argv)
        return "ok\n"
    return calls, run


def test_import_runs_in_the_api_container_and_switches_the_instance_to_the_database(tmp_path):
    ctx = ctx_for(tmp_path)
    calls, run = calls_recorder()
    cli.run_import(SimpleNamespace(admin="ops@example.org"), ctx, out=lambda *_: None, run=run)
    assert calls[-1] == ("run", "--rm", "--no-deps", "-T", "api", "worker-registry", "import", "--admin", "ops@example.org")
    assert cli.database_mode(ctx)
    with pytest.raises(ValueError, match="already in the database"):
        cli.run_import(SimpleNamespace(admin="ops"), ctx, out=lambda *_: None, run=run)
    assert len(calls) == 2, "a second import must not even reach the database"


def test_a_failed_import_does_not_switch_the_instance(tmp_path):
    ctx = ctx_for(tmp_path)

    def failing(*argv):
        raise RuntimeError("the imported registry would not mean the same")
    with pytest.raises(RuntimeError):
        cli.run_import(SimpleNamespace(admin="ops"), ctx, out=lambda *_: None, run=failing)
    assert not cli.database_mode(ctx) and not (ctx.data_root / cli.DATABASE_MARKER).exists()


def database_ctx(tmp_path):
    ctx = ctx_for(tmp_path)
    ctx.data_root.mkdir(parents=True, exist_ok=True)
    (ctx.data_root / cli.DATABASE_MARKER).write_text("database\n")
    return ctx


def test_in_database_mode_changes_go_to_the_database_with_an_admin_and_a_reason(tmp_path):
    ctx = database_ctx(tmp_path)
    calls, run = calls_recorder()
    out = []
    cli.run_database(args(action="cordon", name="worker-01", admin="ops", reason="disk swap"), ctx, out=out.append, run=run)
    cli.run_database(args(action="capacity", name="worker-01", value=3, admin="ops", reason="limit"), ctx, out=out.append, run=run)
    cli.run_database(args(action="list", admin="ops"), ctx, out=out.append, run=run)
    assert calls[0][-7:] == ("worker-registry", "cordon", "worker-01", "--admin", "ops", "--reason", "disk swap")
    assert calls[1][-8:] == ("worker-registry", "capacity", "worker-01", "3", "--admin", "ops", "--reason", "limit")
    assert not (ctx.data_root / "workers.json").exists(), "no second source of truth is written"
    for missing in (dict(admin=None, reason="x"), dict(admin="ops", reason=" ")):
        with pytest.raises(ValueError):
            cli.run_database(args(action="cordon", name="worker-01", **missing), ctx, out=out.append, run=run)
    assert len(calls) == 3, "refused commands never reach the database"


def test_retire_goes_to_the_database_with_a_reason_and_only_carries_residue_when_asked(tmp_path):
    ctx = database_ctx(tmp_path)
    calls, run = calls_recorder()
    out = []
    cli.run_database(args(action="retire", name="worker-02", admin="ops", reason="decommissioned"), ctx, out=out.append, run=run)
    cli.run_database(args(action="retire", name="worker-02", admin="ops", reason="lost", carry_residue=True), ctx, out=out.append, run=run)
    assert calls[0][-7:] == ("worker-registry", "retire", "worker-02", "--admin", "ops", "--reason", "decommissioned")
    assert calls[1][-8:] == ("worker-registry", "retire", "worker-02", "--admin", "ops", "--reason", "lost", "--carry-residue")
    with pytest.raises(ValueError):
        cli.run_database(args(action="retire", name="worker-02", admin="ops", reason=" "), ctx, out=out.append, run=run)
    assert len(calls) == 2


def test_retire_is_refused_in_file_mode_because_nothing_records_what_the_worker_holds(tmp_path):
    ctx = ctx_for(tmp_path)
    record, _ = made_record(tmp_path)
    (tmp_path / "w.json").write_text(json.dumps(record))
    cli.run_control(args(action="add", join_file=str(tmp_path / "w.json")), ctx, out=lambda *_: None)
    with pytest.raises(ValueError, match="database registry"):
        cli.run_control(args(action="retire", name="worker-01"), ctx, out=lambda *_: None)


def test_file_mode_is_unchanged_until_an_import_has_happened(tmp_path):
    ctx = ctx_for(tmp_path)
    assert not cli.database_mode(ctx)
    record, _ = made_record(tmp_path)
    (tmp_path / "w.json").write_text(json.dumps(record))
    cli.run_control(args(action="add", join_file=str(tmp_path / "w.json")), ctx, out=lambda *_: None)
    assert (ctx.data_root / "workers.json").exists()


# ── adding a worker in database mode ──

import hashlib  # noqa: E402
import struct  # noqa: E402

import worker_backfill  # noqa: E402


def bundle(marker: str) -> dict:
    return {"metadata.yaml": f"name: {marker}\n".encode(), "sysbox/main.hcl": f"# {marker}\n".encode(), "sysbox/files/a.txt": b"text"}


def go_style_digest(files: dict) -> str:
    h = hashlib.sha256()
    for path in sorted(files):
        for part in (path.encode(), files[path]):
            h.update(struct.pack(">Q", len(part)))
            h.update(part)
    return "sha256:" + h.hexdigest()


def test_the_bundle_digest_is_the_platforms_content_address():
    files = bundle("x")
    assert worker_backfill.digest(files) == go_style_digest(files)
    assert worker_backfill.digest(files) != worker_backfill.digest(bundle("y"))
    # Verified once against the Go implementation on a real bundle (campaigns/scenarios/prod/L1-struts2).


def test_only_the_topology_subtree_goes_to_the_worker_and_binary_files_are_refused():
    assert worker_backfill.topology_files(bundle("x")) == {"main.hcl": "# x\n", "files/a.txt": "text"}
    with pytest.raises(ValueError, match="UTF-8"):
        worker_backfill.topology_files({"sysbox/img.bin": b"\xff\xfe"})


def test_nothing_is_published_unless_every_needed_revision_matches_a_bundle():
    a, b = bundle("a"), bundle("b")
    bundles = {worker_backfill.digest(a): a}
    published = []
    needed = [{"revision_id": worker_backfill.digest(a), "runtime_revision": "rt-a"},
              {"revision_id": worker_backfill.digest(b), "runtime_revision": "rt-b"}]
    with pytest.raises(ValueError, match="no scenario directory matches"):
        worker_backfill.backfill(needed, bundles, "http://w", "t", publish=lambda *x: published.append(x) or "rt-a", out=lambda *_: None)
    assert published == [], "a partial backfill would leave a worker that cannot start some scenarios"


def test_a_worker_that_answers_a_different_runtime_revision_stops_the_backfill():
    a = bundle("a")
    needed = [{"revision_id": worker_backfill.digest(a), "runtime_revision": "rt-a"}]
    with pytest.raises(ValueError, match="different runtime revision"):
        worker_backfill.backfill(needed, {worker_backfill.digest(a): a}, "http://w", "t", publish=lambda *x: "rt-WRONG", out=lambda *_: None)
    assert worker_backfill.backfill(needed, {worker_backfill.digest(a): a}, "http://w", "t", publish=lambda *x: "rt-a", out=lambda *_: None) == 1


def database_add(tmp_path, listing="", needed=(), publish=None, scenarios=None, probe_ok=True, monkeypatch=None):
    ctx = database_ctx(tmp_path)
    record, _ = made_record(tmp_path)
    join = tmp_path / "worker.join.json"
    join.write_text(json.dumps(record))
    calls, inputs = [], []

    def run(*argv, input=None):
        calls.append(argv)
        inputs.append(input)
        action = argv[argv.index("worker-registry") + 1]
        if action == "list":
            return listing
        if action == "revisions":
            return "\n".join(json.dumps(n) for n in needed)
        return "ok\n"
    a = args(action="add", join_file=str(join), admin="ops", scenarios=scenarios, no_probe=True)
    out = []
    run.inputs = inputs
    return ctx, a, calls, run, out, record


def actions(calls):
    return [c[c.index("worker-registry") + 1] for c in calls]


def test_a_new_worker_is_registered_pending_backfilled_and_only_then_activated(tmp_path):
    a_files = bundle("a")
    scen = tmp_path / "scen"
    (scen / "one").mkdir(parents=True)
    for path, content in a_files.items():
        target = scen / "one" / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(content)
    ctx, a, calls, run, out, record = database_add(tmp_path, needed=[{"revision_id": worker_backfill.digest(a_files), "runtime_revision": "rt-a"}], scenarios=[scen])
    published = []
    cli.add_to_database(a, ctx, out.append, run=run, publish=lambda url, token, files: published.append((url, token, files)) or "rt-a")
    assert actions(calls) == ["list", "add", "revisions", "activate"], "activation is the last step"
    assert published and published[0][0] == record["sysbox"]["url"] and published[0][2] == {"main.hcl": "# a\n", "files/a.txt": "text"}
    add_call = calls[1]
    assert "-v" not in add_call and add_call[add_call.index("--join-file") + 1] == "-", "no mount: the record is not a file the container user has to be able to read"
    assert json.loads(run.inputs[1]) == record, "the record travels on standard input"
    assert record["sysbox"]["token"] not in " ".join(" ".join(c) for c in calls), "no token on any command line"
    assert record["sysbox"]["token"] not in "\n".join(out)


def test_a_failed_backfill_leaves_the_worker_pending_and_never_activates(tmp_path):
    ctx, a, calls, run, out, _ = database_add(tmp_path, needed=[{"revision_id": "sha256:missing", "runtime_revision": "rt"}], scenarios=[tmp_path])
    with pytest.raises(ValueError, match="no scenario directory matches"):
        cli.add_to_database(a, ctx, out.append, run=run)
    assert "activate" not in actions(calls) and "add" in actions(calls)


def test_repeating_add_resumes_a_pending_worker_and_refuses_one_that_is_already_serving(tmp_path):
    ctx, a, calls, run, out, _ = database_add(tmp_path, listing="worker-01\tpending\tcapacity=0\n")
    cli.add_to_database(a, ctx, out.append, run=run)
    assert actions(calls) == ["list", "revisions", "activate"], "no second registration"
    ctx, a, calls, run, out, _ = database_add(tmp_path / "x" if (tmp_path / "x").mkdir() is None else tmp_path, listing="worker-01\tactive\tcapacity=0\n")
    with pytest.raises(ValueError, match="already registered"):
        cli.add_to_database(a, ctx, out.append, run=run)
    assert actions(calls) == ["list"]


def test_a_worker_with_nothing_to_backfill_is_activated_without_needing_scenario_directories(tmp_path):
    ctx, a, calls, run, out, _ = database_add(tmp_path, needed=[])
    cli.add_to_database(a, ctx, out.append, run=run)
    assert actions(calls) == ["list", "add", "revisions", "activate"]


def test_the_join_record_can_come_from_standard_input(tmp_path, monkeypatch):
    import io
    ctx, a, calls, run, out, record = database_add(tmp_path, needed=[], scenarios=[tmp_path])
    a.join_file = "-"
    monkeypatch.setattr("sys.stdin", io.StringIO(json.dumps(record)))
    cli.add_to_database(a, ctx, out.append, run=run)
    assert json.loads(run.inputs[1]) == record


def test_an_import_that_would_lose_observation_links_is_refused_before_it_writes(tmp_path):
    ctx = ctx_for(tmp_path)
    ctx.env_file.write_text('SYSFIELD_OBSERVATION_WORKERS_JSON={"worker-01":{"url":"http://h:1","token":"t"}}\n')
    calls = []

    def run(*argv):
        calls.append(argv)
        return "dry run: 1 workers, 0 with an observation link; nothing written\n"
    with pytest.raises(ValueError, match="observation links"):
        cli.run_import(SimpleNamespace(admin="ops"), ctx, out=lambda *_: None, run=run)
    assert all("--dry-run" in call for call in calls) and not cli.database_mode(ctx), "nothing was imported"


def test_an_import_that_keeps_every_observation_link_goes_ahead(tmp_path):
    ctx = ctx_for(tmp_path)
    ctx.env_file.write_text('SYSFIELD_OBSERVATION_WORKERS_JSON={"worker-01":{"url":"http://h:1","token":"t"}}\n')
    calls = []

    def run(*argv):
        calls.append(argv)
        return "dry run: 1 workers, 1 with an observation link; nothing written\n" if "--dry-run" in argv else "imported\n"
    cli.run_import(SimpleNamespace(admin="ops"), ctx, out=lambda *_: None, run=run)
    assert len(calls) == 2 and cli.database_mode(ctx)


def test_a_new_deployment_declares_database_mode_from_the_start_with_no_marker_and_no_import(tmp_path):
    ctx = ctx_for(tmp_path)
    assert not cli.database_mode(ctx)
    ctx.settings = {"SYSFIELD_WORKER_REGISTRY": "database"}
    assert cli.database_mode(ctx) and not (ctx.data_root / cli.DATABASE_MARKER).exists()
    calls, run = calls_recorder()
    cli.run_database(args(action="list", admin="ops"), ctx, out=lambda *_: None, run=run)
    assert calls and "worker-registry" in calls[0]
    ctx.settings = {"SYSFIELD_WORKER_REGISTRY": "env"}
    assert not cli.database_mode(ctx)


def test_a_worker_with_observation_also_gets_a_service_probe_and_says_so_in_its_join_record(tmp_path):
    record, _ = made_record(tmp_path)
    env = join.parse_env((tmp_path / "worker-01.env").read_text())
    assert env["SYSFIELD_BLACKBOX_HOST_ADDR"] == "10.0.0.2", "bound to the management address, never to every interface"
    assert record["sla"] == {"blackbox_url": "http://10.0.0.2:9115"}


def test_without_observation_the_probe_still_runs_and_the_observe_services_are_not_selected(tmp_path):
    record, _ = made_record(tmp_path, tetragon_image="", observation_volume_id="")
    env = join.parse_env((tmp_path / "worker-01.env").read_text())
    assert record["sla"]["blackbox_url"] == "http://10.0.0.2:9115" and "observation" not in record
    assert env["SYSFIELD_BLACKBOX_HOST_ADDR"] == "10.0.0.2" and env["PROFILES"] == "access"


def test_with_observation_the_default_profiles_stay(tmp_path):
    made_record(tmp_path)
    assert "PROFILES" not in join.parse_env((tmp_path / "worker-01.env").read_text())


def test_a_join_record_with_an_sla_section_is_checked_and_an_older_one_is_still_valid(tmp_path):
    record, _ = made_record(tmp_path)
    assert reg.validate_join(dict(record))["sla"]["blackbox_url"] == "http://10.0.0.2:9115"
    older = {k: v for k, v in record.items() if k != "sla"}
    assert "sla" not in reg.validate_join(older)
    for bad in ({}, {"blackbox_url": ""}, {"blackbox_url": "http://u:p@10.0.0.2:9115"}, {"blackbox_url": "http://10.0.0.2:9115/x"},
                {"blackbox_url": "ftp://10.0.0.2:9115"}, {"blackbox_url": "http://10.0.0.2:9115", "token": "x"}):
        with pytest.raises(ValueError, match="sla"):
            reg.validate_join({**record, "sla": bad})


def test_adding_a_worker_probes_its_blackbox_and_refuses_one_that_does_not_answer(tmp_path):
    import socket
    record, _ = made_record(tmp_path)
    with socket.socket() as closed:
        closed.bind(("127.0.0.1", 0))
        port = closed.getsockname()[1]
    entry = reg.entry_from_join(record)
    entry["blackbox_url"] = f"http://127.0.0.1:{port}"
    problems = [p for p in reg.probe(entry, "worker-01", timeout=0.5) if "blackbox" in p]
    assert problems and "not reachable" in problems[0]


def bundle_args(tmp_path, **over):
    env = tmp_path / '.env'
    env.write_text('# SYSBOX_IMAGE=sysbox:runtime-release\nSYSFIELD_IMAGE=be:7\n# SYSFIELD_TETRAGON_IMAGE=x\n')
    base = dict(output=tmp_path / 'w.tgz', env_file=env, control_url='http://10.0.0.1:39882',
                image=None, sysbox_image=None, tetragon_image=None)
    return SimpleNamespace(**{**base, **over})


def test_bundle_reads_the_control_planes_images_and_prints_the_digest(tmp_path):
    messages = []
    cli.run_bundle(bundle_args(tmp_path), out=messages.append)
    with tarfile.open(tmp_path / 'w.tgz') as archive:
        release = json.loads(archive.extractfile('release.json').read())
    assert release['images'] == {'backend': 'be:7', 'sysbox': 'sysbox:runtime-release',
                                 'observation_source': 'sysfield-tetragon-source:local'}
    assert release['control_url'] == 'http://10.0.0.1:39882'
    assert any(line.startswith(f'wrote {tmp_path / "w.tgz"} sha256:') for line in messages)


def test_bundle_flags_override_the_env_file_and_an_existing_output_is_refused(tmp_path):
    cli.run_bundle(bundle_args(tmp_path, image='be:override'), out=lambda *_: None)
    with tarfile.open(tmp_path / 'w.tgz') as archive:
        assert json.loads(archive.extractfile('release.json').read())['images']['backend'] == 'be:override'
    with pytest.raises(FileExistsError):
        cli.run_bundle(bundle_args(tmp_path), out=lambda *_: None)


def test_bundle_without_a_backend_image_stops_before_writing(tmp_path):
    args = bundle_args(tmp_path)
    args.env_file.write_text('')
    with pytest.raises(ValueError):
        cli.run_bundle(args, out=lambda *_: None)
    assert not (tmp_path / 'w.tgz').exists()


RELEASE = {'schema': 'sysfield.worker-release.v1', 'control_url': 'http://10.0.0.1:39882',
           'images': {'backend': 'be:7', 'sysbox': 'sb:7', 'observation_source': 'tg:7'}}


def init_args(tmp_path, **over):
    base = dict(name='worker-01', advertise='10.0.0.2', endpoint=None, sysbox_image=None, image=None,
                tetragon_image=None, obs_volume_id=None, no_observe=False, control_url=None, data_dir='/var/lib/sysfield-worker',
                project=None, env_out=tmp_path / 'worker.env', join_out=tmp_path / 'worker.join.json')
    return SimpleNamespace(**{**base, **over})


def test_init_takes_everything_shared_from_the_release_and_only_asks_for_the_volume(tmp_path):
    cli.run_init(init_args(tmp_path, obs_volume_id='vol-1'), out=lambda *_: None, release=RELEASE)
    env = join.parse_env((tmp_path / 'worker.env').read_text())
    assert env['SYSFIELD_IMAGE'] == 'be:7' and env['SYSBOX_IMAGE'] == 'sb:7'
    assert env['SYSFIELD_TETRAGON_IMAGE'] == 'tg:7' and env['SYSFIELD_OBS_VOLUME_ID'] == 'vol-1'
    assert env['SYSFIELD_OBSERVATION_INGEST_URL'].startswith('http://10.0.0.1:39882/')
    assert env['SYSFIELD_BLACKBOX_HOST_ADDR'] == '10.0.0.2' and 'PROFILES' not in env


def test_observation_is_on_by_default_so_init_without_a_volume_stops(tmp_path):
    with pytest.raises(ValueError, match='--no-observe'):
        cli.run_init(init_args(tmp_path), out=lambda *_: None, release=RELEASE)
    assert not (tmp_path / 'worker.env').exists()


def test_no_observe_runs_the_probe_only(tmp_path):
    cli.run_init(init_args(tmp_path, no_observe=True), out=lambda *_: None, release=RELEASE)
    env = join.parse_env((tmp_path / 'worker.env').read_text())
    assert env['PROFILES'] == 'access' and 'SYSFIELD_TETRAGON_IMAGE' not in env
    assert env['SYSFIELD_BLACKBOX_HOST_ADDR'] == '10.0.0.2'


def test_no_observe_cannot_be_combined_with_a_volume(tmp_path):
    with pytest.raises(ValueError, match='cannot be combined'):
        cli.run_init(init_args(tmp_path, no_observe=True, obs_volume_id='vol-1'), out=lambda *_: None, release=RELEASE)


def test_init_flags_beat_the_release(tmp_path):
    cli.run_init(init_args(tmp_path, image='be:flag', obs_volume_id='vol-1', tetragon_image='tg:flag',
                           control_url='http://10.9.9.9:1'), out=lambda *_: None, release=RELEASE)
    env = join.parse_env((tmp_path / 'worker.env').read_text())
    assert env['SYSFIELD_IMAGE'] == 'be:flag' and env['SYSFIELD_TETRAGON_IMAGE'] == 'tg:flag'
    assert env['SYSFIELD_OBSERVATION_INGEST_URL'].startswith('http://10.9.9.9:1/')


def test_init_without_a_release_still_requires_the_images(tmp_path):
    with pytest.raises(ValueError, match='--image'):
        cli.run_init(init_args(tmp_path), out=lambda *_: None, release={})


def test_load_release_rejects_a_foreign_file(tmp_path):
    path = tmp_path / 'release.json'
    path.write_text('{"schema": "other"}')
    with pytest.raises(ValueError):
        cli.load_release(path)
    assert cli.load_release(tmp_path / 'absent.json') == {}
