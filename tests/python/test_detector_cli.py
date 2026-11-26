"""`sysfield detector`: what it writes, what it refuses, and that a second run changes nothing it should keep."""
import json
import os
import stat
import subprocess
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import detector  # noqa: E402

NOW = datetime(2026, 11, 24, 12, 0, tzinfo=timezone.utc)


def lay(tmp_path, campaign="cf-abc123"):
    return detector.layout("sysfield-match", tmp_path, campaign)


def test_layout_names_are_derived_and_safe(tmp_path):
    item = lay(tmp_path, "CF-Abc_1")
    assert item.project == "sysfield-match-detector-cf-abc_1"
    assert item.root == (tmp_path / "detector" / "CF-Abc_1").resolve()
    for bad in ("", "../x", "a b", "a/b", "-lead", "x" * 64, "评分"):
        with pytest.raises(ValueError):
            detector.layout("p", tmp_path, bad)


def test_env_round_trip_and_single_line_values():
    values = {"A": "1", "B": "x y"}
    assert detector.parse_env(detector.render_env(values)) == values
    assert detector.parse_env("# c\n\nK=v\n") == {"K": "v"}
    with pytest.raises(ValueError):
        detector.render_env({"A": "x\nB=1"})


def test_a_rerun_keeps_the_operators_port_and_mode(tmp_path):
    kwargs = dict(image="i", campaign="c", platform_url="p", gateway_url="g", secrets_dir=tmp_path / "secrets",
                  uid=1, gid=2, interval="5", scorer_interval="300")
    first = detector.build_env({}, port=39920, **kwargs)
    assert first["BSCORE_MODE"] == "preview" and first["DETECTOR_HOST_PORT"] == "39920"
    settled = {**first, "BSCORE_MODE": "publish", "DETECTOR_HOST_PORT": "39925", "BSCORE_INTERVAL": "60"}
    again = detector.build_env(settled, port=39999, **kwargs)
    assert again["BSCORE_MODE"] == "publish", "up must never turn publishing back into preview"
    assert again["DETECTOR_HOST_PORT"] == "39925" and again["BSCORE_INTERVAL"] == "60"
    with pytest.raises(ValueError):
        detector.build_env({"BSCORE_MODE": "everything"}, port=1, **kwargs)


def test_with_mode_only_changes_the_mode():
    text = detector.render_env({"A": "1", "BSCORE_MODE": "preview", "Z": "9"})
    out = detector.parse_env(detector.with_mode(text, "publish"))
    assert out == {"A": "1", "BSCORE_MODE": "publish", "Z": "9"}
    with pytest.raises(ValueError):
        detector.with_mode(text, "x")


def report(**over):
    base = {"targets": {"a1": {"basis_points": 0}, "a2": {"basis_points": 500}, "a3": {"basis_points": 500}},
            "errors": {}, "calculated_at": (NOW - timedelta(seconds=30)).isoformat()}
    return {**base, **over}


def test_summary_and_publish_blockers():
    summary = detector.summarize_report(report())
    assert summary["targets"] == 3 and summary["errors"] == 0 and summary["basis_points"] == {0: 1, 500: 2}
    assert detector.publish_blockers(summary, now=NOW, max_age_seconds=960) == []
    stale = detector.summarize_report(report(calculated_at=(NOW - timedelta(hours=2)).isoformat()))
    assert "old" in " ".join(detector.publish_blockers(stale, now=NOW, max_age_seconds=960))
    failing = detector.summarize_report(report(errors={"a1": "OSError"}))
    assert "OSError" in " ".join(detector.publish_blockers(failing, now=NOW, max_age_seconds=960))
    empty = detector.summarize_report(report(targets={}))
    assert "no targets" in " ".join(detector.publish_blockers(empty, now=NOW, max_age_seconds=960))
    assert detector.publish_blockers(detector.summarize_report({}), now=NOW, max_age_seconds=960)


class Recorder:
    """Stands in for Docker: records the main-stack calls and the detector project's compose commands."""

    def __init__(self, monkeypatch, fake_report=None):
        self.main_calls, self.compose_calls = [], []
        self.report = fake_report
        monkeypatch.setattr(detector, "wait_healthy", lambda port, timeout=90: None)
        monkeypatch.setattr(detector, "read_report", lambda _lay: self.report)
        monkeypatch.setattr(detector.subprocess, "run", self.run)

    def main(self, *args, **kwargs):
        self.main_calls.append(args)
        # What the one-shot container does: put a token into the mounted directory.
        out = Path(args[args.index("-v") + 1].split(":")[0]) / Path(args[args.index("--out") + 1]).name
        if not out.exists():
            out.write_text("cf_token\n")
            os.chmod(out, 0o640)
        return subprocess.CompletedProcess(args, 0)

    def run(self, command, **kwargs):
        self.compose_calls.append(command)
        return subprocess.CompletedProcess(command, 0, "", "")


