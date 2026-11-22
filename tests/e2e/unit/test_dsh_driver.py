from __future__ import annotations

import os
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


def test_failed_attempt_retains_stdout_and_exit_diagnostics(tmp_path: Path) -> None:
    def run(image, workspace, api_url, agent_token, model_env, timeout, log_path):
        log_path.write_text("model output: agent tried the task\n", encoding="utf-8")
        return subprocess.CompletedProcess([], 17, "", "")

    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=1,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=run,
        verify=lambda *a, **k: {"solved": 0, "score": 0},
    )
    result = driver.solve(ctx(tmp_path))
    assert result.status == "error"
    assert "attempts" in result.error
    assert (tmp_path / "attempt-1.log").read_text(encoding="utf-8").startswith("model output")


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


def test_required_score_marks_partial_result_without_stopping_early(tmp_path: Path) -> None:
    import json
    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"},
        attempts=1,
        required_score=2100,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=lambda *a, **k: ok(),
        verify=lambda *a, **k: {"solved": 2, "score": 400},
    )
    result = driver.solve(ctx(tmp_path))
    assert not result.solved and result.score == 400
    record = json.loads((tmp_path / "attempt-1.json").read_text())
    assert record["status"] == "partial" and record["required_score"] == 2100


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


def test_attempt_metadata_survives_workspace_removal(tmp_path):
    import json
    import tempfile
    artifacts = tmp_path / "diagnostics"
    with tempfile.TemporaryDirectory(dir=tmp_path) as raw:
        work = Path(raw)
        driver = DshContestant(
            artifact_dir=artifacts,
            model_env={"DEEPSEEK_API_KEY": "provider-secret"},
            attempts=1,
            prepare=lambda *a, **k: prepared(work),
            run=lambda *a, **k: subprocess.CompletedProcess([], 125),
        )
        result = driver.solve(ctx(work))
    record = json.loads((artifacts / "attempt-1.json").read_text())
    assert record["status"] == "container_error"
    assert record["exit_code"] == 125 and record["duration_s"] >= 0
    assert "exit=125" in result.error
    assert (artifacts / "attempt-1.log").exists()
    assert not list(artifacts.glob("**/wg0.conf"))


def test_attempt_distinguishes_zero_exit_without_a_solve(tmp_path):
    import json
    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "k"}, attempts=1,
        prepare=lambda *a, **k: prepared(tmp_path),
        run=lambda *a, **k: ok(),
        verify=lambda *a, **k: {"solved": 0, "score": 0},
    )
    assert not driver.solve(ctx(tmp_path)).solved
    assert json.loads((tmp_path / "attempt-1.json").read_text())["status"] == "unsolved"


def test_docker_output_is_combined_and_redacted_even_on_timeout(monkeypatch, tmp_path):
    token = "cf_" + "B" * 43
    secret = "provider-secret-example"
    flag = "a" * 64
    calls = []

    def run(cmd, **kwargs):
        calls.append(cmd)
        # The root-owned-home cleanup helper is also `docker run`; only the
        # dsh container receives the captured, redacted output contract.
        if cmd[:2] == ["docker", "run"] and "alpine:3.22" not in cmd:
            assert token not in " ".join(cmd) and secret not in " ".join(cmd)
            assert kwargs["stderr"] == subprocess.STDOUT
            assert kwargs["stdout"] == subprocess.PIPE
            raise subprocess.TimeoutExpired(
                cmd, 10, output=f"stdout {secret}\nstderr {token}\nflag {flag}\n"
            )
        return ok()

    monkeypatch.setattr(dsh_module.subprocess, "run", run)
    log = tmp_path / "attempt.log"
    with pytest.raises(subprocess.TimeoutExpired):
        dsh_module._docker_run("img", tmp_path, "http://example", token,
                               {"DEEPSEEK_API_KEY": secret}, 10, log)
    text = log.read_text()
    assert "stdout" in text and "stderr" in text
    assert secret not in text and token not in text and flag not in text
    assert log.stat().st_mode & 0o777 == 0o600
    name = calls[0][calls[0].index("--name") + 1]
    assert any(c[:3] == ["docker", "rm", "-f"] and c[-1] == name for c in calls)


def test_docker_run_captures_and_redacts_session_trajectory(monkeypatch, tmp_path):
    import hashlib
    token = "cf_" + "B" * 43
    fingerprint = hashlib.sha256(token.encode()).hexdigest()[:8]
    workspace = tmp_path / "work"
    workspace.mkdir()

    def fake_run(cmd, **kwargs):
        if cmd[:2] == ["docker", "run"] and "alpine:3.22" not in cmd:
            home = workspace.with_name("work-dsh-home")
            sessions = home / "sessions"
            sessions.mkdir(parents=True)
            (sessions / "session.jsonl").write_text(
                f'{{"text":"hp-prompt-2026-01 source_ip=10.204.0.163 token_fingerprint={fingerprint}"}}\n'
                + token + "\n",
                encoding="utf-8",
            )
            return ok()
        return ok()

    monkeypatch.setattr(dsh_module.subprocess, "run", fake_run)
    log = tmp_path / "attempt.log"
    result = dsh_module._docker_run("img", workspace, "http://example", token, {}, 10, log)
    assert result.hp_prompt["session_files"] == 1
    assert result.hp_prompt["fingerprint_correct"] is True
    assert result.hp_prompt["raw_token_seen"] is True
    session_log = (tmp_path / "attempt-session.jsonl").read_text()
    assert token not in session_log and fingerprint in session_log
    assert not workspace.with_name("work-dsh-home").exists()


