"""Permission, visibility and failed-apply boundaries for the isolated stack.

These checks fill the gaps left by ``test_access`` (cross-team API/tunnel
isolation) and ``test_adversarial_shared`` (red/blue seat basics):

* an unopened campaign and a campaign past its window must not reach resources;
* an explicitly open campaign before its window may converge, but hands out no
  credential or access package;
* ``entry-only`` grants exactly the declared entry nodes as /32s and hides the
  rest of the topology from the contestant;
* ``admin-only`` observation denies the red team *and* the blue seat while the
  administrator keeps read access;
* a verified failed Apply keeps topology and subnet ownership, and archive
  cleanup cannot report complete until the provider proves an empty inventory.

One stack is shared by the module; every test owns one campaign and archives it
before returning. Requires an explicit verified ``SYSBOX_IMAGE``, Docker, Sysbox
and WireGuard on an idle host.
"""

from __future__ import annotations

import json
import os
import re
import shutil
import subprocess
import time
from contextlib import contextmanager
from pathlib import Path

import pytest
import yaml

from tests.e2e.harness.api import APIClient, APIError
from tests.e2e.harness.auth import AdminSession, team_session
from tests.e2e.harness.campaign import CampaignFixture, CompetitionFlow, Team
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wgconf import allowed_subnets
from tests.e2e.test_resource_execution import owned_service

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"

pytestmark = pytest.mark.skipif(
    not os.environ.get("SYSBOX_IMAGE"),
    reason="requires explicit verified SYSBOX_IMAGE",
)


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-boundaries")
    stack = Stack.create(artifact)
    try:
        yield stack, stack.start()
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _copy_scenario(
    source: Path,
    target: Path,
    *,
    view: str | None = None,
    observation: str | None = None,
    entry_nodes: str | None = None,
    append_hcl: str = "",
) -> Path:
    """Copy a published bundle and change only its declared policy or checks."""
    shutil.copytree(source, target)
    metadata_path = target / "metadata.yaml"
    metadata = yaml.safe_load(metadata_path.read_text(encoding="utf-8"))
    if view is not None:
        metadata["contestant_view"] = view
    if observation is not None:
        metadata["contestant_observation"] = observation
    if entry_nodes is not None:
        metadata["contestant_entry_nodes"] = entry_nodes
    metadata_path.write_text(yaml.safe_dump(metadata, allow_unicode=True), encoding="utf-8")
    if append_hcl:
        hcl = target / "sysbox" / "field.sysbox.hcl"
        hcl.write_text(hcl.read_text(encoding="utf-8") + append_hcl, encoding="utf-8")
    return target


def _fixture(
    campaign_id: str,
    scenarios: list[str],
    teams: list[Team],
    *,
    mode: str = "offensive",
    shared_match: bool = False,
    window_open_offset_s: int = -60,
    window_close_offset_s: int = 6 * 3600,
) -> CampaignFixture:
    return CampaignFixture(
        campaign_id=campaign_id,
        name=f"{campaign_id} acceptance",
        teams=teams,
        scenarios=scenarios,
        mode=mode,
        shared_match=shared_match,
        window_open_offset_s=window_open_offset_s,
        window_close_offset_s=window_close_offset_s,
    )


def _flow(admin: APIClient, stack, fixture: CampaignFixture, scenario_root: Path) -> CompetitionFlow:
    return CompetitionFlow(
        admin,
        Report(),
        fixture,
        scenario_root=scenario_root,
        ready_timeout=1200,
        absence_probe=CleanupAssertions.for_stack(stack).verify,
    )


def _campaign_status(admin: APIClient, campaign_id: str) -> dict:
    for campaign in admin.get("/v1/campaigns").get("campaigns", []):
        if campaign.get("id") == campaign_id:
            return campaign
    raise AssertionError(f"campaign {campaign_id} disappeared")


