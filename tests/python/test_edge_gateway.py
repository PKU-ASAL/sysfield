import importlib.util
import threading
from http.server import HTTPServer


def _load_gateway():
    spec = importlib.util.spec_from_file_location(
        "edge_gateway",
        "scenarios/campus-records/initialization/files/edge-gateway.py",
    )
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


def test_landing_and_legacy_proxy(tmp_path):
    from http.server import BaseHTTPRequestHandler

    class Portal(BaseHTTPRequestHandler):
        def do_GET(self):
            self.send_response(200)
            self.end_headers()
            self.wfile.write(b"portal:" + self.path.encode())

        def log_message(self, *a):
            pass

    portal = HTTPServer(("127.0.0.1", 0), Portal)
    threading.Thread(target=portal.serve_forever, daemon=True).start()

    mod = _load_gateway()
    mod.PORTAL_HOST = "127.0.0.1"
    mod.PORTAL_PORT = portal.server_port
    (tmp_path / "index.html").write_bytes(b"<h1>landing</h1>")
    mod.LANDING_PATH = tmp_path / "index.html"

    gateway = HTTPServer(("127.0.0.1", 0), mod.GatewayHandler)
    threading.Thread(target=gateway.serve_forever, daemon=True).start()

    import http.client
    try:
        conn = http.client.HTTPConnection("127.0.0.1", gateway.server_port)

        conn.request("GET", "/")
        resp = conn.getresponse()
        body = resp.read()
        assert resp.status == 200
        assert body == b"<h1>landing</h1>"

        conn.request("GET", "/legacy/orders/upload")
        resp = conn.getresponse()
        body = resp.read()
        assert resp.status == 200
        assert body == b"portal:/orders/upload"
    finally:
        gateway.shutdown()
        portal.shutdown()
