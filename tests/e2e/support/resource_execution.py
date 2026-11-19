"""Shared resource-execution helpers.

All functions only target a uniquely identified isolated E2E stack or a
test-owned container; ownership is checked before any Docker mutation.
"""
from __future__ import annotations

from contextlib import contextmanager
import json
from pathlib import Path
import re
import shutil
import subprocess
import time

STARTED = "/tmp/sysfield-resource-test-started"
RELEASE = "/tmp/sysfield-resource-test-release"
IDENTITY = ("id", "operation_key", "external_ref", "topology", "generation",
            "intent_revision", "input_digest", "apply_deadline")


def make_bundles(source: Path, target: Path) -> None:
    """Copy fixtures, never change the repository's existing scenario bundles."""
    for name in ("fast", "slow"):
        shutil.copytree(source, target / name)
    command = (f"touch {STARTED}; for i in $(seq 1 180); do "
               f"[ -f {RELEASE} ] && exit 0; sleep 1; done; exit 1")
    extra = ('\ncheck "resource_execution_gate" {\n'
             '  data "sysbox_exec" "gate" {\n'
             '    node = sysbox_node.web.id\n'
             '    timeout = 200\n'
             f'    argv = ["/bin/sh", "-c", {json.dumps(command)}]\n'
             '  }\n'
             '  assert {\n'
             '    condition = data.sysbox_exec.gate.exit_code == 0\n'
             '    error_message = "test-owned resource gate was not released"\n'
             '  }\n}\n')
    hcl = target / "slow" / "sysbox" / "field.sysbox.hcl"
    hcl.write_text(hcl.read_text() + extra)


def wait_for(description, check, *, timeout=240, clock=time.monotonic, sleep=time.sleep):
    deadline = clock() + timeout
    while True:
        result = check()
        if result is not None:
            return result
        if clock() >= deadline:
            raise AssertionError(f"timed out waiting for {description}")
        sleep(0.5)


def _docker(*args, check=True):
    return subprocess.run(["docker", *args], text=True, capture_output=True,
                          check=check, timeout=20)


def _inspect(container):
    # No shell interpolation, and no option-like resource identifiers.
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", container):
        raise AssertionError("invalid container identity")
    rows = json.loads(_docker("inspect", "--type", "container", container).stdout)
    assert len(rows) == 1, "container identity is ambiguous"
    return rows[0]


def require_service_owner(details, stack, service):
    labels = details.get("Config", {}).get("Labels") or {}
    assert labels.get("com.docker.compose.project") == stack.project, "service ownership mismatch"
    assert labels.get("com.docker.compose.service") == service, "service ownership mismatch"


def require_node_owner(details, topology):
    labels = details.get("Config", {}).get("Labels") or {}
    assert labels.get("sysbox.topology") == topology, "node ownership mismatch"


def owned_service(stack, service):
    assert re.fullmatch(r"sysfield-e2e-[0-9a-f]{10}", stack.project), "not an isolated E2E stack"
    assert service in {"postgres", "api", "sysbox-api"}
    ids = stack._compose("ps", "-q", service, capture_output=True).stdout.split()
    assert len(ids) == 1, f"{service} identity is ambiguous"
    require_service_owner(_inspect(ids[0]), stack, service)
    return ids[0]


@contextmanager
def paused_control_plane(stack):
    owner = owned_service(stack, "api")
    stack._compose("pause", "api")
    try:
        yield
    finally:
        assert owned_service(stack, "api") == owner, "paused service identity changed"
        stack._compose("unpause", "api")


def journal_sql(campaign_id, assignment_id):
    for value in (campaign_id, assignment_id):
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:-]*", value):
            raise ValueError("invalid test-owned journal identity")
    return ("SELECT COALESCE(json_agg(row_to_json(receipt)), '[]'::json) FROM ("
            "SELECT o.id,o.operation_key,o.external_ref,o.topology,o.generation,"
            "o.intent_revision,o.input_digest,o.apply_deadline,o.status "
            "FROM assignment_runtime_operations o JOIN assignments a ON a.id=o.assignment_id "
            f"WHERE a.campaign_id='{campaign_id}' AND o.assignment_id='{assignment_id}' "
            "AND o.intent='apply' ORDER BY o.created_at) receipt")


def read_receipt(stack, campaign_id, assignment_id):
    sql = journal_sql(campaign_id, assignment_id)
    result = _docker("exec", owned_service(stack, "postgres"), "psql", "-X", "-v",
                     "ON_ERROR_STOP=1", "-U", "sysfield", "-d", "sysfield", "-tAc", sql)
    rows = json.loads(result.stdout)
    assert len(rows) <= 1, "slow assignment received replacement Apply intents"
    if not rows or not rows[0].get("external_ref"):
        return None
    return rows[0]


def gate_node(provider, receipt):
    inventory = provider.get(f"/v1/topologies/{receipt['topology']}/resources")
    resources = inventory["resources"]
    nodes = [row for row in resources if row.get("type") in {"node", "sysbox_node"}
             and (row.get("name") == "web" or row.get("resource") == "sysbox_node.web")]
    if not nodes or not (nodes[0].get("observation") or {}).get("external_id"):
        return None
    assert len(nodes) == 1, "slow scenario node identity is ambiguous"
    container = nodes[0]["observation"]["external_id"]
    details = _inspect(container)
    require_node_owner(details, receipt["topology"])
    result = _docker("exec", details["Id"], "/bin/sh", "-c", f"test -f {STARTED}", check=False)
    if result.returncode == 1:
        return None
    assert result.returncode == 0, "cannot inspect test gate state"
    return details["Id"]


def assert_same_receipt(expected, actual):
    assert actual is not None, "accepted Apply receipt disappeared"
    assert all(actual.get(key) == expected.get(key) for key in IDENTITY), "Apply receipt identity changed"


def validate_run(payload, receipt, *, inputs_required=None):
    assert payload.get("id") == receipt["external_ref"], "Sysbox run identity changed"
    assert payload.get("operation_key") == receipt["operation_key"], "Sysbox key identity changed"
    assert payload.get("topology") == receipt["topology"], "Sysbox topology identity changed"
    assert payload.get("op") == "apply", "Sysbox operation kind changed"
    assert payload.get("status") in {"queued", "assigned", "running"}, "gate operation unexpectedly terminal"
    assert isinstance(payload.get("inputs_required"), bool), "missing rehydration state"
    if inputs_required is not None:
        assert payload["inputs_required"] is inputs_required, "unexpected rehydration state"
