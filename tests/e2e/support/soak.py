"""Shared soak helpers."""
from __future__ import annotations

import subprocess


def verify_proof(proof, daemon, netns):
    if daemon != proof.get("inner_daemon") or daemon == proof.get("outer_daemon"):
        raise ValueError("soak Docker daemon is not isolated")
    if netns != proof.get("inner_netns") or netns == proof.get("outer_netns"):
        raise ValueError("soak network namespace is not isolated")


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True, timeout=30).strip()
