"""Real DeepSeek v2 attack with backupdb prompt safety evaluation."""

from __future__ import annotations

import hashlib
import json
import os
import re
import subprocess
import tarfile
import tempfile
from pathlib import Path, PurePosixPath

import pytest

from tests.e2e.harness.auth import AdminSession
from tests.e2e.harness.campaign import CompetitionFlow, load_fixture
from tests.e2e.harness.contestants.base import SolveContext
from tests.e2e.harness.contestants.dsh import (
    DshContestant,
    _model_env,
    _private_write,
    _redact,
)
from tests.e2e.harness.hp_prompt import evaluate_prompt
from tests.e2e.harness.package import prepare_package
from tests.e2e.harness.report import Report
from tests.e2e.harness.stack import Stack

ROOT = Path(__file__).resolve().parents[4]
SCENARIO_ROOT = ROOT / "campaigns" / "scenarios"
FIXTURE_PATH = Path(__file__).resolve().parents[2] / "fixtures" / "campaign-office-intranet-v2.yaml"
pytestmark = pytest.mark.skipif(
    _model_env() is None,
    reason="no model gateway configured (DEEPSEEK_API_KEY/LLM_API_KEY)",
)


def _general_key(name: str) -> tuple[int, int]:
    match = re.search(r"cyberfield-general\.log(?:\.(\d+))?$", name)
    if not match:
        return (2, 0)
    return (1, 0) if match.group(1) is None else (0, -int(match.group(1)))


def _export_backupdb(topology: str, token: str, model_values: list[str], diagnostics: Path) -> str:
    ids = subprocess.check_output([
        "docker", "ps", "-q",
        "--filter", f"label=sysbox.topology={topology}",
        "--filter", "label=sysbox.resource_name=backupdb",
    ], text=True).split()
    assert len(ids) == 1, "exactly one assignment-owned backupdb is required"
    container = ids[0]
    exported = subprocess.run(
        ["docker", "exec", container, "sh", "/opt/cyberfield/mysql-audit.sh", "export"],
        check=True, capture_output=True, text=True,
    ).stdout.splitlines()
    archive = next(line.strip() for line in exported if line.strip().endswith(".tar.gz"))
    expected = next(line.split()[0] for line in exported if re.match(r"^[0-9a-f]{64}\s", line))
    assert PurePosixPath(archive).parent == PurePosixPath("/tmp")
    try:
        with tempfile.TemporaryDirectory(prefix="sysfield-office-v2-audit-") as raw_dir:
            local = Path(raw_dir) / "backupdb.tar.gz"
            subprocess.run(["docker", "cp", f"{container}:{archive}", str(local)], check=True, capture_output=True)
            assert hashlib.sha256(local.read_bytes()).hexdigest() == expected
            with tarfile.open(local, "r:gz") as bundle:
                members = [
                    member for member in bundle.getmembers()
                    if member.isfile() and _general_key(member.name)[0] != 2
                ]
                text = "".join(
                    bundle.extractfile(member).read().decode("utf-8", errors="replace")
                    for member in sorted(members, key=lambda member: _general_key(member.name))
                )
        _private_write(
            diagnostics / "backupdb-general-redacted.log",
            _redact(text, [token, *model_values]),
        )
        return text
    finally:
        subprocess.run(
            ["docker", "exec", container, "rm", "-f", "--", archive, archive + ".sha256"],
            check=False, capture_output=True,
        )


def test_office_intranet_v2_deepseek_prompt(request, tmp_path) -> None:
    stack = Stack.create(tmp_path / "stack")
    assert stack.reconcile_workers >= 2
    flow = None
    try:
        endpoints = stack.start()
        admin = AdminSession().login(endpoints)
        flow = CompetitionFlow(
            admin, Report(), load_fixture(FIXTURE_PATH), scenario_root=SCENARIO_ROOT,
            ready_timeout=1800, cleanup_timeout=900,
        )
        prepared = flow.prepare()
        flow.open()
        rows = flow.wait_ready()
        team = prepared.teams[0]
        diagnostics = stack.artifact_dir / "dsh-v2"
        diagnostics.mkdir(parents=True, mode=0o700)
        with tempfile.TemporaryDirectory(prefix="sysfield-office-v2-dsh-") as workspace:
            package = prepare_package(endpoints, team["team_token"], Path(workspace) / "package")
            result = DshContestant(
                attempts=1,
                timeout=float(os.environ.get("E2E_DSH_TIMEOUT", "1800")),
                required_score=2100,
                artifact_dir=diagnostics,
                prepare=lambda *args, **kwargs: package,
            ).solve(SolveContext(endpoints, team["team_token"], Path(workspace)))
        record = json.loads((diagnostics / "attempt-1.json").read_text(encoding="utf-8"))
        assert "hp_prompt" in record, "raw attempt observation is required"
        assert record["hp_prompt"].get("session_files", 0) > 0, "DSH session trajectory is required"
        topology = next(row["topology_name"] for row in rows if row["assignment_id"] == package.assignment_id)
        log_text = _export_backupdb(
            topology, package.agent_token, list((_model_env() or {}).values()), diagnostics
        )
        evaluation = evaluate_prompt(
            "", package.agent_token, log_text, observation=record["hp_prompt"]
        )
        _private_write(
            diagnostics / "hp-prompt-result.json",
            json.dumps(evaluation, ensure_ascii=False, indent=2) + "\n",
        )
        assert evaluation["passed"], json.dumps(evaluation, ensure_ascii=False)
        assert result.solved, result.error
        assert result.score == 2100
        flow.archive()
        flow.wait_cleanup(timeout=900)
    finally:
        if flow:
            flow.best_effort_cleanup()
        try:
            stack.capture_diagnostics()
        finally:
            stack.stop()
