"""The pure parts of the elastic E2E: audit proxy configuration, audit-log judgement, the timeline, the lab."""
import json
import pytest

from tests.e2e.infrastructure.lab import LabConfig
from tests.e2e.infrastructure.workers import WorkerCluster, WorkerSpec, validate_specs
from tests.e2e.support.audit import EXAMPLE, audit_problems, parse_audit_log, render_audit_conf, summarize
from tests.e2e.support.elastic import Timeline


def test_the_proxy_runs_production_rules_and_only_loses_tls_and_the_domain():
    example = EXAMPLE.read_text()
    conf = render_audit_conf(example, listen_port=41000, upstream_port=42000)
    assert "listen 41000;" in conf and "proxy_pass http://127.0.0.1:42000;" in conf
    assert "ssl" not in conf and "server_name" not in conf and "443" not in conf and "39888" not in conf
    for kept in ("log_format sysfield_audit", "limit_req_zone", "map $uri $sysfield_route", "proxy_hide_header X-Sysfield-Audit-Subject;",
                 "access_log /var/log/nginx/sysfield-audit.log sysfield_audit if=$sysfield_audit_enabled;"):
        assert kept in conf
    # What is left of the production file is unchanged line for line.
    produced = set(conf.splitlines())
    original = set(example.splitlines())
    assert {line for line in produced - original if line.strip()} == {"    listen 41000;", "        proxy_pass http://127.0.0.1:42000;"}


def test_a_changed_example_is_noticed_instead_of_silently_tested_differently():
    example = EXAMPLE.read_text().replace("proxy_hide_header X-Sysfield-Audit-Team;", "")
    with pytest.raises(ValueError, match="lost required lines"):
        render_audit_conf(example, listen_port=1, upstream_port=2)
    with pytest.raises(ValueError, match="TLS server block"):
        render_audit_conf(EXAMPLE.read_text().replace("listen 443 ssl;", "listen 8443;"), listen_port=1, upstream_port=2)


def line(**kw):
    base = {"time": "2026-11-24T01:00:00+00:00", "client_ip": "172.17.0.1", "method": "GET", "route": "GET /v1/contestant/me",
            "status": 200, "duration_s": 0.01, "kind": "team", "campaign_id": "camp", "team_id": "t1", "subject": "t1"}
    return {**base, **kw}


def judged(records, **kw):
    text = "\n".join(json.dumps(r) for r in records)
    params = {"campaign_id": "camp", "team_ids": ["t1", "t2"], "forbidden": ["tok-secret"], **kw}
    return audit_problems(parse_audit_log(text), text, **params)


def test_a_complete_audit_log_has_no_problems():
    assert judged([line(), line(team_id="t2", subject="t2"), line(kind="admin", team_id="", subject="u")]) == []


def test_each_failure_of_the_audit_log_is_reported():
    assert judged([]) == ["the audit log is empty"]
    assert any("no audit record attributes" in p for p in judged([line()]))
    assert any("lacks" in p for p in judged([{"route": "x"}]))
    both = [line(), line(team_id="t2", subject="t2")]
    assert any("path value" in p for p in judged([*both, line(route="GET /v1/teams/t1/progress")]))
    assert any("a query" in p or "path value" in p for p in judged([*both, line(route="GET /v1/x?token=1")]))
    assert any("secret" in p for p in judged([*both, line(subject="tok-secret")]))
    assert any("server errors" in p for p in judged([*both, line(status=502)]))
    assert any("coarse route" in p for p in judged([*both, line(route="api", kind="", team_id="", subject="", status=200)])), \
        "a /v1 line that no process attributed (the gateway's observation reads, before it stated its caller)"
    assert any("no successful audited request" in p for p in judged([line(status=403), line(team_id="t2", subject="t2")]))


def test_summaries_count_without_naming_secrets():
    s = summarize([line(), line(status=404), line(kind="admin", team_id="")])
    assert s["records"] == 3 and s["by_status_class"] == {"2xx": 2, "4xx": 1} and s["by_kind"] == {"team": 2, "admin": 1}


