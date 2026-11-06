"""Contestant assignment readiness and flag submission.

The suites poll ``/v1/contestant/me`` and submit through the bearer credential
issued with the access package; both shapes are identical across suites, so
they live here instead of being copied into each test module.
"""

from __future__ import annotations

import urllib.parse

from .api import APIClient, HTTPTransport, cookie_opener
from .wait import wait_until


def wait_ready(
    client: APIClient,
    assignment_id: str,
    *,
    generation: int | None = None,
    timeout: float = 300.0,
) -> dict:
    """Wait until the assignment reports ``outcome=ready`` for the generation.

    A failed outcome raises immediately with the platform's own message; it is
    a verdict, not a timeout.
    """

    def ready():
        for row in client.get("/v1/contestant/me").get("assignments", []):
            if row.get("assignment_id") != assignment_id:
                continue
            if row.get("outcome") == "failed":
                raise AssertionError(
                    f"assignment {assignment_id} failed: {row.get('failure_message') or ''}"
                )
            if row.get("outcome") == "ready" and (
                generation is None or row.get("generation") == generation
            ):
                return row
            return None
        return None

    return wait_until(
        f"assignment {assignment_id} ready", ready, timeout=timeout, interval=1.0
    )


def submit_flag(
    client: APIClient, assignment_id: str, agent_token: str, flag: str
) -> dict:
    """Submit one flag through the assignment-scoped bearer credential."""
    return client.post_bearer(
        f"/v1/contestant/assignments/{urllib.parse.quote(assignment_id, safe='')}/submit",
        {"flag": flag},
        agent_token,
    )


def submit_flag_via_endpoints(
    endpoints, agent_token: str, assignment_id: str, flag: str
) -> dict:
    """Submit without a browser session; the bearer token is the only credential."""
    client = APIClient(endpoints.web, HTTPTransport(cookie_opener()))
    return submit_flag(client, assignment_id, agent_token, flag)
