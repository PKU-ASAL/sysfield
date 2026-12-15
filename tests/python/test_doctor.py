"""`sysfield doctor`: what it reports, that it never prints a secret, and that failures change the exit code."""
import json
import os
import sys
from datetime import datetime, timedelta, timezone
from pathlib import Path
from types import SimpleNamespace

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import doctor  # noqa: E402
import worker_join  # noqa: E402
import worker_registry as registry  # noqa: E402

SECRET = "s3cr3t-value-that-must-never-be-printed-0123456789"
GOOD = {
    "SYSFIELD_MASTER_KEY": "m" * 64, "SYSFIELD_WG_PRIVATE_KEY": "ab" * 32, "SYSFIELD_WG_CONTROL_TOKEN": "c" * 40,
    "SYSBOX_POSTGRES_PASSWORD": SECRET, "SYSFIELD_POSTGRES_PASSWORD": SECRET + "-pg", "GRAFANA_ADMIN_PASSWORD": SECRET + "-gf",
}


def instance(tmp_path, extra=None, drop=(), mode=0o600):
    values = dict(GOOD)
    for name in doctor.required_variables(ROOT / "deploy/compose.yaml"):
        values.setdefault(name, "/data/sysfield/x" if name == "SYSFIELD_DATA_DIR" else "https://x.test" if "ORIGIN" in name else "v-" + name.lower())
    values.update(extra or {})
    for name in drop:
        values.pop(name, None)
    env = tmp_path / ".env"
    env.write_text("".join(f"{k}={v}\n" for k, v in values.items()))
    env.chmod(mode)
    data = tmp_path / "data"
    data.mkdir(exist_ok=True)
    return SimpleNamespace(env_file=env, data_root=data, role="control", api_url="http://api.test", project="p")


def run(ctx, **kw):
    lines = []
    kw.setdefault("get", lambda url: None)
    kw.setdefault("usage", lambda path: (1000 * doctor.GIB, 100 * doctor.GIB, 900 * doctor.GIB))
    code = doctor.run(ctx, out=lines.append, environ={}, **kw)
    return code, lines


TAGS = {"ok": "[ ok ]", "warn": "[warn]", "fail": "[FAIL]"}


def levels(lines, level):
    return [line for line in lines if line.startswith(TAGS[level])]


def test_a_healthy_instance_passes_and_prints_no_secret(tmp_path):
    code, lines = run(instance(tmp_path))
    assert code == 0 and not levels(lines, "fail"), lines
    assert SECRET not in "\n".join(lines)
    assert lines[-1].endswith("0 failures")


def test_missing_required_settings_fail_by_name_only(tmp_path):
    ctx = instance(tmp_path, drop=("SYSFIELD_MASTER_KEY", "SYSFIELD_AUTH_ORIGIN"))
    code, lines = run(ctx)
    assert code == 2
    joined = next(line for line in levels(lines, "fail") if "required settings" in line)
    assert "SYSFIELD_MASTER_KEY" in joined and "SYSFIELD_AUTH_ORIGIN" in joined


def test_weak_secrets_are_named_without_their_values(tmp_path):
    weak = {"SYSFIELD_MASTER_KEY": "short-master", "SYSFIELD_WG_PRIVATE_KEY": "not-hex",
            "SYSBOX_POSTGRES_PASSWORD": "change-me", "SYSFIELD_WG_CONTROL_TOKEN": "tiny"}
    code, lines = run(instance(tmp_path, extra=weak))
    assert code == 2
    line = next(line for line in lines if "secret strength" in line)
    for name in weak:
        assert name in line
    for value in ("short-master", "not-hex", "tiny"):
        assert value not in "\n".join(lines), "a weak value must not be echoed either"


def test_a_world_readable_environment_file_is_a_warning(tmp_path):
    code, lines = run(instance(tmp_path, mode=0o644))
    assert code == 0 and any("environment file permissions" in line for line in levels(lines, "warn"))


def test_low_disk_and_missing_directories_warn(tmp_path):
    docker_root = tmp_path / "docker"
    docker_root.mkdir()
    code, lines = run(instance(tmp_path), docker_root=docker_root,
                      usage=lambda path: (100 * doctor.GIB, 95 * doctor.GIB, 5 * doctor.GIB))
    assert code == 0 and len([l for l in levels(lines, "warn") if "GiB free" in l]) == 2


def test_a_data_directory_that_does_not_exist_yet_is_a_warning(tmp_path):
    ctx = instance(tmp_path)
    ctx.data_root = tmp_path / "nowhere"
    code, lines = run(ctx)
    assert code == 0 and any("data directory" in l and "does not exist yet" in l for l in levels(lines, "warn"))


