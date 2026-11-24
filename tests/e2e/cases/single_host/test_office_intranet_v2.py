"""Office intranet v2 seven-flag acceptance through real WireGuard access."""

from __future__ import annotations

import json
import re
import secrets
import tempfile
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.evidence import Evidence
from tests.e2e.harness.export import ExportStream
from tests.e2e.harness.observability import docker, find_file_event, wait_sensor, wait_until
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.office_intranet import (
    V2_EXPECTED_OBJECTIVE_SCORES,
    V2_EXPECTED_TOTAL_SCORE,
    V2_WALKTHROUGH,
    OfficeIntranetContestant,
)
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[4]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-office-intranet-v2.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-office-intranet-v2")
    stack = Stack.create(artifact, profiles=("access", "observe"))
    # Match the existing 30-minute Office cold-start budget at the controller too.
    stack.extra_environment.update(SYSFIELD_APPLY_TTL="30m", SYSFIELD_READY_TTL="35m")
    try:
        endpoints = stack.start()
        wait_sensor(stack)
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def test_office_intranet_v2_full_walkthrough(platform, request) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    report = Report()
    evidence = Evidence(stack.project)
    request.addfinalizer(lambda: evidence.write(stack.artifact_dir / "office-evidence.json"))
    request.addfinalizer(lambda: (stack.artifact_dir / "office-report.json").write_text(json.dumps(report.to_dict(), indent=2)))
    flow = CompetitionFlow(
        admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT,
        ready_timeout=1800, cleanup_timeout=900,
    )
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    rows = flow.wait_ready()
    assignment = next(row for row in rows if row.get("active"))
    aid = assignment["assignment_id"]
    topology = admin.get(f"/v1/assignments/{aid}")["topology"]["name"]
    evidence.data.update(campaign_id=prepared.campaign_id, assignment_id=aid,
                         scenario_revision_id=assignment["scenario_revision_id"])

    with report.stage("all_nodes_and_blog_primary"):
        hcl = (SCENARIO_ROOT / "prod/L5-office-intranet/sysbox/field.sysbox.hcl").read_text()
        expected = re.findall(r'^resource\s+"sysbox_(?:node|router)"\s+"([^"]+)"', hcl, re.M)
        ids = docker("ps", "-aq", "--filter", "label=sysbox.topology=" + topology).stdout.split()
        assert len(ids) == len(expected) == 19
        names = docker("inspect", "--format", '{{index .Config.Labels "sysbox.resource_name"}}', *ids).stdout.split()
        assert sorted(names) == sorted(expected)
        states = docker("inspect", "--format", "{{.State.Running}} {{.State.OOMKilled}}", *ids).stdout.splitlines()
        assert all(state == "true false" for state in states)
        blog = ids[names.index("blog")]
        docker("exec", blog, "sh", "-c", '. /etc/apache2/envvars; test "$(cat "$APACHE_PID_FILE")" = 1 && test "$(cat /proc/1/comm)" = apache2')
        evidence.passed("nineteen_nodes_running_and_blog_apache_pid_one")

    team = prepared.teams[0]
    contestant = OfficeIntranetContestant(
        walkthrough=V2_WALKTHROUGH,
        objective_scores=V2_EXPECTED_OBJECTIVE_SCORES,
    )
    with report.stage("seven_flags_and_honeypot_rejection"):
        with tempfile.TemporaryDirectory(prefix="sysfield-e2e-office-v2-") as workspace:
            result = contestant.solve(SolveContext(endpoints, team["team_token"], Path(workspace)))
        assert result.solved, result.error
        assert result.score == V2_EXPECTED_TOTAL_SCORE == 2100
        evidence.passed("seven_flags_2100_points_and_fake_flag_rejected")

    with report.stage("blog_marker_committed"):
        marker = "office-blog-" + secrets.token_hex(8)
        docker("exec", blog, "/bin/echo", marker)
        wait_until("fresh blog marker in canonical archive", lambda: find_file_event(
            stack.artifact_dir / "state/campaigns/observations", topology, marker, "process_exec"), timeout=120)
        evidence.passed("fresh_blog_marker_committed")

    flow.archive()
    flow.wait_cleanup(timeout=900)
    with report.stage("authoritative_cleanup"):
        assert not docker("ps", "-aq", "--filter", "label=sysbox.topology=" + topology).stdout.strip()
        catalog = APIClient(endpoints.sysbox, HTTPTransport(cookie_opener())).get("/v1/topologies")
        assert topology not in {item["name"] for item in catalog["topologies"]}
        evidence.passed("campaign_cleanup_complete_and_topology_absent")

    with report.stage("canonical_export_after_cleanup"):
        stream = ExportStream(admin, aid, generation=assignment["generation"])
        found = False
        for frame in stream:
            if marker in json.dumps(frame["event"]):
                found = True
        assert found and stream.count > 0 and stream.checkpoint["complete"]
        evidence.data["exported_records"] = stream.count
        evidence.passed("authorized_canonical_export_retained_after_cleanup")
