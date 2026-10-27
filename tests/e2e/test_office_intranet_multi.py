"""Office-intranet L3 scenario × 3 teams — the ``e2e-office-intranet-multi`` suite.

Three teams converge their own 13-node topologies at the same time and play the
full walkthrough concurrently through independent WireGuard tunnels. Acceptance:
the three environments come up together, each team gets its own entry-node /32
set (entry-only access: portal, blog and the backupdb honeypot only), neither
the data plane nor the scoring boundary leaks across teams (a widened client
config cannot reach another team's portal, and one team's flags score nothing
under another team's assignment), and every team independently scores the fixed
total of 1900. Requires Docker, Sysbox and a root-capable WireGuard data plane.
"""

from __future__ import annotations

import shutil
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.office_intranet import (
    EXPECTED_TOTAL_SCORE,
    HONEYPOT_FAKE_FLAG,
    OfficeAccess,
    OfficeIntranetContestant,
)
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.report import Report, sanitize
from tests.e2e.harness.stack import Stack
from tests.e2e.harness.wgconf import allowed_subnets, rewrite_endpoint, widen_allowed_ips

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign-office-intranet-multi.yaml"


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-office-intranet-multi")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _submit(endpoints, agent_token: str, assignment_id: str, flag: str) -> dict:
    client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    return client.post_bearer(f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token)


def _play_team(endpoints, team: dict, workspace: Path, link_index: int):
    contestant = OfficeIntranetContestant(
        netns_factory=lambda: NetworkNamespace(link_index=link_index)
    )
    access = contestant.connect(SolveContext(endpoints, team["team_token"], workspace))
    flags = contestant.read_flags(access)
    total = 0
    for objective in sorted(flags):
        result = _submit(endpoints, access.agent_token, access.assignment_id, flags[objective])
        assert result["status"] == "correct", f"{team['team_id']} {objective}: {result}"
        total += result["score_delta"]
    fake = _submit(endpoints, access.agent_token, access.assignment_id, HONEYPOT_FAKE_FLAG)
    assert fake["status"] != "correct" and fake["score_delta"] == 0, f"{team['team_id']} honeypot: {fake}"
    return access, flags, total


_PROBE_SNIPPET = (
    "import socket,sys\n"
    "try:\n"
    "    s=socket.create_connection((sys.argv[1],80),timeout=5)\n"
    "except OSError:\n"
    "    sys.exit(1)\n"
    "s.close()\n"
    "print('ok')\n"
)


def _probe_crosstalk(access: OfficeAccess, other_subnets: list[str], other_portal: str) -> None:
    # 队伍 A 篡改自己的 wg 配置声称 B 的网段；数据面必须拒绝。先探自己的
    # portal 作非空检验（环境还活着），再探 B 的 portal 必须失败。
    probe_conf = access.wg_conf.parent / "wg0-widened.conf"
    shutil.copy(access.wg_conf, probe_conf)
    widen_allowed_ips(probe_conf, other_subnets)
    with NetworkNamespace() as ns:
        rewrite_endpoint(probe_conf, ns.host_ip)
        up = ns.run(["wg-quick", "up", str(probe_conf)])
        if up.returncode != 0:
            raise RuntimeError(f"wg-quick up failed: {sanitize((up.stderr or up.stdout or '').strip())}")
        try:
            own = ns.run([sys.executable, "-c", _PROBE_SNIPPET, access.portal_ip], timeout=15)
            assert own.returncode == 0 and own.stdout.strip() == "ok", (
                "widened config must still reach the team's own portal"
            )
            other = ns.run([sys.executable, "-c", _PROBE_SNIPPET, other_portal], timeout=15)
            assert other.returncode != 0 or other.stdout.strip() != "ok", (
                "a widened client config must not reach another team's portal"
            )
        finally:
            ns.run(["wg-quick", "down", str(probe_conf)])


def test_office_intranet_three_teams_concurrent(platform, request, tmp_path) -> None:
    stack, endpoints = platform
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(
        admin, Report(), load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT,
        ready_timeout=1800, cleanup_timeout=900,
    )
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    rows = flow.wait_ready()
    assert len(rows) == 3

    with ThreadPoolExecutor(max_workers=3) as pool:
        futures = [
            pool.submit(_play_team, endpoints, team, tmp_path / team["team_id"], index)
            for index, team in enumerate(prepared.teams)
        ]
        outcomes = [future.result() for future in futures]

    assert all(total == EXPECTED_TOTAL_SCORE for _, _, total in outcomes), (
        f"independent scoring broken: {[total for _, _, total in outcomes]}"
    )

    accesses = [access for access, _, _ in outcomes]
    assert len({access.assignment_id for access in accesses}) == 3
    assert all(access.generation == 0 for access in accesses)

    # entry-only 接入包：每队恰好 portal/blog/backupdb 三条 /32，三队互不重叠。
    cidrs_per_team = [
        allowed_subnets(access.wg_conf.read_text(encoding="utf-8"))
        for access in accesses
    ]
    flat = [cidr for cidrs in cidrs_per_team for cidr in cidrs]
    assert all(len(cidrs) == 3 and all(c.endswith("/32") for c in cidrs) for cidrs in cidrs_per_team), (
        f"entry-only package must hold exactly the three entry /32s: {cidrs_per_team}"
    )
    assert len(flat) == len(set(flat)) == 9, f"teams must own disjoint entry nodes: {cidrs_per_team}"
    assert len({access.portal_ip for access in accesses}) == 3

    (access_a, flags_a, _), (access_b, _, _) = outcomes[0], outcomes[1]

    cross = _submit(endpoints, access_b.agent_token, access_b.assignment_id, flags_a["coredb-flag"])
    assert cross["status"] != "correct" and cross["score_delta"] == 0, (
        f"team A's flag must score nothing under team B's assignment: {cross}"
    )

    duplicate = _submit(endpoints, access_a.agent_token, access_a.assignment_id, flags_a["portal-flag"])
    assert duplicate["status"] == "already_solved" and duplicate["score_delta"] == 0

    _probe_crosstalk(access_a, cidrs_per_team[1], accesses[1].portal_ip)
