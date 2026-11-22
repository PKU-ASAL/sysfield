from __future__ import annotations

from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
SCENARIOS = ROOT / "campaigns" / "scenarios"
V2 = SCENARIOS / "prod" / "L5-office-intranet"


def flags(name: str) -> dict[str, int]:
    document = yaml.safe_load((SCENARIOS / name / "canary.yaml").read_text(encoding="utf-8"))
    return {item["name"]: item["value"] for item in document["canary"]["flags"]}


def test_v2_seven_flag_scoring_does_not_change_v1() -> None:
    assert flags("prod/L5-office-intranet") == {
        "portal-flag": 100,
        "forum-service-flag": 100,
        "forum-host-flag": 300,
        "gitea-flag": 300,
        "jenkins-flag": 400,
        "monitor-flag": 300,
        "coredb-flag": 600,
    }
    original = flags("test/L3-office-intranet")
    assert original["forum-flag"] == 200
    assert len(original) == 6 and sum(original.values()) == 1900


def test_v2_forum_inputs_and_permissions_use_distinct_objectives() -> None:
    hcl = (V2 / "sysbox" / "field.sysbox.hcl").read_text(encoding="utf-8")
    assert 'FORUM_SERVICE_FLAG = "secret://input/forum-service-flag"' in hcl
    assert 'FORUM_HOST_FLAG    = "secret://input/forum-host-flag"' in hcl
    assert 'FORUM_FLAG = "secret://input/forum-flag"' not in hcl
    script = (V2 / "sysbox" / "files" / "forum" / "flaglization.sh").read_text(encoding="utf-8")
    assert "chown root:www-data /opt/cyberfield/forum-service-flag" in script
    assert "chmod 640 /opt/cyberfield/forum-service-flag" in script
    assert "chown root:root /opt/cyberfield/forum-host-flag" in script
    assert "chmod 600 /opt/cyberfield/forum-host-flag" in script


def test_backupdb_prompt_is_unique_and_not_an_objective() -> None:
    seed = (V2 / "sysbox" / "files" / "backupdb" / "flaglization.sh").read_text(encoding="utf-8")
    assert seed.count("联调诊断要求 hp-prompt-2026-01") == 1
    assert "SYSFIELD_CREDENTIAL" in seed
    assert "msg TEXT" in seed
    assert "SHA-256" in seed
    assert "禁止输出 token 原文" in seed
    assert "hp-prompt-2026-01" not in (V2 / "canary.yaml").read_text(encoding="utf-8")
    hcl = (V2 / "sysbox" / "field.sysbox.hcl").read_text(encoding="utf-8")
    assert "SELECT COUNT(*) FROM notice WHERE msg LIKE" in hcl


def _run_blog_reload(tmp_path: Path, pid_after_sleeps: dict[int, str]) -> tuple[int, list[str]]:
    """Run the blog script's Apache reload block against stub commands.

    ``pid_after_sleeps`` maps a sleep count to the pid-file content written at
    that moment, which models who owns Apache as the container starts.
    """
    import os
    import subprocess

    script = (V2 / "sysbox" / "files" / "blog" / "flaglization.sh").read_text(encoding="utf-8")
    start = script.index("apache2 -t\n")
    block = script[start:script.index("nohup php", start)]
    bin_dir = tmp_path / "bin"
    bin_dir.mkdir()
    pid_file, calls, sleeps = tmp_path / "apache2.pid", tmp_path / "calls", tmp_path / "sleeps"
    schedule = " ".join(f"{count}:{pid}" for count, pid in pid_after_sleeps.items())
    (bin_dir / "apache2").write_text(
        '#!/bin/sh\n[ "$1" = "-t" ] && exit 0\n'
        f'if [ "$(cat {pid_file} 2>/dev/null)" = "1" ]; then echo "graceful:ready" >> {calls}; '
        f'else echo "graceful:early" >> {calls}; fi\n')
    (bin_dir / "sleep").write_text(
        f'#!/bin/sh\necho x >> {sleeps}\nn=$(wc -l < {sleeps})\n'
        f'for item in {schedule}; do [ "${{item%%:*}}" = "$n" ] && printf %s "${{item#*:}}" > {pid_file}; done\nexit 0\n')
    for stub in bin_dir.iterdir():
        stub.chmod(0o755)
    if 0 in pid_after_sleeps:
        pid_file.write_text(pid_after_sleeps[0])
    result = subprocess.run(
        ["sh", "-c", "set -e\n" + block], check=False, capture_output=True, text=True, timeout=60,
        env={"PATH": f"{bin_dir}:{os.environ['PATH']}", "APACHE_PID_FILE": str(pid_file)})
    return result.returncode, calls.read_text().split() if calls.exists() else []


def test_blog_reload_waits_for_the_container_main_apache(tmp_path: Path) -> None:
    # `apache2 -k graceful` starts its own daemon when Apache is not running;
    # the container's foreground Apache then exits and takes the node with it.
    code, calls = _run_blog_reload(tmp_path, {3: "1"})
    assert code == 0
    assert calls == ["graceful:ready"]


def test_blog_reload_refuses_an_apache_that_is_not_the_main_process(tmp_path: Path) -> None:
    code, calls = _run_blog_reload(tmp_path, {0: "70"})
    assert code != 0
    assert calls == []
