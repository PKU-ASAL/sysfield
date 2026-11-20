"""Competition lifecycle orchestration: publish → build → open → ready → archive.

``CompetitionFlow`` is a state machine over one campaign. It owns the admin
half of the E2E run and injects neither a contestant nor a scoring assertion;
those live in the contestant drivers (Task 4). It reads scenario bundles off
disk itself — it must not import ``scripts/campaign.py``, which exits the
process and deletes production rows.
"""

from __future__ import annotations

import base64
import os
import secrets
import time
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from pathlib import Path

import yaml

from .api import APIClient, HTTPTransport, cookie_opener
from .auth import authenticate_team
from .report import Report


def parse_offset(value) -> int:
    """Parse a Go-style offset ("30m", "6h", "-1m", "45s") or plain seconds."""
    if isinstance(value, (int, float)):
        return int(value)
    s = str(value).strip()
    if not s:
        return 0
    if s[-1] not in "smh":
        return int(s)
    return int(s[:-1]) * {"s": 1, "m": 60, "h": 3600}[s[-1]]


@dataclass(frozen=True)
class Team:
    team_id: str
    name: str


@dataclass(frozen=True)
class CampaignFixture:
    campaign_id: str
    name: str
    teams: list[Team]
    scenarios: list[str]
    disclosure: str = "high"
    mode: str = "offensive"
    shared_match: bool = False
    pairings: tuple[tuple[str, str], ...] = ()
    activate_teams: tuple[str, ...] = ()
    reset_max: int = 0
    reset_cooldown_seconds: int = 0
    window_open_offset_s: int = -60
    window_close_offset_s: int = 6 * 3600


@dataclass(frozen=True)
class PreparedCampaign:
    campaign_id: str
    revision_ids: dict[str, str]
    teams: list[dict]


def load_fixture(path: Path) -> CampaignFixture:
    data = yaml.safe_load(path.read_text(encoding="utf-8"))
    if not isinstance(data, dict) or not all(k in data for k in ("campaign_id", "teams", "scenarios")):
        raise ValueError(f"{path}: fixture must declare campaign_id, teams and scenarios")
    teams = [Team(t["id"], t.get("name", t["id"])) for t in data["teams"]]
    raw_pairings = data.get("pairings") or []
    if not isinstance(raw_pairings, list):
        raise ValueError(f"{path}: pairings must be a list")
    pairings = []
    for pair in raw_pairings:
        if not isinstance(pair, (list, tuple)) or len(pair) != 2:
            raise ValueError(f"{path}: pairings must be two-element lists")
        pairings.append((str(pair[0]), str(pair[1])))
    raw_activate = data.get("activate_teams") or []
    if not isinstance(raw_activate, list):
        raise ValueError(f"{path}: activate_teams must be a list")
    activate_teams = tuple(str(label) for label in raw_activate)
    labels = {team.team_id for team in teams}
    unknown = set(activate_teams) - labels
    if unknown:
        raise ValueError(f"{path}: activate_teams names unknown teams: {sorted(unknown)}")
    return CampaignFixture(
        campaign_id=data["campaign_id"],
        name=data.get("name", data["campaign_id"]),
        teams=teams,
        scenarios=list(data["scenarios"]),
        disclosure=data.get("disclosure", "high"),
        mode=data.get("mode", "offensive"),
        shared_match=bool(data.get("shared_match", False)),
        pairings=tuple(pairings),
        activate_teams=activate_teams,
        reset_max=int(data.get("reset_max", 0)),
        reset_cooldown_seconds=int(data.get("reset_cooldown_seconds", 0)),
        window_open_offset_s=parse_offset(data.get("window_open_offset", "-1m")),
        window_close_offset_s=parse_offset(data.get("window_close_offset", "6h")),
    )


