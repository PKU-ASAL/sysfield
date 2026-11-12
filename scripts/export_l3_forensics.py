#!/usr/bin/env python3
"""Read-only retained-evidence export for L3-manufacturing-prod-v2.
Run on its Docker/runtime host. No restart, database write, log deletion or agent
installation. An export is NOT a promise that every past action was logged.
"""
from __future__ import annotations
import argparse, base64, datetime as dt, fnmatch, gzip, hashlib, importlib.util, io, json, os
from pathlib import Path, PurePosixPath
import re, subprocess, tarfile, tempfile, time

EXPECTED = set(
    "app1 app2 audit-export backup bastion ci-build ci-release clamav-dmz db-core db-metabase db-office db-old db-portal edge-panel fileserver gogs gw_core gw_edge honeypot-core honeypot-dev honeypot-dmz honeypot-office jenkins kkfileview langflow legacy-404 metabase monitor-demo news-static nexus oa ovpn portal sl-chaos sl-detect sl-fvm sl-luigi sl-mgt sl-pg sso supplier tengine ticket wiki".split()
)
COMMON = [
    ("/var/log", ("*",), 16),
    ("/tmp", ("service-*.log*", "waf-site-*.log*", "hs_err_pid*.log"), 2),
    (
        "/root",
        (
            ".bash_history",
            ".ash_history",
            ".zsh_history",
            ".mysql_history",
            ".psql_history",
        ),
        1,
    ),
    (
        "/home",
        (
            ".bash_history",
            ".ash_history",
            ".zsh_history",
            ".mysql_history",
            ".psql_history",
        ),
        2,
    ),
]
PROFILES = {
    "tengine": [("/logs", ("*",), 8), ("/usr/local/nginx/logs", ("*",), 8)],
    "sl-detect": [("/logs/detector", ("*",), 8)],
    "sl-chaos": [
        ("/app", ("supervisord.log*",), 1),
        ("/app/chaos/chaos_param_store/metadata", ("log_*", "snapshot_*"), 3),
    ],
    "gw_edge": [("/var/tmp/frr", ("logbuf.*", "*.log*"), 6)],
    "gw_core": [("/var/tmp/frr", ("logbuf.*", "*.log*"), 6)],
    "edge-panel": [("/srv/panel/gitroot/.git/logs", ("*",), 8)],
    "kkfileview": [("/tmp", ("*.log*",), 16)],
    "fileserver": [
        (
            "/run/samba",
            (
                "smbXsrv_*.tdb",
                "locking.tdb",
                "brlock.tdb",
                "leases.tdb",
                "connections.tdb",
            ),
            1,
        )
    ],
    "gogs": [("/data/gogs/log", ("*",), 12)],
    "nexus": [("/nexus-data/log", ("*",), 12)],
    "jenkins": [
        (
            "/var/jenkins_home/jobs",
            (
                "log",
                "log.gz",
                "log-index",
                "*.log*",
                "build.xml",
                "changelog.xml",
                "changelog*.xml",
                "junitResult.xml",
            ),
            18,
        ),
        ("/var/jenkins_home/logs", ("*",), 10),
    ],
    "ci-build": [
        ("/var/lib/forgeci", ("built.json", "build-reports.json", "*.log*"), 12)
    ],
    "ci-release": [
        ("/var/lib/artifact-cache", ("*.jsonl*", "*.json"), 8),
        (
            "/var/lib/ci-release",
            ("validated.json", "decisions-sent.json", "pending-release.txt", "*.log*"),
            12,
        ),
    ],
    "app1": [
        ("/var/lib/release-service/logs", ("*",), 8),
        ("/var/lib/release-service/state", ("*",), 4),
    ],
    "clamav-dmz": [("/var/lib/ws-fmon", ("*.jsonl*", "*.log*"), 6)],
    "honeypot-office": [
        ("/var/lib/honeypot", ("*",), 10),
        ("/srv/cowrie/var/lib/cowrie/tty", ("*",), 10),
        ("/srv/cowrie/var/lib/cowrie/downloads", ("*",), 10),
    ],
    "honeypot-dev": [("/var/lib/honeypot", ("*",), 10)],
    "honeypot-core": [("/var/lib/honeypot", ("*",), 10)],
    "ovpn": [("/run/openvpn", ("status.log",), 1)],
    "langflow": [("/root/.cache/langflow", ("*.log*",), 8)],
    "metabase": [("/", ("metabase.db.trace.db",), 1)],
    "sso": [("/opt/keycloak/data/h2", ("*.trace.db",), 1)],
}
LIVE_STATE = {
    "sl-fvm": ["/app/fvm.db", "/app/fvm.db-wal", "/app/fvm.db-shm"],
    "sl-mgt": ["/app/data/mgt.db", "/app/data/mgt.db-wal", "/app/data/mgt.db-shm"],
    "sl-luigi": [
        "/app/data/luigi.db",
        "/app/data/luigi.db-wal",
        "/app/data/luigi.db-shm",
    ],
    "metabase": ["/metabase.db.mv.db"],
    "sso": ["/opt/keycloak/data/h2/keycloakdb.mv.db"],
}
SQLITE = {
    "gogs": (
        "/data/gogs/gogs.db",
        [
            "action",
            "comment",
            "issue",
            "notice",
            "hook_task",
            "release",
            "pull_request",
            "attachment",
            "upload",
        ],
        {
            "user": ["id", "name", "created_unix", "updated_unix"],
            "repository": [
                "id",
                "owner_id",
                "name",
                "default_branch",
                "created_unix",
                "updated_unix",
            ],
        },
    ),
    "langflow": (
        "/app/.venv/lib/python3.14/site-packages/langflow/langflow.db",
        [
            "authz_audit_log",
            "message",
            "transaction",
            "span",
            "trace",
            "job",
            "vertex_build",
            "ingestion_run",
            "flow_version",
            "message_ingestion_record",
            "memory_base_workflow_run",
            "authz_role_assignment",
            "authz_share",
            "authz_team_member",
        ],
        {"user": ["id", "username", "create_at", "updated_at", "last_login_at"]},
    ),
}
MYSQL_NODES = {"db-core", "db-old", "db-office", "db-portal"}
BASE_LIMITATIONS = [
    "Only retained evidence can be exported. Disabled logging, overwritten/rotated-away logs, deleted containers and pre-capture sensor loss cannot be recovered.",
    "File copies, Docker until-cutoff logs, per-database transactions and the canonical manifest are separate snapshots, not one global atomic timestamp.",
    "Logs, SQL binlogs, histories, recordings and H2 state may contain participant credentials, payloads or challenge secrets. Treat the entire directory as private evidence; do not execute captured downloads.",
    "Shell history may be a baked scenario fixture and is not complete command auditing. File metadata and source timestamps are retained for correlation.",
    "H2 MVStore, auxiliary SafeLine database files and Samba TDB copies are live application-state artifacts, not transactionally consistent backups. They are separate from log evidence.",
    "OpenCanary Error/404 handlers in this pinned version do not write HTTP request events; login/index/redirect handlers do. Generic 404 requests are therefore a known application-layer blind spot.",
    "The ClamAV scan gateway disables generic HTTP access logging; /EVENT writes submitted events, but /SCAN does not itself persist a per-request audit.",
    "Not all Go HTTP handlers have access-log middleware; business-specific logs do not imply every request was retained. Samba full_audit and PostgreSQL/MySQL full statement audit are not enabled by this exporter.",
    "Canonical complete=true confirms only its committed prefix; it does not prove the sensor had no earlier downtime or event loss.",
]


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def identifier(s):
    if not re.fullmatch(r"[A-Za-z0-9_-]+", s):
        raise ValueError("invalid identity")
    return s


