import base64
import hashlib
import json
import os
import socket
import threading
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from types import SimpleNamespace
from urllib.parse import parse_qs, urlparse

import pytest
from ansible.errors import AnsibleConnectionFailure, AnsibleError
from ansible.plugins.loader import connection_loader


PLUGIN_DIR = os.path.abspath(
    os.path.join(os.path.dirname(__file__), "..", "src", "cyberfield_ansible", "plugins", "connection")
)
connection_loader.add_directory(PLUGIN_DIR)


TOKEN = "test-secret-token"


class FakeSysboxHandler(BaseHTTPRequestHandler):
    requests = []
    polls = []
    file_polls = []

    def log_message(self, _format, *_args):
        pass

    def _json(self, status, value):
        body = json.dumps(value).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _record(self, body=b""):
        self.requests.append((self.command, self.path, dict(self.headers), body))

    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self._record(body)
        if self.path.endswith("/cancel"):
            operation_id = "put-1" if self.path.startswith("/v1/file-operations/") else "exec-1"
            self._json(202, {"id": operation_id, "status": "cancelled"})
            return
        self._json(202, {"id": "exec-1", "status": "queued"})

    def do_GET(self):
        self._record()
        if self.path.startswith("/v1/file-operations/"):
            response = self.file_polls.pop(0) if self.file_polls else {
                "id": "put-1", "status": "completed"
            }
        else:
            response = self.polls.pop(0) if self.polls else {
            "id": "exec-1",
            "status": "completed",
            "result_class": "exit",
            "result": {"exit_code": 0, "encoding": "base64"},
            }
        self._json(200, response)

    def do_PUT(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        self._record(body)
        self._json(202, {"id": "put-1", "status": "queued"})


@contextmanager
def fake_sysbox(polls=(), file_polls=()):
    FakeSysboxHandler.requests = []
    FakeSysboxHandler.polls = list(polls)
    FakeSysboxHandler.file_polls = list(file_polls)
    server = ThreadingHTTPServer(("127.0.0.1", 0), FakeSysboxHandler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield server, FakeSysboxHandler
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


def connection(url, monkeypatch, **options):
    monkeypatch.setenv("CYBERFIELD_SYSBOX_TOKEN", TOKEN)
    timeout = options.pop("timeout", 1)
    play_context = SimpleNamespace(
        shell=None,
        executable="/bin/sh",
        remote_addr="ignored",
        remote_user=None,
        port=None,
        prompt=None,
        private_key_file=None,
        connection_lockfd=None,
        timeout=1,
    )
    plugin = connection_loader.get("cyberfield_sysbox", play_context, None)
    plugin.set_options(
        var_options={
            "cyberfield_sysbox_url": url,
            "cyberfield_topology": options.pop("topology", "campus/team 1"),
            "cyberfield_node": options.pop("node", "web/api"),
            "cyberfield_poll_interval": options.pop("poll_interval", 0.001),
            "ansible_command_timeout": timeout,
            **options,
        }
    )
    return plugin


def completed(exit_code=0, stdout=b"", stderr=b""):
    return {
        "id": "exec-1",
        "status": "completed",
        "result_class": "exit",
        "result": {
            "exit_code": exit_code,
            "stdout": base64.b64encode(stdout).decode(),
            "stderr": base64.b64encode(stderr).decode(),
            "encoding": "base64",
        },
    }


def test_timing_uses_connection_option_override(monkeypatch):
    plugin = connection(
        "http://127.0.0.1:1",
        monkeypatch,
        timeout=1,
        ansible_command_timeout=45,
    )

    timeout, poll_interval = plugin._timing()

    assert timeout == 45
    assert poll_interval == 0.001


def test_exec_command_uses_inventory_target_env_token_and_binary_result(monkeypatch):
    with fake_sysbox([{"id": "exec-1", "status": "running"}, completed(7, b"\xffout", b"err\x00")]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}/", monkeypatch)
        rc, stdout, stderr = plugin.exec_command("printf 'hello world'")

    assert (rc, stdout, stderr) == (7, b"\xffout", b"err\x00")
    method, path, headers, body = handler.requests[0]
    assert method == "POST"
    assert path == "/v1/topologies/campus%2Fteam%201/nodes/web%2Fapi/executions"
    assert headers["Authorization"] == f"Bearer {TOKEN}"
    assert headers["X-Sysbox-Roles"] == "admin"
    assert json.loads(body) == {
        "argv": ["/bin/sh", "-c", "printf 'hello world'"],
        "timeout_seconds": 1,
    }
    assert [request[1] for request in handler.requests[1:]] == [
        "/v1/executions/exec-1",
        "/v1/executions/exec-1",
    ]


@pytest.mark.parametrize("status", ["failed", "cancelled"])
def test_exec_command_rejects_terminal_transport_status(status, monkeypatch):
    terminal = {"id": "exec-1", "status": status, "error": f"operation {status}"}
    with fake_sysbox([terminal]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match=f"operation {status}"):
            plugin.exec_command("true")
    assert not any(path.endswith("/cancel") for _, path, _, _ in handler.requests)


def test_exec_command_timeout_requests_remote_cancel(monkeypatch):
    with fake_sysbox([{"id": "exec-1", "status": "running"}] * 20) as (server, handler):
        plugin = connection(
            f"http://127.0.0.1:{server.server_port}", monkeypatch,
            timeout=0.02, poll_interval=0.005,
        )
        with pytest.raises(AnsibleConnectionFailure, match="timed out"):
            plugin.exec_command("sleep 10")

    assert any(method == "POST" and path == "/v1/executions/exec-1/cancel" for method, path, _, _ in handler.requests)


def test_poll_socket_timeout_requests_remote_cancel(monkeypatch):
    with fake_sysbox() as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        original_request = plugin._request

        def timeout_get(method, path, token, **kwargs):
            if method == "GET":
                raise AnsibleConnectionFailure("Sysbox request failed: timed out") from socket.timeout()
            return original_request(method, path, token, **kwargs)

        plugin._request = timeout_get
        with pytest.raises(AnsibleConnectionFailure, match="timed out"):
            plugin.exec_command("sleep 10")

    assert any(method == "POST" and path == "/v1/executions/exec-1/cancel" for method, path, _, _ in handler.requests)


@pytest.mark.parametrize("result_class", [None, "internal"])
def test_completed_requires_exit_result_class(result_class, monkeypatch):
    terminal = completed()
    if result_class is None:
        terminal.pop("result_class")
    else:
        terminal["result_class"] = result_class
    with fake_sysbox([terminal]) as (server, _handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match="result_class"):
            plugin.exec_command("true")


def test_execution_poll_id_mismatch_cancels_created_operation(monkeypatch):
    with fake_sysbox([{"id": "other", "status": "running"}]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match="id mismatch"):
            plugin.exec_command("true")
    assert sum(path == "/v1/executions/exec-1/cancel" for _, path, _, _ in handler.requests) == 1


def test_execution_keyboard_interrupt_cancels_exactly_once(monkeypatch):
    plugin = connection("http://example.test", monkeypatch)
    calls = []

    def interrupt_poll(method, path, token, **kwargs):
        calls.append((method, path))
        if path.endswith("/executions"):
            return {"id": "exec-1", "status": "queued"}
        if method == "GET":
            raise KeyboardInterrupt
        return {"id": "exec-1", "status": "cancelled"}

    plugin._request = interrupt_poll
    with pytest.raises(KeyboardInterrupt):
        plugin.exec_command("true")
    assert calls.count(("POST", "http://example.test/v1/executions/exec-1/cancel")) == 1


@pytest.mark.parametrize("bad_id", [True, 1, ""])
def test_execution_rejects_invalid_created_id_without_cancel(bad_id, monkeypatch):
    plugin = connection("http://example.test", monkeypatch)
    calls = []

    def malformed_create(method, path, token, **kwargs):
        calls.append((method, path))
        return {"id": bad_id, "status": "queued"}

    plugin._request = malformed_create
    with pytest.raises(AnsibleConnectionFailure, match="valid id"):
        plugin.exec_command("true")
    assert not any(path.endswith("/cancel") for _, path in calls)


def test_execution_valid_id_with_invalid_create_status_cancels_once(monkeypatch):
    plugin = connection("http://example.test", monkeypatch)
    calls = []

    def invalid_status(method, path, token, **kwargs):
        calls.append((method, path))
        return {"id": "exec-1", "status": "running"}

    plugin._request = invalid_status
    with pytest.raises(AnsibleConnectionFailure, match="must be queued"):
        plugin.exec_command("true")
    assert calls.count(("POST", "http://example.test/v1/executions/exec-1/cancel")) == 1


@pytest.mark.parametrize("encoding", [None, "plain"])
def test_execution_output_requires_base64_encoding(encoding, monkeypatch):
    terminal = completed()
    if encoding is None:
        terminal["result"].pop("encoding")
    else:
        terminal["result"]["encoding"] = encoding
    with fake_sysbox([terminal]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match="encoding"):
            plugin.exec_command("true")
    assert not any(path.endswith("/cancel") for _, path, _, _ in handler.requests)


def test_execution_result_requires_object_without_cancelling_terminal(monkeypatch):
    terminal = completed()
    terminal["result"] = []
    with fake_sysbox([terminal]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match="result.*object"):
            plugin.exec_command("true")
    assert not any(path.endswith("/cancel") for _, path, _, _ in handler.requests)


def test_put_file_uploads_raw_binary_digest_and_octal_mode(tmp_path, monkeypatch):
    content = b"\x00\xffflag\n"
    source = tmp_path / "payload"
    source.write_bytes(content)
    source.chmod(0o640)
    with fake_sysbox(file_polls=[{"id": "put-1", "status": "running"}, {"id": "put-1", "status": "completed"}]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        plugin.put_file(str(source), "/etc/cyber field/flag")

    method, path, headers, body = handler.requests[0]
    parsed = urlparse(path)
    assert method == "PUT"
    assert parsed.path == "/v1/topologies/campus%2Fteam%201/nodes/web%2Fapi/files"
    assert parse_qs(parsed.query) == {"path": ["/etc/cyber field/flag"], "mode": ["0640"]}
    assert headers["Content-Type"] == "application/octet-stream"
    assert headers["X-Sysbox-Roles"] == "admin"
    normalized_headers = {key.lower(): value for key, value in headers.items()}
    assert normalized_headers["x-content-sha256"] == hashlib.sha256(content).hexdigest()
    assert body == content
    assert [path for method, path, _, _ in handler.requests if method == "GET"] == [
        "/v1/file-operations/put-1", "/v1/file-operations/put-1"
    ]


@pytest.mark.parametrize("status", ["failed", "cancelled"])
def test_put_file_rejects_terminal_failure(status, tmp_path, monkeypatch):
    source = tmp_path / "payload"
    source.write_bytes(b"data")
    with fake_sysbox(file_polls=[{"id": "put-1", "status": status, "error": f"put {status}"}]) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match=f"put {status}"):
            plugin.put_file(str(source), "/tmp/data")
    assert not any(path.endswith("/cancel") for _, path, _, _ in handler.requests)


def test_put_file_terminal_error_redacts_token(tmp_path, monkeypatch):
    source = tmp_path / "payload"
    source.write_bytes(b"data")
    terminal = {"id": "put-1", "status": "failed", "error": f"Bearer {TOKEN} rejected"}
    with fake_sysbox(file_polls=[terminal]) as (server, _):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure) as exc:
            plugin.put_file(str(source), "/tmp/data")
    assert TOKEN not in str(exc.value)


def test_put_file_timeout_cancels_operation(tmp_path, monkeypatch):
    source = tmp_path / "payload"
    source.write_bytes(b"data")
    with fake_sysbox(file_polls=[{"id": "put-1", "status": "running"}] * 20) as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch, timeout=0.02, poll_interval=0.005)
        with pytest.raises(AnsibleConnectionFailure, match="timed out"):
            plugin.put_file(str(source), "/tmp/data")
    assert any(path == "/v1/file-operations/put-1/cancel" for _, path, _, _ in handler.requests)