def read_scenario_bundle(scenario_dir: Path) -> dict[str, str]:
    """Bundle a scenario directory as path → base64, rejecting symlinks."""
    if not scenario_dir.is_dir():
        raise ValueError(f"scenario directory not found: {scenario_dir}")
    files: dict[str, str] = {}
    for root, directories, names in os.walk(scenario_dir):
        directories[:] = sorted(d for d in directories if d not in {".git", "__pycache__"})
        for name in directories + sorted(names):
            path = Path(root) / name
            if path.is_symlink():
                raise ValueError(f"scenario bundle must not contain symlinks: {path}")
            if path.is_file():
                files[path.relative_to(scenario_dir).as_posix()] = base64.b64encode(
                    path.read_bytes()
                ).decode()
    if not any(p.startswith("sysbox/") for p in files):
        raise ValueError(f"scenario bundle requires a non-empty sysbox/ subtree: {scenario_dir}")
    return files


BUNDLE_TIERS = ("prod", "test")


def resolve_bundle(scenario_root: Path, scenario: str) -> Path:
    """Resolve a bundle by name across the lifecycle tiers.

    Fixtures name a bundle once; the same name works whether it sits directly
    under the root (legacy layout) or under prod/ or dev/.
    """
    direct = scenario_root / scenario
    if direct.is_dir():
        return direct
    for tier in BUNDLE_TIERS:
        candidate = scenario_root / tier / scenario
        if candidate.is_dir():
            return candidate
    raise ValueError(f"scenario {scenario} not found under {scenario_root} or its tiers")


