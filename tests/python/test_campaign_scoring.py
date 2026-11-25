"""The CLI opens campaigns with the same scoring default as the admin console.

The console's open dialog starts on locked exponential decay (floor 90%, half-life 5 teams); the API keeps fixed
scoring only when a client says nothing, for old clients. `campaign up` used to say nothing, so CLI-made campaigns
silently differed from console-made ones (found on 2026-11-25: two teams solving minutes apart both scored 100).
"""
from pathlib import Path
import sys

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))

import campaign
import lib


def test_lib_sends_the_console_default_and_lets_a_caller_override_it(monkeypatch):
    sent = []
    monkeypatch.setattr(lib, "http_json", lambda url, method, body, **kw: sent.append((url, body)))
    lib.open_campaign("http://api", "lab")
    assert sent[-1][1] == {"scoring_policy": {"mode": "locked_exponential", "minimum_percent": 90,
                                              "half_life_teams": 5}}
    lib.open_campaign("http://api", "lab", scoring_policy={"mode": "fixed", "minimum_percent": 0,
                                                           "half_life_teams": 0})
    assert sent[-1][1]["scoring_policy"]["mode"] == "fixed"


def test_the_yaml_can_choose_fixed_or_decay_and_defaults_to_decay():
    assert campaign.scoring_policy_from({}) == {"mode": "locked_exponential", "minimum_percent": 90,
                                                "half_life_teams": 5}
    assert campaign.scoring_policy_from({"scoring_policy": "fixed"}) == {"mode": "fixed", "minimum_percent": 0,
                                                                         "half_life_teams": 0}
    assert campaign.scoring_policy_from({"scoring_policy": {"minimum_percent": 50, "half_life_teams": 2}}) == {
        "mode": "locked_exponential", "minimum_percent": 50, "half_life_teams": 2}


@pytest.mark.parametrize("bad", ["decreasing", {"minimum_percent": 120}, {"mode": "fixed", "minimum_percent": 10}])
def test_an_invalid_policy_is_refused_before_anything_is_created(bad):
    with pytest.raises(SystemExit, match="scoring_policy"):
        campaign.scoring_policy_from({"scoring_policy": bad})


def test_cmd_up_opens_with_the_policy_from_the_yaml(monkeypatch, tmp_path):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: lab\nteams:\n  - {id: red, name: Red}\nscenarios:\n  - L1-struts2\n"
                       "scoring_policy:\n  minimum_percent: 50\n  half_life_teams: 2\n")
    opened = []
    import scenario_preflight
    monkeypatch.setattr(scenario_preflight, "preflight", lambda bundle: None)
    monkeypatch.setattr(lib, "Tee", lambda path: sys.stdout)
    monkeypatch.setattr(lib, "campaign_log_path", lambda cid: tmp_path / cid)
    monkeypatch.setattr(lib, "publish_scenario", lambda api, name: "revision-1")
    monkeypatch.setattr(lib, "build_campaign", lambda *a, **k: None)
    monkeypatch.setattr(lib, "add_team", lambda *a: {"team_id": "red", "invitation": "invite-red"})
    monkeypatch.setattr(lib, "open_campaign", lambda api, cid, **kw: opened.append(kw.get("scoring_policy")))
    monkeypatch.setattr(lib, "http_json", lambda *a, **k: {"token": "token-red"})
    monkeypatch.setattr(lib, "login_team", lambda *a: None)
    monkeypatch.setattr(lib, "wait_ready", lambda *a: [])
    campaign.cmd_up(type("Args", (), {"file": fixture, "api_url": "http://test", "timeout": 1, "preflight": "auto"})())
    assert opened == [{"mode": "locked_exponential", "minimum_percent": 50, "half_life_teams": 2}]
