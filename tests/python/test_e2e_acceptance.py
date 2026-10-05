"""Launcher tests use fake processes/API clients, never Docker or a live endpoint."""
from pathlib import Path
import importlib
import json
import sys

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))


def launcher():
    assert (ROOT / "scripts/e2e_acceptance.py").exists(), "one-command E2E launcher is missing"
    return importlib.import_module("e2e_acceptance")


def test_env_file_is_data_not_shell_and_relative_files_use_its_directory(tmp_path):
    config = tmp_path / "test.env"
    config.write_text('LLM_API_KEY="literal-$(touch never)"\nE2E_TOKEN_FILE=token\n')
    values = launcher().read_config(config)
    assert values["LLM_API_KEY"] == "literal-$(touch never)"
    assert values["E2E_TOKEN_FILE"] == str(tmp_path / "token")
    assert not (tmp_path / "never").exists()


def test_dsh_fails_for_missing_model_key_before_running_anything():
    with pytest.raises(ValueError, match="模型"):
        launcher().settings("dsh", {})


def test_live_requires_explicit_target_and_token_file():
    with pytest.raises(ValueError, match="E2E_BASE_URL"):
        launcher().settings("live", {})
    with pytest.raises(ValueError, match="E2E_TOKEN_FILE"):
        launcher().settings("live", {"E2E_BASE_URL": "https://platform.example"})


@pytest.mark.parametrize("url", ["https://user:pass@example.com", "https://example.com/?key=secret", "file:///tmp/a"])
def test_target_url_cannot_embed_credentials(url):
    with pytest.raises(ValueError):
        launcher().validate_url(url)


def test_live_rejects_cookie_authentication(tmp_path):
    with pytest.raises(ValueError, match="CYBERFIELD_COOKIE_FILE"):
        launcher().settings("live", {
            "E2E_BASE_URL": "https://platform.example",
            "CYBERFIELD_COOKIE_FILE": str(tmp_path / "admin.cookies"),
        })


def test_junit_skipped_is_not_a_pass(tmp_path):
    report = tmp_path / "results.xml"
    report.write_text('<testsuites><testsuite><testcase><skipped/></testcase></testsuite></testsuites>')
    assert launcher().test_result(report, 0)["status"] == "failed"
    report.write_text('<testsuites><testsuite><testcase/></testsuite></testsuites>')
    assert launcher().test_result(report, 0)["status"] == "passed"
    assert launcher().test_result(report, 1)["status"] == "failed"


def test_empty_junit_is_not_a_pass(tmp_path):
    report = tmp_path / "empty.xml"
    report.write_text("<testsuites/>")
    assert launcher().test_result(report, 0)["status"] == "failed"


def test_live_preflight_accepts_valid_token_and_health(tmp_path, monkeypatch):
    token = tmp_path / "existing.token"
    token.write_text("cf_" + "B" * 43)
    token.chmod(0o600)
    class Response:
        status = 200
        def __enter__(self): return self
        def __exit__(self, *args): pass
    monkeypatch.setattr(launcher().urllib.request, "urlopen", lambda *args, **kwargs: Response())
    config = launcher().preflight_live({"E2E_BASE_URL": "https://platform.example", "E2E_TOKEN_FILE": str(token)})
    assert config["E2E_TOKEN_FILE"] == str(token)


@pytest.mark.parametrize("mode", [None, 0o644])
def test_live_preflight_rejects_missing_or_wide_token(tmp_path, mode):
    token = tmp_path / "token"
    if mode is not None:
        token.write_text("token")
        token.chmod(mode)
    with pytest.raises(ValueError, match="E2E_TOKEN_FILE"):
        launcher().preflight_live({"E2E_BASE_URL": "https://platform.example", "E2E_TOKEN_FILE": str(token)})


def test_redaction_removes_literal_model_key_and_platform_credentials():
    raw = "provider-secret cf_" + "C" * 43
    result = launcher().redact(raw, ["provider-secret"])
    assert "provider-secret" not in result and "C" * 43 not in result


def test_wrapper_preserves_arguments_from_another_directory(tmp_path):
    import subprocess
    fake = tmp_path / "python"
    fake.write_text('#!/bin/sh\nprintf "%s\\n" "$@"\n')
    fake.chmod(0o755)
    for suite in ("dsh", "live"):
        wrapper = ROOT / f"scripts/test-e2e-{suite}.sh"
        assert wrapper.is_file()
        result = subprocess.run(["bash", str(wrapper), "--env-file", "/tmp/config with spaces"],
                                cwd=tmp_path, env={"PYTHON": str(fake), "PATH": "/usr/bin:/bin"},
                                capture_output=True, text=True)
        assert result.returncode == 0
        assert result.stdout.splitlines() == [str(ROOT / "scripts/e2e_acceptance.py"), suite, "--env-file", "/tmp/config with spaces"]


def test_dsh_reports_stay_beside_junit_on_test_failure(tmp_path, monkeypatch):
    import subprocess
    module = launcher()
    monkeypatch.setattr(module.tempfile, "mkdtemp", lambda **kw: str(tmp_path))
    calls = []
    def run(cmd, **kw):
        calls.append((cmd, kw))
        if "pytest" in cmd:
            assert kw["env"]["E2E_DSH_ARTIFACT_DIR"] == str(tmp_path / "dsh")
            return subprocess.CompletedProcess(cmd, 1)
        return subprocess.CompletedProcess(cmd, 0)
    monkeypatch.setattr(module.subprocess, "run", run)
    assert module.run_suite("dsh", {"DEEPSEEK_API_KEY": "fixture-only"}) == 1
    assert len(calls) == 2