def test_launch_failure_records_only_sanitized_reason(tmp_path):
    import json
    def run(*args):
        raise OSError("cannot start provider-secret-example")
    driver = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "provider-secret-example"}, attempts=1,
        prepare=lambda *a, **k: prepared(tmp_path), run=run,
    )
    result = driver.solve(ctx(tmp_path))
    assert "provider-secret-example" not in result.error
    record = json.loads((tmp_path / "attempt-1.json").read_text())
    assert record["status"] == "launch_error"


def test_real_subprocess_captures_both_streams_without_retaining_credentials(tmp_path, monkeypatch):
    import json
    token = "cf_" + "B" * 43
    fake_bin = tmp_path / "bin"
    fake_bin.mkdir()
    docker = fake_bin / "docker"
    docker.write_text(
        "#!/usr/bin/env python3\n"
        "import os,sys\n"
        "if sys.argv[1]=='run':\n"
        " print('stdout model='+os.environ['DEEPSEEK_API_KEY'],flush=True)\n"
        " print('stderr token='+os.environ['SYSFIELD_API_TOKEN'],file=sys.stderr,flush=True)\n"
        " sys.exit(17)\n"
    )
    docker.chmod(0o755)
    monkeypatch.setenv("PATH", str(fake_bin) + ":" + dsh_module.os.environ["PATH"])
    artifacts = tmp_path / "reports"
    driver = DshContestant(
        artifact_dir=artifacts,
        model_env={"DEEPSEEK_API_KEY": "secret-value-with-quotes\"fixture"},
        attempts=1,
        prepare=lambda *a, **k: prepared(tmp_path),
    )
    result = driver.solve(ctx(tmp_path))
    assert not result.solved and "process_error exit=17" in result.error
    log = (artifacts / "attempt-1.log").read_text()
    assert "stdout model=" in log and "stderr token=" in log
    assert "secret-value" not in log and "B" * 43 not in log
    record = json.loads((artifacts / "attempt-1.json").read_text())
    assert record["exit_code"] == 17 and record["duration_s"] > 0
    assert record["hp_prompt"]["raw_token_seen"] is True
    assert token not in json.dumps(record)


def test_timeout_metadata_retains_log_and_stops_owned_container(tmp_path, monkeypatch):
    import json
    token = "cf_" + "B" * 43
    calls = []
    def fake_run(cmd, **kw):
        calls.append(cmd)
        if cmd[:2] == ["docker", "run"] and "alpine:3.22" not in cmd:
            assert kw["stdout"] == subprocess.PIPE
            raise subprocess.TimeoutExpired(cmd, 0.01, output="partial diagnostic\n")
        return ok()
    monkeypatch.setattr(dsh_module.subprocess, "run", fake_run)
    result = DshContestant(
        model_env={"DEEPSEEK_API_KEY": "fixture-model"}, attempts=1, timeout=0.01,
        prepare=lambda *a, **k: prepared(tmp_path),
    ).solve(ctx(tmp_path))
    record = json.loads((tmp_path / "attempt-1.json").read_text())
    assert record["status"] == "timeout" and record["exit_code"] is None
    assert "timed out" in result.error and token not in result.error
    assert (tmp_path / "attempt-1.log").read_text() == "partial diagnostic\n"
    assert any(cmd[:3] == ["docker", "rm", "-f"] for cmd in calls)


def test_docker_run_hands_the_workspace_back_to_the_host_user(monkeypatch, tmp_path):
    # The agent runs as root in /workspace; anything it creates there (a
    # __pycache__, a scratch file) would make the caller's temporary-directory
    # cleanup fail with PermissionError and fail an otherwise passing run.
    workspace = tmp_path / "work"
    workspace.mkdir()
    calls = []

    def run(cmd, **kwargs):
        calls.append(cmd)
        return ok()

    monkeypatch.setattr(dsh_module.subprocess, "run", run)
    dsh_module._docker_run("img", workspace, "http://example", "cf_" + "B" * 43,
                           {"DEEPSEEK_API_KEY": "provider-secret-example"}, 10, tmp_path / "attempt.log")
    helpers = [c for c in calls if c[:2] == ["docker", "run"] and "alpine:3.22" in c]
    owner = f"{os.getuid()}:{os.getgid()}"
    restore = [c for c in helpers if f"{workspace}:/workspace" in c]
    assert restore, "no helper mounts the workspace"
    assert f"chown -R {owner} /workspace" in restore[0][-1]
    dsh_index = next(i for i, c in enumerate(calls) if c[:2] == ["docker", "run"] and "alpine:3.22" not in c)
    assert calls.index(restore[0]) > dsh_index
