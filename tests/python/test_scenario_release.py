import importlib.util
from pathlib import Path
import sys
import pytest

SCRIPTS = Path(__file__).resolve().parents[2] / "scripts"
sys.path.insert(0, str(SCRIPTS))
import campaign
import lib


def test_release_rules_resolve_revisions(monkeypatch):
    calls = []
    monkeypatch.setattr(lib, "http_json", lambda *a, **kw: calls.append((a, kw)) or {"campaign_id": "test"})
    lib.build_campaign("http://unused", "test", [], {"A": "rev-a", "B": "rev-b"},
                       release_rules={"B": {"mode": "auto", "prerequisites": ["A"]}})
    body = calls[0][0][2]
    assert "release" not in body["scenarios"][0]
    assert body["scenarios"][1]["release"] == {"mode": "auto", "prerequisite_revision_ids": ["rev-a"]}


def test_waiting_for_release_is_not_ready_timeout(monkeypatch):
    rows = [{"assignment_id": "a", "active": False, "release": {"available": False}}]
    monkeypatch.setattr(lib, "list_assignments", lambda *a: rows)
    monkeypatch.setattr(lib.time, "sleep", lambda *a: pytest.fail("must not wait for an intentionally closed environment"))
    assert lib.wait_ready("http://unused", "test", 1) == rows
    assert not lib.waiting_for_release([])
    assert not lib.waiting_for_release([{"active": False}])


@pytest.mark.parametrize("rules", ["[]", "{B: {prerequisites: [missing]}}", "{B: {mode: unknown}}", "{B: {prerequisites: [B]}}"])
def test_bad_rules_rejected_before_publishing(tmp_path, rules):
    file = tmp_path / "campaign.yaml"
    file.write_text("campaign_id: test\nteams: [{id: red}]\nscenarios: [A, B]\nrelease_rules: " + rules + "\n")
    with pytest.raises(SystemExit):
        campaign.load_def(file)
