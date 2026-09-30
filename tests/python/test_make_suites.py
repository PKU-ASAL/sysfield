from __future__ import annotations

import subprocess
import shlex
from pathlib import Path

import yaml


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


def test_module_suite_includes_e2e_harness_unit_tests() -> None:
    result = make_dry_run("SUITE=module")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/unit" in result.stdout


def test_ci_e2e_entrypoint_is_a_valid_make_target() -> None:
    config = yaml.safe_load((ROOT / ".gitea/workflows/test.yaml").read_text())
    job = config["jobs"]["e2e-platform"]
    step = next(step for step in job["steps"] if step.get("name") == "E2E platform")
    command = shlex.split(step["run"])
    assert command[0] == "make"
    result = subprocess.run(["make", "--dry-run", *command[1:]], cwd=ROOT, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr


def test_database_compose_function_supplies_state_for_every_command():
    text = (ROOT/'Makefile').read_text()
    function = text.split('compose() {',1)[1].split('};',1)[0]
    assert 'CYBERFIELD_DATA_DIR=' in function, 'port/down must resolve the same required variables as up'