def run_up(item, recorder, tmp_path, **over):
    kwargs = dict(admin="ops@example.org", image="sysfield-detector:t", platform_url="http://p:1", gateway_url="http://g:2",
                  owner=(os.getuid(), os.getgid()), out=lambda *_a, **_k: None)
    kwargs.update(over)
    detector.up(item, recorder.main, **kwargs)


def test_up_issues_both_credentials_creates_own_secrets_and_starts_in_preview(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path)
    profiles = [call[call.index("--profile") + 1] for call in recorder.main_calls]
    assert profiles == ["detector", "scorer"]
    for call in recorder.main_calls:
        assert call[:6] == ("run", "--rm", "--no-deps", "-T", "--user", f"{os.getuid()}:{os.getgid()}")
        assert call[call.index("--campaign") + 1] == "cf-abc123" and call[call.index("--admin") + 1] == "ops@example.org"
        assert call[call.index("--out") + 1].startswith("/out/")
    for name in ("detector-api-token", "detector-cursor-key", "detector-platform-token", "scorer-platform-token"):
        mode = stat.S_IMODE((item.secrets / name).stat().st_mode)
        assert mode == 0o640, f"{name} is {oct(mode)}"
    assert len((item.secrets / "detector-api-token").read_text().strip()) == 64
    env = detector.parse_env(item.env.read_text())
    assert env["DETECTOR_UID"] == "10001", "the service runs as the image user whoever ran up"
    assert env["DETECTOR_GID"] == str(os.getgid()), "only the group follows the secret owner"
    assert env["BSCORE_MODE"] == "preview" and env["DETECTOR_CAMPAIGN"] == "cf-abc123"
    assert stat.S_IMODE(item.env.stat().st_mode) == 0o640
    started = [c[c.index("up") + 5:] for c in recorder.compose_calls if "up" in c]
    assert started == [["detector"], ["scorer"]], "detector first, then scorer"
    assert all("--no-build" in c and "never" in c for c in recorder.compose_calls if "up" in c)
    assert not any("publish" in c for c in recorder.compose_calls)


def test_a_second_up_keeps_secrets_credentials_and_publishing_mode(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path)
    api_token = (item.secrets / "detector-api-token").read_text()
    detector.write_private(item.env, detector.with_mode(item.env.read_text(), "publish"), os.getuid(), os.getgid())
    run_up(item, recorder, tmp_path)
    assert (item.secrets / "detector-api-token").read_text() == api_token
    assert (item.secrets / "scorer-platform-token").read_text() == "cf_token\n"
    assert detector.parse_env(item.env.read_text())["BSCORE_MODE"] == "publish"


def test_dry_run_changes_nothing(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path, dry_run=True)
    assert not item.root.exists() and not recorder.main_calls and not recorder.compose_calls


