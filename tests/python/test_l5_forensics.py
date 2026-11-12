"""Offline regression tests for pagination, shellless reads and replay integrity."""

import argparse, copy, importlib.util, json, os, sqlite3, sys, tempfile, unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
S = ROOT / "scripts"
if not (S / "export_l5_forensics.py").exists():
    S = Path(__file__).parent
sys.path.insert(0, str(S))
import export_l5_forensics as x
from l5_forensics_reader import Root
import l5_forensics_reader as reader
import verify_l5_forensics as verify


def args(output):
    return argparse.Namespace(
        output=output,
        assignment="assign-test",
        max_file_bytes=8 << 20,
        max_total_bytes=32 << 20,
        platform_db="unused",
        skip_observations=True,
        observation_token_file=None,
        observation_helper=S / "observation_export.py",
        gateway_url="http://localhost",
        page_size=2,
        max_sessions=100,
        max_commands=1000,
    )


def fake_api(path):
    from urllib.parse import urlsplit, parse_qs

    p = urlsplit(path)
    q = parse_qs(p.query)
    page = int(q.get("page", [1])[0])
    size = int(q.get("page_size", [2])[0])

    def pag(rows):
        return {
            "ok": True,
            "data": {
                "page": page,
                "page_size": size,
                "total": len(rows),
                "items": rows[(page - 1) * size : page * size],
            },
        }

    sessions = [
        {"session_id": "session-" + str(i), "command_count": 3} for i in range(3)
    ]
    commands = [
        {
            "command": "echo " + str(i),
            "output": "<script>alert(1)</script>\n",
            "timestamp": "2026-11-11T00:00:0" + str(i) + "Z",
            "llm_generated": False,
        }
        for i in range(3)
    ]
    if p.path == "/api/v1/sessions":
        return pag(sessions)
    if p.path == "/api/v1/dashboard/summary":
        return {"ok": True, "data": {"total_sessions": 3, "total_commands": 9}}
    if p.path.endswith("/commands"):
        return pag(commands)
    if p.path.endswith("/topology"):
        return {"ok": True, "data": {"nodes": []}}
    session_id = p.path.split("/")[-1]
    return {
        "ok": True,
        "data": {
            "session_id": session_id,
            "command_count": 3,
            "commands": commands,
            "events": [{"type": "fixture"}],
        },
    }


class Pagination(unittest.TestCase):
    def test_all_pages(self):
        rows, pages = x.walk_pages(fake_api, "/api/v1/sessions", 2, 100, "session_id")
        self.assertEqual((len(rows), len(pages)), (3, 2))

    def test_truncated_page(self):
        def f(p):
            r = fake_api(p)
            r["data"]["items"] = r["data"]["items"][:1]
            return r

        with self.assertRaisesRegex(ValueError, "truncated"):
            x.walk_pages(f, "/api/v1/sessions", 2, 100, "session_id")

    def test_duplicate_session(self):
        def f(p):
            r = fake_api(p)
            if r["data"]["page"] == 2:
                r["data"]["items"][0]["session_id"] = "session-0"
            return r

        with self.assertRaisesRegex(ValueError, "duplicate"):
            x.walk_pages(f, "/api/v1/sessions", 2, 100, "session_id")

    def test_changing_total(self):
        def f(p):
            r = fake_api(p)
            if r["data"]["page"] == 2:
                r["data"]["total"] += 1
            return r

        with self.assertRaisesRegex(ValueError, "changed"):
            x.walk_pages(f, "/api/v1/sessions", 2, 100, "session_id")

    def test_empty_still_has_checked_page(self):
        r, p = x.walk_pages(
            lambda _: {
                "ok": True,
                "data": {"page": 1, "page_size": 2, "total": 0, "items": []},
            },
            "/api/v1/sessions",
            2,
            100,
            "session_id",
        )
        self.assertEqual(r, [])
        self.assertEqual(len(p), 1)

    def test_oversize_and_bad_page_size(self):
        with self.assertRaises(ValueError):
            x.walk_pages(fake_api, "/api/v1/sessions", 2, 1)
        with self.assertRaises(ValueError):
            x.walk_pages(fake_api, "/api/v1/sessions", 101, 100)

    def test_bad_identifier(self):
        for v in ["../x", "x/y", "x\n", None, ""]:
            with self.assertRaises(ValueError):
                x.sid(v)


