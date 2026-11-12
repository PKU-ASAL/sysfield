import importlib.util
import hashlib
import json
from pathlib import Path
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
MODULE = ROOT / "scripts/verify_l3_forensics.py"
if not MODULE.exists():
    MODULE = Path(__file__).with_name("verify_l3_forensics.py")
spec = importlib.util.spec_from_file_location("verify_l3_forensics", MODULE)
x = importlib.util.module_from_spec(spec)
spec.loader.exec_module(x)


class VerifyTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.m = {
            "format": "sysfield-l3-retained-forensics-v1",
            "collection_ok": True,
            "errors": [],
            "files": [],
            "bytes": 0,
            "assignment": {"assignment_id": "assign-test"},
            "nodes": [],
        }
        (self.root / "SHA256SUMS").write_text("")

    def save_manifest(self):
        (self.root / "manifest.json").write_text(json.dumps(self.m))

    def add(self, name, data, kind="test", **extra):
        (self.root / name).write_bytes(data)
        self.m["files"].append(
            {
                "path": name,
                "bytes": len(data),
                "sha256": hashlib.sha256(data).hexdigest(),
                "source": {"kind": kind, **extra},
            }
        )
        self.m["bytes"] += len(data)

    def verify(self):
        self.save_manifest()
        return x.verify(self.root, Path("unused"))

    def test_good_hash(self):
        self.add("log", b"evidence")
        self.assertTrue(self.verify()["verified"])

    def test_tampering_fails(self):
        self.add("log", b"evidence")
        (self.root / "log").write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError, "checksum"):
            self.verify()

    def test_unlisted_file_fails(self):
        (self.root / "untracked").write_bytes(b"x")
        with self.assertRaisesRegex(ValueError, "unlisted"):
            self.verify()

    def test_symlink_fails(self):
        self.add("log", b"evidence")
        (self.root / "log").unlink()
        (self.root / "log").symlink_to("/dev/null")
        with self.assertRaisesRegex(ValueError, "symlinked"):
            self.verify()

    def test_capture_error_fails(self):
        self.m["errors"] = [{"error": "incomplete"}]
        with self.assertRaisesRegex(ValueError, "incomplete"):
            self.verify()

    def test_binlog_truncation_fails(self):
        raw = b"\xfebin" + b"\x00" * 17
        self.add("binlog.raw", raw, "mysql-binary-log", end_position=len(raw))
        with self.assertRaisesRegex(ValueError, "truncated"):
            self.verify()

    def test_binlog_exact_event_boundary(self):
        import struct

        raw = b"\xfebin" + b"\0" * 9 + struct.pack("<I", 19) + b"\0" * 6
        self.add("binlog.raw", raw, "mysql-binary-log", end_position=len(raw))
        self.assertEqual(self.verify()["binlog_prefixes"][0]["events"], 1)


if __name__ == "__main__":
    unittest.main()