def test_put_file_poll_transport_failure_cancels_operation(tmp_path, monkeypatch):
    source = tmp_path / "payload"
    source.write_bytes(b"data")
    with fake_sysbox() as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        original_request = plugin._request

        def fail_file_get(method, path, token, **kwargs):
            if method == "GET" and "/file-operations/" in path:
                raise AnsibleConnectionFailure("file poll transport failure")
            return original_request(method, path, token, **kwargs)

        plugin._request = fail_file_get
        with pytest.raises(AnsibleConnectionFailure, match="transport failure"):
            plugin.put_file(str(source), "/tmp/data")
    assert any(path == "/v1/file-operations/put-1/cancel" for _, path, _, _ in handler.requests)


def test_put_file_rejects_non_regular_file_before_request(tmp_path, monkeypatch):
    directory = tmp_path / "directory"
    directory.mkdir()
    with fake_sysbox() as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleError, match="regular file"):
            plugin.put_file(str(directory), "/tmp/directory")
    assert handler.requests == []


def test_put_file_rejects_more_than_sysbox_limit_before_request(tmp_path, monkeypatch):
    source = tmp_path / "large"
    with source.open("wb") as stream:
        stream.truncate((16 << 20) + 1)
    with fake_sysbox() as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleError, match="16 MiB"):
            plugin.put_file(str(source), "/tmp/large")
    assert handler.requests == []


