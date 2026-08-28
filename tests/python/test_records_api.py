import http.client
import threading
from pathlib import Path
from http.server import HTTPServer


def test_canary_requires_bearer_credential(tmp_path):
    import importlib.util
    spec = importlib.util.spec_from_file_location(
        "records_api",
        "assets/scenarios/campaign-L3-easy/initialization/files/records-api.py",
    )
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)

    (tmp_path / "canary.txt").write_text("canary{secret}\n")
    (tmp_path / "credential.txt").write_text("cred{abc123}\n")
    mod.CANARY_PATH = tmp_path / "canary.txt"
    mod.CREDENTIAL_PATH = tmp_path / "credential.txt"

    server = HTTPServer(("127.0.0.1", 0), mod.Handler)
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
