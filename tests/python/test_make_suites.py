from __future__ import annotations

import subprocess
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]


def make_dry_run(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["make", "--no-print-directory", "--dry-run", "test", *args],
        cwd=ROOT,
        text=True,
        capture_output=True,
    )


def test_unit_suite_selects_only_unit_command() -> None:
    result = make_dry_run("SUITE=unit")
    assert result.returncode == 0, result.stderr
    assert "go test ./..." in result.stdout
    assert "docker compose" not in result.stdout
    assert "pytest tests/e2e" not in result.stdout


def test_allinone_suite_selects_renamed_e2e_module() -> None:
    result = make_dry_run("SUITE=e2e-allinone")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/test_allinone.py" in result.stdout
    assert "test_platform.py" not in result.stdout


def test_live_suite_selects_live_module() -> None:
    result = make_dry_run("SUITE=e2e-live")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/test_live.py" in result.stdout


def test_unknown_suite_fails_with_legal_values() -> None:
    result = make_dry_run("SUITE=not-a-suite")
    assert result.returncode != 0
    output = result.stdout + result.stderr
    assert "e2e-allinone" in output
    assert "e2e-live" in output
