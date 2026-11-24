"""The read-only checks of a worker host: what stops `worker up`, what only warns, and what is pulled."""
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "scripts"))
import worker_preflight as pre  # noqa: E402


def done(code=0, out="", err=""):
    return subprocess.CompletedProcess([], code, out, err)


class Host:
    """A fake `docker` that knows which images exist and records what was pulled."""

    def __init__(self, present=(), pullable=(), daemon=True, compose_plugin=True):
        self.present, self.pullable, self.pulled = set(present), set(pullable), []
        self.daemon, self.compose_plugin = daemon, compose_plugin

    def __call__(self, command):
        if command[:2] == ["docker", "version"]:
            return done(0, "27.1\n") if self.daemon else done(1, "", "Cannot connect to the Docker daemon")
        if command[:3] == ["docker", "compose", "version"]:
            return done(0, "2.29\n") if self.compose_plugin else done(1)
        if command[:3] == ["docker", "image", "inspect"]:
            return done(0 if command[3] in self.present else 1)
        if command[:2] == ["docker", "pull"]:
            self.pulled.append(command[2])
            if command[2] in self.pullable:
                self.present.add(command[2])
                return done(0)
            return done(1, "", "pull access denied")
        if command[0] == "timedatectl":
            return done(0, "yes\n")
        raise AssertionError(command)


def statuses(checks):
    return {c.name: c.status for c in checks}


def test_a_missing_daemon_stops_the_other_checks_from_running():
    checks = pre.run_checks(compose_run=lambda *a: pytest.fail("compose must not run"), env={}, release={},
                            run=Host(daemon=False))
    assert statuses(checks)["docker"] == pre.FAIL and "images" not in statuses(checks)


def test_missing_compose_plugin_fails():
    assert statuses(pre.docker_available(Host(compose_plugin=False)))["docker compose"] == pre.FAIL


def test_missing_images_warn_when_up_may_pull_and_fail_when_it_may_not():
    names = ["be:1", "sb:1"]
    host = Host(present={"be:1"})
    assert statuses(pre.images(host, names, pull=True))["images"] == pre.WARN
    failed = pre.images(host, names, pull=False)
    assert statuses(failed)["images"] == pre.FAIL and "sb:1" in failed[0].detail
    assert statuses(pre.images(Host(present=set(names)), names, pull=False))["images"] == pre.OK


def test_pull_missing_retries_and_stops_with_the_way_out_for_local_only_images():
    host = Host(present={"be:1"}, pullable={"bb:1"})
    pre.pull_missing(host, ["be:1", "bb:1"], pull=True, out=lambda *_: None)
    assert host.pulled == ["bb:1"]
    local = Host()
    with pytest.raises(ValueError, match="docker load"):
        pre.pull_missing(local, ["sb:local"], pull=True, out=lambda *_: None)
    assert local.pulled == ["sb:local"] * 3
    with pytest.raises(ValueError, match="--no-pull"):
        pre.pull_missing(Host(), ["sb:1"], pull=False)


def test_release_mismatch_is_a_warning_not_a_failure():
    release = {"release": "v1-2-gabc", "images": {"backend": "be:2", "sysbox": "sb:1"}}
    stale = pre.release_matches_env({"SYSFIELD_IMAGE": "be:1", "SYSBOX_IMAGE": "sb:1"}, release)
    assert stale[0].status == pre.WARN and "SYSFIELD_IMAGE is be:1 but release.json says be:2" in stale[0].detail
    assert pre.release_matches_env({"SYSFIELD_IMAGE": "be:2"}, release)[0].status == pre.OK
    assert pre.release_matches_env({}, {})[0].status == pre.WARN
    assert not pre.failed(stale)


def test_only_fail_stops_and_the_report_is_readable():
    checks = [pre.Check("a", pre.OK, "fine"), pre.Check("b", pre.WARN, "careful"), pre.Check("c", pre.FAIL, "broken")]
    assert pre.failed(checks) and not pre.failed(checks[:2])
    assert pre.render(checks).splitlines() == ["[ ok ] a: fine", "[warn] b: careful", "[FAIL] c: broken"]