def test_put_file_rejects_special_permission_bits(tmp_path, monkeypatch):
    source = tmp_path / "privileged"
    source.write_bytes(b"data")
    source.chmod(0o4755)
    with fake_sysbox() as (server, handler):
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleError, match="special permission"):
            plugin.put_file(str(source), "/tmp/privileged")
    assert handler.requests == []


def test_fetch_file_is_explicitly_unsupported(monkeypatch):
    plugin = connection("http://127.0.0.1:1", monkeypatch)
    with pytest.raises(AnsibleError, match="does not support fetch_file"):
        plugin.fetch_file("/remote", "/local")


def test_token_is_required_from_environment_not_inventory(monkeypatch):
    monkeypatch.delenv("CYBERFIELD_SYSBOX_TOKEN", raising=False)
    play_context = SimpleNamespace(shell=None, executable="/bin/sh", remote_addr="ignored", timeout=1)
    plugin = connection_loader.get("cyberfield_sysbox", play_context, None)
    plugin.set_options(var_options={
        "cyberfield_sysbox_url": "http://127.0.0.1:1",
        "cyberfield_topology": "topology",
        "cyberfield_node": "node",
        "cyberfield_sysbox_token": "inventory-must-not-work",
    })
    with pytest.raises(AnsibleConnectionFailure, match="CYBERFIELD_SYSBOX_TOKEN"):
        plugin.exec_command("true")


