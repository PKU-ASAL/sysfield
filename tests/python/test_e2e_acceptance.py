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


def test_live_requires_explicit_target_and_credentials():
    with pytest.raises(ValueError, match="E2E_BASE_URL"):
        launcher().settings("live", {})
    with pytest.raises(ValueError, match="token|cookie"):
        launcher().settings("live", {"E2E_BASE_URL": "https://platform.example"})


@pytest.mark.parametrize("url", ["https://user:pass@example.com", "https://example.com/?key=secret", "file:///tmp/a"])
def test_target_url_cannot_embed_credentials(url):
    with pytest.raises(ValueError):
        launcher().validate_url(url)


def test_live_cookie_path_does_not_get_passed_to_pytest(tmp_path):
    config = launcher().settings("live", {
        "E2E_BASE_URL": "https://platform.example",
        "CYBERFIELD_COOKIE_FILE": str(tmp_path / "admin.cookies"),
    })
    env = launcher().test_environment(config, "/tmp/issued-token")
    assert env["E2E_TOKEN_FILE"] == "/tmp/issued-token"
    assert "CYBERFIELD_COOKIE_FILE" not in env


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


def test_temporary_token_is_scoped_revoked_and_removed_on_failure(tmp_path):
    calls = []
    class Admin:
        def post(self, path, body):
            calls.append(("POST", path, body))
            return {"credential": {"id": "owned-token"}, "token": "cf_" + "A" * 43}
        def request(self, method, path):
            calls.append((method, path))
    config = launcher().settings("live", {
        "E2E_BASE_URL": "https://platform.example", "CYBERFIELD_COOKIE_FILE": "/private/cookie",
    })
    with pytest.raises(RuntimeError, match="test failed"):
        with launcher().live_token(config, tmp_path, lambda *_: Admin()) as token:
            token_path = Path(token)
            assert token_path.stat().st_mode & 0o777 == 0o600
            assert calls[0][2]["service"] == "e2e-runner"
            assert calls[0][2]["scopes"] == ["e2e:run", "scenario:publish"]
            raise RuntimeError("test failed")
    assert calls[-1] == ("DELETE", "/v1/credentials/owned-token")
    assert not token_path.exists()


def test_existing_token_is_not_deleted_or_revoked(tmp_path):
    token = tmp_path / "existing.token"
    token.write_text("cf_" + "B" * 43)
    token.chmod(0o600)
    config = launcher().settings("live", {"E2E_BASE_URL": "https://platform.example", "E2E_TOKEN_FILE": str(token)})
    with launcher().live_token(config, tmp_path, lambda *_: pytest.fail("unexpected admin access")) as value:
        assert Path(value) == token
    assert token.exists()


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
