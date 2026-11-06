"""Administrator pause/resume/archive against a real isolated Docker/Sysbox stack.
Never run against the production instance. Includes real peer revocation,
controller restart, preserved scores and untouched sibling runtime identities.
"""

from dataclasses import replace
from pathlib import Path
import json
import subprocess
import uuid

import pytest
from tests.e2e.harness.api import APIError
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CompetitionFlow, Team, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.report import Report
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.contestants.reference import (
    ReferenceContestant,
    ConnectedAccess,
    derive_target,
)
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wait import wait_until
from tests.e2e.test_resource_execution import owned_service

ROOT = Path(__file__).resolve().parents[2]


def wait(check, timeout=300):
    # Administrator controls are verdicts: a rejected transition must fail the
    # test immediately, not be retried like a starting service.
    return wait_until(
        "environment control did not converge",
        check,
        timeout=timeout,
        retry_errors=(),
    )


def containers(topology):
    ids = subprocess.check_output(
        ["docker", "ps", "-q", "--filter", f"label=sysbox.topology={topology}"],
        text=True,
    ).split()
    if not ids:
        return {}
    return {
        d["Id"]: (d["State"]["Pid"], d["State"]["StartedAt"], d["RestartCount"])
        for d in json.loads(subprocess.check_output(["docker", "inspect", *ids]))
    }


def control(client, row, operation, key=None):
    return client.request(
        "POST",
        f"/v1/assignments/{row['assignment_id']}/{operation}",
        {
            "reason": "isolated lifecycle acceptance",
            "expected_generation": row["generation"],
            "expected_version": row["control_version"],
        },
        extra_headers={"Idempotency-Key": key or str(uuid.uuid4())},
    )


