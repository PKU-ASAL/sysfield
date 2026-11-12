"""Focused regression tests; no Docker or running platform required."""

import argparse
import importlib.util
import io
import json
from pathlib import Path
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
MODULE = ROOT / "scripts" / "export_l3_forensics.py"
if not MODULE.exists():
    MODULE = Path(__file__).with_name("export_l3_forensics.py")
spec = importlib.util.spec_from_file_location("l3_forensics", MODULE)
x = importlib.util.module_from_spec(spec)
spec.loader.exec_module(x)


def args(output):
    return argparse.Namespace(
        output=output,
        assignment="assign-test",
        max_file_bytes=1048576,
        max_total_bytes=4 * 1048576,
        platform_db="unused",
        observation_token_file=None,
        observation_helper=Path("unused"),
        gateway_url="http://localhost",
        skip_observations=True,
    )


def archive(name="access.log", kind=tarfile.REGTYPE, data=b"test"):
    b = io.BytesIO()
    with tarfile.open(fileobj=b, mode="w") as tf:
        m = tarfile.TarInfo(name)
        m.type = kind
        if kind == tarfile.REGTYPE:
            m.size = len(data)
            tf.addfile(m, io.BytesIO(data))
        else:
            m.linkname = "/etc/shadow"
            tf.addfile(m)
    return b.getvalue()


class Paths(unittest.TestCase):
    def test_all_expected_nodes(self):
        self.assertEqual(len(x.EXPECTED), 44)

    def test_retained_nonstandard_sources(self):
        for node, path in [
            ("clamav-dmz", "/var/lib/ws-fmon/events.jsonl"),
            ("tengine", "/usr/local/nginx/logs/error.log"),
            ("gw_core", "/var/tmp/frr/staticd.132/logbuf.133"),
            ("fileserver", "/run/samba/smbXsrv_session_global.tdb"),
            ("sl-mgt", "/app/data/mgt.db"),
            ("kkfileview", "/tmp/.jodconverter/user/GraphicsRenderTests.log"),
            ("honeypot-office", "/srv/cowrie/var/lib/cowrie/tty/session"),
            ("honeypot-office", "/srv/cowrie/var/lib/cowrie/downloads/sha256"),
            ("gogs", "/data/gogs/log/hooks/post-receive.log.1"),
            ("jenkins", "/var/jenkins_home/jobs/a/builds/2/build.xml"),
            ("ci-release", "/var/lib/artifact-cache/publish-history.jsonl"),
            ("app1", "/var/lib/release-service/state/history.json"),
            ("tengine", "/var/log/nginx/field-access.jsonl.1.gz"),
            ("metabase", "/metabase.db.mv.db"),
        ]:
            with self.subTest(node=node, path=path):
                self.assertTrue(x.allowed_path(node, path))

    def test_refuses_credentials_and_cross_node_paths(self):
        for node, path in [
            ("gogs", "/data/gogs/conf/app.ini"),
            ("gogs", "/data/gogs/gogs.db"),
            ("sso", "/root/.ssh/id_rsa"),
            ("app1", "/srv/cowrie/var/lib/cowrie/tty/a"),
            ("tengine", "/var/log/../../etc/shadow"),
            ("tengine", "/var/log/a\nb"),
            ("tengine", "/var/log/a\x00b"),
        ]:
            self.assertFalse(x.allowed_path(node, path))

    def test_regular_tar_content_only(self):
        self.assertEqual(x.safe_tar_file(archive())[0], b"test")
        for name, kind in [
            ("../oops", tarfile.REGTYPE),
            ("/etc/shadow", tarfile.REGTYPE),
            ("log", tarfile.SYMTYPE),
            ("log", tarfile.LNKTYPE),
            ("log", tarfile.FIFOTYPE),
        ]:
            with self.subTest(name=name, kind=kind), self.assertRaises(ValueError):
                x.safe_tar_file(archive(name, kind))

    def test_identifiers(self):
        self.assertEqual(x.identifier("assign-abc_123"), "assign-abc_123")
        for s in ["a/b", "a' OR 1=1", "a\nb", ""]:
            with self.assertRaises(ValueError):
                x.identifier(s)


