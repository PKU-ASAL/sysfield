from __future__ import annotations

import http.cookiejar
import subprocess
from pathlib import Path

import pytest

from tests.e2e.harness import scenario_cli


def _cookie(name: str = "sysfield_session", value: str = "abc") -> http.cookiejar.Cookie:
    return http.cookiejar.Cookie(
        version=0,
        name=name,
        value=value,
        port=None,
        port_specified=False,
        domain="127.0.0.1",
        domain_specified=False,
        domain_initial_dot=False,
        path="/",
        path_specified=True,
        secure=False,
        expires=None,
        discard=True,
        comment=None,
        comment_url=None,
        rest={},
        rfc2109=False,
    )


def test_parse_import_revision_reads_the_operator_line() -> None:
    assert (
        scenario_cli.parse_import_revision(
            "noise\n[导入] campaigns/scenarios/archive/L1-struts2-v1: rev-abc\n已导入 1 个赛题；刷新建赛页面即可选择。\n"
        )
        == "rev-abc"
    )


def test_parse_import_revision_rejects_missing_or_ambiguous_output() -> None:
    with pytest.raises(ValueError, match="exactly one"):
        scenario_cli.parse_import_revision("[检查] bundle: 4 个文件")
    with pytest.raises(ValueError, match="exactly one"):
        scenario_cli.parse_import_revision("[导入] a: rev-1\n[导入] b: rev-2")


def test_cookie_file_round_trip_keeps_the_session_cookie(tmp_path: Path) -> None:
    jar = http.cookiejar.CookieJar()
    jar.set_cookie(_cookie())
    path = scenario_cli.write_netscape_cookie_file(jar, tmp_path / "cookies.txt")

    assert path.stat().st_mode & 0o777 == 0o600
    loaded = http.cookiejar.MozillaCookieJar(str(path))
    loaded.load(ignore_discard=True, ignore_expires=True)
    cookies = {(cookie.domain, cookie.name): cookie.value for cookie in loaded}
    assert cookies[("127.0.0.1", "sysfield_session")] == "abc"


def test_cli_import_uses_the_cookie_file_and_drops_service_tokens(
    monkeypatch, tmp_path: Path
) -> None:
    cookie_file = tmp_path / "cookies.txt"
    cookie_file.write_text("# Netscape HTTP Cookie File\n")
    seen: dict[str, object] = {}

    def fake_run(command, **kwargs):
        seen["command"] = list(command)
        seen["environment"] = dict(kwargs["env"])
        return subprocess.CompletedProcess(
            command, 0, "[导入] /tmp/bundle: rev-123\n", ""
        )

    monkeypatch.setenv("SYSFIELD_API_TOKEN", "must-not-leak")
    monkeypatch.setenv("SYSFIELD_AUTH_ORIGIN", "https://unrelated-instance.example")
    monkeypatch.setenv("SYSFIELD_REQUEST_ORIGIN", "https://unrelated-request.example")
    monkeypatch.delenv("SYSFIELD_COOKIE_FILE", raising=False)
    monkeypatch.setattr(scenario_cli.subprocess, "run", fake_run)

    revision = scenario_cli.import_scenario_via_cli(
        "http://127.0.0.1:39880", Path("/tmp/bundle"), cookie_file
    )

    assert revision == "rev-123"
    assert seen["command"][1:] == [
        "scenario",
        "import",
        "--dir",
        "/tmp/bundle",
        "--api-url",
        "http://127.0.0.1:39880",
    ]
    environment = seen["environment"]
    assert environment["SYSFIELD_COOKIE_FILE"] == str(cookie_file)
    assert "SYSFIELD_API_TOKEN" not in environment
    assert environment["SYSFIELD_REQUEST_ORIGIN"] == "http://127.0.0.1:39880"


def test_cli_import_failure_is_reported_without_credentials(monkeypatch, tmp_path: Path) -> None:
    cookie_file = tmp_path / "cookies.txt"
    cookie_file.write_text("# Netscape HTTP Cookie File\n")

    def fake_run(command, **kwargs):
        return subprocess.CompletedProcess(
            command, 1, "", "OAuth session expired; set SYSFIELD_COOKIE_FILE"
        )

    monkeypatch.setattr(scenario_cli.subprocess, "run", fake_run)
    with pytest.raises(RuntimeError, match="scenario import CLI failed"):
        scenario_cli.import_scenario_via_cli(
            "http://127.0.0.1:39880", Path("/tmp/bundle"), cookie_file
        )