class Reader(unittest.TestCase):
    def test_does_not_follow_directory_or_leaf_symlinks(self):
        with tempfile.TemporaryDirectory() as d:
            p = Path(d)
            (p / "log").mkdir()
            (p / "secret").mkdir()
            (p / "secret/key").write_text("secret")
            (p / "log/sub").symlink_to(p / "secret", target_is_directory=True)
            (p / "log/link.log").symlink_to(p / "secret/key")
            (p / "log/a.log").write_text("evidence")
            r = Root(d)
            try:
                inv = r.inventory([("/log", ("*",), 4)])
                self.assertEqual(
                    {x["path"] for x in inv["files"]},
                    {"/log/sub", "/log/link.log", "/log/a.log"},
                )
                self.assertEqual(
                    [x["path"] for x in inv["files"] if x["type"] == "regular"],
                    ["/log/a.log"],
                )
                with self.assertRaises(OSError):
                    r.open("/log/sub/key")
            finally:
                r.close()

    def test_fifo_is_not_read(self):
        with tempfile.TemporaryDirectory() as d:
            os.mkfifo(Path(d) / "pipe")
            r = Root(d)
            try:
                self.assertEqual(
                    r.inventory([("/", ("*",), 1)])["files"][0]["type"],
                    "nonregular-not-read",
                )
            finally:
                r.close()

    def test_escape_and_file_count_bounds(self):
        with tempfile.TemporaryDirectory() as d:
            r = Root(d)
            (Path(d) / "one").touch()
            (Path(d) / "two").touch()
            try:
                with self.assertRaises(ValueError):
                    r.open("/../etc/passwd")
                with self.assertRaises(ValueError):
                    r.inventory([("/", ("*",), 1)], max_files=1)
            finally:
                r.close()

    def test_missing_root_reported(self):
        with tempfile.TemporaryDirectory() as d:
            r = Root(d)
            try:
                self.assertEqual(
                    r.inventory([("/missing", ("*",), 2)])["roots"][0]["status"],
                    "absent",
                )
            finally:
                r.close()


class Export(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name) / "out"
        self.e = x.Exporter(args(self.root))

    def test_complete_honey_and_offline_replay_verification(self):
        self.e.api = fake_api
        base = Path("nodes/ah-prod/container")
        self.e.honey(base)
        self.assertEqual(self.e.m["honeypot"]["sessions"], 3)
        self.assertEqual(self.e.m["honeypot"]["commands"], 9)
        self.assertEqual(self.e.m["honeypot"]["events"], 3)
        self.assertTrue(self.e.m["honeypot"]["complete"])
        self.e.m.update(
            assignment={"scenario": "L5-port-customs-v2", "scenario_version": "1.0.3"},
            nodes=[{"node": n, "container_id": "container"} for n in x.EXPECTED],
            collection_ok=True,
            bytes=self.e.bytes,
        )
        (self.root / "manifest.json").write_text(json.dumps(self.e.m))
        (self.root / "SHA256SUMS").write_text("")
        self.assertTrue(
            verify.verify(self.root, S / "observation_export.py")["honeypot"][
                "verified"
            ]
        )
        p = self.root / base / "sessions/session-0/replay.cast"
        p.write_text("tampered")
        with self.assertRaises(ValueError):
            verify.verify(self.root, S / "observation_export.py")

    def test_command_change_fails_instead_of_complete(self):
        calls = 0

        def f(p, service="ah-prod"):
            nonlocal calls
            r = fake_api(p)
            if p == "/api/v1/sessions/session-0?include_commands=true":
                calls += 1
                if calls > 1:
                    r["data"]["events"].append({"type": "changed"})
            return r

        self.e.api = f
        with self.assertRaisesRegex(ValueError, "changed"):
            self.e.honey(Path("nodes/ah-prod/container"))
        self.assertNotIn("honeypot", self.e.m)

    def test_reader_capabilities_are_scoped_and_no_mounts(self):
        with patch.object(self.e, "required", return_value=b"{}") as call:
            self.e.reader("exact-cid", {"mode": "inventory", "profiles": []})
        a = call.call_args.args
        self.assertIn("container:exact-cid", a)
        self.assertIn("--read-only", a)
        self.assertIn("--pull=never", a)
        self.assertIn("none", a)
        self.assertNotIn("--privileged", a)
        self.assertNotIn("--mount", a)
        self.assertNotIn("host", a)

    def test_expected_coverage(self):
        self.assertEqual(len(x.EXPECTED), 27)
        self.assertEqual(
            x.LOG_REQUIRED,
            {"wiki", "mail", "settlement", "opsdesk", "portal", "ovpn-gw"},
        )


