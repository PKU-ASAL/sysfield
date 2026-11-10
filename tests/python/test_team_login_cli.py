"""Exercise CLI team authentication over HTTP without starting a real stack."""
import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "scripts"))
import lib


@pytest.fixture
def team_api(monkeypatch, tmp_path):
    monkeypatch.setenv("SYSFIELD_API_TOKEN", "admin-secret")
    monkeypatch.setenv("SYSFIELD_COOKIE_FILE", str(tmp_path / "unused-admin-cookies"))
    monkeypatch.delenv("SYSFIELD_AUTH_ORIGIN", raising=False)
    monkeypatch.delenv("SYSFIELD_REQUEST_ORIGIN", raising=False)
    state = {"requests": [], "session": {"user": {"id": "player"}, "csrf_token": "team-csrf"},
             "assignments": [{"assignment_id": "first", "seat_role": "red", "release": {"available": True}}]}

    class Handler(BaseHTTPRequestHandler):
        def handle_request(self):
            state["requests"].append((self.command, self.path, dict(self.headers)))
            raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
            body = json.loads(raw) if raw else None
            status, payload = 200, {}
            origin = f"http://127.0.0.1:{self.server.server_port}"
            if self.command == "POST" and self.headers.get("Origin") != origin:
                status = 403
            elif self.path == "/auth/team/activate":
                status, payload = 201, {"token": "team-secret"}
                assert body == {"invitation": "one-use-invitation"}
            elif self.path == "/auth/team/join":
                assert body == {"token": "team-secret"}
            elif self.headers.get("Cookie") != "sysfield_session=team-cookie":
                status = 401
            elif self.path == "/auth/session":
                payload = state["session"]
            elif self.path == "/v1/contestant/me":
                payload = {"assignments": state["assignments"]}
            elif self.path.endswith("/activate") and self.headers.get("X-CSRF-Token") != "team-csrf":
                status = 403
            self.send_response(status)
            if self.path == "/auth/team/join" and status == 200:
                self.send_header("Set-Cookie", "sysfield_session=team-cookie; Path=/; HttpOnly")
            self.end_headers()
            self.wfile.write(json.dumps(payload).encode())

        do_GET = handle_request
        do_POST = handle_request

        def log_message(self, *args):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield f"http://127.0.0.1:{server.server_port}", state
    finally:
        server.shutdown()
        server.server_close()
        thread.join()


def test_anonymous_invitation_activation_has_origin_without_admin_credentials(team_api):
    url, state = team_api
    assert lib.http_json(url + "/auth/team/activate", "POST", {"invitation": "one-use-invitation"}) == {"token": "team-secret"}
    headers = state["requests"][0][2]
    assert headers["Origin"] == url
    assert "Authorization" not in headers and "Cookie" not in headers


def test_team_login_establishes_csrf_before_explicit_environment_activation(team_api):
    url, state = team_api
    lib.login_team(url, "team-secret")
    assert [(method, path) for method, path, _ in state["requests"]] == [
        ("POST", "/auth/team/join"), ("GET", "/auth/session"),
        ("GET", "/v1/contestant/me"), ("POST", "/v1/contestant/assignments/first/activate"),
    ]
    for _, _, headers in state["requests"]:
        assert "Authorization" not in headers
    headers = state["requests"][-1][2]
    assert headers["X-Csrf-Token"] == "team-csrf"
    assert headers["Cookie"] == "sysfield_session=team-cookie"


@pytest.mark.parametrize("session", [{"user": None, "csrf_token": "csrf"}, {"user": {"id": "player"}}])
def test_incomplete_team_session_aborts_before_contestant_requests(team_api, session):
    url, state = team_api
    state["session"] = session
    with pytest.raises(RuntimeError, match="CSRF session"):
        lib.login_team(url, "team-secret")
    assert [path for _, path, _ in state["requests"]] == ["/auth/team/join", "/auth/session"]


@pytest.mark.parametrize("unavailable", [
    {"seat_role": "blue"}, {"release": {"available": False}},
    {"retired": True}, {"admin_paused": True}, {"suspend_pending": True},
    {"active": True}, {"outcome": "failed"},
])
def test_team_login_does_not_activate_unavailable_environments(team_api, unavailable):
    url, state = team_api
    state["assignments"][0].update(unavailable)
    lib.login_team(url, "team-secret")
    assert not any(path.endswith("/activate") for _, path, _ in state["requests"])


def test_team_login_selects_first_available_red_environment(team_api):
    url, state = team_api
    state["assignments"] = [
        {"assignment_id": "observer", "seat_role": "blue"},
        {"assignment_id": "locked", "seat_role": "red", "release": {"available": False}},
        {"assignment_id": "first", "seat_role": "red", "release": {"available": True}},
        {"assignment_id": "second", "seat_role": "red", "release": {"available": True}},
    ]
    lib.login_team(url, "team-secret")
    assert [path for _, path, _ in state["requests"] if path.endswith("/activate")] == [
        "/v1/contestant/assignments/first/activate",
    ]


def test_team_login_preserves_existing_active_environment(team_api):
    url, state = team_api
    state["assignments"].append({"assignment_id": "already-active", "seat_role": "red", "active": True})
    lib.login_team(url, "team-secret")
    assert not any(path.endswith("/activate") for _, path, _ in state["requests"])


def test_request_origin_respects_explicit_overrides(monkeypatch):
    monkeypatch.delenv("SYSFIELD_REQUEST_ORIGIN", raising=False)
    monkeypatch.setenv("SYSFIELD_AUTH_ORIGIN", "https://public.example")
    assert lib.request_origin("http://localhost:8080/path") == "https://public.example"
    monkeypatch.setenv("SYSFIELD_REQUEST_ORIGIN", "https://request.example")
    assert lib.request_origin("http://localhost:8080/path") == "https://request.example"
