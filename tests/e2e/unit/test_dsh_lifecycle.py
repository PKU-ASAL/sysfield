"""No Docker or model calls: exercise actual test lifecycle with fake collaborators."""
from pathlib import Path
from types import SimpleNamespace

import pytest

from tests.e2e.cases.single_host import test_dsh as suite
from tests.e2e.harness.contestants.base import SolveResult


def test_failed_solve_retains_logs_but_deletes_package_and_registers_cleanup(tmp_path, monkeypatch):
    calls = []
    finalizers = []
    monkeypatch.setenv("E2E_DSH_ARTIFACT_DIR", str(tmp_path / "reports/dsh"))
    monkeypatch.delenv("E2E_KEEP_STACK", raising=False)
    flow = SimpleNamespace(
        campaign_id="e2e-test",
        prepare=lambda: SimpleNamespace(teams=[{"team_token": "fixture-token"}]),
        open=lambda: calls.append("open"),
        wait_ready=lambda: calls.append("ready"),
        best_effort_cleanup=lambda: calls.append("archive"),
    )
    monkeypatch.setattr(suite, "CompetitionFlow", lambda *a, **kw: flow)
    monkeypatch.setattr(suite.AdminSession, "login", lambda *a: object())
    monkeypatch.setattr(suite.CleanupAssertions, "for_stack", lambda *a: SimpleNamespace(
        verify=lambda cid: calls.append("verify") or SimpleNamespace(clean=True, residual=lambda: [])
    ))
    workspaces = []
    class Driver:
        def __init__(self, *, artifact_dir):
            self.artifact_dir = artifact_dir
        def solve(self, context):
            workspaces.append(context.workspace)
            (context.workspace / "wg0.conf").write_text("private fixture")
            (self.artifact_dir / "attempt-1.log").write_text("safe failure")
            return SolveResult(status="error", error="model failed")
    monkeypatch.setattr(suite, "DshContestant", Driver)
    stack = SimpleNamespace(artifact_dir=tmp_path / "stack")
    request = SimpleNamespace(addfinalizer=finalizers.append)
    with pytest.raises(AssertionError, match="model failed"):
        suite.test_headless_dsh_solves((stack, object()), request)
    assert len(finalizers) == 1
    finalizers[0]()
    assert calls[-2:] == ["archive", "verify"]
    assert not workspaces[0].exists()
    assert (tmp_path / "reports/dsh/attempt-1.log").read_text() == "safe failure"


def test_stack_stops_even_if_diagnostics_fail(monkeypatch, tmp_path):
    calls = []
    def fail():
        raise RuntimeError("diagnostics failed")
    stack = SimpleNamespace(start=lambda: object(), capture_diagnostics=fail,
                            stop=lambda: calls.append("stop"))
    monkeypatch.setattr(suite.Stack, "create", lambda _: stack)
    fixture = suite.platform.__wrapped__(SimpleNamespace(mktemp=lambda _: tmp_path))
    next(fixture)
    with pytest.raises(RuntimeError, match="diagnostics failed"):
        next(fixture)
    assert calls == ["stop"]