def _wait_cleanup(admin: APIClient, campaign_id: str, *, timeout: float = 300.0) -> None:
    deadline = time.monotonic() + timeout
    while _campaign_status(admin, campaign_id).get("cleanup_state") != "complete":
        if time.monotonic() >= deadline:
            raise AssertionError(f"campaign {campaign_id} cleanup did not complete")
        time.sleep(1.0)


def _archive(admin: APIClient, campaign_id: str) -> None:
    result = admin.post(f"/v1/campaigns/{campaign_id}/archive")
    assert result.get("state") == "archived", result


def _assignment_rows(admin: APIClient, campaign_id: str) -> list[dict]:
    return admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]


def _wait_outcome(admin: APIClient, campaign_id: str, assignment_id: str, outcome: str,
                  *, timeout: float = 300.0) -> dict:
    deadline = time.monotonic() + timeout
    while True:
        for row in _assignment_rows(admin, campaign_id):
            if row.get("assignment_id") != assignment_id:
                continue
            if row.get("outcome") == outcome:
                return row
            if row.get("outcome") not in (None, outcome):
                raise AssertionError(f"assignment reached unexpected outcome {row.get('outcome')}")
            break
        if time.monotonic() >= deadline:
            raise AssertionError(f"assignment {assignment_id} never reached {outcome}")
        time.sleep(1.0)


def _psql_json(stack, sql: str):
    """Run one read-only query against this stack's Postgres (owned container only)."""
    owner = owned_service(stack, "postgres")
    result = subprocess.run(
        ["docker", "exec", owner, "psql", "-X", "-U", "sysfield", "-d", "sysfield", "-tAc", sql],
        capture_output=True,
        text=True,
        check=False,
        timeout=30,
    )
    assert result.returncode == 0, "postgres query failed"
    return json.loads(result.stdout)


def _runtime_operations(stack, campaign_id: str, assignment_id: str) -> list[dict]:
    for value in (campaign_id, assignment_id):
        assert re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]*", value), "unexpected identifier"
    sql = (
        "SELECT COALESCE(json_agg(row_to_json(op)), '[]'::json) FROM ("
        "SELECT o.intent,o.status,o.external_ref,o.topology,o.generation,o.intent_revision "
        "FROM assignment_runtime_operations o JOIN assignments a ON a.id=o.assignment_id "
        f"WHERE a.campaign_id='{campaign_id}' AND o.assignment_id='{assignment_id}' "
        "ORDER BY o.created_at) op"
    )
    return _psql_json(stack, sql)


def _active_subnets(stack, campaign_id: str) -> int:
    assert re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]*", campaign_id), "unexpected identifier"
    sql = (
        "SELECT count(*) FROM assignment_subnets s JOIN assignments a ON a.id=s.assignment_id "
        f"WHERE a.campaign_id='{campaign_id}' AND s.released_at IS NULL"
    )
    return int(_psql_json(stack, sql))


def _wait_retired_generations_clean(
    stack, campaign_id: str, assignment_id: str, *, current_generation: int,
    timeout: float = 300.0,
) -> None:
    """Wait until every earlier generation's cleanup reached a terminal state."""
    deadline = time.monotonic() + timeout
    while True:
        operations = _runtime_operations(stack, campaign_id, assignment_id)
        busy = [
            op
            for op in operations
            if op["generation"] < current_generation
            and op["status"] not in {"succeeded", "handed_off"}
        ]
        if not busy:
            return
        if time.monotonic() >= deadline:
            raise AssertionError(f"earlier generations still own cleanup: {busy}")
        time.sleep(1.0)


def _containers_for_topology(topology: str) -> list[str]:
    result = subprocess.run(
        ["docker", "ps", "-a", "--format", '{{.Names}}\t{{.Label "sysbox.topology"}}'],
        capture_output=True,
        text=True,
        check=False,
        timeout=30,
    )
    assert result.returncode == 0, "container inventory failed"
    return [
        name
        for line in result.stdout.splitlines()
        if (name := line.partition("\t")[0]) and line.partition("\t")[2] == topology
    ]


