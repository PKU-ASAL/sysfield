from __future__ import annotations

import json
from pathlib import Path

import pytest

from tests.e2e.harness.api import APIClient, Response
from tests.e2e.harness.campaign import (
    CampaignFixture,
    CompetitionFlow,
    Team,
    load_fixture,
    parse_offset,
    read_scenario_bundle,
)
from tests.e2e.harness.report import Report, sanitize


class FakeTransport:
    """Records every request and answers from a test-supplied handler."""

    def __init__(self) -> None:
        self.requests: list[tuple[str, str, dict, bytes | None]] = []
        self.handler = None

    def request(self, method: str, url: str, headers, body: bytes | None) -> Response:
        self.requests.append((method, url, dict(headers), body))
        if self.handler is None:
            raise AssertionError("FakeTransport has no handler")
        return self.handler(method, url, headers, body)


def json_response(status: int, payload) -> Response:
    return Response(status, {"Content-Type": "application/json"}, json.dumps(payload).encode())


def make_scenario(root: Path) -> None:
    d = root / "test-L1-struts2-rce" / "sysbox"
    d.mkdir(parents=True)
    (d / "field.sysbox.hcl").write_text("topology {}\n", encoding="utf-8")
    (root / "test-L1-struts2-rce" / "metadata.yaml").write_text("name: Struts2\n", encoding="utf-8")
    (root / "test-L1-struts2-rce" / "canary.yaml").write_text("canary:\n  flags: []\n", encoding="utf-8")


def fixture() -> CampaignFixture:
    return CampaignFixture(
        campaign_id="e2e",
        name="e2e test",
        teams=[Team("team-a", "Team A"), Team("team-b", "Team B")],
        scenarios=["test-L1-struts2-rce"],
        disclosure="high",
        window_open_offset_s=-60,
        window_close_offset_s=3600,
    )


def assignments_payload(phase: str, outcome: str | None) -> dict:
    rows = [
        {"assignment_id": f"a-{i}", "team_id": t, "phase": phase, "outcome": outcome, "active": True}
        for i, t in enumerate(("team-a", "team-b"))
    ]
    ready = 1 if outcome == "ready" else 0
    return {"campaign_id": "e2e", "ready_count": ready, "failed_count": 0, "assignments": rows}


def lifecycle_handler(ready_after: int | None = 1, cleanup_after: int | None = 0):
    """Answers the full admin lifecycle; GET /assignments returns inactive 'queued' once
    (pre-open) then poll values. ready_after=None keeps converging forever."""

    state = {"assignments": 0, "campaigns": 0, "cid": None, "teams": []}

    def handler(method: str, url: str, headers, body: bytes | None) -> Response:
        payload = json.loads(body) if body else None
        if method == "POST" and url == "http://e2e/v1/scenarios":
            return json_response(201, {"revision_id": "rev-1", "digest": "sha256:test"})
        if method == "POST" and url == "http://e2e/v1/campaigns":
            state["cid"] = payload["campaign_id"]
            return json_response(201, {"campaign_id": payload["campaign_id"]})
        if method == "POST" and url.endswith("/teams"):
            state["teams"].append(payload["idempotency_key"].removeprefix("e2e-team-"))
            return json_response(
                200,
                {
                    "campaign_id": "e2e",
                    "team_id": payload["idempotency_key"].removeprefix("e2e-team-"),
                    "name": payload["name"],
                    "invitation": "invite_" + "B" * 43,
                },
            )
        if method == "GET" and url.endswith("/matches"):
            return json_response(200, {"matches": [
                {"id": "group-" + team, "red_team_id": team} for team in state.get("teams", [])
            ]})
        if method == "POST" and url.endswith("/matches"):
            return json_response(201, {"match_id": "group-a", "assignment_ids": ["a-0"]})
        if method == "POST" and url.endswith("/observer"):
            return json_response(204, {})
        if method == "POST" and url == "http://e2e/auth/team/activate":
            return json_response(201,{"token":"cf_team_"+"B"*43})
        if method == "GET" and url == "http://e2e/v1/contestant/me":
            return json_response(200,{"assignments":[]})
        if method == "GET" and url == "http://e2e/auth/session":
            return json_response(200, {"user": {"id": "player"}, "csrf_token": "team-csrf"})
        if method == "POST" and url == "http://e2e/auth/team/join":
            return json_response(200, {"campaign_id": state["cid"], "team_id": "red"})
        if method == "POST" and url.endswith("/open"):
            return json_response(200, {"campaign_id": "e2e", "state": "open"})
        if method == "POST" and url.endswith("/archive"):
            return json_response(200, {"campaign_id": "e2e", "state": "archived"})
        if method == "GET" and url.endswith("/assignments"):
            state["assignments"] += 1
            if state["assignments"] == 1:
                preopen = assignments_payload("queued", None)
                for row in preopen["assignments"]:
                    row["active"] = False
                return json_response(200, preopen)
            if ready_after is None or state["assignments"] - 1 < ready_after:
                return json_response(200, assignments_payload("converging", None))
            return json_response(200, assignments_payload("ready", "ready"))
        if method == "GET" and url == "http://e2e/v1/campaigns":
            state["campaigns"] += 1
            if cleanup_after is None or state["campaigns"] <= cleanup_after:
                cleanup = "pending"
            else:
                cleanup = "complete"
            return json_response(
                200,
                {"campaigns": [{"id": state["cid"], "name": "e2e", "state": "archived", "cleanup_state": cleanup}]},
            )
        raise AssertionError(f"unexpected request {method} {url}")

    return handler


