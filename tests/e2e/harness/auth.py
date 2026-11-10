"""Admin OAuth login.

sysfield keeps the real OAuth boundary: ``/auth/oauth/login`` issues a PKCE
flow through the (mocked) UAAA and lands back with a ``sysfield_session``
cookie. The opener follows the cross-host redirect chain and its cookie jar
captures both the flow and session cookies, so ``login`` only has to kick the
chain off and then read ``/auth/session`` for the CSRF token.
"""

from __future__ import annotations

from .api import APIClient, HTTPTransport, cookie_opener


class AdminSession:
    def login(self, endpoints) -> APIClient:
        transport = HTTPTransport(cookie_opener())
        # Follow /auth/oauth/login → mock UAAA authorize → callback → continue.
        # Cookies are captured in the opener's jar across the redirect hops.
        transport.request("GET", endpoints.web + "/auth/oauth/login", {}, None)

        client = APIClient(endpoints.web, transport)
        session = client.get("/auth/session")
        if not session.get("user"):
            raise RuntimeError("OAuth login did not establish an admin session")
        client.csrf_token = session["csrf_token"]
        return client


def authenticate_team(client: APIClient, team_token: str) -> APIClient:
    """Establish the cookie and CSRF pair before any contestant writes.

    ``/auth/team/join`` sets the ``sysfield_session`` cookie; the
    returned CSRF token from ``/auth/session`` then authorizes team writes.
    """
    client.csrf_token = None
    client.post("/auth/team/join", {"token": team_token})
    session = client.get("/auth/session")
    if not session.get("user") or not session.get("csrf_token"):
        raise RuntimeError("Team login did not establish an authenticated CSRF session")
    client.csrf_token = session["csrf_token"]
    return client


def team_session(endpoints, team_token: str) -> APIClient:
    """Create an independent contestant client with cookie and CSRF state."""
    return authenticate_team(
        APIClient(endpoints.web, HTTPTransport(cookie_opener())), team_token,
    )
