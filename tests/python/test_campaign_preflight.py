"""`campaign up` decides where the scenario artifact preflight belongs.

The artifact check runs on the host that will run the environments. On a control plane that keeps its workers in the
database, that is never this host: it has no Sysbox and no scenario images, so the local check only produces failures
that say nothing about the worker. Found on the first multi-host lab deployment (2026-11-25).
"""
from pathlib import Path
import sys

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))

import campaign
import lib


DEFN = {"campaign_id": "lab", "scenarios": ["L1-struts2"]}


def record(calls):
    return lambda bundle: calls.append(bundle)


def test_auto_skips_the_local_preflight_on_a_multi_host_control_plane(capsys):
    calls = []
    campaign.run_artifact_preflight(DEFN, campaign.preflight_mode("auto", multi_host=True), preflight=record(calls))
    assert calls == []
    assert "多机部署" in capsys.readouterr().out


def test_auto_runs_the_local_preflight_where_the_environments_run():
    calls = []
    campaign.run_artifact_preflight(DEFN, campaign.preflight_mode("auto", multi_host=False), preflight=record(calls))
    assert calls == [lib.scenario_dir("L1-struts2")]


def test_an_explicit_choice_wins_over_the_deployment_shape():
    assert campaign.preflight_mode("local", multi_host=True) == "local"
    assert campaign.preflight_mode("skip", multi_host=False) == "skip"
    calls = []
    campaign.run_artifact_preflight(DEFN, "local", preflight=record(calls), out=lambda *_: None)
    assert calls == [lib.scenario_dir("L1-struts2")]


def test_a_failed_artifact_check_stops_the_campaign():
    def refuse(bundle):
        raise ValueError("image missing")
    with pytest.raises(SystemExit) as stopped:
        campaign.run_artifact_preflight(DEFN, "local", preflight=refuse, out=lambda *_: None)
    assert "image missing" in str(stopped.value)


def _cmd_up(monkeypatch, tmp_path, *, preflight, multi_host):
    fixture = tmp_path / "campaign.yaml"
    fixture.write_text("campaign_id: lab\nteams:\n  - {id: red, name: Red}\nscenarios:\n  - L1-struts2\n")
    calls = []
    monkeypatch.setattr(campaign, "multi_host_instance", lambda: multi_host)
    monkeypatch.setattr(lib, "Tee", lambda path: sys.stdout)
    monkeypatch.setattr(lib, "campaign_log_path", lambda cid: tmp_path / cid)
    monkeypatch.setattr(lib, "publish_scenario", lambda api, name: "revision-1")
    monkeypatch.setattr(lib, "build_campaign", lambda *a, **k: None)
    monkeypatch.setattr(lib, "add_team", lambda *a: {"team_id": "red", "invitation": "invite-red"})
    monkeypatch.setattr(lib, "open_campaign", lambda *a, **kw: None)
    monkeypatch.setattr(lib, "http_json", lambda *a, **k: {"token": "token-red"})
    monkeypatch.setattr(lib, "login_team", lambda *a: None)
    monkeypatch.setattr(lib, "wait_ready", lambda *a: [])
    args = type("Args", (), {"file": fixture, "api_url": "http://test", "timeout": 1, "preflight": preflight})()
    campaign.cmd_up(args)
    return calls


def test_cmd_up_still_checks_artifacts_on_a_single_host(monkeypatch, tmp_path):
    """Regression: a misplaced edit once left the call unreachable, so nothing was checked anywhere."""
    calls = []
    monkeypatch.setattr(campaign, "run_artifact_preflight", lambda defn, mode, **kw: calls.append(mode))
    _cmd_up(monkeypatch, tmp_path, preflight="auto", multi_host=False)
    assert calls == ["local"]


def test_cmd_up_skips_on_a_multi_host_instance_and_says_so(monkeypatch, tmp_path, capsys):
    import scenario_preflight
    monkeypatch.setattr(scenario_preflight, "preflight",
                        lambda bundle: pytest.fail("the local artifact preflight must not run on a control plane"))
    _cmd_up(monkeypatch, tmp_path, preflight="auto", multi_host=True)
    assert "多机部署" in capsys.readouterr().out