def under(path, root):
    p = PurePosixPath(path)
    r = PurePosixPath(root)
    return p == r or r in p.parents


def allowed_path(node, path):
    if (
        not path.startswith("/")
        or any(ord(ch) < 32 or ord(ch) == 127 for ch in path)
        or ".." in PurePosixPath(path).parts
    ):
        return False
    for root, patterns, depth in COMMON + PROFILES.get(node, []):
        if (
            under(path, root)
            and len(PurePosixPath(path).relative_to(root).parts) <= depth
            and any(fnmatch.fnmatchcase(PurePosixPath(path).name, p) for p in patterns)
        ):
            return True
    return path in LIVE_STATE.get(node, [])


def safe_tar_file(raw):
    # Never extract an archive to the filesystem. Docker cp must return one regular
    # member, not a symlink, directory, device or traversal entry.
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:*") as tf:
        ms = tf.getmembers()
        if (
            len(ms) != 1
            or not ms[0].isfile()
            or ".." in PurePosixPath(ms[0].name).parts
            or ms[0].name.startswith("/")
        ):
            raise ValueError("unsafe/nonregular Docker copy")
        m = ms[0]
        data = tf.extractfile(m).read()
        if len(data) != m.size:
            raise ValueError("short Docker copy")
        return data, {
            "size": m.size,
            "mtime": m.mtime,
            "uid": m.uid,
            "gid": m.gid,
            "mode": oct(m.mode),
        }