@contextmanager
def _paused_sysbox_api(stack):
    """Pause only the runtime API so cleanup cannot obtain provider proof."""
    owner = owned_service(stack, "sysbox-api")
    stack._compose("pause", "sysbox-api")
    try:
        yield
    finally:
        assert owned_service(stack, "sysbox-api") == owner, "paused service identity changed"
        stack._compose("unpause", "sysbox-api")
        stack._wait_for_sysbox_api()


def test_entry_only_hides_non_entry_nodes_and_grants_only_entry_slash32(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "entry-only-l2"
    _copy_scenario(
        SCENARIO_ROOT / "test-L2-struts2-records",
        bundle_root / name,
        view="entry-only",
        entry_nodes="web",
        observation="assignment",
    )
    fixture = _fixture("e2e-entry-only", [name], [Team("team-a", "Team A")])
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    team = prepared.teams[0]
    client = team_session(endpoints, team["team_token"])
    rows = list_assignments(endpoints, team["team_token"], client=client)
    assert len(rows) == 1
    assignment_id = rows[0]["assignment_id"]

    admin_nodes = {
        node["name"]: node["address"]
        for node in admin.get(f"/v1/assignments/{assignment_id}")["topology"]["nodes"]
    }
    assert {"web", "records"} <= set(admin_nodes), "the scenario must really have non-entry nodes"
    contestant_detail = client.get(f"/v1/assignments/{assignment_id}")
    contestant_nodes = {node["name"] for node in contestant_detail["topology"]["nodes"]}
    assert contestant_nodes == {"web"}, "entry-only must hide non-entry nodes from the contestant"

    workspace = tmp_path / "workspace"
    workspace.mkdir(mode=0o700)
    package = prepare_package(
        endpoints, team["team_token"], workspace, assignment_id=assignment_id, client=client
    )
    cidrs = allowed_subnets(package.wg_conf.read_text(encoding="utf-8"))
    web_address = admin_nodes["web"].split("/", 1)[0]
    records_address = admin_nodes["records"].split("/", 1)[0]
    assert cidrs == [web_address + "/32"], (
        f"entry-only must grant exactly the entry /32, got {cidrs}"
    )
    assert records_address not in cidrs
    assert not any(cidr.endswith("/24") for cidr in cidrs)

    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()


def test_admin_only_observation_denies_red_and_blue_but_not_admin(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "admin-only-l1"
    _copy_scenario(
        SCENARIO_ROOT / "test-L1-struts2-rce",
        bundle_root / name,
        observation="admin-only",
    )
    fixture = _fixture(
        "e2e-admin-only",
        [name],
        [Team("team-red", "Red Team"), Team("team-blue", "Blue Team")],
        mode="adversarial",
    )
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    rows = flow.wait_ready()
    assert len(rows) == 1
    assignment_id = rows[0]["assignment_id"]

    red = team_session(endpoints, prepared.teams[0]["team_token"])
    blue = team_session(endpoints, prepared.teams[1]["team_token"])
    generations_path = f"/v1/assignments/{assignment_id}/observations/generations"

    for label, client in (("blue seat", blue), ("red team", red)):
        with pytest.raises(APIError) as denied:
            client.get(generations_path)
        assert denied.value.status == 403, f"{label} must not read admin-only observations"

    admin_generations = admin.get(generations_path)
    assert "generations" in admin_generations, "administrator keeps observation read access"
    assert 0 in {entry["generation"] for entry in admin_generations["generations"]}

    blue_export = blue.transport.request(
        "GET", blue.base_url + f"/v1/assignments/{assignment_id}/observations/export", {}, None
    )
    assert blue_export.status == 403, "admin-only must deny the gateway export to the blue seat"
    admin_export = admin.transport.request(
        "GET", admin.base_url + f"/v1/assignments/{assignment_id}/observations/export", {}, None
    )
    assert admin_export.status not in (401, 403), (
        "administrator export must be authorized even when no archive exists"
    )

    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()


def test_committed_campaign_creates_no_runtime_resources(platform, request, tmp_path) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "committed-l1"
    _copy_scenario(SCENARIO_ROOT / "test-L1-struts2-rce", bundle_root / name)
    fixture = _fixture("e2e-committed", [name], [Team("team-a", "Team A")])
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()

    rows = _assignment_rows(admin, flow.campaign_id)
    assert rows and all(row.get("phase") == "queued" for row in rows)
    assert not any(row.get("active") for row in rows)
    assignment_id = rows[0]["assignment_id"]

    with pytest.raises(APIError) as join_denied:
        team_session(endpoints, prepared.teams[0]["team_token"])
    assert join_denied.value.status == 409, "enrollment before open must be refused"

    with pytest.raises(APIError) as provision_denied:
        admin.post(f"/v1/assignments/{assignment_id}/provision")
    assert provision_denied.value.status == 409, "provisioning before open must be refused"

    absence = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert absence.clean, f"a committed campaign created resources: {absence.residual()}"

    _archive(admin, flow.campaign_id)
    _wait_cleanup(admin, flow.campaign_id)
    assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean


def test_campaign_past_its_window_cannot_open(platform, request, tmp_path) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "expired-l1"
    _copy_scenario(SCENARIO_ROOT / "test-L1-struts2-rce", bundle_root / name)
    fixture = _fixture(
        "e2e-expired",
        [name],
        [Team("team-a", "Team A")],
        window_open_offset_s=-120,
        window_close_offset_s=-60,
    )
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    flow.prepare()

    with pytest.raises(APIError) as open_denied:
        admin.post(f"/v1/campaigns/{flow.campaign_id}/open")
    assert open_denied.value.status == 409, "a campaign past its window must not open"
    assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean

    _archive(admin, flow.campaign_id)
    _wait_cleanup(admin, flow.campaign_id)
    assert CleanupAssertions.for_stack(stack).verify(flow.campaign_id).clean


def test_open_campaign_before_its_window_hands_out_no_credentials(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "future-l1"
    _copy_scenario(SCENARIO_ROOT / "test-L1-struts2-rce", bundle_root / name)
    fixture = _fixture(
        "e2e-future-window",
        [name],
        [Team("team-a", "Team A")],
        window_open_offset_s=3600,
        window_close_offset_s=7200,
    )
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    team = prepared.teams[0]
    client = team_session(endpoints, team["team_token"])
    rows = list_assignments(endpoints, team["team_token"], client=client)
    assignment_id = rows[0]["assignment_id"]

    with pytest.raises(APIError) as provision_denied:
        prepare_package(
            endpoints,
            team["team_token"],
            tmp_path / "workspace",
            assignment_id=assignment_id,
            client=client,
        )
    assert provision_denied.value.status == 409, "the package window must be closed before open_at"

    with pytest.raises(APIError) as grant_denied:
        admin.post(f"/v1/assignments/{assignment_id}/access")
    assert grant_denied.value.status == 409, "the data-plane window must be closed before open_at"

    evidence = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert evidence.active_leases == 0 and evidence.packages == 0, evidence.residual()

    flow.archive()
    flow.wait_cleanup()
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()


def test_failed_apply_retains_ownership_until_cleanup_is_proven(
    platform, request, tmp_path
) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    bundle_root = tmp_path / "scenarios"
    bundle_root.mkdir()
    name = "failing-l1"
    _copy_scenario(
        SCENARIO_ROOT / "test-L1-struts2-rce",
        bundle_root / name,
        append_hcl=(
            '\ncheck "e2e_forced_apply_failure" {\n'
            '  data "sysbox_exec" "forced_failure" {\n'
            "    node = sysbox_node.web.id\n"
            '    argv = ["/bin/sh", "-c", "exit 7"]\n'
            "  }\n"
            "  assert {\n"
            "    condition = data.sysbox_exec.forced_failure.exit_code == 0\n"
            '    error_message = "intentional E2E apply failure"\n'
            "  }\n"
            "}\n"
        ),
    )
    fixture = _fixture("e2e-failed-apply", [name], [Team("team-a", "Team A")])
    flow = _flow(admin, stack, fixture, bundle_root)
    request.addfinalizer(flow.best_effort_cleanup)
    flow.prepare()
    flow.open()

    rows = _assignment_rows(admin, flow.campaign_id)
    assignment_id = rows[0]["assignment_id"]
    failed = _wait_outcome(admin, flow.campaign_id, assignment_id, "failed", timeout=600)
    # The provider may surface the HCL assertion verbatim or, if its status
    # omits the condition, the kernel's rebuild policy may try later
    # generations before committing the failure. Both mean the current Apply is
    # verified failed; ownership semantics below are identical.
    assert failed["failure_class"] in {"assertion_failed", "rebuild_exhausted"}, failed
    if failed["failure_class"] == "assertion_failed":
        assert "intentional E2E apply failure" in (failed.get("failure_message") or "")

    operations = _runtime_operations(stack, flow.campaign_id, assignment_id)
    applies = [op for op in operations if op["intent"] == "apply"]
    assert applies, "a verified failure must leave its Apply journal behind"
    receipt = applies[-1]
    assert receipt["status"] == "apply_failed" and receipt["external_ref"], receipt
    # Retries reuse the same keyed row; distinct rows can only be the kernel's
    # explicit rebuild generations. Either way the current generation is the
    # one that still owns resources, and no row may be silently succeeded.
    assert len({op["generation"] for op in applies}) == len(applies), "duplicate apply intent"
    assert all(op["status"] in {"apply_failed", "handed_off"} for op in applies), applies
    topology = receipt["topology"]
    assert topology and _containers_for_topology(topology), (
        "the verified failure already lost its topology"
    )
    assert _active_subnets(stack, flow.campaign_id) >= 1, (
        "a verified failed apply must retain its subnet allocation"
    )

    # If the kernel rebuilt earlier generations before committing the failure,
    # their cleanup must have finished first. Archive processes generations in
    # order; otherwise a paused provider would block on an old generation and
    # never reach the current handoff this test is about.
    _wait_retired_generations_clean(
        stack, flow.campaign_id, assignment_id, current_generation=receipt["generation"]
    )

    # Archive while the provider is unreachable. Ownership may move from the
    # failed apply to the archive intent, but cleanup may not claim completion
    # without an authoritative empty inventory.
    with _paused_sysbox_api(stack):
        _archive(admin, flow.campaign_id)
        deadline = time.monotonic() + 120
        handed_off = None
        while handed_off is None:
            operations = _runtime_operations(stack, flow.campaign_id, assignment_id)
            handed_off = next(
                (op for op in operations
                 if op["intent"] == "apply"
                 and op["status"] == "handed_off"
                 and op["external_ref"] == receipt["external_ref"]),
                None,
            )
            if time.monotonic() >= deadline:
                raise AssertionError("failed apply was never handed off to archive cleanup")
            time.sleep(1.0)
        assert any(op["intent"] == "archive" for op in operations), (
            "archive must create a new cleanup intent for the retained topology"
        )
        time.sleep(5)
        assert _campaign_status(admin, flow.campaign_id)["cleanup_state"] != "complete", (
            "cleanup completed without provider proof of an empty inventory"
        )
        assert _containers_for_topology(topology), "paused cleanup released ownership early"
        assert _active_subnets(stack, flow.campaign_id) >= 1

    _wait_cleanup(admin, flow.campaign_id)
    final_operations = _runtime_operations(stack, flow.campaign_id, assignment_id)
    archive_operations = [op for op in final_operations if op["intent"] == "archive"]
    assert archive_operations and all(op["status"] == "succeeded" for op in archive_operations), (
        f"archive cleanup did not verify completion: {archive_operations}"
    )
    assert _active_subnets(stack, flow.campaign_id) == 0
    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()
