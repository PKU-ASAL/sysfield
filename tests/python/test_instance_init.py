"""`sysfield init` writes a complete control-plane .env from .env.example without printing or reusing a secret."""
import os
import stat
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import instance_init as init  # noqa: E402
import worker_join  # noqa: E402

TEMPLATE = (ROOT / ".env.example").read_text(encoding="utf-8")
ARGS = dict(project="demo", data_dir="/data/sysfield/demo", origin="https://match.example.edu",
            image="be:1", web_image="web:1")


def env(mode="control", **over):
    text, password = init.build_env(TEMPLATE, mode=mode, **{**ARGS, **over})
    return worker_join.parse_env(text), text, password


def test_every_secret_is_generated_and_distinct():
    values, _, password = env()
    secrets_ = [values[k] for k in (*init.HEX_SECRETS, *init.PASSWORDS)]
    assert len(set(secrets_)) == len(secrets_) and all(len(v) >= 32 for v in secrets_)
    assert len(values["SYSFIELD_MASTER_KEY"]) == 64 and len(values["SYSFIELD_WG_PRIVATE_KEY"]) == 64
    assert values["LOCAL_ADMIN_PASSWORD"] == password and len(password) >= init.MIN_PASSWORD
    assert not any("change" in v.lower() for v in secrets_), "the example's placeholder passwords must be replaced"


def test_two_runs_never_share_a_secret():
    first, second = env()[0], env()[0]
    assert all(first[k] != second[k] for k in (*init.HEX_SECRETS, *init.PASSWORDS))


def test_control_mode_is_a_control_plane_with_an_empty_registry():
    values, text, _ = env("control")
    assert values["PROFILES"] == "" and values["SYSFIELD_WORKER_REGISTRY"] == "database"
    assert values["SYSFIELD_AUTH_ORIGIN"] == ARGS["origin"] and values["SYSFIELD_DATA_DIR"] == ARGS["data_dir"]
    assert values["COMPOSE_PROJECT_NAME"] == "demo" and values["SYSFIELD_IMAGE"] == "be:1"
    assert "# 怎么读这个文件" in text, "the example's comments stay"


def test_single_mode_keeps_local_sysbox_and_observation():
    values, _, _ = env("single")
    assert values["PROFILES"] == "access observe" and "SYSFIELD_WORKER_REGISTRY" not in values


@pytest.mark.parametrize("over", [dict(origin="match.example.edu"), dict(origin="https://m.example.edu/"),
                                  dict(data_dir="data/relative"), dict(project="Bad Name"), dict(image=""),
                                  dict(web_image="")])
def test_bad_values_are_refused_before_anything_is_written(over):
    with pytest.raises(ValueError):
        env(**over)


def test_a_template_without_the_expected_line_is_reported_not_skipped():
    with pytest.raises(ValueError, match="no line for"):
        init.build_env(TEMPLATE.replace("SYSFIELD_MASTER_KEY=", "SYSFIELD_OTHER="), mode="control", **ARGS)


def test_the_file_is_private_and_never_replaced(tmp_path):
    path = tmp_path / ".env"
    init.write_new(path, "A=1\n")
    assert stat.S_IMODE(path.stat().st_mode) == 0o600
    with pytest.raises(FileExistsError):
        init.write_new(path, "A=2\n")
    assert path.read_text() == "A=1\n"


def test_the_command_prints_no_secret_and_the_result_passes_the_instance_parser(tmp_path):
    out = tmp_path / ".env"
    done = subprocess.run([sys.executable, str(ROOT / "scripts/sysfield.py"), "init", "--mode", "control",
                           "--origin", ARGS["origin"], "--data-dir", str(tmp_path / "data"), "--image", "be:1",
                           "--web-image", "web:1", "--output", str(out)], capture_output=True, text=True)
    assert done.returncode == 0, done.stderr
    values = worker_join.parse_env(out.read_text())
    assert not any(values[k] in done.stdout for k in (*init.HEX_SECRETS, *init.PASSWORDS, "LOCAL_ADMIN_PASSWORD"))
    sys.path.insert(0, str(ROOT / "scripts"))
    import instance
    ctx = instance.resolve_instance(project=None, env_file=out, caller_cwd=tmp_path, environ={})
    assert ctx.project == "sysfield-match" and ctx.profiles == ()
