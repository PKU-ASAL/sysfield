#!/usr/bin/env python3
"""Remove only Compose-owned resources of generated E2E projects.

Sysbox-created resources without the exact Compose project label are preserved.
Their names alone do not prove ownership, even when they contain cf- or e2e-.
"""
from __future__ import annotations

import json
import re
import subprocess
import sys

PROJECT = re.compile(r"cyberfield-e2e-[0-9a-f]{10}\Z")


def output(*args: str) -> str:
    return subprocess.run(
        ["docker", *args], check=True, capture_output=True, text=True
    ).stdout


def cleanup() -> None:
    projects = json.loads(output("compose", "ls", "--all", "--format", "json"))
    if not isinstance(projects, list):
        raise ValueError("Docker returned an invalid project inventory")
    names = set()
    for project in projects:
        if not isinstance(project, dict) or not isinstance(project.get("Name"), str):
            raise ValueError("Docker returned an invalid project entry")
        if PROJECT.fullmatch(project["Name"]):
            names.add(project["Name"])

    # Finish every inventory query before the first mutation. No destructive
    # fallback is allowed when Docker fails or reports unexpected output.
    removals: list[list[str]] = []
    for name in sorted(names):
        selector = "label=com.docker.compose.project=" + name
        resources = (
            (("ps", "-aq"), ("rm",)),
            (("network", "ls", "-q"), ("network", "rm")),
            (("volume", "ls", "-q"), ("volume", "rm")),
        )
        for query, remove in resources:
            ids = output(*query, "--filter", selector).split()
            if any(value.startswith("-") for value in ids):
                raise ValueError("Docker returned an invalid resource identifier")
            if ids:
                if remove == ("rm",):
                    # Give host-network WireGuard time to remove its owned
                    # firewall rules on SIGTERM before deleting the container.
                    # Short flag on purpose: this Docker CLI build rejects
                    # --timeout ("unknown flag", exit 125) on `docker stop`.
                    removals.append(["docker", "stop", "-t", "20", *ids])
                removals.append(["docker", *remove, *ids])

    for command in removals:
        subprocess.run(command, check=True)
    print(f"Cleaned Compose resources for {len(names)} E2E project(s).")
    print("Unlabelled Sysbox resources are preserved; identify and release their exact topology separately.")


if __name__ == "__main__":
    try:
        cleanup()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        print(f"e2e-clean failed: {error}", file=sys.stderr)
        sys.exit(1)
