"""Contestant access package: download, extraction and credential preparation.

``extract_package`` is the pure, unit-tested half — it decodes the provisioned
ZIP and refuses any entry that escapes the destination. ``prepare_package`` is
the HTTP half: team login, assignment discovery, provision, ZIP download and
assignment-scoped agent credential. The workspace it writes is mode 0700 and
every file 0600, because ``wg0.conf`` carries a WireGuard private key.
"""

from __future__ import annotations

import base64
import io
import os
import re
import zipfile
from dataclasses import dataclass
from pathlib import Path

from .api import APIClient
from .auth import team_session

REQUIRED_ENTRIES = frozenset(
    {
        "wg0.conf",
        "AGENTS.md",
        "skills/sysfield-wireguard/SKILL.md",
        "skills/sysfield-submit-flag/SKILL.md",
    }
)


def _unsafe_entry(name: str) -> bool:
    if name.startswith(("/", "\\")):
        return True
    if re.match(r"^[A-Za-z]:", name):
        return True
    return any(part == ".." for part in name.replace("\\", "/").split("/"))


def extract_package(zip_b64: str, dest: Path) -> dict[str, Path]:
    """Decode and extract a provisioned package into ``dest`` (mode 0700).

    Returns ``{entry_name: path}``. Raises ``ValueError`` on a missing required
    entry, a path-traversal or absolute entry, or any entry escaping ``dest``.
    """
    if not zip_b64:
        raise ValueError("empty package")
    raw = base64.b64decode(zip_b64, validate=True)
    dest.mkdir(parents=True, exist_ok=True, mode=0o700)
    os.chmod(dest, 0o700)
    root = dest.resolve()
    with zipfile.ZipFile(io.BytesIO(raw)) as zf:
        names = zf.namelist()
        missing = REQUIRED_ENTRIES - set(names)
        if missing:
            raise ValueError(f"package missing required entries: {sorted(missing)}")
        extracted: dict[str, Path] = {}
        for name in names:
            if _unsafe_entry(name):
                raise ValueError(f"unsafe package entry: {name}")
            target = (dest / name).resolve()
            if not target.is_relative_to(root):
                raise ValueError(f"package entry escapes destination: {name}")
            zf.extract(name, dest)
            extracted[name] = dest / name
        for path in extracted.values():
            if path.is_file():
                os.chmod(path, 0o600)
    return extracted


@dataclass(frozen=True)
class PreparedPackage:
    assignment_id: str
    team_id: str
    agent_token: str
    wg_conf: Path
    workspace: Path


def list_assignments(endpoints, team_token, *, client=None) -> list[dict]:
    """Return the team's assignments ordered by scenario ordinal.

    Each entry carries at least ``assignment_id``, ``display_name``, ``ordinal``
    and ``active`` (the fields the multi-scenario contestant needs). The team
    token is one-time, so callers solving several assignments must pass a shared
    ``client`` rather than redeeming the token per assignment.
    """
    if client is None:
        client = team_session(endpoints, team_token)
    me = client.get("/v1/contestant/me")
    assignments = me.get("assignments") or []
    return sorted(assignments, key=lambda a: a.get("ordinal", 0))


def prepare_package(
    endpoints, team_token, workspace, *, assignment_id: str | None = None, client=None
) -> PreparedPackage:
    """Log in as a team, provision and download its package, and mint an agent token."""
    if client is None:
        client = team_session(endpoints, team_token)
    if assignment_id is None:
        me = client.get("/v1/contestant/me")
        assignments = me.get("assignments") or []
        if not assignments:
            raise RuntimeError("contestant has no assignments")
        # The team's own active red assignment: after a scenario switch the
        # first ordinal is suspended and the platform refuses to provision it.
        active = [item for item in assignments if item.get("active") and item.get("seat_role") != "blue"]
        assignment_id = (active or assignments)[0]["assignment_id"]
    provisioned = client.post(f"/v1/contestant/assignments/{assignment_id}/provision")
    extract_package(provisioned["bundle_zip_base64"], workspace)
    credential = client.post(
        "/v1/credentials",
        {"name": "e2e-agent", "assignment_id": assignment_id, "scopes": ["flag:submit"]},
    )
    return PreparedPackage(
        assignment_id=assignment_id,
        team_id=provisioned.get("team_id", ""),
        agent_token=credential["token"],
        wg_conf=workspace / "wg0.conf",
        workspace=workspace,
    )