class CompetitionFlow:
    """Drives one campaign's admin lifecycle in strict order."""

    def __init__(
        self,
        client: APIClient,
        report: Report,
        fixture: CampaignFixture,
        *,
        scenario_root: Path,
        poll_interval: float = 1.0,
        ready_timeout: float = 600.0,
        cleanup_timeout: float = 300.0,
        absence_probe=None,
        invitation_probe=None,
    ) -> None:
        self.client = client
        self.invitation_probe = invitation_probe
        self.report = report
        self.fixture = fixture
        self.scenario_root = scenario_root
        self.poll_interval = poll_interval
        self.ready_timeout = ready_timeout
        self.cleanup_timeout = cleanup_timeout
        self.absence_probe = absence_probe
        self.campaign_id: str | None = None
        self._prepared_teams: list[dict] = []
        self._phase = "new"

    # ── lifecycle ──────────────────────────────────────────────────────

    def prepare(self) -> PreparedCampaign:
        self._expect("new")
        with self.report.stage("prepare"):
            self.campaign_id = f"{self.fixture.campaign_id}-{secrets.token_hex(4)}"
            revision_ids = {}
            for scenario in self.fixture.scenarios:
                bundle = read_scenario_bundle(resolve_bundle(self.scenario_root, scenario))
                result = self.client.post("/v1/scenarios", {"files": bundle})
                revision_ids[scenario] = result["revision_id"]
            self._build(revision_ids)
            teams = [self._add_team(t) for t in self.fixture.teams]
            self._prepared_teams = teams
            identities = {source.team_id: created["team_id"] for source, created in zip(self.fixture.teams, teams)}
            labels = [label for pair in self.fixture.pairings for label in pair]
            if self.fixture.pairings and (set(labels) != set(identities) or len(labels) != len(identities)):
                raise RuntimeError("pairings must cover registered teams exactly once")
            pairings = tuple((identities[red], identities[blue]) for red, blue in self.fixture.pairings)
            if self.fixture.pairings:
                registered = {team["team_id"] for team in teams}
                participants = [team_id for pair in pairings for team_id in pair]
                if set(participants) != registered or len(participants) != len(registered):
                    raise RuntimeError("pairings must cover registered teams exactly once")
                if self.fixture.mode == "adversarial":
                    for red_team_id, blue_team_id in pairings:
                        self.client.post(f"/v1/campaigns/{self.campaign_id}/matches", {"revision_ids": list(revision_ids.values()), "red_team_id": red_team_id, "blue_team_id": blue_team_id})
                else:
                    groups = self.client.get(f"/v1/campaigns/{self.campaign_id}/matches")["matches"]
                    by_red = {group["red_team_id"]: group["id"] for group in groups}
                    for red_team_id, blue_team_id in pairings:
                        self.client.post(f"/v1/campaigns/{self.campaign_id}/matches/{by_red[red_team_id]}/observer", {"blue_team_id": blue_team_id})
            elif self.fixture.mode == "adversarial":
                if len(teams) != 2:
                    raise RuntimeError("shared fixture requires exactly two teams")
                self.client.post(f"/v1/campaigns/{self.campaign_id}/matches", {"revision_ids": list(revision_ids.values()), "red_team_id": teams[0]["team_id"], "blue_team_id": teams[1]["team_id"]})
            elif self.fixture.shared_match:
                if len(teams) != 2:
                    raise RuntimeError("shared fixture requires exactly two teams")
                groups = self.client.get(f"/v1/campaigns/{self.campaign_id}/matches")["matches"]
                group = next(group for group in groups if group["red_team_id"] == teams[0]["team_id"])
                self.client.post(f"/v1/campaigns/{self.campaign_id}/matches/{group['id']}/observer", {"blue_team_id": teams[1]["team_id"]})
            self._assert_no_topology()
        self._phase = "prepared"
        return PreparedCampaign(self.campaign_id, revision_ids, teams)

    def open(self) -> None:
        self._expect("prepared")
        with self.report.stage("open"):
            result = self.client.post(f"/v1/campaigns/{self.campaign_id}/open")
            if result.get("state") != "open":
                raise RuntimeError(f"open returned state {result.get('state')}")
            if self.fixture.mode == "offensive":
                for team in self._prepared_teams:
                    # An observer team is also an enrolled red team on this
                    # platform; leaving it inactive keeps the suite to the
                    # intended red environments without starting extra topology.
                    if self.fixture.activate_teams and team["label"] not in self.fixture.activate_teams:
                        continue
                    transport = HTTPTransport(cookie_opener()) if isinstance(self.client.transport, HTTPTransport) else self.client.transport
                    team_client=APIClient(self.client.base_url, transport)
                    authenticate_team(team_client, team["team_token"])
                    available=team_client.get("/v1/contestant/me").get("assignments",[])
                    for assignment in available:
                        if assignment.get("seat_role")=="red" and assignment.get("release",{}).get("available",True):
                            team_client.post(f"/v1/contestant/assignments/{assignment['assignment_id']}/activate")
                            break
        self._phase = "opened"

    def wait_ready(self) -> list[dict]:
        self._expect("opened")
        with self.report.stage("wait_ready"):
            assignments = self._poll("assignments to become ready", self._ready_state, self.ready_timeout)
        self._phase = "ready"
        return assignments

    def archive(self) -> None:
        self._expect("ready")
        with self.report.stage("archive"):
            result = self.client.post(f"/v1/campaigns/{self.campaign_id}/archive")
            if result.get("state") != "archived":
                raise RuntimeError(f"archive returned state {result.get('state')}")
        self._phase = "archived"

    def wait_cleanup(self, timeout: float | None = None) -> None:
        self._expect("archived")
        with self.report.stage("wait_cleanup"):
            limit = min(self.cleanup_timeout, 30.0) if timeout is None else timeout
            self._poll("campaign cleanup to complete", self._cleanup_state, limit)
        self._phase = "cleaned"

    def best_effort_cleanup(self) -> None:
        """Archive and wait for cleanup without masking the original failure."""
        if not self.campaign_id or self._phase == "cleaned":
            return
        if os.environ.get("E2E_KEEP_STACK") == "1":
            print(f"E2E_KEEP_STACK=1: retaining campaign {self.campaign_id} for diagnostics", flush=True)
            return
        try:
            if self._phase != "archived":
                self.client.post(f"/v1/campaigns/{self.campaign_id}/archive")
                self._phase = "archived"
            self._poll("campaign cleanup to complete", self._cleanup_state, self.cleanup_timeout)
            self._phase = "cleaned"
        except Exception:
            return

    # ── internals ──────────────────────────────────────────────────────

    def _expect(self, phase: str) -> None:
        if self._phase != phase:
            raise RuntimeError(f"invalid state: expected {phase}, got {self._phase}")

    def _build(self, revision_ids: dict[str, str]) -> None:
        now = datetime.now(timezone.utc)
        body = {
            "campaign_id": self.campaign_id,
            "name": self.fixture.name,
            "disclosure": self.fixture.disclosure,
            "mode": self.fixture.mode,
            "reset_max": self.fixture.reset_max,
            "reset_cooldown_seconds": self.fixture.reset_cooldown_seconds,
            "scenarios": [
                {"revision_id": revision_ids[s], "display_name": s} for s in self.fixture.scenarios
            ],
            "window_open_at": (now + timedelta(seconds=self.fixture.window_open_offset_s)).isoformat(),
            "window_close_at": (now + timedelta(seconds=self.fixture.window_close_offset_s)).isoformat(),
        }
        self.client.post("/v1/campaigns", body)

    def _add_team(self, team: Team) -> dict:
        result = self.client.post(
            f"/v1/campaigns/{self.campaign_id}/teams", {"idempotency_key": "e2e-team-" + team.team_id, "name": team.name}
        )
        if self.invitation_probe is not None:
            self.invitation_probe.before_activation(team, result)
        token = self.client.post("/auth/team/activate", {"invitation": result["invitation"]})["token"]
        if self.invitation_probe is not None:
            self.invitation_probe.after_activation(team, result)
        return {
            "label": team.team_id,
            "team_id": result["team_id"],
            "name": result.get("name", team.name),
            "team_token": token,
        }

    def _assert_no_topology(self) -> None:
        result = self.client.get(f"/v1/campaigns/{self.campaign_id}/assignments")
        assignments = result["assignments"]
        if not assignments:
            raise RuntimeError("expected assignments before open, found none")
        for a in assignments:
            if (a.get("phase") not in ("queued", "gone") or a.get("outcome") is not None
                    or (a.get("phase") == "queued" and a.get("active", False))):
                raise RuntimeError(
                    f"committed campaign must not own a topology; assignment "
                    f"{a.get('assignment_id')} reports phase {a.get('phase')}"
                )
        if self.absence_probe is not None:
            inventory = self.absence_probe(self.campaign_id)
            if not inventory.clean:
                raise RuntimeError("committed campaign owns resources: " + ", ".join(inventory.residual()))

    def _ready_state(self) -> tuple[bool, list[dict]]:
        result = self.client.get(f"/v1/campaigns/{self.campaign_id}/assignments")
        assignments = result["assignments"]
        failed = [a for a in assignments if a.get("outcome") == "failed"]
        if failed:
            raise RuntimeError(
                f"assignment {failed[0].get('assignment_id')} failed: "
                f"{failed[0].get('failure_message') or ''}"
            )
        # A campaign may keep several assignments per team but only the active
        # ones converge at open; the suspended ones stay non-terminal until the
        # contestant activates them. Wait for the active assignments only.
        active = [a for a in assignments if a.get("active")]
        ready = bool(active) and all(a.get("outcome") == "ready" for a in active)
        return ready, assignments

    def _cleanup_state(self) -> tuple[bool, None]:
        result = self.client.get("/v1/campaigns")
        for campaign in result.get("campaigns", []):
            if campaign.get("id") == self.campaign_id:
                return campaign.get("cleanup_state") == "complete", None
        raise RuntimeError(f"campaign {self.campaign_id} not found during cleanup poll")

    def _poll(self, description: str, check, timeout: float):
        deadline = time.monotonic() + timeout
        while True:
            done, value = check()
            if done:
                return value
            if time.monotonic() >= deadline:
                raise RuntimeError(f"timed out waiting for {description}")
            time.sleep(self.poll_interval)
