"""Administrator environment-control helpers.

`control` submits a lifecycle operation; a rejected transition is a verdict and
is never retried. `containers` fingerprints the containers owned by a topology.
"""
from __future__ import annotations

import json
import subprocess
import uuid

from tests.e2e.harness.wait import wait_until


def wait(check, timeout=300):
    # Administrator controls are verdicts: a rejected transition must fail the
    # test immediately, not be retried like a starting service.
    return wait_until(
        "environment control did not converge",
        check,
        timeout=timeout,
        retry_errors=(),
    )


def containers(topology):
    ids = subprocess.check_output(
        ["docker", "ps", "-q", "--filter", f"label=sysbox.topology={topology}"],
        text=True,
    ).split()
    if not ids:
        return {}
    return {
        d["Id"]: (d["State"]["Pid"], d["State"]["StartedAt"], d["RestartCount"])
        for d in json.loads(subprocess.check_output(["docker", "inspect", *ids]))
    }


def control(client, row, operation, key=None):
    return client.request(
        "POST",
        f"/v1/assignments/{row['assignment_id']}/{operation}",
        {
            "reason": "isolated lifecycle acceptance",
            "expected_generation": row["generation"],
            "expected_version": row["control_version"],
        },
        extra_headers={"Idempotency-Key": key or str(uuid.uuid4())},
    )