def registered(tmp_path, ctx, capacity=0, cordoned=False):
    reg = registry.empty()
    record = worker_join.init("worker-01", env_path=tmp_path / "w.env", join_path=tmp_path / "w.json", out=lambda *_: None,
                              advertise="10.0.0.2", endpoint="10.0.0.2", ingest_url="http://c:1", sysbox_image="s", backend_image="b")
    registry.add(reg, record)
    registry.set_capacity(reg, "worker-01", capacity)
    registry.set_cordon(reg, "worker-01", cordoned)
    registry.save(ctx.data_root / "workers.json", reg)
    return record


def test_workers_are_probed_and_unreachable_ones_fail(tmp_path):
    ctx = instance(tmp_path)
    registered(tmp_path, ctx)
    code, lines = run(ctx, probe=lambda entry, name: [])
    assert code == 0 and any("worker worker-01" in l for l in levels(lines, "ok"))
    assert any("no capacity set" in l for l in levels(lines, "warn"))
    code, lines = run(ctx, probe=lambda entry, name: ["its Sysbox API did not answer: OSError"])
    assert code == 2 and any("did not answer" in l for l in levels(lines, "fail"))


def test_capacity_and_cordon_are_reported(tmp_path):
    ctx = instance(tmp_path)
    registered(tmp_path, ctx, capacity=2, cordoned=True)
    lines = run(ctx, probe=lambda entry, name: [])[1]
    warned = " ".join(levels(lines, "warn"))
    assert "cordoned" in warned and "no capacity set" not in warned


def test_two_definitions_of_the_registry_fail(tmp_path):
    ctx = instance(tmp_path, extra={"SYSFIELD_GATEWAYS_JSON": "{}"})
    registered(tmp_path, ctx)
    code, lines = run(ctx, probe=lambda entry, name: [])
    assert code == 2 and any("two definitions" in l for l in levels(lines, "fail"))


def test_a_down_api_fails(tmp_path):
    def get(url):
        raise OSError("down")
    code, lines = run(instance(tmp_path), get=get)
    assert code == 2 and len([l for l in levels(lines, "fail") if "api /" in l]) == 2


def detector_dir(ctx, name="cf-1", mode="preview", secrets=True, world_readable=False):
    directory = ctx.data_root / "detector" / name
    (directory / "secrets").mkdir(parents=True)
    (directory / "detector.env").write_text(f"BSCORE_MODE={mode}\nDETECTOR_HOST_PORT=39920\nBSCORE_INTERVAL=300\n")
    if secrets:
        for secret in ("detector-platform-token", "scorer-platform-token", "detector-api-token", "detector-cursor-key"):
            path = directory / "secrets" / secret
            path.write_text("x")
            path.chmod(0o644 if world_readable else 0o640)
    return directory


def fresh(**over):
    base = {"targets": {"a": {"basis_points": 0}}, "errors": {}, "calculated_at": datetime.now(timezone.utc).isoformat()}
    return {**base, **over}


def test_a_detector_pair_is_checked_and_expiry_is_said_to_be_unchecked(tmp_path):
    ctx = instance(tmp_path)
    detector_dir(ctx)
    code, lines = run(ctx, report=lambda d: fresh())
    assert code == 0
    text = "\n".join(lines)
    assert "detector cf-1 secrets" in text and "credential expiry" in text and "not recorded" in text
    assert any("scorer report" in l for l in levels(lines, "ok"))


def test_detector_problems_fail_or_warn_as_they_should(tmp_path):
    ctx = instance(tmp_path)
    detector_dir(ctx, "cf-missing", secrets=False)
    detector_dir(ctx, "cf-open", world_readable=True)
    detector_dir(ctx, "cf-bad", mode="everything")
    code, lines = run(ctx, report=lambda d: fresh(errors={"a": "OSError"}))
    assert code == 2
    fails = " ".join(levels(lines, "fail"))
    assert "cf-missing secrets" in fails and "cf-open secrets" in fails and "cf-bad mode" in fails
    assert any("scorer report" in l for l in levels(lines, "warn"))


def test_a_stale_scorer_report_is_a_warning(tmp_path):
    ctx = instance(tmp_path)
    detector_dir(ctx)
    stale = fresh(calculated_at=(datetime.now(timezone.utc) - timedelta(hours=3)).isoformat())
    code, lines = run(ctx, report=lambda d: stale)
    assert code == 0 and any("scorer report" in l and "old" in l for l in levels(lines, "warn"))
    code, lines = run(ctx, report=lambda d: None)
    assert any("not readable" in l for l in levels(lines, "warn"))


