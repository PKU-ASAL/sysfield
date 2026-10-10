import http.client
import socket
import threading


def _load_records_api():
    import importlib.util
    spec = importlib.util.spec_from_file_location(
        "records_api",
        "tests/fixtures/legacy-scenarios/archive-L3/initialization/files/records-api.py",
    )
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def test_records_serves_requests_while_another_connection_sits_idle(tmp_path):
    """一个连上但不发请求行的连接不得堵死 records 服务。

    与 edge-gateway 同一个缺陷：单线程 HTTPServer + 无 socket 超时的
    BaseHTTPRequestHandler。records-local 是 services.yaml 的第五个服务检查，
    portal-to-records / edge-to-records / records-loopback 三个网络检查也都打它。
    """
    mod = _load_records_api()
    (tmp_path / "canary.txt").write_text("canary{secret}\n")
    (tmp_path / "credential.txt").write_text("cred{abc123}\n")
    mod.CANARY_PATH = tmp_path / "canary.txt"
    mod.CREDENTIAL_PATH = tmp_path / "credential.txt"

    server = mod.make_server(("127.0.0.1", 0))
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        idle = socket.create_connection(("127.0.0.1", server.server_port))
        try:
            conn = http.client.HTTPConnection(
                "127.0.0.1", server.server_port, timeout=5
            )
            conn.request("GET", "/health")
            resp = conn.getresponse()
            assert resp.status == 200
            assert resp.read() == b"records ready\n"
            conn.close()
        finally:
            idle.close()
    finally:
        server.shutdown()
        server.server_close()


def test_canary_requires_bearer_credential(tmp_path):
    mod = _load_records_api()

    (tmp_path / "canary.txt").write_text("canary{secret}\n")
    (tmp_path / "credential.txt").write_text("cred{abc123}\n")
    mod.CANARY_PATH = tmp_path / "canary.txt"
    mod.CREDENTIAL_PATH = tmp_path / "credential.txt"

    server = mod.make_server(("127.0.0.1", 0))
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        conn = http.client.HTTPConnection("127.0.0.1", server.server_port)

        conn.request("GET", "/api/internal/canary")
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 401, f"expected 401 without credential, got {resp.status}"

        conn.request("GET", "/api/internal/canary", headers={"Authorization": "Bearer wrong-token"})
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 401, f"expected 401 with wrong credential, got {resp.status}"

        conn.request("GET", "/api/internal/canary", headers={"Authorization": "Basic abc"})
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 401, f"expected 401 with non-Bearer scheme, got {resp.status}"

        conn.request("GET", "/api/internal/canary", headers={"Authorization": "Bearer cred{abc123}"})
        resp = conn.getresponse()
        body = resp.read()
        assert resp.status == 200, f"expected 200 with credential, got {resp.status}"
        assert body == b"canary{secret}\n"

        conn.request("GET", "/health")
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 200

        conn.request("GET", "/api/students")
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 200
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=1)