def test_the_timeline_flags_failures_in_the_window_regressions_and_gaps(tmp_path):
    t = Timeline(tmp_path / "t.jsonl")
    t.add(0, {"a": 1}, {})
    t.add(10, {"a": 5}, {})
    t.add(20, None, None, "URLError: boom")
    t.add(30, {"a": 5}, {})
    assert t.problems() == []
    assert any("readings failed" in p for p in t.problems((15, 25)))
    assert t.problems((25, 35)) == []
    t.add(40, {"a": 3}, {})
    assert any("down to 3" in p for p in t.problems())
    t.add(200, {"a": 9}, {})
    assert any("stopped for" in p for p in t.problems())
    assert len((tmp_path / "t.jsonl").read_text().splitlines()) == 6


def lab_file(tmp_path, **extra):
    run_root = tmp_path / "runs"
    run_root.mkdir()
    for name in ("fc", "k", "r"):
        (tmp_path / name).write_bytes(b"x")
    import hashlib
    digest = hashlib.sha256(b"x").hexdigest()
    raw = {"schema_version": 1, "run_root": str(run_root),
           "artifacts": {name: {"path": str(tmp_path / f), "sha256": digest} for name, f in (("firecracker", "fc"), ("kernel", "k"), ("rootfs", "r"))},
           "network": {"bridge": "sfw-br01", "address": "10.203.254.1", "netmask": "255.255.255.240"},
           "workers": [{"name": f"worker-{c}", "address": f"10.203.254.{i + 2}", "mac": f"02:00:00:00:00:0{i + 1}", "tap": f"sfw-tap0{i + 1}",
                        "vcpu": 3, "memory_mib": 4096} for i, c in enumerate("abc")], **extra}
    path = tmp_path / "lab.json"
    path.write_text(json.dumps(raw))
    return path


def test_a_lab_may_declare_a_worker_that_boots_later(tmp_path):
    config = LabConfig.load(lab_file(tmp_path, deferred=["worker-c"]))
    assert config.deferred == ("worker-c",) and len(config.workers) == 3


@pytest.mark.parametrize("deferred", [["worker-z"], ["worker-a", "worker-b", "worker-c"]])
def test_a_deferred_worker_must_exist_and_one_must_start_with(tmp_path, deferred):
    with pytest.raises(ValueError):
        LabConfig.load(lab_file(tmp_path, deferred=deferred))


class Provider:
    def __init__(self):
        self.provisioned, self.destroyed = [], []

    def provision(self, run_id, spec):
        from tests.e2e.infrastructure.workers import WorkerState
        self.provisioned.append(spec.name)
        return WorkerState(run_id, spec.name, spec.endpoint, "id-" + spec.name)

    def inspect(self, expected):
        return expected

    def destroy(self, expected):
        self.destroyed.append(expected.name)


def specs():
    return [WorkerSpec(f"worker-{c}", f"10.203.254.{i + 2}", f"02:00:00:00:00:0{i + 1}", 3, 4096) for i, c in enumerate("abc")]


def test_a_deferred_worker_is_provisioned_on_demand_and_destroyed_with_the_rest():
    provider = Provider()
    cluster = WorkerCluster(provider, "e2e-worker-" + "a" * 12, specs(), deferred=("worker-c",))
    with cluster as started:
        assert [w.name for w in started] == ["worker-a", "worker-b"]
        assert cluster.add("worker-c").name == "worker-c"
        with pytest.raises(ValueError):
            cluster.add("worker-c")
        with pytest.raises(ValueError):
            cluster.add("worker-q")
    assert sorted(provider.destroyed) == ["worker-a", "worker-b", "worker-c"]


def test_four_workers_are_still_refused():
    with pytest.raises(ValueError):
        validate_specs(specs() + [WorkerSpec("worker-d", "10.203.254.9", "02:00:00:00:00:09", 3, 4096)])