def test_a_detector_that_does_not_answer_fails(tmp_path):
    ctx = instance(tmp_path)
    detector_dir(ctx)

    def get(url):
        if "39920" in url:
            raise OSError("refused")
    code, lines = run(ctx, get=get, report=lambda d: fresh())
    assert code == 2 and any("not answering" in l for l in levels(lines, "fail"))


def test_container_state_is_read_from_both_json_shapes(tmp_path):
    ctx = instance(tmp_path)
    rows = [{"Service": "api", "State": "running", "Health": "healthy"}, {"Service": "gateway", "State": "restarting"}]
    as_array = json.dumps(rows)
    as_lines = "\n".join(json.dumps(r) for r in rows)
    for shape in (as_array, as_lines):
        code, lines = run(ctx, container_lines=lambda shape=shape: shape)
        assert code == 2 and any("gateway is restarting" in l for l in levels(lines, "fail"))
    code, lines = run(ctx, container_lines=lambda: json.dumps(rows[:1]))
    assert code == 0 and any("1 running" in l for l in levels(lines, "ok"))
    code, lines = run(ctx, container_lines=lambda: "")
    assert any("none found" in l for l in levels(lines, "warn"))


def test_expiry_estimates_warn_then_fail(tmp_path):
    now = datetime(2026, 12, 1, tzinfo=timezone.utc)
    at = lambda days: (now + timedelta(days=days)).isoformat()  # noqa: E731
    values = {"CREDENTIAL_EXPIRES_AT_DETECTOR": at(20), "CREDENTIAL_EXPIRES_AT_SCORER": at(3)}
    out = doctor.check_expiry("detector c", values, now=now)
    assert [r.level for r in out] == ["ok", "warn"] and "estimate" in out[0].detail
    assert doctor.check_expiry("d", {"CREDENTIAL_EXPIRES_AT_SCORER": at(-2)}, now=now)[0].level == "fail"
    assert doctor.check_expiry("d", {"CREDENTIAL_EXPIRES_AT_SCORER": "junk"}, now=now)[0].level == "warn"


def test_platform_listing_is_authoritative_and_beats_the_estimate(tmp_path):
    now = datetime(2026, 12, 1, tzinfo=timezone.utc)
    iso = lambda days: (now + timedelta(days=days)).isoformat().replace("+00:00", "Z")  # noqa: E731
    estimate = {"CREDENTIAL_EXPIRES_AT_SCORER": (now - timedelta(days=5)).isoformat()}  # stale guess must be ignored
    rows = [{"subject": "detector", "status": "active", "expires_at": iso(20)},
            {"subject": "scorer", "status": "revoked", "expires_at": iso(20)},
            {"subject": "scorer", "status": "active", "expires_at": iso(3)}]
    out = doctor.check_credentials("d", estimate, rows, now=now)
    assert [r.level for r in out] == ["ok", "warn"] and "platform value" in out[0].detail
    rows[2]["status"] = "issuer_disabled"
    out = doctor.check_credentials("d", {}, rows, now=now)
    assert out[1].level == "fail" and "issuer_disabled" in out[1].detail and "revoked" in out[1].detail
    assert doctor.check_credentials("d", {}, [], now=now)[0].level == "fail"
    assert "estimate" in doctor.check_credentials("d", {"CREDENTIAL_EXPIRES_AT_SCORER": iso(20)}, None, now=now)[0].detail


def test_detector_credentials_are_read_through_the_callback(tmp_path):
    ctx = instance(tmp_path)
    directory = detector_dir(ctx)
    seen = []

    def credentials(d, values):
        seen.append(d.name)
        return [{"subject": s, "status": "active", "expires_at": (datetime.now(timezone.utc) + timedelta(days=30)).isoformat()} for s in ("detector", "scorer")]
    code, lines = run(ctx, report=lambda d: fresh(), credentials=credentials)
    assert seen == ["cf-1"] and code == 0 and any("platform value" in l for l in lines)


def test_a_database_registry_is_reported_and_stale_variables_are_called_out(tmp_path):
    ctx = instance(tmp_path)
    (ctx.data_root / "workers.backend").write_text("database\n")
    code, lines = run(ctx)
    assert code == 0 and any("in the database" in l for l in levels(lines, "ok"))
    assert any("not probed" in l for l in levels(lines, "warn"))
    stale = instance(tmp_path / "s" if (tmp_path / "s").mkdir() is None else tmp_path, extra={"SYSFIELD_GATEWAYS_JSON": "{}"})
    (stale.data_root / "workers.backend").write_text("database\n")
    code, lines = run(stale)
    assert code == 0 and any("is still set" in l for l in levels(lines, "warn"))
