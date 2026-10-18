import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import threading

from scripts.archive_export import download


def test_archive_export_resumes_and_verifies_sha256(tmp_path: Path) -> None:
    payload = b"immutable archive data" * 10000
    etag = '"' + hashlib.sha256(payload).hexdigest() + '"'
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self) -> None:
            requests.append((self.headers.get("Range"), self.headers.get("Authorization")))
            start = int(self.headers.get("Range", "bytes=0-").split("=")[1].split("-")[0])
            self.send_response(206 if start else 200)
            self.send_header("ETag", etag)
            self.send_header("Content-Length", str(len(payload) - start))
            if start:
                self.send_header("Content-Range", f"bytes {start}-{len(payload) - 1}/{len(payload)}")
            self.end_headers()
            self.wfile.write(payload[start:])

        def log_message(self, *_args) -> None:
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        output = tmp_path / "export.zip"
        part = output.with_name(output.name + ".part")
        part.write_bytes(payload[:4096])
        part.with_name(part.name + ".etag").write_text(etag + "\n")
        download(f"http://127.0.0.1:{server.server_port}", "00000000-0000-0000-0000-000000000001", "secret", output)
        assert output.read_bytes() == payload
        assert requests == [("bytes=4096-", "Bearer secret")]
        assert not part.exists()
    finally:
        server.shutdown()
        thread.join()
        server.server_close()