class Evidence(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.out = Path(self.tmp.name) / "evidence"
        self.ex = x.Exporter(args(self.out))

    def tearDown(self):
        self.tmp.cleanup()

    def test_nonoverwrite_and_limits(self):
        self.ex.save("a", b"evidence", {"kind": "test"})
        with self.assertRaises(FileExistsError):
            self.ex.save("a", b"b", {})
        with self.assertRaises(ValueError):
            self.ex.save("../escape", b"b", {})
        self.ex.a.max_total_bytes = self.ex.bytes
        with self.assertRaises(RuntimeError):
            self.ex.save("b", b"b", {})
        with self.assertRaises(ValueError):
            x.Exporter(args(self.out))

    def test_no_canonical_archive_output(self):
        with self.assertRaises(ValueError):
            x.Exporter(args(Path(self.tmp.name) / "campaigns/observations/a"))

    def test_symlink_not_followed(self):
        with patch.object(self.ex, "required", return_value=b"/etc/shadow\n") as call:
            self.ex.file("tengine", "cid", Path("nodes/tengine"), "/var/log/link")
        self.assertEqual(call.call_count, 1)
        self.assertEqual(self.ex.m["sources"][0]["status"], "symlink-not-followed")
        self.assertEqual(self.ex.m["files"], [])

    def test_partial_snapshot_not_success(self):
        with patch.object(self.ex, "mapping", side_effect=ValueError("missing")):
            self.assertEqual(self.ex.execute(), 2)
        m = json.loads((self.out / "manifest.json").read_text())
        self.assertFalse(m["collection_ok"])
        self.assertFalse(m["all_past_actions_recorded"])
        self.assertTrue(m["errors"])

    def test_pg_count_mismatch_is_error(self):
        payload = b'{"type":"count","table":"test","count":2}\n{"type":"row","table":"test","row":{}}\n'
        with patch.object(self.ex, "psql", return_value=payload):
            with self.assertRaises(ValueError):
                self.ex.pg_tables("cid", Path("rows.gz"), ["test"], "u", "db")
        self.assertEqual(self.ex.m["files"], [])

    def test_inventory_missing_nodes_not_success(self):
        c = {
            "Config": {
                "Labels": {"sysbox.resource_name": "app1", "sysbox.topology": "t"}
            }
        }
        with patch.object(
            self.ex, "required", side_effect=[b"cid\n", json.dumps([c]).encode()]
        ):
            self.ex.inventory({"topology_name": "t"})
        self.assertTrue(self.ex.m["errors"])

    def test_sqlite_projection_does_not_export_password(self):
        db = Path(self.tmp.name) / "audit.db"
        with sqlite3.connect(db) as conn:
            conn.execute("CREATE TABLE user(id INTEGER, name TEXT, passwd TEXT)")
            conn.execute("INSERT INTO user VALUES (1,'alice','do-not-export')")
            conn.execute("CREATE TABLE action(id INTEGER, content TEXT)")
            conn.execute("INSERT INTO action VALUES(1,'probe')")
        payload = [str(db), ["action"], {"user": ["id", "name"]}]
        data = subprocess.check_output(
            [sys.executable, "-c", x.SQLITE_PROGRAM, json.dumps(payload)]
        )
        self.assertNotIn(b"do-not-export", data)
        self.assertNotIn(b"passwd", data)
        self.assertIn(b"probe", data)
        self.assertEqual(
            sum(json.loads(v)["type"] == "row" for v in data.splitlines()), 2
        )

    def test_canonical_required_unless_explicit_skip(self):
        r = subprocess.run(
            [
                sys.executable,
                str(MODULE),
                "--assignment",
                "a",
                "--output",
                str(self.out / "not-created"),
            ],
            capture_output=True,
        )
        self.assertNotEqual(r.returncode, 0)
        self.assertFalse((self.out / "not-created").exists())

    def test_command_limit_fails_without_truncated_success(self):
        with self.assertRaises(RuntimeError):
            self.ex.run([sys.executable, "-c", 'print("x"*3000)'], limit=100)

    def test_intentional_canonical_skip_documented(self):
        self.ex.observations({"generation": 0})
        self.assertTrue(
            any("explicitly skipped" in s for s in self.ex.m["limitations"])
        )

    def test_busybox_network_fallback_is_retained(self):
        with patch.object(
            self.ex, "docker", return_value=(1, b"", b"no -j")
        ), patch.object(
            self.ex, "required", return_value=b"=== /proc/net/route\nIface\n"
        ):
            self.ex.network("app1", "cid", Path("nodes/app1"))
        self.assertTrue((self.out / "nodes/app1/network-proc.txt").exists())
        self.assertFalse(self.ex.m["errors"])

    def test_generation_change_fails_export(self):
        first = {"generation": 0}
        final = {"generation": 1}
        with patch.object(self.ex, "mapping", side_effect=[first, final]), patch.object(
            self.ex, "inventory", return_value={}
        ), patch.object(self.ex, "platform"), patch.object(self.ex, "observations"):
            self.assertEqual(self.ex.execute(), 2)
        self.assertIn("generation", self.ex.m["errors"][-1]["error"])

    def test_canonical_stream_budget_is_enforced_before_write(self):
        helper = Path(self.tmp.name) / "helper.py"
        helper.write_text(
            "def copy_chunk(source,target,*args,**kw): target.write(b'1234567890')\ndef download(*args):\n import io\n copy_chunk(None,io.BytesIO())\n return {'complete':True}\n"
        )
        token = Path(self.tmp.name) / "token"
        token.write_text("not-real")
        token.chmod(0o600)
        self.ex.a.observation_helper = helper
        self.ex.a.observation_token_file = token
        self.ex.a.skip_observations = False
        self.ex.a.max_total_bytes = 65540
        with self.assertRaisesRegex(ValueError, "budget exceeded"):
            self.ex.observations({"generation": 0})


if __name__ == "__main__":
    unittest.main()
