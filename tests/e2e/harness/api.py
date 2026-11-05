"""Stdlib-only HTTP client with an injectable transport.

The E2E harness talks to sysfield over plain ``http.client``/``urllib``; no
third-party HTTP dependency is introduced. ``APIClient`` holds a ``Transport``
port so unit tests can substitute a fake and assert on the exact request
sequence without spinning up a server. ``HTTPTransport`` is the real
implementation, sharing an opener (and therefore a cookie jar) across requests
so OAuth and team sessions persist.
"""

from __future__ import annotations

import http.cookiejar
import json
import urllib.error
import urllib.request
from dataclasses import dataclass
from typing import Any, Mapping, Protocol


class APIError(RuntimeError):
    def __init__(self, status: int, body: str) -> None:
        self.status = status
        self.body = body
        super().__init__(f"HTTP {status}: {body}")


@dataclass
class Response:
    status: int
    headers: Mapping[str, str]
    body: bytes

    def json(self) -> Any:
        return json.loads(self.body.decode()) if self.body else {}


class Transport(Protocol):
    def request(
        self, method: str, url: str, headers: Mapping[str, str], body: bytes | None
    ) -> Response: ...


class HTTPTransport:
    def __init__(self, opener: urllib.request.OpenerDirector) -> None:
        self._opener = opener

    def cookie_jar(self) -> http.cookiejar.CookieJar:
        """The jar shared by this transport's opener.

        The CLI acceptance needs to replay an established browser session in a
        separate process; exposing the jar keeps that file (not a token) the
        only credential crossing the process boundary.
        """
        for handler in self._opener.handlers:
            if isinstance(handler, urllib.request.HTTPCookieProcessor):
                return handler.cookiejar
        raise RuntimeError("transport has no cookie jar")

    def request(self, method: str, url: str, headers: Mapping[str, str], body: bytes | None) -> Response:
        req = urllib.request.Request(url, data=body, method=method, headers=dict(headers))
        try:
            with self._opener.open(req, timeout=60) as resp:
                return Response(resp.status, dict(resp.headers), resp.read())
        except urllib.error.HTTPError as exc:
            return Response(exc.code, dict(exc.headers), exc.read())


def cookie_opener() -> urllib.request.OpenerDirector:
    jar = http.cookiejar.CookieJar()
    return urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))


class APIClient:
    """A session-aware client for sysfield's JSON API.

    Authenticated POSTs carry ``Origin`` and ``X-CSRF-Token``; the session
    cookie rides in the shared transport's jar. ``csrf_token`` is filled after
    login (AdminSession) or team join, so GETs may run before authentication.
    """

    def __init__(
        self,
        base_url: str,
        transport: Transport,
        *,
        csrf_token: str | None = None,
        bearer_token: str | None = None,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        self.transport = transport
        self.csrf_token = csrf_token
        self.bearer_token = bearer_token

    def get(self, path: str) -> Any:
        return self.request("GET", path)

    def post(self, path: str, payload: dict | None = None) -> Any:
        return self.request("POST", path, payload)

    def request(self, method: str, path: str, payload: dict | None = None, *, extra_headers: dict[str,str] | None = None) -> Any:
        url = self.base_url + path
        headers: dict[str, str] = {"Content-Type": "application/json"}
        if self.bearer_token:
            headers["Authorization"] = f"Bearer {self.bearer_token}"
        elif method not in ("GET", "HEAD"):
            # The server requires Origin and CSRF on every write, not only POST.
            headers["Origin"] = self.base_url
            if self.csrf_token:
                headers["X-CSRF-Token"] = self.csrf_token
        if extra_headers:
            headers.update(extra_headers)
        body = json.dumps(payload).encode() if payload is not None else None
        resp = self.transport.request(method, url, headers, body)
        if resp.status >= 400:
            raise APIError(resp.status, resp.body.decode(errors="replace"))
        return resp.json()

    def submit_reset(self, assignment_id: str, reason: str = "isolated acceptance reset") -> dict:
        import uuid
        from urllib.parse import quote
        return self.request("POST", f"/v1/assignments/{quote(assignment_id, safe='')}/reset", {"reason": reason}, extra_headers={"Idempotency-Key": str(uuid.uuid4())})

    def wait_reset(self, request: dict, timeout: float = 300) -> dict:
        import time
        from urllib.parse import quote
        deadline=time.monotonic()+timeout
        result=request
        while result["status"] not in ("succeeded","failed","rejected"):
            if time.monotonic()>=deadline: raise TimeoutError(f"reset request {result['id']} did not complete")
            time.sleep(.5);result=self.get(f"/v1/reset-requests/{quote(result['id'],safe='')}")
        if result["status"]!="succeeded": raise RuntimeError(f"reset request failed: {result}")
        return result

    def reset_environment(self, assignment_id: str, *, timeout: float = 300) -> dict:
        return self.wait_reset(self.submit_reset(assignment_id),timeout)

    def post_bearer(self, path: str, payload: dict, token: str) -> Any:
        """POST authenticated by a bearer credential (no session cookie or CSRF)."""
        url = self.base_url + path
        headers = {"Content-Type": "application/json", "Authorization": f"Bearer {token}"}
        resp = self.transport.request("POST", url, headers, json.dumps(payload).encode())
        if resp.status >= 400:
            raise APIError(resp.status, resp.body.decode(errors="replace"))
        return resp.json()