@pytest.mark.parametrize("mode", ["offensive", "adversarial"])
def test_admin_environment_controls(tmp_path, mode):
    stack = Stack.create(tmp_path / "stack")
    assert (
        stack.reconcile_workers >= 2
    ), "real lifecycle tests require at least two workers"
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        fixture = replace(
            load_fixture(ROOT / "tests/e2e/fixtures/campaign.yaml"),
            scenarios=("test-L1-struts2-rce",),
            mode=mode,
        )
        if mode == "adversarial":
            fixture = replace(
                fixture,
                teams=[
                    Team("team-a", "Red A"),
                    Team("team-b", "Blue B"),
                    Team("team-c", "Red C"),
                    Team("team-d", "Blue D"),
                ],
                pairings=(("team-a", "team-b"), ("team-c", "team-d")),
            )
        flow = CompetitionFlow(
            admin,
            Report(),
            fixture,
            scenario_root=ROOT / "campaigns/scenarios",
            absence_probe=CleanupAssertions.for_stack(stack).verify,
        )
        prepared = flow.prepare()
        flow.open()
        # Obtain a fresh browser session, without reusing the one-time join token.
        red = prepared.teams[0]["team_id"]
        token = admin.post(f"/v1/campaigns/{flow.campaign_id}/teams/{red}/join-token")[
            "token"
        ]
        contestant = team_session(endpoints, token)
        rows = lambda: admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")[
            "assignments"
        ]
        target = next(r for r in rows() if r["team_id"] == red)
        aid = target["assignment_id"]
        get = lambda: next(r for r in rows() if r["assignment_id"] == aid)
        if not target["active"]:
            contestant.post(f"/v1/contestant/assignments/{aid}/activate")
        if mode == "adversarial":
            other_red = prepared.teams[2]["team_id"]
            other_token = admin.post(
                f"/v1/campaigns/{flow.campaign_id}/teams/{other_red}/join-token"
            )["token"]
            other_client = team_session(endpoints, other_token)
            other_row = next(r for r in rows() if r["team_id"] == other_red)
            if not other_row["active"]:
                other_client.post(
                    f"/v1/contestant/assignments/{other_row['assignment_id']}/activate"
                )
            blue_token = admin.post(
                f"/v1/campaigns/{flow.campaign_id}/teams/{prepared.teams[1]['team_id']}/join-token"
            )["token"]
            blue = team_session(endpoints, blue_token)
            for operation in ["pause", "resume", "archive"]:
                with pytest.raises(APIError) as denied:
                    control(blue, get(), operation)
                assert denied.value.status == 403
        flow.wait_ready()
        target = get()
        topology = target["topology_name"]
        siblings = {
            r["assignment_id"]: containers(r["topology_name"])
            for r in rows()
            if r["assignment_id"] != aid
        }
        assert containers(topology) and siblings and all(siblings.values())
        prior_events = admin.get(f"/v1/assignments/{aid}")["events"]
        # Score through the real authenticated API; reading a test-owned canary
        # is a fixture operation, not a substitute for lifecycle checks.
        node = next(iter(containers(topology)))
        flag = subprocess.check_output(
            ["docker", "exec", node, "cat", "/flag"], text=True
        ).strip()
        result = contestant.post(
            f"/v1/contestant/assignments/{aid}/submit", {"flag": flag}
        )
        assert result["status"] == "correct"
        scoreboard = admin.get("/v1/scoreboard")
        package = prepare_package(
            endpoints,
            token,
            tmp_path / "access-before",
            assignment_id=aid,
            client=contestant,
        )
        old_access = ConnectedAccess(
            aid, "test-L1-struts2-rce", package.wg_conf, package.agent_token
        )
        probe = ReferenceContestant(wg_timeout=5)
        target_address = derive_target(package.wg_conf.read_text())
        reachable = lambda access: probe.reachability(
            access, [target_address], timeout=3
        )[0]
        assert reachable(old_access), "real WireGuard access must work before pause"
        request = get()
        key = str(uuid.uuid4())
        control(admin, request, "pause", key)
        control(admin, request, "pause", key)
        for operation in ["pause", "resume", "archive"]:
            with pytest.raises(APIError) as denied:
                control(contestant, get(), operation)
            assert denied.value.status == 403
        with pytest.raises(APIError):
            contestant.post(f"/v1/contestant/assignments/{aid}/activate")
        # Restart only this isolated test's control plane; persistent admin lock survives.
        stack._compose("restart", "api")

        def paused():
            try:
                r = get()
                return (
                    r.get("admin_paused")
                    and not r.get("suspend_pending")
                    and not containers(topology)
                )
            except (APIError, OSError):
                return False

        wait(paused)
        assert not reachable(
            old_access
        ), "paused credential must not reach the environment"
        token = admin.post(f"/v1/campaigns/{flow.campaign_id}/teams/{red}/join-token")[
            "token"
        ]
        contestant = team_session(endpoints, token)
        assert get()["admin_paused"] and not get()["active"]
        # Real data-plane leases must be confirmed deregistered before resume.
        sql = f"SELECT count(*) FROM access_leases WHERE assignment_id='{aid}' AND deregistered_at IS NULL"
        assert (
            subprocess.check_output(
                [
                    "docker",
                    "exec",
                    owned_service(stack, "postgres"),
                    "psql",
                    "-U",
                    "sysfield",
                    "-d",
                    "sysfield",
                    "-tAc",
                    sql,
                ],
                text=True,
            ).strip()
            == "0"
        )
        control(admin, get(), "resume")
        wait(lambda: get()["phase"] == "ready" and get()["active"])
        assert get()["generation"] == target["generation"]
        assert containers(topology)
        # The same-generation destination exists again: failure of the OLD
        # tunnel now proves revocation, not merely the absence of the container.
        assert not reachable(old_access), "resume must not revive the old credential"
        fresh_package = prepare_package(
            endpoints,
            token,
            tmp_path / "access-after",
            assignment_id=aid,
            client=contestant,
        )
        fresh_access = ConnectedAccess(
            aid, "test-L1-struts2-rce", fresh_package.wg_conf, fresh_package.agent_token
        )
        assert reachable(fresh_access), "new credential must reach resumed environment"
        control(admin, get(), "archive")
        wait(lambda: get().get("cleanup_state") == "complete")
        assert not reachable(
            fresh_access
        ), "archived credential must not reach the environment"
        assert get()["admin_archived"] and get()["retired"] and not containers(topology)
        for operation in ["resume", "pause"]:
            with pytest.raises(APIError):
                control(admin, get(), operation)
        with pytest.raises(APIError):
            contestant.post(f"/v1/contestant/assignments/{aid}/activate")
        assert admin.get("/v1/scoreboard") == scoreboard
        detail = admin.get(f"/v1/assignments/{aid}")
        assert all(e in detail["events"] for e in prior_events)
        assert {
            "admin_environment_pause",
            "admin_environment_resume",
            "admin_environment_archive",
        } <= {e["reason"] for e in detail["events"]}
        for r in rows():
            if r["assignment_id"] in siblings:
                assert containers(r["topology_name"]) == siblings[r["assignment_id"]]
        flow.archive()
        flow.wait_cleanup()
        assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
    finally:
        if flow:
            flow.best_effort_cleanup()
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()


