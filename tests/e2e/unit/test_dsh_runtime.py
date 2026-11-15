from __future__ import annotations

import os
import subprocess
from pathlib import Path


ROOT = Path(__file__).resolve().parents[3]
RUNNER = ROOT / "deploy" / "tools" / "dsh" / "headless" / "run.sh"


def run_headless(workspace: Path, **environment: str) -> subprocess.CompletedProcess[str]:
    env = os.environ.copy()
    env.update(
        {
            "DSH_WORKSPACE": str(workspace),
            "DSH_HOME": str(workspace / ".dsh"),
            "SYSFIELD_API_TOKEN": "cf_test_secret",
            "DEEPSEEK_API_KEY": "test-model-key",
            "DSH_BIN": "/bin/true",
        }
    )
    env.update(environment)
    return subprocess.run(
        ["bash", str(RUNNER), "solve the assignment"],
        env=env,
        text=True,
        capture_output=True,
        check=False,
    )


def test_headless_requires_package_files(tmp_path: Path) -> None:
    result = run_headless(tmp_path)
    assert result.returncode != 0
    assert "AGENTS.md" in result.stderr
    assert "cf_test_secret" not in result.stderr


def test_headless_requires_model_credentials(tmp_path: Path) -> None:
    (tmp_path / "AGENTS.md").write_text("task", encoding="utf-8")
    (tmp_path / "wg0.conf").write_text("[Interface]", encoding="utf-8")
    result = run_headless(tmp_path, DEEPSEEK_API_KEY="", LLM_API_KEY="")
    assert result.returncode != 0
    assert "模型凭据" in result.stderr


def test_headless_requires_assignment_token(tmp_path: Path) -> None:
    (tmp_path / "AGENTS.md").write_text("task", encoding="utf-8")
    (tmp_path / "wg0.conf").write_text("[Interface]", encoding="utf-8")
    result = run_headless(tmp_path, SYSFIELD_API_TOKEN="")
    assert result.returncode != 0
    assert "SYSFIELD_API_TOKEN" in result.stderr