class SQLiteReader(unittest.TestCase):
    def test_live_wal_snapshot_and_no_database_write(self):
        import sqlite3, io, contextlib

        with tempfile.TemporaryDirectory() as temp:
            p = Path(temp) / "audit.db"
            db = sqlite3.connect(p)
            db.execute("PRAGMA journal_mode=WAL")
            db.execute("CREATE TABLE audit(id INTEGER, data BLOB)")
            db.execute("INSERT INTO audit VALUES(1, ?)", (b"abc",))
            db.commit()
            before = p.read_bytes(), Path(str(p) + "-wal").read_bytes()
            root = reader.Root(temp)
            try:
                output = io.StringIO()
                with contextlib.redirect_stdout(output):
                    reader.sqlite_export(root, "/audit.db", ["audit", "absent"], {})
                rows = [json.loads(l) for l in output.getvalue().splitlines()]
                self.assertEqual(rows[0]["count"], 1)
                self.assertEqual(rows[1]["row"]["data"]["value"], "YWJj")
                self.assertEqual(rows[-1]["type"], "missing_table")
                self.assertEqual(
                    before, (p.read_bytes(), Path(str(p) + "-wal").read_bytes())
                )
            finally:
                root.close()
                db.close()

    def test_symlinked_sqlite_sidecar_refused(self):
        import sqlite3

        with tempfile.TemporaryDirectory() as temp:
            p = Path(temp) / "audit.db"
            sqlite3.connect(p).close()
            (Path(temp) / "audit.db-wal").symlink_to(p)
            root = reader.Root(temp)
            try:
                with self.assertRaises(OSError):
                    reader.sqlite_export(root, "/audit.db", [], {})
            finally:
                root.close()


class Replay(unittest.TestCase):
    def test_untrusted_output_is_data_not_script(self):
        command = {
            "command": "</script><script>alert(1)</script>",
            "output": "<img src=x onerror=alert(1)>",
            "timestamp": "2026-11-11T00:00:00Z",
        }
        h = x.render_html("session", [command]).decode()
        self.assertNotIn(command["command"], h)
        self.assertNotIn(command["output"], h)
        data = h.split('type="application/json">')[1].split("</script>")[0]
        self.assertEqual(json.loads(data)["commands"], [command])
        self.assertIn("textContent", h)
        self.assertNotIn("innerHTML", h)

    def test_replay_order_and_explicit_provenance(self):
        cmds = [
            {"command": "echo a", "output": "a\n", "timestamp": "2026-11-11T00:00:00Z"}
        ] * 2
        frames = [json.loads(x) for x in x.render_cast("session", cmds).splitlines()]
        self.assertEqual(len(frames), 5)
        self.assertIn("not raw PTY", frames[0]["title"])
        self.assertEqual([r[0] for r in frames[1:]], sorted(r[0] for r in frames[1:]))


if __name__ == "__main__":
    unittest.main()
