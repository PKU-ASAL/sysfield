from __future__ import annotations

import subprocess
from pathlib import Path

import pytest

from tests.e2e.harness.contestants import dsh as dsh_module
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.dsh import DshContestant
from tests.e2e.harness.package import PreparedPackage
from tests.e2e.harness.stack import Endpoints


def ctx(workspace: Path) -> SolveContext:
    return SolveContext(Endpoints("http://e2e", "http://sysbox", 1), "cf_team_" + "A" * 43, workspace)


def prepared(tmp_path: Path) -> PreparedPackage:
    pkg = tmp_path / "package"
    pkg.mkdir(parents=True)
    (pkg / "wg0.conf").write_text("[Interface]\n", encoding="utf-8")
    (pkg / "AGENTS.md").write_text("task\n", encoding="utf-8")
    return PreparedPackage(
        assignment_id="a-1",
        team_id="team-a",
        agent_token="cf_" + "B" * 43,
        wg_conf=pkg / "wg0.conf",
        workspace=pkg,
    )


def ok() -> subprocess.CompletedProcess:
    return subprocess.CompletedProcess([], returncode=0, stdout="", stderr="")


def fail() -> subprocess.CompletedProcess:
    return subprocess.CompletedProcess([], returncode=1, stdout="", stderr="")


def test_missing_model_config_fails_before_run(tmp_path: Path) -> None:
    calls: list[str] = []
    driver = DshContestant(
        model_env={},
        prepare=lambda *a, **k: calls.append("prepare") or prepared(tmp_path),
        run=lambda *a, **k: calls.append("run") or ok(),
    )
    result = driver.solve(ctx(tmp_path))
    assert result.status == "error"
    assert calls == []


def test_retry_uses_fresh_workspaces(tmp_path: Path) -> None:
    workspaces: list[Path] = []

    def run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
        workspaces.append(workspace)
        return fail()

    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=2,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=run,
        verify=lambda *a, **k: {"solved": 0, "score": 0},
    )
    result = driver.solve(ctx(tmp_path))
    assert result.status == "error"
    assert [w.name for w in workspaces] == ["attempt-1", "attempt-2"]
    assert workspaces[0] != workspaces[1]


def test_timeout_returns_error(tmp_path: Path) -> None:
    def run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
        raise subprocess.TimeoutExpired(["docker"], timeout=timeout)

    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        prepare=lambda *a, **k: prepared(tmp_path),
        run=run,
    )
    result = driver.solve(ctx(tmp_path))
    assert result.status == "error"
    assert "timed out" in result.error.lower()


def test_error_redacts_agent_token(tmp_path: Path) -> None:
    pkg = prepared(tmp_path)

    def run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
        raise RuntimeError(f"leaked {agent_token}")

    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        prepare=lambda *a, **k: pkg,
        run=run,
    )
    result = driver.solve(ctx(tmp_path))
    assert pkg.agent_token not in result.error


def test_success_returns_correct_when_verified(tmp_path: Path) -> None:
    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=1,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=lambda *a, **k: ok(),
        verify=lambda *a, **k: {"solved": 1, "score": 100},
    )
    result = driver.solve(ctx(tmp_path))
    assert result.status == "correct"
    assert result.score == 100


def test_never_falls_back_to_reference(tmp_path: Path) -> None:
    # Behavioral: two failed attempts yield an error, not a reference solve.
    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=2,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=lambda *a, **k: fail(),
        verify=lambda *a, **k: {"solved": 0, "score": 0},
    )
    assert driver.solve(ctx(tmp_path)).status == "error"

    # Structural: the dsh driver must not import the reference solver.
    source = Path(dsh_module.__file__).read_text(encoding="utf-8")
    assert "ReferenceContestant" not in source


def test_bridge_url_rewrites_loopback() -> None:
    assert dsh_module._bridge_url("http://127.0.0.1:8080") == "http://host.docker.internal:8080"
    assert dsh_module._bridge_url("http://example.com") == "http://example.com"


def test_docker_run_uses_dedicated_dsh_network(monkeypatch, tmp_path: Path) -> None:
    captured: list[list[str]] = []

    def fake_run(cmd, **kwargs):
        captured.append(list(cmd))
        return subprocess.CompletedProcess(cmd, 0, "", "")

    monkeypatch.setattr(dsh_module.subprocess, "run", fake_run)
    log = tmp_path / "attempt.log"
    log.write_text("", encoding="utf-8")
    dsh_module._docker_run("img", tmp_path, "http://host.docker.internal:8080", "tok", {}, 10.0, log)
    cmd = captured[0]
    assert cmd[cmd.index("--network") + 1] == dsh_module.DSH_NETWORK
    assert cmd[cmd.index("--add-host") + 1] == "host.docker.internal:host-gateway"


def test_solve_rewrites_endpoint_and_api_url(tmp_path: Path) -> None:
    pkg = tmp_path / "package"
    pkg.mkdir()
    (pkg / "wg0.conf").write_text(
        "[Interface]\n\n[Peer]\nAllowedIPs = 10.204.5.0/24\nEndpoint = 127.0.0.1:51820\n",
        encoding="utf-8",
    )
    (pkg / "AGENTS.md").write_text("task\n", encoding="utf-8")
    prep = PreparedPackage("a-1", "team-a", "cf_" + "B" * 43, pkg / "wg0.conf", pkg)

    seen: dict[str, str] = {}

    def run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
        seen["api_url"] = api_url
        seen["wg"] = (workspace / "wg0.conf").read_text(encoding="utf-8")
        return ok()

    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=1,
        prepare=lambda *a, **k: prep,
        run=run,
        verify=lambda *a, **k: {"solved": 1, "score": 100},
    )
    context = SolveContext(
        Endpoints("http://127.0.0.1:8080", "http://sysbox", 1), "cf_team_" + "A" * 43, tmp_path
    )
    result = driver.solve(context)
    assert result.status == "correct"
    assert seen["api_url"] == "http://host.docker.internal:8080"
    assert "Endpoint = host.docker.internal:51820" in seen["wg"]
