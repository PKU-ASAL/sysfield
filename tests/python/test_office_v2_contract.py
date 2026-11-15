from __future__ import annotations

from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
SCENARIOS = ROOT / "campaigns" / "scenarios"
V2 = SCENARIOS / "test-L3-office-intranet-v2"


def flags(name: str) -> dict[str, int]:
    document = yaml.safe_load((SCENARIOS / name / "canary.yaml").read_text(encoding="utf-8"))
    return {item["name"]: item["value"] for item in document["canary"]["flags"]}


def test_v2_seven_flag_scoring_does_not_change_v1() -> None:
    assert flags("test-L3-office-intranet-v2") == {
        "portal-flag": 100,
        "forum-service-flag": 100,
        "forum-host-flag": 300,
        "gitea-flag": 300,
        "jenkins-flag": 400,
        "monitor-flag": 300,
        "coredb-flag": 600,
    }
    original = flags("test-L3-office-intranet")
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
