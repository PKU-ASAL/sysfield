"""Full competition flow against an isolated stack — the ``e2e-allinone`` suite.

This deterministic test deploys an isolated platform
stack, drives the admin lifecycle, runs the reference contestant through the
real WireGuard tunnel, and asserts scoreboard, history, wrong-flag rejection
and cleanup. A second test restarts only the data plane and asserts that access
already handed out comes back, and that a revoked lease does not. It requires
Docker, Sysbox and a root-capable WireGuard data plane, so it runs in an
isolated environment (``make test SUITE=e2e-allinone``), not against an
already-running platform.
"""

from __future__ import annotations

from pathlib import Path
import tempfile
import time

import pytest

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.cleanup import CleanupAssertions
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.reference import ConnectedAccess, ReferenceContestant
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[2]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parent / "fixtures" / "campaign.yaml"

# The E2E control plane replays live leases every 2s
# (CYBERFIELD_ACCESS_RECOVERY_INTERVAL in tests/e2e/compose.yaml), so this window
# is several rounds: long enough that a revoked lease would have been restored if
# the eligibility check were wrong, short enough not to slow the suite.
RECOVERY_WINDOW_SECONDS = 10.0


@pytest.fixture(scope="module")
def platform(tmp_path_factory):
    artifact = tmp_path_factory.mktemp("e2e-allinone")
    stack = Stack.create(artifact)
    try:
        endpoints = stack.start()
        yield stack, endpoints
    finally:
        stack.capture_diagnostics()
        stack.stop()


def _scoreboard_row(admin: APIClient, campaign_id: str, team_id: str) -> dict | None:
    standings = admin.get("/v1/scoreboard").get("standings", [])
    for entry in standings:
        if entry.get("campaign_id") == campaign_id and entry.get("name", "").endswith(team_id):
            return entry
    return None


def test_reference_contestant_solves_and_scores(platform, request) -> None:
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT)
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()
    flow.wait_ready()

    team_a = prepared.teams[0]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-team-a-") as workspace:
        result = ReferenceContestant().solve(
            SolveContext(endpoints, team_a["team_token"], Path(workspace))
        )
    assert result.solved, result.error
    # Each scenario's first flag is worth 100 (canary value) and scoring is
    # fixed until a scenario declares a decay policy, so a full 3-scenario solve
    # is exactly 300. Pinning the exact total (not just "> 0") catches a
    # "correct" submit that awards 0 for any scenario.
    assert result.score == 300

    # Scenario switching recycled the solved scenarios' environments: after
    # solving all three in ordinal order, only the last stays active and the
    # earlier two are released (phase "gone").
    team_a_id = prepared.teams[0]["team_id"]
    rows = admin.get(f"/v1/campaigns/{flow.campaign_id}/assignments")["assignments"]
    team_a_rows = [a for a in rows if a.get("team_id") == team_a_id]
    assert len(team_a_rows) == 3, f"expected 3 assignments for team-a, got {len(team_a_rows)}"
    assert sum(1 for a in team_a_rows if a.get("active")) == 1
    assert sum(1 for a in team_a_rows if a.get("phase") == "gone") == 2

    # Wrong-flag rejection: the non-solving team submits a bogus flag.
    team_b = prepared.teams[1]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-team-b-") as workspace:
        prepared_b = prepare_package(endpoints, team_b["team_token"], Path(workspace))
        submit = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
        wrong = submit.post_bearer(
            f"/v1/contestant/assignments/{prepared_b.assignment_id}/submit",
            {"flag": "0" * 64},
            prepared_b.agent_token,
        )
    assert wrong["status"] == "incorrect"

    # Scoreboard: team-a scored; team-b (no solve) is absent or lower.
    row_a = _scoreboard_row(admin, flow.campaign_id, "team-a")
    assert row_a is not None and row_a["score"] == 300
    row_b = _scoreboard_row(admin, flow.campaign_id, "team-b")
    assert row_b is None or row_b["score"] < row_a["score"]

    # History: team-a's cumulative series reaches its awarded score.
    series = {
        s["name"]: s for s in admin.get("/v1/scoreboard/history").get("series", [])
    }
    row = next(s for name, s in series.items() if name.endswith("team-a"))
    assert row["points"]
    assert row["points"][-1]["score"] == row_a["score"]

    flow.archive()
    flow.wait_cleanup()
    assert [s.name for s in report.stages] == ["prepare", "open", "wait_ready", "archive", "wait_cleanup"]

    cleanup = CleanupAssertions.for_stack(stack).verify(flow.campaign_id)
    assert cleanup.clean, cleanup.residual()


def test_handed_out_access_survives_a_data_plane_restart(platform, request) -> None:
    """Restart only the WireGuard data plane; access already handed out comes back.

    This is the R2 acceptance (docs/design/architecture-review.md) at the real
    components. The data plane keeps its peers in memory, so the restart drops
    them while the control plane's leases survive; the control plane has to
    replay them. The contestant never provisions again — it keeps the credential
    it holds — so the same wg0.conf must carry traffic to the same environment
    afterwards, and the flag must be unchanged, which is only true if the
    environment was left alone rather than rebuilt.
    """
    stack, endpoints = platform
    report = Report()
    admin = AdminSession().login(endpoints)
    flow = CompetitionFlow(admin, report, load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT)
    request.addfinalizer(flow.best_effort_cleanup)

    prepared = flow.prepare()
    flow.open()

    # A short per-attempt timeout: a probe against a peer that is gone has to
    # fail quickly so the retry loop below stays the thing that bounds the wait.
    contestant = ReferenceContestant(wg_timeout=10.0)
    team_a = prepared.teams[0]
    with tempfile.TemporaryDirectory(prefix="cyberfield-e2e-recovery-") as workspace:
        access = contestant.connect(
            SolveContext(endpoints, team_a["team_token"], Path(workspace))
        )
        # The credential works before the restart; otherwise the assertion below
        # would be measuring an environment that was never reachable.
        before = contestant.read_flag(access)

        stack.restart_data_plane()

        after = _read_flag_until_the_tunnel_recovers(contestant, access)
        assert after == before, "recovery must restore the same environment, not rebuild one"

        # Negative control: a lease the control plane has revoked must not come
        # back through the same restart. The environment stays up, so a failure
        # here can only mean the peer is gone — not that the target is.
        admin.request("DELETE", f"/v1/assignments/{access.assignment_id}/access")
        stack.restart_data_plane()
        time.sleep(RECOVERY_WINDOW_SECONDS)
        with pytest.raises(RuntimeError, match="exploit|timed out"):
            contestant.read_flag(access)

    flow.archive()
    flow.wait_cleanup()


def _read_flag_until_the_tunnel_recovers(
    contestant: ReferenceContestant, access: ConnectedAccess, *, deadline_seconds: float = 60.0
) -> str:
    """Retry the same credential until traffic flows again.

    A contestant reconnects on its own; the first attempts can land before the
    control plane's next replay, which is expected rather than a failure.
    """
    deadline = time.monotonic() + deadline_seconds
    last: RuntimeError | None = None
    while True:
        try:
            return contestant.read_flag(access)
        except RuntimeError as exc:
            last = exc
        if time.monotonic() >= deadline:
            raise AssertionError(f"access did not recover within {deadline_seconds:g}s: {last}") from last