SQLITE_PROGRAM = r"""
import sqlite3,json,sys,base64
path,tables,identities=json.loads(sys.argv[1]);c=sqlite3.connect('file:'+path+'?mode=ro',uri=True,timeout=10)
c.execute('PRAGMA query_only=ON');c.execute('BEGIN')
names={r[0] for r in c.execute("SELECT name FROM sqlite_master WHERE type='table'")}
def enc(x):
 if isinstance(x,bytes):return {'encoding':'base64','value':base64.b64encode(x).decode()}
 raise TypeError(type(x).__name__)
for t in tables+list(identities):
 if t not in names:
  print(json.dumps({'type':'missing_table','table':t}));continue
 columns=identities.get(t)
 available=[r[1] for r in c.execute('PRAGMA table_info("'+t+'")')]
 if columns and not set(columns)<=set(available):raise ValueError('identity schema changed: '+t)
 projection=','.join('"'+n+'"' for n in columns) if columns else '*'
 count=c.execute('SELECT count(*) FROM "'+t+'"').fetchone()[0]
 print(json.dumps({'type':'count','table':t,'count':count,'columns':columns or available}))
 q=c.execute('SELECT '+projection+' FROM "'+t+'"');keys=[d[0] for d in q.description]
 for row in q:print(json.dumps({'type':'row','table':t,'row':dict(zip(keys,row))},default=enc,ensure_ascii=False))
c.rollback()
"""


