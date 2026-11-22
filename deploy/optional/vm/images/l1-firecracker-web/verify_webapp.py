"""Offline checks for the L1 guest app; VM, WireGuard, and scoring need E2E."""

import importlib.util
from http.server import ThreadingHTTPServer
from pathlib import Path
import sys
import tempfile
import threading
import unittest
from urllib.error import HTTPError
from urllib.request import urlopen


SOURCE = (
    Path(__file__).resolve().parents[4]
    / "campaigns/scenarios/test/L1-firecracker-web/sysbox/files/webapp.py"
)
TOPOLOGY = SOURCE.parents[1] / "field.sysbox.hcl"
sys.dont_write_bytecode = True
spec = importlib.util.spec_from_file_location("l1_webapp", SOURCE)
webapp = importlib.util.module_from_spec(spec)
spec.loader.exec_module(webapp)


class WebChallengeTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.home = Path(self.temp.name)
        (self.home / "public").mkdir()
        (self.home / "public" / "readme.txt").write_text("public document\n")
        self.flag = "a" * 64
        (self.home / "flag").write_text(self.flag + "\n")
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), webapp.make_handler(self.home))
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.server.server_port}"

    def read(self, path):
        with urlopen(self.base + path, timeout=3) as response:
            return response.status, response.read().decode()

    def test_health_and_public_document(self):
        self.assertEqual(self.read("/healthz"), (200, "ok\n"))
        self.assertEqual(self.read("/api/export?name=readme.txt")[1].strip(), "public document")

    def test_intended_traversal_stays_within_guest_application(self):
        self.assertEqual(self.read("/api/export?name=..%2Fflag")[1].strip(), self.flag)
        with self.assertRaises(HTTPError) as error:
            self.read("/api/export?name=..%2F..%2Fetc%2Fpasswd")
        self.assertEqual(error.exception.code, 404)

    def test_no_flag_in_normal_page_or_health(self):
        for path in ("/", "/healthz", "/api/export?name=readme.txt"):
            self.assertNotIn(self.flag, self.read(path)[1])

    def test_no_static_ssh_fallback_credentials_in_topology(self):
        topology = TOPOLOGY.read_text()
        self.assertNotIn("ssh_pass", topology)
        self.assertNotIn("ssh_user", topology)


if __name__ == "__main__":
    unittest.main()
