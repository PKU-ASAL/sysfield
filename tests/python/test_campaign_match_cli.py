from pathlib import Path
import sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))

import campaign
import lib


def test_campaign_up_creates_matches_before_open(monkeypatch, tmp_path):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: test-campaign\nteams:\n  - {id: red, name: Red}\n  - {id: blue, name: Blue}\nscenarios:\n  - L1-struts2\nmode: offensive\nmatches:\n  - {scenario: L1-struts2, red_team_id: red, blue_team_id: blue}\n")
    calls = []
    monkeypatch.setattr(lib, "Tee", lambda path: sys.stdout)
    monkeypatch.setattr(lib, "campaign_log_path", lambda cid: tmp_path / cid)
    monkeypatch.setattr(lib, "publish_scenario", lambda api, name: "revision-1")
    monkeypatch.setattr(lib, "build_campaign", lambda *args, **kwargs: calls.append("build"))
    monkeypatch.setattr(lib, "add_team", lambda *args: calls.append("team"))
    monkeypatch.setattr(lib, "create_match", lambda *args, **kwargs: calls.append(("match", kwargs)))
    monkeypatch.setattr(lib, "open_campaign", lambda *args: calls.append("open"))
    monkeypatch.setattr(lib, "wait_ready", lambda *args: [])
    campaign.cmd_up(type("Args", (), {"file": fixture, "api_url": "http://test", "timeout": 1})())
    assert calls == ["build", "team", "team", ("match", {"blue_team_id": "blue"}), "open"]


def test_wait_ready_ignores_queued_assignments(monkeypatch):
    monkeypatch.setattr(lib, "list_assignments", lambda *args: [
        {"assignment_id": "a", "active": True, "outcome": "ready", "phase": "ready"},
        {"assignment_id": "b", "active": False, "outcome": None, "phase": "gone"},
    ])
    assert len(lib.wait_ready("http://test", "campaign", 1)) == 2


def test_invalid_match_is_rejected_before_publication(tmp_path):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: test-campaign\nteams:\n  - {id: red, name: Red}\nscenarios:\n  - L1-struts2\nmode: adversarial\nmatches:\n  - {scenario: L1-struts2, red_team_id: red}\n")
    with pytest.raises(SystemExit, match="蓝队席位"):
        campaign.load_def(fixture)