def test_publish_requires_the_campaign_id_a_fresh_clean_report_and_a_started_pair(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    with pytest.raises(ValueError, match="confirm"):
        detector.publish(item, confirm="")
    with pytest.raises(ValueError, match="does not exist"):
        detector.publish(item, confirm=item.campaign)
    run_up(item, recorder, tmp_path)
    calls = len(recorder.compose_calls)
    for bad in (None, report(errors={"a1": "X"}), report(targets={}), report(calculated_at=(NOW - timedelta(hours=3)).isoformat())):
        recorder.report = bad
        with pytest.raises(ValueError):
            detector.publish(item, confirm=item.campaign, now=NOW)
    assert detector.parse_env(item.env.read_text())["BSCORE_MODE"] == "preview"
    assert len(recorder.compose_calls) == calls, "a refused publish must not touch the scorer"


def test_publish_switches_only_the_scorer(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path)
    recorder.report = report()
    recorder.compose_calls.clear()
    messages = []
    detector.publish(item, confirm=item.campaign, now=NOW, out=messages.append)
    assert detector.parse_env(item.env.read_text())["BSCORE_MODE"] == "publish"
    assert len(recorder.compose_calls) == 1 and recorder.compose_calls[0][-3:] == ["--pull", "never", "scorer"]
    assert "--no-deps" in recorder.compose_calls[0]
    recorder.compose_calls.clear()
    detector.publish(item, confirm=item.campaign, now=NOW, out=messages.append)
    assert not recorder.compose_calls, "publishing twice does nothing"


def test_down_keeps_state_unless_asked(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    with pytest.raises(ValueError):
        detector.down(item, out=lambda *_: None)
    run_up(item, recorder, tmp_path)
    recorder.compose_calls.clear()
    detector.down(item, out=lambda *_: None)
    assert "-v" not in recorder.compose_calls[0]
    detector.down(item, purge_state=True, out=lambda *_: None)
    assert "-v" in recorder.compose_calls[1]


def test_the_cli_exposes_the_four_actions():
    result = subprocess.run([sys.executable, str(ROOT / "scripts/sysfield.py"), "detector", "--help"], capture_output=True, text=True)
    assert result.returncode == 0
    for action in ("up", "publish", "down", "status"):
        assert action in result.stdout


def test_up_records_expiry_only_for_credentials_it_issued(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path, days=10)
    first = detector.parse_env(item.env.read_text())
    assert set(k for k in first if k.startswith("CREDENTIAL_EXPIRES_AT_")) == {"CREDENTIAL_EXPIRES_AT_DETECTOR", "CREDENTIAL_EXPIRES_AT_SCORER"}
    run_up(item, recorder, tmp_path, days=30)
    again = detector.parse_env(item.env.read_text())
    assert again["CREDENTIAL_EXPIRES_AT_SCORER"] == first["CREDENTIAL_EXPIRES_AT_SCORER"], "a kept credential keeps its recorded expiry"
    (item.secrets / "scorer-platform-token").unlink()
    run_up(item, recorder, tmp_path, days=30)
    renewed = detector.parse_env(item.env.read_text())
    assert renewed["CREDENTIAL_EXPIRES_AT_SCORER"] > first["CREDENTIAL_EXPIRES_AT_SCORER"]
    assert renewed["CREDENTIAL_EXPIRES_AT_DETECTOR"] == first["CREDENTIAL_EXPIRES_AT_DETECTOR"]


def test_up_records_which_administrator_issued_the_credentials(tmp_path, monkeypatch):
    item, recorder = lay(tmp_path), Recorder(monkeypatch)
    run_up(item, recorder, tmp_path, admin="ops@example.org")
    assert detector.parse_env(item.env.read_text())["CREDENTIAL_ADMIN"] == "ops@example.org"


def test_a_report_error_carries_its_reason_and_old_reports_still_read():
    new = detector.summarize_report(report(errors={"a1": "ValueError: stale detection source assign-1/G0", "a2": "OSError"}))
    assert new["error_kinds"] == ["OSError", "ValueError"]
    assert new["error_messages"] == ["OSError", "ValueError: stale detection source assign-1/G0"]
    problems = detector.publish_blockers(new, now=NOW, max_age_seconds=600)
    assert any("stale detection source assign-1/G0" in problem for problem in problems)
    old = detector.summarize_report(report(errors={"a1": "OSError"}))
    assert old["error_kinds"] == ["OSError"] and old["error_messages"] == ["OSError"]


def test_extra_compose_files_are_appended_in_order(monkeypatch, tmp_path):
    """A loopback-only control plane (its API and audit entrance on 127.0.0.1) cannot be reached from a container on
    a Compose bridge; an operator adds a file that puts the pair on the host network instead of widening a listener."""
    monkeypatch.delenv("DETECTOR_COMPOSE_FILES", raising=False)
    plain = lay(tmp_path).compose("ps")
    assert plain.count("-f") == 1 and str(detector.DETECTOR_COMPOSE) in plain
    monkeypatch.setenv("DETECTOR_COMPOSE_FILES", "/opt/sysfield/a.yaml:/opt/sysfield/b.yaml")
    with_extra = lay(tmp_path).compose("ps")
    files = [with_extra[i + 1] for i, arg in enumerate(with_extra) if arg == "-f"]
    assert files == [str(detector.DETECTOR_COMPOSE), "/opt/sysfield/a.yaml", "/opt/sysfield/b.yaml"]


def test_an_empty_extra_file_entry_is_ignored(monkeypatch, tmp_path):
    monkeypatch.setenv("DETECTOR_COMPOSE_FILES", ":  :")
    assert lay(tmp_path).compose("ps").count("-f") == 1