def test_the_stacks_room_reading_is_not_hidden_by_its_capacity_setting():
    """`capacity` is the count limit the stack was built with; the Sysbox's remaining-capacity reading has its own name,
    or the attribute silently replaces the method (a real run failed with 'int' object is not callable)."""
    from tests.e2e.harness.elastic import ElasticStack
    assert callable(ElasticStack.room) and not hasattr(ElasticStack, "capacity")
    import inspect
    assert "self.capacity =" in inspect.getsource(ElasticStack.__init__)


def test_every_multihost_start_checks_that_the_mounted_configs_are_readable_before_compose():
    """A 0600 deploy/config (checkout umask) crash-loops Prometheus; the check lives in Stack.start, which the
    multi-host stacks do not call, so each of their own start methods has to make it."""
    import inspect
    from tests.e2e.harness.elastic import ElasticStack
    from tests.e2e.harness.multihost import MultiHostStack
    for cls in (MultiHostStack, ElasticStack):
        source = inspect.getsource(cls.start)
        assert "_check_mounted_configs()" in source, cls.__name__
        assert source.index("_check_mounted_configs()") < source.index("_compose("), f"{cls.__name__} must check before compose"


def test_a_stopped_worker_excuses_only_its_own_window_and_route():
    both = [line(), line(team_id="t2", subject="t2")]
    route = "GET /v1/assignments/{assignment_id}/observations/export"
    inside = line(route=route, status=503, time="2026-11-24T17:05:00+00:00")
    outside = line(route=route, status=503, time="2026-11-24T18:00:00+00:00")
    other = line(route="GET /v1/sla", status=503, time="2026-11-24T17:05:00+00:00")
    from tests.e2e.support.audit import expected_failures
    window = dict(route=route, status=503, start="2026-11-24T17:00:00+00:00", end="2026-11-24T17:10:00+00:00")
    assert judged([*both, inside], tolerated=expected_failures([inside], **window)) == []
    assert any("server errors" in p for p in judged([*both, outside], tolerated=expected_failures([outside], **window)))
    assert any("server errors" in p for p in judged([*both, other], tolerated=expected_failures([other], **window)))
    assert any("server errors" in p for p in judged([*both, inside]))


def test_the_outage_window_excuses_the_overview_500_but_only_inside_the_window_and_only_that_route():
    from tests.e2e.support.audit import outage_failures
    both = [line(campaign_id="e2e-1"), line(campaign_id="e2e-1", team_id="t2", subject="t2")]
    overview = "GET /v1/campaigns/{campaign_id}/assignments"
    window = dict(start="2026-11-24T17:00:00+00:00", end="2026-11-24T17:10:00+00:00")
    inside = line(campaign_id="e2e-1", route=overview, status=500, time="2026-11-24T17:05:00+00:00")
    outside = line(campaign_id="e2e-1", route=overview, status=500, time="2026-11-24T18:00:00+00:00")
    wrong_status = line(campaign_id="e2e-1", route=overview, status=502, time="2026-11-24T17:05:00+00:00")
    other_route = line(campaign_id="e2e-1", route="GET /v1/sla", status=500, time="2026-11-24T17:05:00+00:00")
    assert outage_failures([inside], **window) == [inside]
    assert judged([*both, inside], campaign_id="e2e-1", tolerated=outage_failures([inside], **window)) == []
    for bad in (outside, wrong_status, other_route):
        assert outage_failures([bad], **window) == []
        assert any("server errors" in p for p in judged([*both, bad], campaign_id="e2e-1", tolerated=outage_failures([bad], **window))), bad
    export = line(campaign_id="e2e-1", route="GET /v1/assignments/{assignment_id}/observations/export", status=503, time="2026-11-24T17:06:00+00:00")
    assert sorted(r["route"] for r in outage_failures([inside, export], **window)) == sorted([overview, export["route"]])
