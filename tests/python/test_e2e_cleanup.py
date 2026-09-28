# Exercise the actual make target with a shadow Docker, never a live daemon.
import json
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PROJECT = "cyberfield-e2e-0123456789"


def run_cleanup(tmp_path, projects, fail_query=False):
    binary = tmp_path / "bin"
    binary.mkdir()
    calls = tmp_path / "calls.jsonl"
    docker = binary / "docker"
    docker.write_text("#!" + sys.executable + "\n" + r'''
import json, os, sys
args = sys.argv[1:]
with open(os.environ["TEST_CALLS"], "a") as f:
    f.write(json.dumps(args) + "\n")
projects = json.loads(os.environ["TEST_PROJECTS"])
if args[:2] == ["compose", "ls"]:
    if os.environ["TEST_FAIL_QUERY"] == "1": sys.exit(1)
    if "--format" in args:
        print(json.dumps([{"Name": p} for p in projects]))
    else:
        print("\n".join(projects))
elif args[0] == "ps" or args[:2] in (["network", "ls"], ["volume", "ls"]):
    owned = "label=com.docker.compose.project=cyberfield-e2e-0123456789" in args
    kind = "container" if args[0] == "ps" else args[0]
    if os.environ["TEST_FAIL_QUERY"] == "2" and kind == "network": sys.exit(1)
    print(("test-" if owned else "ordinary-") + kind)
''')
    docker.chmod(0o700)
    env = dict(os.environ, PATH=str(binary)+os.pathsep+os.environ["PATH"], TEST_CALLS=str(calls), TEST_PROJECTS=json.dumps(projects), TEST_FAIL_QUERY=str(fail_query or 0))
    result = subprocess.run(["make", "--no-print-directory", "e2e-clean", "PYTHON="+sys.executable], cwd=ROOT, env=env, capture_output=True, text=True)
    return result, [json.loads(line) for line in calls.read_text().splitlines()]


def deletes(calls):
    return [c for c in calls if c[0] in {"rm", "stop"} or len(c)>1 and c[1]=="rm" or c[0]=="compose" and "down" in c]


def test_no_test_project_never_deletes_ordinary_resources(tmp_path):
    result, calls = run_cleanup(tmp_path, ["cyberfield", "ordinary-campaign"])
    assert result.returncode == 0, result.stderr
    assert not deletes(calls)


def test_cleanup_selects_only_exact_test_project_labels(tmp_path):
    result, calls = run_cleanup(tmp_path, ["cyberfield", PROJECT, "cyberfield-e2e-production"])
    assert result.returncode == 0, result.stderr
    removed = deletes(calls)
    assert removed
    assert all(not any("ordinary" in arg for arg in c) for c in removed)
    assert ["stop", "--timeout", "20", "test-container"] in removed
    assert ["rm", "test-container"] in removed
    assert calls.index(["stop", "--timeout", "20", "test-container"]) < calls.index(["rm", "test-container"])
    assert ["network", "rm", "test-network"] in removed
    assert ["volume", "rm", "test-volume"] in removed


def test_failed_inventory_never_deletes_anything(tmp_path):
    result, calls = run_cleanup(tmp_path, [PROJECT], fail_query=2)
    assert result.returncode != 0
    assert not deletes(calls)


def test_failed_project_query_is_not_reported_as_success(tmp_path):
    result, calls = run_cleanup(tmp_path, [PROJECT], fail_query=1)
    assert result.returncode != 0
    assert not deletes(calls)