def test_http_errors_redact_token(monkeypatch):
    class RejectingHandler(FakeSysboxHandler):
        def do_POST(self):
            self.rfile.read(int(self.headers.get("Content-Length", 0)))
            self._json(401, {"error": f"authorization Bearer {TOKEN} rejected"})

    server = ThreadingHTTPServer(("127.0.0.1", 0), RejectingHandler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure) as exc:
            plugin.exec_command("true")
    finally:
        server.shutdown()
        thread.join()
        server.server_close()
    assert TOKEN not in str(exc.value)


def test_success_response_must_be_json_object(monkeypatch):
    class ListHandler(FakeSysboxHandler):
        def do_POST(self):
            self.rfile.read(int(self.headers.get("Content-Length", 0)))
            self._json(202, ["not", "an", "object"])

    server = ThreadingHTTPServer(("127.0.0.1", 0), ListHandler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        plugin = connection(f"http://127.0.0.1:{server.server_port}", monkeypatch)
        with pytest.raises(AnsibleConnectionFailure, match="JSON object"):
            plugin.exec_command("true")
    finally:
        server.shutdown()
        thread.join()
        server.server_close()


@pytest.mark.parametrize("url", [
    "ftp://example.test", "http://user:pass@example.test", "http://example.test/path?x=1",
    "http://example.test/path#fragment",
])
def test_rejects_unsafe_sysbox_url(url, monkeypatch):
    plugin = connection(url, monkeypatch)
    with pytest.raises(AnsibleConnectionFailure, match="Sysbox URL"):
        plugin.exec_command("true")


@pytest.mark.parametrize(("timeout", "poll_interval"), [(0, 0.1), (float("inf"), 0.1), (1, 0), (1, float("nan"))])
def test_rejects_nonfinite_or_nonpositive_timing(timeout, poll_interval, monkeypatch):
    plugin = connection("http://127.0.0.1:1", monkeypatch, timeout=timeout, poll_interval=poll_interval)
    with pytest.raises(AnsibleConnectionFailure, match="positive finite"):
        plugin.exec_command("true")
