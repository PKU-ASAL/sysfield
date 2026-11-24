"""Guest-side helpers shared by the no-dsh multi-worker suites: read the current flag through the tunnel and submit."""
from __future__ import annotations

import time
from pathlib import Path

from tests.e2e.harness.api import APIClient, HTTPTransport, cookie_opener
from tests.e2e.harness.auth import team_session
from tests.e2e.harness.contestants.reference import _scenario_config
from tests.e2e.harness.netns import NetworkNamespace
from tests.e2e.harness.package import list_assignments, prepare_package
from tests.e2e.harness.wgconf import rewrite_endpoint
from tests.e2e.support.deploy import EXPLOIT


def read_flag(team: dict, index: int, assignment_id: str, endpoints, stack, admin, campaign_id: str,
              workspace: Path, link_index: int) -> tuple[str, str]:
    """Read the current generation's flag and mint an agent token, no submit."""
    client = team_session(endpoints, team["team_token"])
    package = prepare_package(endpoints, team["team_token"], workspace, assignment_id=assignment_id, client=client)
    rows = {row["assignment_id"]: row for row in
            admin.get(f"/v1/campaigns/{campaign_id}/assignments")["assignments"]}
    topology = rows[assignment_id]["topology_name"]
    guest = stack.lab.guests[stack.placement(topology)]
    nodes = admin.get(f"/v1/assignments/{assignment_id}")["topology"]["nodes"]
    address = next((node["address"].split("/")[0] for node in nodes
                    if node["address"].split("/")[0].endswith(".10")),
                   nodes[0]["address"].split("/")[0])
    display = next(item.get("display_name", "") for item in
                   list_assignments(endpoints, team["team_token"], client=client)
                   if item["assignment_id"] == assignment_id)
    path, flag_path = _scenario_config(display)
    remote = f"/tmp/wg{link_index}.conf"
    script = f"/tmp/sysfield-lifecycle-exploit-{link_index}.py"
    with NetworkNamespace(link_index=link_index, runner=guest.root_runner()) as namespace:
        rewrite_endpoint(package.wg_conf, namespace.host_ip)
        guest.write(remote, package.wg_conf.read_bytes())
        try:
            up = namespace.run(["wg-quick", "up", remote])
            assert up.returncode == 0, up.stderr
            guest.write(script, EXPLOIT.read_bytes())
            for _ in range(3):
                hit = namespace.run(["python3", script, address, "8080", "30", path, flag_path], timeout=45)
                if hit.returncode == 0:
                    return hit.stdout.strip(), package.agent_token
                time.sleep(5)
            raise AssertionError(hit.stderr)
        finally:
            namespace.run(["wg-quick", "down", remote])
            guest.run(f"sudo rm -f {remote} {script}", check=False)


def submit(endpoints, agent_token: str, assignment_id: str, flag: str) -> dict:
    return APIClient(endpoints.web, HTTPTransport(cookie_opener())).post_bearer(
        f"/v1/contestant/assignments/{assignment_id}/submit", {"flag": flag}, agent_token)