# ── redaction ──────────────────────────────────────────────────────────────


def test_sanitize_redacts_team_token_and_flag() -> None:
    flag = "a" * 64
    team = "cf_team_" + "A" * 43
    out = sanitize(f"team {team} flag {flag} kept")
    assert team not in out
    assert flag not in out
    assert "kept" in out


def test_report_stage_sanitizes_error() -> None:
    report = Report()
    secret = "cf_team_" + "C" * 43
    with pytest.raises(RuntimeError):
        with report.stage("boom"):
            raise RuntimeError(f"leaked {secret}")
    assert report.stages[0].error is not None
    assert secret not in report.stages[0].error


# ── state order ────────────────────────────────────────────────────────────


def test_open_before_prepare_is_rejected(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    flow = CompetitionFlow(APIClient("http://e2e", FakeTransport()), Report(), fixture(), scenario_root=tmp_path)
    with pytest.raises(RuntimeError):
        flow.open()


def test_archive_before_open_is_rejected(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    flow = CompetitionFlow(APIClient("http://e2e", FakeTransport()), Report(), fixture(), scenario_root=tmp_path)
    with pytest.raises(RuntimeError):
        flow.archive()


# ── prepare sequence ───────────────────────────────────────────────────────


def test_prepare_publishes_builds_adds_teams_and_asserts_no_topology(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    transport = FakeTransport()
    client = APIClient("http://e2e", transport)
    flow = CompetitionFlow(client, Report(), fixture(), scenario_root=tmp_path)

    seen: dict = {}
    transport.handler = lifecycle_handler()
    prepared = flow.prepare()

    methods = [r[0] for r in transport.requests]
    assert methods == ["POST", "POST", "POST", "POST", "POST", "POST", "GET"]
    assert prepared.revision_ids == {"test-L1-struts2-rce": "rev-1"}
    assert [t["team_id"] for t in prepared.teams] == ["team-a", "team-b"]
    assert prepared.campaign_id.startswith("e2e-")

    scenario_body = json.loads(transport.requests[0][3])
    assert "sysbox/field.sysbox.hcl" in scenario_body["files"]
    build_body = json.loads(transport.requests[1][3])
    assert build_body["scenarios"][0]["revision_id"] == "rev-1"
    assert flow.campaign_id == prepared.campaign_id


def test_prepare_calls_the_invitation_probe_around_activation(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    calls = []

    class Probe:
        def before_activation(self, team, created):
            calls.append(("before", team.team_id, created["team_id"]))

        def after_activation(self, team, created):
            calls.append(("after", team.team_id, created["team_id"]))

    transport = FakeTransport()
    transport.handler = lifecycle_handler()
    flow = CompetitionFlow(
        APIClient("http://e2e", transport),
        Report(),
        fixture(),
        scenario_root=tmp_path,
        invitation_probe=Probe(),
    )
    prepared = flow.prepare()
    assert calls == [
        ("before", "team-a", "team-a"),
        ("after", "team-a", "team-a"),
        ("before", "team-b", "team-b"),
        ("after", "team-b", "team-b"),
    ]
    assert [team["label"] for team in prepared.teams] == ["team-a", "team-b"]


def test_open_only_activates_teams_named_by_the_fixture(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    chosen = CampaignFixture(
        campaign_id="activation",
        name="activation",
        teams=[Team("team-a", "Team A"), Team("team-b", "Team B")],
        scenarios=["test-L1-struts2-rce"],
        activate_teams=("team-a",),
    )
    transport = FakeTransport()
    transport.handler = lifecycle_handler()
    flow = CompetitionFlow(APIClient("http://e2e", transport), Report(), chosen, scenario_root=tmp_path)
    flow.prepare()
    flow.open()
    joins = [request for request in transport.requests if request[1].endswith("/auth/team/join")]
    assert len(joins) == 1, "only the selected red team may be activated"


def test_prepare_creates_two_disjoint_observer_pairings(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    chosen = CampaignFixture(
        campaign_id="observed",
        name="observed",
        teams=[Team("red-a", "Red A"), Team("blue-a", "Blue A"), Team("red-b", "Red B"), Team("blue-b", "Blue B")],
        scenarios=["test-L1-struts2-rce"],
        pairings=(("red-a", "blue-a"), ("red-b", "blue-b")),
    )
    transport = FakeTransport()
    transport.handler = lifecycle_handler()
    CompetitionFlow(APIClient("http://e2e", transport), Report(), chosen, scenario_root=tmp_path).prepare()
    observers = [json.loads(body)["blue_team_id"] for method, url, _, body in transport.requests if method == "POST" and url.endswith("/observer")]
    assert observers == ["blue-a", "blue-b"]


# ── timeouts ───────────────────────────────────────────────────────────────


def test_wait_ready_times_out(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    transport = FakeTransport()
    client = APIClient("http://e2e", transport)
    flow = CompetitionFlow(
        client, Report(), fixture(), scenario_root=tmp_path, ready_timeout=0.05, poll_interval=0.02
    )
    transport.handler = lifecycle_handler(ready_after=None)
    flow.prepare()
    flow.open()
    with pytest.raises(RuntimeError, match="ready"):
        flow.wait_ready()


def test_wait_cleanup_times_out(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    transport = FakeTransport()
    client = APIClient("http://e2e", transport)
    flow = CompetitionFlow(
        client, Report(), fixture(), scenario_root=tmp_path, cleanup_timeout=0.05, poll_interval=0.02
    )
    transport.handler = lifecycle_handler(ready_after=1, cleanup_after=None)
    flow.prepare()
    flow.open()
    flow.wait_ready()
    flow.archive()
    with pytest.raises(RuntimeError, match="cleanup"):
        flow.wait_cleanup()


def test_wait_cleanup_honors_an_explicit_timeout(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    transport = FakeTransport()
    client = APIClient("http://e2e", transport)
    flow = CompetitionFlow(
        client, Report(), fixture(), scenario_root=tmp_path, cleanup_timeout=0.05, poll_interval=0.02
    )
    transport.handler = lifecycle_handler(ready_after=1, cleanup_after=None)
    flow.prepare()
    flow.open()
    flow.wait_ready()
    flow.archive()
    with pytest.raises(RuntimeError, match="cleanup"):
        flow.wait_cleanup(timeout=0.05)


# ── full lifecycle records one named stage per method ──────────────────────


def test_full_lifecycle_records_stages(tmp_path: Path) -> None:
    make_scenario(tmp_path)
    transport = FakeTransport()
    client = APIClient("http://e2e", transport)
    report = Report()
    flow = CompetitionFlow(client, report, fixture(), scenario_root=tmp_path)
    transport.handler = lifecycle_handler(ready_after=1, cleanup_after=0)

    flow.prepare()
    flow.open()
    flow.wait_ready()
    flow.archive()
    flow.wait_cleanup()

    assert [s.name for s in report.stages] == ["prepare", "open", "wait_ready", "archive", "wait_cleanup"]
    assert not report.failed()


# ── fixture loading ────────────────────────────────────────────────────────


def test_parse_offset() -> None:
    assert parse_offset("30m") == 1800
    assert parse_offset("6h") == 21600
    assert parse_offset("-1m") == -60
    assert parse_offset("45s") == 45
    assert parse_offset(3600) == 3600


def test_read_scenario_bundle_rejects_missing_sysbox(tmp_path: Path) -> None:
    (tmp_path / "metadata.yaml").write_text("name: x\n", encoding="utf-8")
    with pytest.raises(ValueError, match="sysbox"):
        read_scenario_bundle(tmp_path)


def test_load_fixture_parses_offsets(tmp_path: Path) -> None:
    p = tmp_path / "campaign.yaml"
    p.write_text(
        "campaign_id: e2e\nname: 联测\nteams:\n  - {id: team-a, name: Team A}\n"
        "scenarios: [test-L1-struts2-rce]\ndisclosure: high\nwindow_open_offset: -1m\nwindow_close_offset: 6h\n",
        encoding="utf-8",
    )
    f = load_fixture(p)
    assert f.campaign_id == "e2e"
    assert f.teams[0].team_id == "team-a"
    assert f.window_open_offset_s == -60
    assert f.window_close_offset_s == 21600


def test_load_fixture_parses_pairings(tmp_path: Path) -> None:
    p = tmp_path / "campaign.yaml"
    p.write_text(
        "campaign_id: e2e\nmode: offensive\nteams:\n"
        "  - {id: red-a, name: Red A}\n  - {id: blue-a, name: Blue A}\n"
        "  - {id: red-b, name: Red B}\n  - {id: blue-b, name: Blue B}\n"
        "pairings:\n  - [red-a, blue-a]\n  - [red-b, blue-b]\n"
        "activate_teams: [red-a, red-b]\n"
        "scenarios: [test-L1-struts2-rce]\n",
        encoding="utf-8",
    )
    f = load_fixture(p)
    assert f.pairings == (("red-a", "blue-a"), ("red-b", "blue-b"))
    assert f.activate_teams == ("red-a", "red-b")


def test_load_fixture_rejects_malformed_pairings(tmp_path: Path) -> None:
    p = tmp_path / "campaign.yaml"
    p.write_text(
        "campaign_id: e2e\nteams:\n  - {id: red-a, name: Red A}\n"
        "pairings: [red-a]\nscenarios: [test-L1-struts2-rce]\n",
        encoding="utf-8",
    )
    with pytest.raises(ValueError, match="two-element"):
        load_fixture(p)


def test_load_fixture_rejects_unknown_activate_teams(tmp_path: Path) -> None:
    p = tmp_path / "campaign.yaml"
    p.write_text(
        "campaign_id: e2e\nteams:\n  - {id: red-a, name: Red A}\n"
        "activate_teams: [missing]\nscenarios: [test-L1-struts2-rce]\n",
        encoding="utf-8",
    )
    with pytest.raises(ValueError, match="unknown teams"):
        load_fixture(p)


def test_queued_preopen_projection_still_checks_authoritative_inventory(tmp_path):
    from types import SimpleNamespace
    make_scenario(tmp_path)
    transport=FakeTransport();transport.handler=lifecycle_handler()
    client=APIClient("http://e2e",transport);seen=[]
    def probe(cid):
        seen.append(cid)
        return SimpleNamespace(clean=True,residual=lambda:[])
    flow=CompetitionFlow(client,Report(),fixture(),scenario_root=tmp_path,absence_probe=probe)
    flow.prepare();assert seen==[flow.campaign_id]
    transport.handler = lifecycle_handler()
    flow.absence_probe=lambda cid:SimpleNamespace(clean=False,residual=lambda:["unexpected Docker container"])
    with pytest.raises(RuntimeError,match="owns resources"):
        flow._assert_no_topology()


def test_preopen_active_selection_is_not_resource_liveness(tmp_path):
    from types import SimpleNamespace
    make_scenario(tmp_path)
    transport = FakeTransport()
    payload = assignments_payload("gone", None)  # Selected slots may be active before open.
    transport.handler = lambda *args: json_response(200, payload)
    seen = []
    flow = CompetitionFlow(APIClient("http://e2e", transport), Report(), fixture(),
                           scenario_root=tmp_path, absence_probe=lambda cid: (seen.append(cid) or SimpleNamespace(clean=True)))
    flow.campaign_id = "test-preopen"
    flow._assert_no_topology()
    assert seen == ["test-preopen"]
    payload["assignments"][0]["outcome"] = "ready"
    with pytest.raises(RuntimeError, match="must not own a topology"):
        flow._assert_no_topology()
