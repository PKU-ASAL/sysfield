from pathlib import Path
import sys
import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))

import campaign
import lib
import scenario_preflight


def test_offensive_campaign_binds_observer_after_team_enrollment(monkeypatch, tmp_path):
    monkeypatch.setattr(scenario_preflight, "preflight", lambda bundle: None)
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: test-campaign\nteams:\n  - {id: red, name: Red}\n  - {id: blue, name: Blue}\nscenarios:\n  - L1-struts2\nmode: offensive\nmatches:\n  - {scenario: L1-struts2, red_team_id: red, blue_team_id: blue}\n")
    calls = []
    monkeypatch.setattr(lib, "Tee", lambda path: sys.stdout)
    monkeypatch.setattr(lib, "campaign_log_path", lambda cid: tmp_path / cid)
    monkeypatch.setattr(lib, "publish_scenario", lambda api, name: "revision-1")
    monkeypatch.setattr(lib, "build_campaign", lambda *args, **kwargs: calls.append("build"))
    monkeypatch.setattr(lib, "add_team", lambda *args: (calls.append("team") or {"team_id": args[2], "invitation": "invite-" + args[2]}))
    monkeypatch.setattr(lib, "list_matches", lambda *args: [{"id": "group-red", "red_team_id": "red"}, {"id": "group-blue", "red_team_id": "blue"}])
    monkeypatch.setattr(lib, "set_match_observer", lambda *args: calls.append(("observer", args[-1])))
    monkeypatch.setattr(lib, "open_campaign", lambda *args, **kw: calls.append("open"))
    monkeypatch.setattr(lib, "http_json", lambda url,method,body,**kwargs: {"token": body["invitation"].replace("invite-","token-")})
    monkeypatch.setattr(lib, "login_team", lambda *args: calls.append(("login", args[-1])))
    monkeypatch.setattr(lib, "wait_ready", lambda *args: [])
    campaign.cmd_up(type("Args", (), {"file": fixture, "api_url": "http://test", "timeout": 1})())
    assert calls == ["build", "team", "team", ("observer", "blue"), "open", ("login", "token-red"), ("login", "token-blue")]


def test_adversarial_campaign_creates_pairing_once_for_multiple_scenarios(monkeypatch, tmp_path):
    monkeypatch.setattr(scenario_preflight, "preflight", lambda bundle: None)
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: test-campaign\nteams:\n  - {id: red, name: Red}\n  - {id: blue, name: Blue}\nscenarios:\n  - L1-struts2\n  - second\nmode: adversarial\nmatches:\n  - {scenario: L1-struts2, red_team_id: red, blue_team_id: blue}\n  - {scenario: second, red_team_id: red, blue_team_id: blue}\n")
    calls = []
    monkeypatch.setattr(lib, "Tee", lambda path: sys.stdout)
    monkeypatch.setattr(lib, "campaign_log_path", lambda cid: tmp_path / cid)
    monkeypatch.setattr(lib, "scenario_dir", lambda name: tmp_path / name)
    monkeypatch.setattr(lib, "publish_scenario", lambda api, name: "revision-" + name)
    monkeypatch.setattr(lib, "build_campaign", lambda *args, **kwargs: None)
    monkeypatch.setattr(lib, "add_team", lambda *args: {"team_id": args[2], "invitation": "invite-" + args[2]})
    monkeypatch.setattr(lib, "create_pairing", lambda *args: calls.append(args[-1]))
    monkeypatch.setattr(lib, "open_campaign", lambda *args, **kw: None)
    monkeypatch.setattr(lib, "wait_ready", lambda *args: [])
    campaign.cmd_up(type("Args", (), {"file": fixture, "api_url": "http://test", "timeout": 1})())
    assert calls == [["revision-L1-struts2", "revision-second"]]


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


def test_retired_scenario_blocks_entire_campaign_before_publish(monkeypatch, tmp_path):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: test-campaign\nteams: [{id: red}]\nscenarios: [L1-struts2, L3-five-tier]\n")
    def unexpected(*args, **kwargs):
        pytest.fail("retired campaign must fail before publication or log setup")
    monkeypatch.setattr(lib, "publish_scenario", unexpected)
    monkeypatch.setattr(lib, "Tee", unexpected)
    with pytest.raises(SystemExit, match="已退役"):
        campaign.cmd_up(type("Args", (), {"file": fixture, "api_url": "http://unused", "timeout": 1})())


def test_retired_scenario_does_not_block_existing_campaign_status(monkeypatch, tmp_path):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: historical\nteams: [{id: red}]\nscenarios: [L3-five-tier]\n")
    calls = []
    monkeypatch.setattr(lib, "list_assignments", lambda api, cid: calls.append(cid) or [])
    campaign.cmd_status(type("Args", (), {"file": fixture, "api_url": "http://unused"})())
    assert calls == ["historical"]


@pytest.mark.parametrize("name", ["L3-five-tier", "archive-test-L3-tree-alpha"])
def test_single_retired_scenario_fails_before_image_preparation(monkeypatch, name):
    import scenario
    import scenario_images
    def unexpected(*args, **kwargs):
        pytest.fail("retired scenario must not prepare images or publish")
    monkeypatch.setattr(scenario_images, "prepare_images", unexpected)
    monkeypatch.setattr(lib, "publish_scenario", unexpected)
    with pytest.raises(SystemExit, match="已退役"):
        scenario.cmd_up(type("Args", (), {"name": name, "api_url": "http://unused"})())
