"""The scorer talks to the platform with ONE Bearer service credential and never a browser session."""
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from scripts.blue_team import detection_bscore as bscore

CAMPAIGN = "c1"
PLATFORM_TOKEN, DETECTION_TOKEN = "platform-token-value", "detection-token-value"
TARGET = {"assignment_id": "a1", "scenario_revision_id": "r1", "generation": 0, "previous_assignment_ids": []}
SNAPSHOT = {"assignment_id": "a1", "scenario_revision_id": "r1", "generation": 0, "accepted_version": 0,
            "deduction_basis_points": 0, "awards": [], "objective_adjustments": []}


RUNTIME = [{"generation": 0, "diagnosis": "x", "has_runtime": True}]
DETECTION_SOURCES = {"rows": None}


class Recorder:
    def __init__(self):
        self.requests = []


def _server(routes, recorder):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def _serve(self, method):
            body = self.rfile.read(int(self.headers.get("Content-Length", 0) or 0))
            recorder.requests.append((method, self.path, dict(self.headers), body))
            path = self.path.split("?")[0]
            payload = routes(method, path, body)
            data = json.dumps(payload).encode()
            self.send_response(202 if method == "POST" else 200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            self._serve("GET")

        def do_POST(self):
            self._serve("POST")

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return server, f"http://127.0.0.1:{server.server_address[1]}"


def platform_routes(method, path, body):
    if path.endswith("/b-score/targets"):
        return {"targets": [TARGET]}
    if path == "/v1/b-score/snapshot":
        return {"targets": [SNAPSHOT]}
    if path == "/v1/assignments/a1/runtime":
        # Service view: no worker, no operation, only whether the generation ever had runtime.
        return {"assignment_id": "a1", "generation": 0, "generations": RUNTIME}
    if path == "/v1/scoring-adjustments":
        command = json.loads(body)
        return {"request_id": command["request_id"], "request_version": command["version"]}
    raise AssertionError(f"unexpected platform request {method} {path}")


def detection_routes(method, path, body):
    assert path == "/v1/alerts"
    from datetime import datetime, timezone
    rows = DETECTION_SOURCES["rows"]
    if rows is None:
        rows = [{"campaign_id": CAMPAIGN, "assignment_id": "a1", "generation": 0, "state": "active",
                 "updated_at": datetime.now(timezone.utc).isoformat(), "error": None}]
    return {"alerts": [], "has_more": False, "snapshot_revision": 1, "next_cursor": "n", "sources": rows}


@pytest.fixture
def stack(tmp_path, monkeypatch):
    platform_log, detection_log = Recorder(), Recorder()
    platform, platform_url = _server(platform_routes, platform_log)
    detection, detection_url = _server(detection_routes, detection_log)
    (tmp_path / "platform").write_text(PLATFORM_TOKEN + "\n")
    (tmp_path / "detection").write_text(DETECTION_TOKEN + "\n")
    for name, value in {"BSCORE_PLATFORM_URL": platform_url, "BSCORE_DETECTION_URL": detection_url,
                        "BSCORE_CAMPAIGN": CAMPAIGN, "BSCORE_DATA": str(tmp_path / "data"),
                        "BSCORE_PLATFORM_TOKEN_FILE": str(tmp_path / "platform"),
                        "BSCORE_DETECTION_TOKEN_FILE": str(tmp_path / "detection")}.items():
        monkeypatch.setenv(name, value)
    monkeypatch.delenv("BSCORE_MODE", raising=False)
    monkeypatch.setitem(DETECTION_SOURCES, "rows", None)
    monkeypatch.setitem(RUNTIME[0], "has_runtime", True)
    monkeypatch.setattr("sys.argv", ["detection_bscore", "--once"])
    yield platform_log, detection_log
    platform.shutdown()
    detection.shutdown()


def run():
    return bscore.main()


def posts(log):
    return [request for request in log.requests if request[0] == "POST"]


def test_preview_is_the_default_reads_with_bearer_and_never_posts(stack):
    platform_log, _ = stack
    assert run() == 0
    assert platform_log.requests and not posts(platform_log)
    for _, _, headers, _ in platform_log.requests:
        assert headers["Authorization"] == "Bearer " + PLATFORM_TOKEN
        assert "Cookie" not in headers


def test_publish_posts_with_the_same_platform_credential(stack, monkeypatch):
    monkeypatch.setenv("BSCORE_MODE", "publish")
    SNAPSHOT_BPS = SNAPSHOT["deduction_basis_points"]
    platform_log, _ = stack
    # With no alerts the ratio equals the current 0, so nothing is posted; force a difference.
    monkeypatch.setitem(SNAPSHOT, "deduction_basis_points", 700)
    try:
        assert run() == 0
    finally:
        SNAPSHOT["deduction_basis_points"] = SNAPSHOT_BPS
    sent = posts(platform_log)
    assert len(sent) == 1 and sent[0][1] == "/v1/scoring-adjustments"
    assert sent[0][2]["Authorization"] == "Bearer " + PLATFORM_TOKEN
    assert "Cookie" not in sent[0][2]
    assert json.loads(sent[0][3])["deduction_basis_points"] == 0


def test_detection_is_read_with_its_own_token(stack):
    _, detection_log = stack
    run()
    assert detection_log.requests
    for _, _, headers, _ in detection_log.requests:
        assert headers["Authorization"] == "Bearer " + DETECTION_TOKEN


@pytest.mark.parametrize("mode", ["Publish", "publish ", "dry-run", ""])
def test_invalid_mode_is_rejected_before_any_request(stack, monkeypatch, mode):
    monkeypatch.setenv("BSCORE_MODE", mode)
    platform_log, detection_log = stack
    with pytest.raises(ValueError, match="BSCORE_MODE"):
        run()
    assert not platform_log.requests and not detection_log.requests


def test_a_generation_without_runtime_needs_no_detection_source(stack, monkeypatch):
    """has_runtime=False means it was never deployed: no source row may block scoring."""
    monkeypatch.setitem(RUNTIME[0], "has_runtime", False)
    monkeypatch.setitem(DETECTION_SOURCES, "rows", [])
    assert run() == 0


def test_a_generation_with_runtime_and_no_detection_source_blocks(stack, monkeypatch):
    monkeypatch.setitem(DETECTION_SOURCES, "rows", [])
    assert run() == 1


def test_old_runtime_fields_are_not_consulted(stack, monkeypatch):
    """operation/worker no longer exist; a generation counts only through has_runtime."""
    result = bscore.runtime_generations({"generations": [
        {"generation": 0, "operation": {"x": 1}, "worker": "w", "has_runtime": False},
        {"generation": 1, "has_runtime": True}]})
    assert result == [1]
