"""Post-archive cleanup invariants.

After ``wait_cleanup`` reports complete, nothing of the run may remain: no
Sysbox topology, no Docker container, no active access lease, no provisioned
package, no allocated subnet. ``CleanupAssertions`` checks all five with
read-only probes — the sysbox topology list, ``docker ps`` filtered by the
``sysbox.topology`` label, and three read-only ``psql`` counts — so it can run
against a live stack without mutating it. The three data sources are injected
as callables so the detection logic is unit-testable without Docker or Sysbox.
"""

from __future__ import annotations

import json
import subprocess
import urllib.request
from dataclasses import dataclass


@dataclass
class CleanupResult:
    campaign_id: str
    topologies: list[str]
    containers: list[str]
    active_leases: int
    packages: int
    active_subnets: int

    @property
    def clean(self) -> bool:
        return (
            not self.topologies
            and not self.containers
            and self.active_leases == 0
            and self.packages == 0
            and self.active_subnets == 0
        )

    def residual(self) -> list[str]:
        parts: list[str] = []
        if self.topologies:
            parts.append(f"topologies={self.topologies}")
        if self.containers:
            parts.append(f"containers={self.containers}")
        if self.active_leases:
            parts.append(f"active_leases={self.active_leases}")
        if self.packages:
            parts.append(f"packages={self.packages}")
        if self.active_subnets:
            parts.append(f"active_subnets={self.active_subnets}")
        return parts


_KIND_SQL = {
    "leases": (
        "SELECT count(*) FROM access_leases l JOIN assignments a ON a.id = l.assignment_id "
        "WHERE a.campaign_id = '{cid}' AND l.revoked_at IS NULL"
    ),
    "packages": (
        "SELECT count(*) FROM provisioned_packages p JOIN assignments a ON a.id = p.assignment_id "
        "WHERE a.campaign_id = '{cid}'"
    ),
    "subnets": (
        "SELECT count(*) FROM assignment_subnets s JOIN assignments a ON a.id = s.assignment_id "
        "WHERE a.campaign_id = '{cid}' AND s.released_at IS NULL"
    ),
}


class CleanupAssertions:
    def __init__(self, list_topologies, list_containers, count) -> None:
        self._list_topologies = list_topologies
        self._list_containers = list_containers
        self._count = count

    def verify(self, campaign_id: str) -> CleanupResult:
        return CleanupResult(
            campaign_id=campaign_id,
            topologies=self._list_topologies(campaign_id),
            containers=self._list_containers(campaign_id),
            active_leases=self._count("leases", campaign_id),
            packages=self._count("packages", campaign_id),
            active_subnets=self._count("subnets", campaign_id),
        )

    @classmethod
    def for_stack(cls, stack) -> "CleanupAssertions":
        sysbox_url = stack.endpoints().sysbox
        project = stack.project
        return cls(
            list_topologies=lambda cid: _list_topologies(sysbox_url, cid),
            list_containers=_list_containers,
            count=lambda kind, cid: _count_rows(project, kind, cid),
        )


def _list_topologies(sysbox_url: str, campaign_id: str) -> list[str]:
    prefix = f"cf-{campaign_id}-"
    url = f"{sysbox_url.rstrip('/')}/v1/topologies?prefix={prefix}"
    with urllib.request.urlopen(url, timeout=30) as resp:
        payload = json.load(resp)
    return [t["name"] for t in payload.get("topologies", []) if t.get("name", "").startswith(prefix)]


def _list_containers(campaign_id: str) -> list[str]:
    prefix = f"cf-{campaign_id}-"
    proc = subprocess.run(
        ["docker", "ps", "-a", "--format", '{{.Names}}\t{{.Label "sysbox.topology"}}'],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError("container inventory failed; cleanup cannot be confirmed")
    residual: list[str] = []
    for line in proc.stdout.splitlines():
        name, _, topology = line.partition("\t")
        if topology.startswith(prefix):
            residual.append(name)
    return residual


def _postgres_container(project: str) -> str:
    """Resolve the project's Postgres container by compose labels.

    Not by name: the stack no longer pins container names, and this helper used to
    guess "<project>-postgres-1". A wrong guess returned zero rows, which made the
    cleanup assertions pass for the wrong reason.
    """
    proc = subprocess.run(
        [
            "docker", "ps", "-q",
            "--filter", f"label=com.docker.compose.project={project}",
            "--filter", "label=com.docker.compose.service=postgres",
        ],
        capture_output=True, text=True, check=False,
    )
    ids = proc.stdout.split()
    if not ids:
        raise RuntimeError(f"no postgres container in compose project {project}")
    return ids[0]


def _count_rows(project: str, kind: str, campaign_id: str) -> int:
    sql = _KIND_SQL[kind].format(cid=campaign_id)
    proc = subprocess.run(
        [
            "docker", "exec", _postgres_container(project),
            "psql", "-U", "cyberfield", "-d", "cyberfield", "-tAc", sql,
        ],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        # Reporting zero here would let a cleanup assertion pass because the query
        # never ran.
        raise RuntimeError(f"psql count failed for {kind}: {proc.stderr.strip()}")
    return int(proc.stdout.strip() or 0)