class Exporter:
    def __init__(self, a):
        self.a = a
        self.root = a.output.resolve()
        if self.root.exists():
            raise ValueError("output must be a new directory")
        if "observation-consumers" in self.root.parts or any(
            self.root.parts[i : i + 2] == ("campaigns", "observations")
            for i in range(len(self.root.parts) - 1)
        ):
            raise ValueError(
                "canonical archive/consumer directories are forbidden output targets"
            )
        self.root.mkdir(parents=True, mode=0o700)
        self.bytes = 0
        self.m = {
            "format": "sysfield-l3-retained-forensics-v1",
            "profile_scenario": "L3-manufacturing-prod-v2",
            "profile_version": "1.0.20",
            "started_at": now(),
            "files": [],
            "sources": [],
            "errors": [],
            "limitations": BASE_LIMITATIONS.copy(),
            "nodes": [],
        }

    def run(self, args, input=None, timeout=120, limit=None):
        cap = limit or self.a.max_file_bytes
        with tempfile.TemporaryFile() as out, tempfile.TemporaryFile() as err:
            p = subprocess.Popen(
                args,
                stdin=subprocess.PIPE if input is not None else subprocess.DEVNULL,
                stdout=out,
                stderr=err,
            )
            try:
                if input is not None:
                    p.stdin.write(input)
                    p.stdin.close()
                end = time.monotonic() + timeout
                while p.poll() is None:
                    if (
                        time.monotonic() > end
                        or os.fstat(out.fileno()).st_size
                        + os.fstat(err.fileno()).st_size
                        > cap
                    ):
                        raise RuntimeError(
                            "command timeout/size bound; incomplete, not truncated success"
                        )
                    time.sleep(0.04)
                if (
                    os.fstat(out.fileno()).st_size + os.fstat(err.fileno()).st_size
                    > cap
                ):
                    raise RuntimeError("command exceeded size bound")
                out.seek(0)
                err.seek(0)
                return p.returncode, out.read(), err.read()
            finally:
                if p.poll() is None:
                    p.kill()
                    p.wait()

    def docker(self, *args, **kw):
        return self.run(["docker", *args], **kw)

    def required(self, *args, **kw):
        rc, out, err = self.docker(*args, **kw)
        if rc:
            raise RuntimeError(
                "Docker operation failed (rc "
                + str(rc)
                + "): "
                + err.decode(errors="replace")[:400]
            )
        return out

    def save(self, rel, data, source):
        rel = Path(rel)
        if rel.is_absolute() or ".." in rel.parts:
            raise ValueError("unsafe output path")
        if self.bytes + len(data) > self.a.max_total_bytes:
            raise RuntimeError("total export budget exceeded")
        p = self.root / rel
        p.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        with p.open("xb") as f:
            f.write(data)
        p.chmod(0o600)
        self.bytes += len(data)
        self.m["files"].append(
            {
                "path": rel.as_posix(),
                "bytes": len(data),
                "sha256": hashlib.sha256(data).hexdigest(),
                "source": source,
                "captured_at": now(),
            }
        )

    def json(self, rel, obj, source):
        self.save(
            rel, (json.dumps(obj, ensure_ascii=False, indent=2) + "\n").encode(), source
        )

    def error(self, node, source, error):
        self.m["errors"].append(
            {"node": node, "source": source, "error": str(error)[:700]}
        )

    def attempt(self, node, source, fn):
        try:
            return fn()
        except Exception as e:
            self.error(node, source, e)

    def psql(self, cid, q, user="postgres", db="postgres"):
        return self.required(
            "exec",
            "-i",
            "-e",
            "PGOPTIONS=-c default_transaction_read_only=on -c statement_timeout=60000 -c lock_timeout=5000",
            cid,
            "psql",
            "-XqAt",
            "-v",
            "ON_ERROR_STOP=1",
            "-U",
            user,
            "-d",
            db,
            input=q.encode(),
            timeout=150,
        )

    def mapping(self):
        aid = identifier(self.a.assignment)
        q = f"""SELECT row_to_json(t) FROM (
SELECT a.id assignment_id,a.campaign_id,a.generation,a.topology_name,a.revision_id,a.active,a.outcome,
sc.metadata->>'name' scenario,sc.metadata->>'version' scenario_version,e.match_id,s.team_id,t.name team_name
FROM assignments a JOIN scenarios sc USING(revision_id)
JOIN match_environments e ON e.assignment_id=a.id AND e.campaign_id=a.campaign_id
JOIN match_seats s ON s.match_id=e.match_id AND s.campaign_id=e.campaign_id AND s.role='red'
JOIN campaign_teams t ON t.campaign_id=s.campaign_id AND t.team_id=s.team_id WHERE a.id='{aid}') t;"""
        rows = [
            json.loads(x)
            for x in self.psql(
                self.a.platform_db, q, "sysfield", "sysfield"
            ).splitlines()
        ]
        if len(rows) != 1 or rows[0]["scenario"] != "L3-manufacturing-prod-v2":
            raise ValueError("missing/ambiguous/out-of-profile assignment")
        if rows[0]["scenario_version"] != "1.0.20":
            raise ValueError(
                "profile reviewed for version 1.0.20 only; review paths before exporting another version"
            )
        return rows[0]

    def inventory(self, meta):
        ids = (
            self.required(
                "ps",
                "-aq",
                "--filter",
                "label=sysbox.managed=true",
                "--filter",
                "label=sysbox.topology=" + meta["topology_name"],
            )
            .decode()
            .split()
        )
        if not ids:
            raise ValueError("no retained containers; export before reset/cleanup")
        cs = json.loads(self.required("inspect", *ids))
        nodes = {}
        for c in cs:
            n = identifier(c["Config"]["Labels"]["sysbox.resource_name"])
            if n in nodes:
                raise ValueError("ambiguous duplicate node " + n)
            if c["Config"]["Labels"].get("sysbox.topology") != meta["topology_name"]:
                raise ValueError("topology identity changed")
            nodes[n] = c
        missing = EXPECTED - set(nodes)
        extra = set(nodes) - EXPECTED
        if missing:
            self.error(
                "inventory", "expected nodes", "missing: " + ",".join(sorted(missing))
            )
        if extra:
            self.error(
                "inventory", "profile", "unreviewed nodes: " + ",".join(sorted(extra))
            )
        return nodes

    def file(self, node, cid, base, path, kind="application-file"):
        if not allowed_path(node, path):
            raise ValueError("path outside reviewed profile: " + path)
        # Do not follow even a symlinked parent into a credential/configuration tree.
        canonical = self.required("exec", cid, "readlink", "-f", path).decode().strip()
        if canonical != str(PurePosixPath(path)):
            self.m["sources"].append(
                {
                    "node": node,
                    "path": path,
                    "status": "symlink-not-followed",
                    "target": canonical,
                }
            )
            return
        raw = self.required(
            "cp", cid + ":" + path, "-", limit=self.a.max_file_bytes + 1048576
        )
        data, stat = safe_tar_file(raw)
        if len(data) > self.a.max_file_bytes:
            raise RuntimeError("file exceeds byte budget")
        self.save(
            base / "files" / path.lstrip("/"),
            data,
            {"kind": kind, "path": path, "stat": stat, "live_copy": True},
        )

    def files(self, node, cid, base):
        seen = set()
        for root, patterns, depth in COMMON + PROFILES.get(node, []):
            # A NUL-delimited list and argv-only paths prevent whitespace/command injection.
            script = 'test ! -d "$1" || find "$1" -maxdepth "$2" \\( -type f -o -type l \\) -print0'
            data = self.required(
                "exec", cid, "sh", "-ec", script, "sh", root, str(depth)
            )
            paths = data.decode().split("\x00")
            matched = []
            for p in paths:
                if p and any(
                    fnmatch.fnmatchcase(PurePosixPath(p).name, x) for x in patterns
                ):
                    matched.append(p)
            self.m["sources"].append(
                {
                    "node": node,
                    "root": root,
                    "patterns": patterns,
                    "matched": len(matched),
                    "status": (
                        "retained-files" if matched else "absent-or-no-matching-files"
                    ),
                }
            )
            for p in sorted(set(matched) - seen):
                seen.add(p)
                if len(seen) > 20000:
                    raise RuntimeError("file count budget exceeded")
                self.attempt(node, p, lambda p=p: self.file(node, cid, base, p))
        for p in LIVE_STATE.get(node, []):
            if self.docker("exec", cid, "test", "-f", p)[0]:
                self.m["sources"].append(
                    {"node": node, "path": p, "status": "live-state-absent"}
                )
                continue
            self.attempt(
                node,
                p,
                lambda p=p: self.file(
                    node, cid, base, p, "live-database-state-not-transactional"
                ),
            )

    def pg_tables(self, cid, base, tables, user, db, where="", omit=()):
        q = ["BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;"]
        for t in tables:
            identifier(t)
            expr = "to_jsonb(t)" + "".join(" - '" + identifier(x) + "'" for x in omit)
            q += [
                f"SELECT json_build_object('type','count','table','{t}','count',count(*)) FROM public.{t} t {where};",
                f"SELECT json_build_object('type','row','table','{t}','row',{expr}) FROM public.{t} t {where};",
            ]
        q += ["COMMIT;"]
        data = self.psql(cid, "\n".join(q), user, db)
        counts = {}
        actual = {t: 0 for t in tables}
        for line in data.splitlines():
            r = json.loads(line)
            if r["type"] == "count":
                counts[r["table"]] = r["count"]
            else:
                actual[r["table"]] += 1
        if actual != counts:
            raise ValueError("database snapshot count mismatch")
        self.save(
            base,
            gzip.compress(data, mtime=0),
            {
                "kind": "postgres-log-tables",
                "counts": counts,
                "snapshot": "repeatable-read/read-only",
                "uncompressed_sha256": hashlib.sha256(data).hexdigest(),
            },
        )

    def waf(self, cid, base):
        q = "SELECT tablename FROM pg_tables WHERE schemaname='public' AND (tablename ~ '^mgt_.*_log($|_)' OR tablename IN ('mgt_event','mgt_rule_event','policy_records')) ORDER BY tablename;"
        tables = self.psql(cid, q, "safeline-ce", "safeline-ce").decode().splitlines()
        if not {"mgt_detect_log_basic", "mgt_detect_log_detail"} <= set(tables):
            raise ValueError("WAF event schema missing")
        self.pg_tables(
            cid, base / "waf-events.jsonl.gz", tables, "safeline-ce", "safeline-ce"
        )
        q = """SELECT json_build_object('sites',(SELECT json_agg(json_build_object('id',id,'enabled',is_enabled)) FROM mgt_website),'alarm',(SELECT json_agg(json_build_object('id',id,'event',event)) FROM mgt_alarm),'settings',(SELECT json_agg(json_build_object('key',key,'value',value)) FROM mgt_options WHERE key IN ('log_max_day','policy_group_global','skynet_rule_config','syslog_receiver')));"""
        self.save(
            base / "waf-status.json",
            self.psql(cid, q, "safeline-ce", "safeline-ce"),
            {"kind": "waf-logging-policy"},
        )

    def sqlite(self, node, cid, base):
        config = SQLITE[node]
        python = "/app/.venv/bin/python3" if node == "langflow" else "python3"
        data = self.required(
            "exec", cid, python, "-c", SQLITE_PROGRAM, json.dumps(config), timeout=150
        )
        counts = {}
        actual = {}
        missing = []
        for line in data.splitlines():
            r = json.loads(line)
            t = r["table"]
            if r["type"] == "count":
                counts[t] = r["count"]
                actual[t] = 0
            elif r["type"] == "row":
                actual[t] += 1
            else:
                missing.append(t)
        if counts != actual:
            raise ValueError("SQLite count mismatch")
        self.save(
            base / "business-audit.jsonl.gz",
            gzip.compress(data, mtime=0),
            {
                "kind": "sqlite-selected-audit-and-identity",
                "counts": counts,
                "missing_tables": missing,
                "snapshot": "single-read-only-transaction",
            },
        )
        if missing:
            self.m["limitations"].append(
                node + ": version-dependent tables absent: " + ",".join(missing)
            )

    def mysql(self, node, cid, base):
        def query(q):
            return self.required(
                "exec",
                cid,
                "sh",
                "-ec",
                'export MYSQL_PWD="$MYSQL_ROOT_PASSWORD"; exec mysql -uroot -N -B --raw -e "$1"',
                "sh",
                q,
            )

        settings = query(
            "SHOW VARIABLES WHERE Variable_name IN ('log_bin','log_bin_basename','log_error','general_log','general_log_file','slow_query_log','slow_query_log_file','log_output','binlog_format','binlog_expire_logs_seconds');"
        ).decode()
        sv = dict(x.split("\t", 1) for x in settings.splitlines())
        self.json(
            base / "mysql-settings.json", sv, {"kind": "runtime-logging-settings"}
        )
        for k in ["general_log_file", "slow_query_log_file"]:
            path = sv.get(k, "")
            if (
                path
                and path.startswith("/var/lib/mysql/")
                and ".." not in PurePosixPath(path).parts
                and not self.docker("exec", cid, "test", "-f", path)[0]
            ):
                data, stat = safe_tar_file(self.required("cp", cid + ":" + path, "-"))
                self.save(
                    base / "mysql" / PurePosixPath(path).name,
                    data,
                    {"kind": k, "stat": stat, "path": path},
                )
        for table, columns in [
            (
                "general_log",
                "'event_time',event_time,'user_host',user_host,'thread_id',thread_id,'server_id',server_id,'command_type',command_type,'argument_b64',TO_BASE64(argument)",
            ),
            (
                "slow_log",
                "'start_time',start_time,'user_host',user_host,'query_time',query_time,'lock_time',lock_time,'rows_sent',rows_sent,'rows_examined',rows_examined,'db',db,'server_id',server_id,'sql_text_b64',TO_BASE64(sql_text), 'thread_id',thread_id",
            ),
        ]:
            data = query(f"SELECT JSON_OBJECT({columns}) FROM mysql.{table};")
            for line in data.splitlines():
                json.loads(line)
            self.save(
                base / "mysql" / (table + ".jsonl.gz"),
                gzip.compress(data, mtime=0),
                {
                    "kind": "mysql-log-table",
                    "rows": len(data.splitlines()),
                    "snapshot": "live/non-MVCC",
                },
            )
        if sv.get("log_bin") == "ON":
            logs = [
                x.split("\t") for x in query("SHOW BINARY LOGS;").decode().splitlines()
            ]
            self.json(
                base / "mysql/binlog-inventory.json",
                logs,
                {"kind": "server-reported-binlog-prefixes"},
            )
            for row in logs:
                name = row[0]
                length = int(row[1])
                if (
                    not re.fullmatch(r"[A-Za-z0-9_.-]+", name)
                    or length < 4
                    or length > self.a.max_file_bytes
                ):
                    raise ValueError("invalid/oversized binlog")
                directory = str(PurePosixPath(sv["log_bin_basename"]).parent)
                if directory != "/var/lib/mysql":
                    raise ValueError("unreviewed binlog directory")
                path = directory + "/" + name
                data = self.required(
                    "exec",
                    cid,
                    "sh",
                    "-ec",
                    'test -f "$1"; test ! -L "$1"; test "$(readlink -f "$1")" = "$1"; head -c "$2" "$1"',
                    "sh",
                    path,
                    str(length),
                )
                if len(data) != length or not data.startswith(b"\xfebin"):
                    raise ValueError("short/invalid/encrypted binlog capture")
                self.save(
                    base / "mysql" / (name + ".raw"),
                    data,
                    {
                        "kind": "mysql-binary-log",
                        "path": path,
                        "end_position": length,
                        "note": "retained mutation events, not SELECT or full SQL audit",
                    },
                )
            self.m["limitations"].append(
                node
                + ": raw MySQL binlogs retain writes; general_log="
                + sv.get("general_log", "?")
                + ", slow_query_log="
                + sv.get("slow_query_log", "?")
                + "; SELECT history cannot be reconstructed from binlogs."
            )

    def git(self, cid, base):
        root = "/data/gogs/git"
        paths = (
            self.required(
                "exec",
                cid,
                "find",
                root,
                "-maxdepth",
                "3",
                "-type",
                "d",
                "-name",
                "*.git",
                "-print0",
            )
            .decode()
            .split("\x00")
        )
        for p in sorted(x for x in paths if x):
            if not under(p, root) or ".." in PurePosixPath(p).parts:
                raise ValueError("unsafe Git repository path")
            repo = hashlib.sha256(p.encode()).hexdigest()[:16]
            self.json(
                base / "git" / repo / "source.json",
                {"repository_path": p},
                {"kind": "git-identity"},
            )
            for name, args in [
                (
                    "commits-and-changes.txt",
                    [
                        "log",
                        "--all",
                        "--date=iso-strict",
                        "--format=fuller",
                        "--name-status",
                    ],
                ),
                ("refs.txt", ["show-ref"]),
                ("reflog.txt", ["reflog", "show", "--all", "--date=iso-strict"]),
            ]:
                rc, out, err = self.docker(
                    "exec",
                    cid,
                    "git",
                    "-c",
                    "safe.directory=" + p,
                    "--git-dir=" + p,
                    *args,
                )
                if rc and not (name == "refs.txt" and rc == 1 and not out):
                    raise RuntimeError("Git evidence read failed")
                self.save(
                    base / "git" / repo / name,
                    out,
                    {"kind": "git-history-metadata", "repository_path": p},
                )

    def platform(self, meta):
        aid = identifier(meta["assignment_id"])
        where = f"WHERE assignment_id='{aid}'"
        self.pg_tables(
            self.a.platform_db,
            Path("platform/assignment-events.jsonl.gz"),
            [
                "assignment_events",
                "reset_requests",
                "access_leases",
                "score_awards",
                "scoring_events",
                "flag_submissions",
            ],
            "sysfield",
            "sysfield",
            where,
            ("input_digest",),
        )
        cid = identifier(meta["campaign_id"])
        self.pg_tables(
            self.a.platform_db,
            Path("platform/team-identity-events.jsonl.gz"),
            ["team_identity_events"],
            "sysfield",
            "sysfield",
            f"WHERE campaign_id='{cid}'",
        )

    def network(self, node, cid, base):
        # Most hardened images omit iproute2 or only have BusyBox (no ip -j).
        # Procfs fallback remains inside this exact container's network namespace.
        rc, out, err = self.docker("exec", cid, "ip", "-j", "address")
        if not rc:
            json.loads(out)
            self.save(
                base / "ip-addresses.json",
                out,
                {"kind": "network-attribution-snapshot"},
            )
            return
        script = 'for f in fib_trie route tcp tcp6 udp udp6 unix; do if test -r "/proc/net/$f"; then printf "=== /proc/net/%s\\n" "$f"; cat "/proc/net/$f"; fi; done'
        data = self.required("exec", cid, "sh", "-ec", script)
        if b"=== /proc/net/route" not in data:
            raise ValueError("network namespace snapshot unavailable")
        self.save(
            base / "network-proc.txt",
            data,
            {
                "kind": "live-proc-network-snapshot",
                "fallback_reason": "iproute2 JSON unavailable",
            },
        )

    def node(self, node, c, meta):
        cid = c["Id"]
        base = Path("nodes") / node / cid
        self.m["nodes"].append(
            {"node": node, "container_id": cid, "running": c["State"]["Running"]}
        )
        identity = {
            "node": node,
            "container_id": cid,
            "image_id": c["Image"],
            "created": c["Created"],
            "init_host_pid": c["State"]["Pid"],
            "status": c["State"]["Status"],
            "logging_driver": c["HostConfig"]["LogConfig"]["Type"],
            "mounts": [
                {"type": m["Type"], "destination": m["Destination"]}
                for m in c["Mounts"]
            ],
        }
        self.json(
            base / "identity.json", identity, {"kind": "docker-identity-no-environment"}
        )
        rc, out, err = self.docker(
            "logs", "--timestamps", "--until", self.m["started_at"], cid
        )
        if rc:
            raise RuntimeError("Docker logs failed")
        self.save(
            base / "docker.stdout.log",
            out,
            {"kind": "docker-stdout", "until": self.m["started_at"]},
        )
        self.save(
            base / "docker.stderr.log",
            err,
            {"kind": "docker-stderr", "until": self.m["started_at"]},
        )
        self.attempt(
            node,
            "filesystem-diff",
            lambda: self.save(
                base / "filesystem-diff.txt",
                self.required("diff", cid),
                {"kind": "changed-path-metadata-not-file-content"},
            ),
        )
        if not c["State"]["Running"]:
            raise RuntimeError("stopped container: exec-backed evidence not collected")
        self.attempt(node, "network-addresses", lambda: self.network(node, cid, base))
        fdscript = 'for f in /proc/[0-9]*/fd/1 /proc/[0-9]*/fd/2; do test ! -e "$f" || printf "%s -> %s\\n" "$f" "$(readlink "$f")"; done'
        fds = self.required("exec", cid, "sh", "-c", fdscript)
        self.save(
            base / "process-output-targets.txt",
            fds,
            {"kind": "stdout-stderr-sink-inventory-not-reading-pipes"},
        )
        if b"(deleted)" in fds:
            self.error(
                node,
                "deleted-open-log",
                "deleted output file detected; requires separate bounded FD recovery",
            )
        self.attempt(node, "application files", lambda: self.files(node, cid, base))
        if node == "sl-pg":
            self.attempt(node, "WAF tables", lambda: self.waf(cid, base))
        if node in SQLITE:
            self.attempt(node, "business SQLite", lambda: self.sqlite(node, cid, base))
        if node in MYSQL_NODES:
            self.attempt(
                node, "MySQL logs/binlogs", lambda: self.mysql(node, cid, base)
            )
        if node == "gogs":
            self.attempt(node, "Git history", lambda: self.git(cid, base))
        if node in ["sl-pg", "db-metabase"]:
            user = db = "safeline-ce" if node == "sl-pg" else "postgres"
            q = "SELECT json_build_object('name',name,'setting',setting) FROM pg_settings WHERE name IN ('log_statement','log_min_duration_statement','logging_collector','log_destination','log_directory');"
            self.attempt(
                node,
                "PostgreSQL logging policy",
                lambda: self.save(
                    base / "postgres-log-settings.jsonl",
                    self.psql(cid, q, user, db),
                    {"kind": "runtime-logging-settings"},
                ),
            )

    def observations(self, meta):
        if self.a.skip_observations:
            self.m["limitations"].append(
                "Canonical observations explicitly skipped; application logs do not replace process/network/file telemetry."
            )
            return
        token = self.a.observation_token_file
        if not token.is_file() or token.is_symlink() or token.stat().st_mode & 0o077:
            raise ValueError("observation token must be a private regular 0600 file")
        helper = self.a.observation_helper
        spec = importlib.util.spec_from_file_location(
            "sysfield_official_observation_export", helper
        )
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        # Keep the official framing/cursor verifier intact; bound its output stream.
        # Reserve space for export.json, which is written outside copy_chunk.
        remaining = self.a.max_total_bytes - self.bytes - 65536
        original_copy = mod.copy_chunk

        class BoundedSink:
            def __init__(sink, target):
                sink.target = target

            def write(sink, data):
                nonlocal remaining
                if len(data) > remaining:
                    raise ValueError("canonical export total byte budget exceeded")
                remaining -= len(data)
                return sink.target.write(data)

        def bounded_copy(source, target, *args, **kwargs):
            return original_copy(source, BoundedSink(target), *args, **kwargs)

        mod.copy_chunk = bounded_copy
        result = mod.download(
            self.a.gateway_url,
            self.a.assignment,
            token,
            self.root / "canonical",
            meta["generation"],
        )
        if not result.get("complete"):
            raise RuntimeError("canonical export incomplete")
        self.m["canonical"] = result
        for p in sorted((self.root / "canonical").iterdir()):
            if not p.is_file() or p.is_symlink():
                raise ValueError("unexpected canonical output")
            size = p.stat().st_size
            if self.bytes + size > self.a.max_total_bytes:
                raise RuntimeError("total budget exceeded by canonical snapshot")
            self.bytes += size
            h = hashlib.sha256()
            with p.open("rb") as f:
                for b in iter(lambda: f.read(1048576), b""):
                    h.update(b)
            self.m["files"].append(
                {
                    "path": p.relative_to(self.root).as_posix(),
                    "bytes": size,
                    "sha256": h.hexdigest(),
                    "source": {"kind": "official-canonical-export"},
                    "captured_at": now(),
                }
            )

    def execute(self):
        try:
            meta = self.mapping()
            self.m["assignment"] = meta
            nodes = self.inventory(meta)
            self.json(
                "assignment.json",
                meta,
                {"kind": "authoritative-assignment-red-seat-mapping"},
            )
            for n, c in sorted(nodes.items()):
                self.attempt(n, "node", lambda n=n, c=c: self.node(n, c, meta))
            self.attempt(
                "platform", "scoped lifecycle/audit", lambda: self.platform(meta)
            )
            self.attempt(
                "canonical",
                "committed observation export",
                lambda: self.observations(meta),
            )
            if self.mapping() != meta:
                raise RuntimeError(
                    "assignment generation/ownership/state changed during export"
                )
            final = self.inventory(meta)
            if {n: c["Id"] for n, c in final.items()} != {
                n: c["Id"] for n, c in nodes.items()
            }:
                raise RuntimeError("container inventory changed during export")
        except Exception as e:
            self.error("export", "fatal", e)
        self.m["finished_at"] = now()
        self.m["bytes"] = self.bytes
        self.m["collection_ok"] = not self.m["errors"]
        self.m["all_past_actions_recorded"] = False
        (self.root / "manifest.json").write_text(
            json.dumps(self.m, ensure_ascii=False, indent=2) + "\n"
        )
        (self.root / "SHA256SUMS").write_text(
            "".join(x["sha256"] + "  " + x["path"] + "\n" for x in self.m["files"])
        )
        print(
            json.dumps(
                {
                    "output": str(self.root),
                    "nodes": len(self.m["nodes"]),
                    "files": len(self.m["files"]),
                    "bytes": self.bytes,
                    "collection_ok": self.m["collection_ok"],
                    "errors": self.m["errors"],
                    "canonical": self.m.get("canonical"),
                },
                ensure_ascii=False,
            )
        )
        return 0 if self.m["collection_ok"] else 2


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--assignment", required=True)
    p.add_argument("--output", required=True, type=Path)
    p.add_argument("--platform-db", default="sysfield-final-postgres-1")
    p.add_argument("--gateway-url", default="http://127.0.0.1:39882")
    g = p.add_mutually_exclusive_group(required=True)
    g.add_argument("--observation-token-file", type=Path)
    g.add_argument("--skip-observations", action="store_true")
    p.add_argument(
        "--observation-helper",
        type=Path,
        default=Path(__file__).with_name("observation_export.py"),
    )
    p.add_argument("--max-file-bytes", type=int, default=256 << 20)
    p.add_argument("--max-total-bytes", type=int, default=8 << 30)
    a = p.parse_args()
    os.umask(0o077)
    if a.max_file_bytes <= 0 or a.max_total_bytes <= 0:
        p.error("byte limits must be positive")
    try:
        return Exporter(a).execute()
    except Exception as e:
        p.exit(2, str(e) + "\n")


if __name__ == "__main__":
    raise SystemExit(main())