def test_admin_pause_interrupts_inflight_apply(tmp_path):
    from tests.e2e.test_resource_execution import make_bundles, read_receipt, gate_node
    from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener

    stack = Stack.create(tmp_path / "stack")
    assert (
        stack.reconcile_workers >= 2
    ), "real lifecycle tests require at least two workers"
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        bundle_root = tmp_path / "bundles"
        make_bundles(ROOT / "campaigns/scenarios/test-L1-struts2-rce", bundle_root)
        fixture = replace(
            load_fixture(ROOT / "tests/e2e/fixtures/campaign.yaml"),
            scenarios=("fast", "slow"),
        )
        flow = CompetitionFlow(
            admin,
            Report(),
            fixture,
            scenario_root=bundle_root,
            absence_probe=CleanupAssertions.for_stack(stack).verify,
        )
        prepared = flow.prepare()
        flow.open()
        flow.wait_ready()
        red = prepared.teams[0]["team_id"]
        token = admin.post(f"/v1/campaigns/{flow.campaign_id}/teams/{red}/join-token")[
            "token"
        ]
        contestant = team_session(endpoints, token)
        rows = lambda: admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")[
            "assignments"
        ]
        target = next(
            r
            for r in rows()
            if r["team_id"] == red
            and r["scenario_revision_id"] == prepared.revision_ids["slow"]
        )
        aid = target["assignment_id"]
        get = lambda: next(r for r in rows() if r["assignment_id"] == aid)
        contestant.post(f"/v1/contestant/assignments/{aid}/activate")
        provider = APIClient(endpoints.sysbox, HTTPTransport(cookie_opener()))
        receipt = wait(lambda: read_receipt(stack, flow.campaign_id, aid))
        wait(lambda: gate_node(provider, receipt))
        assert (
            get()["phase"] != "ready"
        ), "must exercise in-flight Apply, not ready environment"
        siblings = {
            r["assignment_id"]: containers(r["topology_name"])
            for r in rows()
            if r["team_id"] != red and r["active"]
        }
        assert siblings and all(siblings.values())
        control(admin, get(), "pause")
        wait(
            lambda: get().get("admin_paused")
            and not get().get("suspend_pending")
            and not containers(target["topology_name"])
        )
        with pytest.raises(APIError):
            contestant.post(f"/v1/contestant/assignments/{aid}/activate")
        control(admin, get(), "archive")
        wait(lambda: get().get("cleanup_state") == "complete")
        for r in rows():
            if r["assignment_id"] in siblings:
                assert containers(r["topology_name"]) == siblings[r["assignment_id"]]
        flow.archive()
        flow.wait_cleanup()
        assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean
    finally:
        if flow:
            flow.best_effort_cleanup()
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()
