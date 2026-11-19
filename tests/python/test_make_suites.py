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


def test_help_is_grouped_and_hides_duplicate_dev_alias() -> None:
    result = subprocess.run(["make", "--no-print-directory", "help"], cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    for section in ("快速开始", "镜像与部署", "日常运维", "比赛与赛题", "本地开发与验证", "端到端验收"):
        assert section in result.stdout
    assert "bootstrap" in result.stdout
    assert "e2e-closed-loop" in result.stdout
    assert "dev-match" not in result.stdout


def test_bootstrap_target_runs_the_single_cli_entrypoint() -> None:
    result = subprocess.run(["make", "--no-print-directory", "--dry-run", "bootstrap",
                             "PROJECT=demo", f"ENV_FILE={ROOT / 'tests/e2e/env/e2e.env'}", "NO_PULL=1"],
                            cwd=ROOT, text=True, capture_output=True)
    assert result.returncode == 0, result.stderr
    assert "./sysfield sysbox bootstrap" in result.stdout
    assert "--no-pull" in result.stdout


def test_unit_suite_selects_only_unit_command() -> None:
    result = make_dry_run("SUITE=unit")
    assert result.returncode == 0, result.stderr
    assert "go test ./..." in result.stdout
    assert "docker compose" not in result.stdout
    assert "pytest tests/e2e" not in result.stdout


def test_flow_suite_selects_flow_module() -> None:
    result = make_dry_run("SUITE=e2e-flow")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/cases/single_host/test_flow.py" in result.stdout


def test_access_suite_selects_access_module() -> None:
    result = make_dry_run("SUITE=e2e-access")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/cases/single_host/test_access.py" in result.stdout


def test_live_suite_selects_live_module() -> None:
    result = make_dry_run("SUITE=e2e-live")
    assert result.returncode == 0, result.stderr
    assert "scripts/test-e2e-live.sh" in result.stdout


def test_unknown_suite_fails_with_legal_values() -> None:
    result = make_dry_run("SUITE=not-a-suite")
    assert result.returncode != 0
    output = result.stdout + result.stderr
    assert "e2e-flow" in output
    assert "e2e-live" in output


def test_module_suite_includes_e2e_harness_unit_tests() -> None:
    result = make_dry_run("SUITE=module")
    assert result.returncode == 0, result.stderr
    assert "tests/e2e/unit" in result.stdout


def test_ci_e2e_entrypoint_is_a_valid_make_target() -> None:
    config = yaml.safe_load((ROOT / ".gitea/workflows/test.yaml").read_text())
    job = config["jobs"]["e2e-platform"]
    step = next(step for step in job["steps"] if step.get("name") == "E2E flow")
    command = shlex.split(step["run"])
    assert command[0] == "make"
    result = subprocess.run(["make", "--dry-run", *command[1:]], cwd=ROOT, capture_output=True, text=True)
    assert result.returncode == 0, result.stderr


def test_database_compose_function_supplies_state_for_every_command():
    text = (ROOT/'Makefile').read_text()
    function = text.split('compose() {',1)[1].split('};',1)[0]
    assert 'SYSFIELD_DATA_DIR=' in function, 'port/down must resolve the same required variables as up'


def test_observability_suite_has_an_explicit_entrypoint():
    result=make_dry_run('SUITE=e2e-observability')
    assert result.returncode==0,result.stderr
    assert 'tests/e2e/cases/single_host/test_observability.py' in result.stdout


def test_observability_ci_runs_after_core_e2e_on_the_same_job():
    config=yaml.safe_load((ROOT/'.gitea/workflows/test.yaml').read_text())
    steps=config['jobs']['e2e-platform']['steps']
    core=next(i for i,s in enumerate(steps) if s.get('name')=='E2E flow')
    observer=next((i for i,s in enumerate(steps) if s.get('name')=='E2E observability'),None)
    assert observer is not None, 'real observer coverage must be a CI entrypoint'
    assert observer>core
    assert 'SUITE=e2e-observability' in steps[observer]['run']


def test_all_suite_serializes_host_mutating_tests_even_with_parallel_make(tmp_path):
    probe=tmp_path/'probe.py'
    lock=tmp_path/'host.lock'
    probe.write_text('import pathlib,time\np=pathlib.Path('+repr(str(lock))+')\nwith p.open("x"):\n time.sleep(0.3)\np.unlink()\n')
    substitutes=tmp_path/'substitutes.mk'
    content=''
    for target in ('test-unit','test-db','test-module','test-browser','e2e-flow','e2e-access','e2e-observability','e2e-recovery'):
        command='python3 '+shlex.quote(str(probe)) if target.startswith('e2e-') else 'true'
        content+=f'{target}:\n\t@{command}\n'
    substitutes.write_text(content)
    result=subprocess.run(['make','--no-print-directory','-f',str(ROOT/'Makefile'),'-f',str(substitutes),'-j4','test','SUITE=all'],cwd=ROOT,capture_output=True,text=True)
    assert result.returncode==0,result.stderr

def test_recovery_suite_has_explicit_entrypoint():
    result=make_dry_run('SUITE=e2e-recovery')
    assert result.returncode==0,result.stderr
    assert 'tests/e2e/cases/single_host/test_recovery.py' in result.stdout


def test_recovery_ci_is_serial_after_observability():
    config=yaml.safe_load((ROOT/'.gitea/workflows/test.yaml').read_text())
    steps=config['jobs']['e2e-platform']['steps']
    observer=next(i for i,s in enumerate(steps) if s.get('name')=='E2E observability')
    recovery=next((i for i,s in enumerate(steps) if s.get('name')=='E2E recovery'),None)
    assert recovery is not None
    assert recovery>observer
    assert 'SUITE=e2e-recovery' in steps[recovery]['run']


def test_resource_execution_suite_configures_workers_without_mode():
    selected = make_dry_run('SUITE=e2e-resource-execution', 'SYSBOX_IMAGE=sysbox:verified')
    assert selected.returncode == 0, selected.stderr
    assert 'E2E_RECONCILE_WORKERS="4"' in selected.stdout
    assert 'E2E_RESOURCE_EXECUTION' not in selected.stdout
    assert 'test_resource_execution.py' in selected.stdout
    # Recursive make recipes execute even under -n; exclude the Docker fixture.
    default = make_dry_run('SUITE=all', '-o', 'test-db')
    assert default.returncode == 0
    assert 'E2E_RESOURCE_EXECUTION' not in default.stdout


def test_closed_loop_suite_selects_its_module_and_requires_an_image():
    result = make_dry_run('SUITE=e2e-closed-loop', 'SYSBOX_IMAGE=sysbox:verified')
    assert result.returncode == 0, result.stderr
    assert 'tests/e2e/cases/single_host/test_closed_loop.py' in result.stdout
    assert 'E2E_RECONCILE_WORKERS="4"' in result.stdout
    assert 'SYSBOX_IMAGE' in result.stdout


def test_boundaries_suite_selects_its_module_and_requires_an_image():
    result = make_dry_run('SUITE=e2e-boundaries', 'SYSBOX_IMAGE=sysbox:verified')
    assert result.returncode == 0, result.stderr
    assert 'tests/e2e/cases/single_host/test_boundaries.py' in result.stdout
    assert 'E2E_RECONCILE_WORKERS="4"' in result.stdout
    assert 'SYSBOX_IMAGE' in result.stdout
