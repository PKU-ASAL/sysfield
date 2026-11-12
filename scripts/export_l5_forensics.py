#!/usr/bin/env python3
"""Read-only, current-generation L5 retained-evidence snapshot. Requires Docker
operator access and a scoped observations:export credential. No log deletion,
service restart, target executable injection or canonical archive writes.
"""
from __future__ import annotations
import argparse, datetime as dt, gzip, hashlib, ipaddress, json, math, os, re, sys
from pathlib import Path, PurePosixPath

sys.path.insert(0, str(Path(__file__).resolve().parent))
import export_l3_forensics as common

EXPECTED = set(
    "ah-prod bastion confcenter coredb dms fileshare gw_core gw_edge iam jobsrv legacy-db mail monitor oa opsdesk ovpn-gw portal portal-db settlement sl-chaos sl-detect sl-fvm sl-luigi sl-mgt sl-pg tengine wiki".split()
)
COMMON = common.COMMON
PROFILES = {
    "tengine": [("/usr/local/nginx/logs", ("*",), 8), ("/logs", ("*",), 8)],
    "sl-detect": [("/logs/detector", ("*",), 8)],
    "sl-chaos": [
        ("/app", ("supervisord.log*",), 1),
        ("/app/chaos/chaos_param_store/metadata", ("log_*", "snapshot_*"), 3),
    ],
    "sl-mgt": [("/app/data", ("mgt.db", "mgt.db-wal", "mgt.db-shm"), 1)],
    "sl-luigi": [("/app/data", ("luigi.db", "luigi.db-wal", "luigi.db-shm"), 1)],
    "sl-fvm": [("/app", ("fvm.db", "fvm.db-wal", "fvm.db-shm"), 1)],
    "fileshare": [
        (
            "/var/cache/samba",
            (
                "smbXsrv_*.tdb",
                "locking.tdb",
                "leases.tdb",
                "brlock.tdb",
                "connections.tdb",
            ),
            1,
        ),
        (
            "/run/samba",
            (
                "smbXsrv_*.tdb",
                "locking.tdb",
                "leases.tdb",
                "brlock.tdb",
                "connections.tdb",
            ),
            1,
        ),
    ],
    "confcenter": [
        ("/home/nacos/logs", ("*",), 12),
        ("/home/nacos", ("derby.log*",), 1),
        ("/home/nacos/data/derby-data/log", ("log*.dat", "log*.ctrl"), 2),
        (
            "/home/nacos/data/protocol/raft",
            (
                "*.log",
                "LOG",
                "LOG.old*",
                "MANIFEST-*",
                "CURRENT",
                "IDENTITY",
                "OPTIONS-*",
            ),
            5,
        ),
    ],
    "monitor": [("/var/lib/grafana", ("*.log*",), 8)],
    "gw_edge": [("/var/tmp/frr", ("logbuf.*", "*.log*"), 6)],
    "gw_core": [("/var/tmp/frr", ("logbuf.*", "*.log*"), 6)],
    "ovpn-gw": [("/run/openvpn", ("*.log", "*status*"), 3)],
    "ah-prod": [
        ("/var/lib/alterhive", ("*.log*", "*.jsonl*", "*.cast", "*.ttyrec"), 10),
        ("/app/logs", ("*",), 10),
        ("/app/recordings", ("*",), 10),
    ],
}
LOG_REQUIRED = {"wiki", "mail", "settlement", "opsdesk", "portal", "ovpn-gw"}
MYSQL_NODES = {"portal-db", "coredb", "legacy-db"}
READER_IMAGE = "sha256:8eb657f6ac24f97505ed7db75e089c2b1e97ba8f61f4812807c4943b0bcee53f"
LIMITATIONS = [
    "Only retained evidence is exported. Disabled/deleted/rotated-away logging and sensor/precommit loss cannot be recovered.",
    "All snapshot sources have separate capture times; they are not one globally atomic timestamp.",
    "AlterHive exposes in-memory sessions, command/output records and detail events, not a native raw PTY recording endpoint in this pinned image. replay.cast and replay.html are explicitly derived replays, not raw keystroke/resize/network-byte recordings.",
    "A stable double-read verifies the exported AlterHive retained snapshot, not evicted or deleted sessions. Same-source SSH reconnects can reuse one session identity.",
    "Honeypot authentication failures may exist only in Docker logs, not in the authenticated session index.",
    "8080 remains the intended L4 WAF bypass: stream logs are connection metadata; HTTP paths/content belong to backend Apache logs, not semantic WAF attack alerts.",
    "MySQL binlogs retain mutations, not SELECT history. Generic SQL and Samba full_audit are not enabled by this exporter.",
    "Existing shell histories and initialization logs can be baked scenario fixtures, not participant actions.",
    "Auxiliary DB/TDB/engine-journal files are live state copies, not transactionally consistent backups.",
    "Canonical complete=true covers its committed prefix only, not proof of zero sensor downtime or loss.",
    "Evidence may contain participant credentials, requests, commands, downloaded content and challenge secrets. Keep it private and never execute captured content.",
]
HTTP_READER = r"""
import json,sys,urllib.request,urllib.error
class NoRedirect(urllib.request.HTTPRedirectHandler):
 def redirect_request(self,*a,**k):raise ValueError('redirect refused')
b=json.load(sys.stdin);headers={'Accept':'application/json'}
if b.get('token'):headers['Authorization']='Bearer '+b['token']
r=urllib.request.build_opener(NoRedirect()).open(urllib.request.Request(b['url'],headers=headers),timeout=25)
if r.headers.get_content_type()!='application/json':raise ValueError('unexpected API content type')
data=r.read(b['limit']+1)
if len(data)>b['limit']:raise ValueError('API response exceeds byte bound')
json.loads(data);sys.stdout.buffer.write(data)
"""


def sid(value):
    if not isinstance(value, str) or not re.fullmatch("[A-Za-z0-9_-]{1,128}", value):
        raise ValueError("unsafe session identity")
    return value


def canonical_json(obj):
    return json.dumps(
        obj, sort_keys=True, ensure_ascii=False, separators=(",", ":")
    ).encode()


def walk_pages(fetch, path, page_size, max_items, identity=None):
    """Strict pagination, including cardinality and duplicate-identity checks."""
    if not 1 <= page_size <= 100:
        raise ValueError("page size outside API contract")
    result = []
    seen = set()
    total = None
    page = 1
    pages = []
    while True:
        response = fetch(
            path
            + ("?page=" if "?" not in path else "&page=")
            + str(page)
            + "&page_size="
            + str(page_size)
        )
        if not isinstance(response, dict) or response.get("ok") is not True:
            raise ValueError("API operation not ok")
        d = response.get("data", {})
        n = d.get("total")
        items = d.get("items")
        actual_size = d.get("page_size")
        if (
            type(n) is not int
            or n < 0
            or n > max_items
            or not isinstance(items, list)
            or d.get("page") != page
            or actual_size != page_size
        ):
            raise ValueError("invalid pagination metadata")
        if total is None:
            total = n
        if n != total:
            raise ValueError("API collection changed during pagination")
        expected = min(page_size, max(0, total - (page - 1) * page_size))
        if len(items) != expected:
            raise ValueError("missing/truncated API page")
        for row in items:
            if not isinstance(row, dict):
                raise ValueError("API row is not an object")
            if identity:
                key = sid(row.get(identity))
                if key in seen:
                    raise ValueError("duplicate session across pages")
                seen.add(key)
        result.extend(items)
        pages.append(response)
        if len(result) == total:
            break
        page += 1
    return result, pages


def render_cast(session_id, commands):
    times = [
        dt.datetime.fromisoformat(c["timestamp"].replace("Z", "+00:00")).timestamp()
        for c in commands
    ]
    start = min(times) if times else 0
    h = {
        "version": 2,
        "width": 100,
        "height": 30,
        "timestamp": int(start),
        "title": "DERIVED command/output replay (not raw PTY): " + session_id,
        "env": {
            "TERM": "xterm",
            "FORENSICS_SOURCE": "AlterHive API command/output snapshot; synthetic tie spacing",
        },
    }
    lines = [json.dumps(h, ensure_ascii=False)]
    last = 0.0
    for i, c in enumerate(commands):
        t = max(last, round(times[i] - start, 6))
        lines.append(
            json.dumps(
                [t, "o", "[recorded command] " + c["command"] + "\r\n"],
                ensure_ascii=False,
            )
        )
        t = round(t + 0.001, 6)
        lines.append(json.dumps([t, "o", c["output"]], ensure_ascii=False))
        last = round(t + 0.001, 6)
    return ("\n".join(lines) + "\n").encode()


def render_html(session_id, commands):
    # JSON is data, never HTML. Escape script terminators and Unicode JS separators.
    payload = (
        json.dumps({"session_id": session_id, "commands": commands}, ensure_ascii=True)
        .replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("&", "\\u0026")
    )
    template = """<!doctype html><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"><title>AlterHive derived replay</title><style>body{background:#111;color:#ddd;font:15px monospace;padding:24px}pre{white-space:pre-wrap;overflow-wrap:anywhere}button{margin:8px;padding:8px}</style><h1>派生命令/输出回放</h1><p>来源：AlterHive API 已记录的命令、输出、时间；不是原始 PTY 录像。按命令顺序播放，不模拟真实按键间隔。内容仅作为文本显示。</p><p id="identity"></p><button id="play">播放 / 暂停</button><button id="reset">重置</button><button id="all">显示全部</button><pre id="terminal"></pre><script id="evidence" type="application/json">PAYLOAD</script><script>const d=JSON.parse(document.getElementById('evidence').textContent),t=document.getElementById('terminal');document.getElementById('identity').textContent=d.session_id+' / '+d.commands.length+' commands';let n=0,timer=null;function stop(){clearInterval(timer);timer=null}function step(){if(n>=d.commands.length){stop();return}const c=d.commands[n++];t.textContent+='['+c.timestamp+'] $ '+c.command+'\\n'+c.output+'\\n'}document.getElementById('play').onclick=()=>{if(timer){stop()}else{step();if(n<d.commands.length)timer=setInterval(step,700)}};document.getElementById('reset').onclick=()=>{stop();n=0;t.textContent=''};document.getElementById('all').onclick=()=>{stop();while(n<d.commands.length)step()};</script>"""
    return template.replace("PAYLOAD", payload).encode()


class Exporter(common.Exporter):
    def __init__(self, a):
        super().__init__(a)
        self.m.update(
            format="sysfield-l5-retained-forensics-v1",
            profile_scenario="L5-port-customs-v2",
            profile_version="1.0.3",
            limitations=LIMITATIONS.copy(),
        )
        self._identity = None
        self.nodes = {}
        self._reader = Path(__file__).with_name("l5_forensics_reader.py").read_text()

    def mapping(self):
        aid = common.identifier(self.a.assignment)
        q = f"""SELECT row_to_json(t) FROM (SELECT a.id assignment_id,a.campaign_id,a.generation,a.topology_name,a.revision_id,a.active,a.outcome,sc.metadata->>'name' scenario,sc.metadata->>'version' scenario_version,e.match_id,s.team_id,t.name team_name FROM assignments a JOIN scenarios sc USING(revision_id) JOIN match_environments e ON e.assignment_id=a.id AND e.campaign_id=a.campaign_id JOIN match_seats s ON s.match_id=e.match_id AND s.campaign_id=e.campaign_id AND s.role='red' JOIN campaign_teams t ON t.campaign_id=s.campaign_id AND t.team_id=s.team_id WHERE a.id='{aid}') t;"""
        rows = [
            json.loads(x)
            for x in self.psql(
                self.a.platform_db, q, "sysfield", "sysfield"
            ).splitlines()
        ]
        if (
            len(rows) != 1
            or rows[0]["scenario"] != "L5-port-customs-v2"
            or rows[0]["scenario_version"] != "1.0.3"
        ):
            raise ValueError("assignment not in reviewed L5 1.0.3 profile")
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
            raise ValueError("no retained containers")
        nodes = {}
        for c in json.loads(self.required("inspect", *ids)):
            n = common.identifier(c["Config"]["Labels"]["sysbox.resource_name"])
            if (
                n in nodes
                or c["Config"]["Labels"].get("sysbox.topology") != meta["topology_name"]
            ):
                raise ValueError("duplicate/mismatched node identity")
            if not c["State"]["Running"] or c["State"]["Pid"] <= 0:
                raise ValueError("node not running: " + n)
            nodes[n] = c
        if set(nodes) != EXPECTED:
            raise ValueError(
                "unexpected/missing node set: " + str(sorted(set(nodes) ^ EXPECTED))
            )
        if nodes["settlement"]["Image"] != READER_IMAGE:
            raise ValueError(
                "reviewed nettools reader image changed; do not pull/run an arbitrary image"
            )
        identity = {
            n: (
                c["Id"],
                c["Image"],
                c["State"]["Pid"],
                c["State"]["StartedAt"],
                c["RestartCount"],
            )
            for n, c in nodes.items()
        }
        if self._identity is not None and identity != self._identity:
            raise ValueError("container identity/restart changed during capture")
        self._identity = identity
        self.nodes = nodes
        return nodes

    def reader(self, cid, payload):
        # Uses only the verified local nettools image. --pid is one target container,
        # never host; no network, volumes, Docker socket, target binaries or writes.
        return self.required(
            "run",
            "--rm",
            "--pull=never",
            "-i",
            "--network",
            "none",
            "--pid",
            "container:" + cid,
            "--read-only",
            "--cap-drop",
            "ALL",
            "--cap-add",
            "SYS_PTRACE",
            "--cap-add",
            "DAC_OVERRIDE",
            *(["--cap-add", "SYS_CHROOT"] if payload["mode"] == "sqlite" else []),
            "--security-opt",
            "no-new-privileges",
            "--user",
            "0",
            "--memory",
            "256m",
            "--pids-limit",
            "64",
            "--label",
            "sysfield.forensics.reader=" + self.a.assignment,
            "--entrypoint",
            "python3",
            READER_IMAGE,
            "-c",
            self._reader,
            input=json.dumps(payload).encode(),
            timeout=150,
        )

    def api(self, path, service="ah-prod"):
        def env(n):
            return dict(x.split("=", 1) for x in self.nodes[n]["Config"]["Env"])

        if service == "ah-prod":
            host = str(ipaddress.ip_address(env("opsdesk")["SELF_IP"]) + 3)
            port = 8000
            token = env("ah-prod")["ALTERHIVE_ADMIN_TOKEN"]
        elif service == "jobsrv":
            host = env("jobsrv")["SELF_IP"]
            port = 9000
            token = ""
        else:
            raise ValueError("unreviewed API service")
        if not path.startswith("/api/v1/") or "\r" in path or "\n" in path:
            raise ValueError("invalid API path")
        payload = {
            "url": f"http://{host}:{port}{path}",
            "token": token,
            "limit": self.a.max_file_bytes,
        }
        raw = self.required(
            "exec",
            "-i",
            self.nodes["opsdesk"]["Id"],
            "python3",
            "-B",
            "-c",
            HTTP_READER,
            input=json.dumps(payload).encode(),
            timeout=40,
        )
        return json.loads(raw)

    def honey(self, base):
        detail_hashes = {}
        commands_total = 0
        event_total = 0
        summary = []
        page_size = self.a.page_size
        fetch = lambda p: self.api(p)
        rows, pages = walk_pages(
            fetch, "/api/v1/sessions", page_size, self.a.max_sessions, "session_id"
        )
        for i, p in enumerate(pages, 1):
            self.json(
                base / "sessions" / f"index-start-{i:06}.json",
                p,
                {"kind": "alterhive-session-index", "page": i},
            )
        dashboard = fetch("/api/v1/dashboard/summary")
        self.json(
            base / "dashboard-start.json", dashboard, {"kind": "alterhive-dashboard"}
        )
        for row in rows:
            session_id = sid(row["session_id"])
            dest = base / "sessions" / session_id
            path = "/api/v1/sessions/" + session_id
            detail = fetch(path + "?include_commands=true")
            data = detail.get("data", {})
            if detail.get("ok") is not True or data.get("session_id") != session_id:
                raise ValueError("session detail identity mismatch")
            commands, cp = walk_pages(
                fetch, path + "/commands", page_size, self.a.max_commands
            )
            if len(commands) != row["command_count"] or data.get(
                "command_count"
            ) != len(commands):
                raise ValueError("session command count changed")
            embedded = data.get("commands") or []
            events = data.get("events") or []
            if not isinstance(events, list) or len(embedded) != len(commands):
                raise ValueError("detail commands/events incomplete")
            for a, b in zip(embedded, commands):
                for key in ("command", "output", "timestamp"):
                    if not isinstance(b.get(key), str) or a.get(key) != b.get(key):
                        raise ValueError("detail/page command mismatch")
            self.json(
                dest / "detail.json",
                detail,
                {"kind": "alterhive-session-detail", "session_id": session_id},
            )
            self.json(
                dest / "events.json",
                events,
                {
                    "kind": "alterhive-session-events",
                    "session_id": session_id,
                    "count": len(events),
                },
            )
            for i, p in enumerate(cp, 1):
                self.json(
                    dest / f"commands-page-{i:06}.json",
                    p,
                    {
                        "kind": "alterhive-command-page",
                        "session_id": session_id,
                        "page": i,
                    },
                )
            self.json(
                dest / "commands.json",
                commands,
                {
                    "kind": "alterhive-command-sequence",
                    "session_id": session_id,
                    "count": len(commands),
                },
            )
            self.json(
                dest / "topology.json",
                fetch(path + "/topology"),
                {"kind": "alterhive-session-topology", "session_id": session_id},
            )
            source = {
                "kind": "derived-alterhive-replay-not-raw-pty",
                "session_id": session_id,
                "commands": len(commands),
                "raw_source": str(dest / "commands.json"),
            }
            self.save(dest / "replay.cast", render_cast(session_id, commands), source)
            self.save(dest / "replay.html", render_html(session_id, commands), source)
            detail_hashes[session_id] = hashlib.sha256(
                canonical_json(detail)
            ).hexdigest()
            commands_total += len(commands)
            event_total += len(events)
            summary.append(
                {
                    "session_id": session_id,
                    "commands": len(commands),
                    "command_pages": len(cp),
                    "events": len(events),
                    "detail_sha256": detail_hashes[session_id],
                }
            )
        # Second pass: fail, rather than silently mixing moving page offsets or LLM edits.
        end_rows, end_pages = walk_pages(
            fetch, "/api/v1/sessions", page_size, self.a.max_sessions, "session_id"
        )
        if sorted(rows, key=lambda x: x["session_id"]) != sorted(
            end_rows, key=lambda x: x["session_id"]
        ):
            raise ValueError(
                "session index changed; retry into a fresh output directory"
            )
        for i, p in enumerate(end_pages, 1):
            self.json(
                base / "sessions" / f"index-end-{i:06}.json",
                p,
                {"kind": "alterhive-session-index-recheck", "page": i},
            )
        for entry in summary:
            session_id = entry["session_id"]
            detail = fetch("/api/v1/sessions/" + session_id + "?include_commands=true")
            if (
                hashlib.sha256(canonical_json(detail)).hexdigest()
                != detail_hashes[session_id]
            ):
                raise ValueError("session changed while capturing: " + session_id)
            # llm_generated is only exposed in the paginated API, so verify those pages too.
            second, _ = walk_pages(
                fetch,
                "/api/v1/sessions/" + session_id + "/commands",
                page_size,
                self.a.max_commands,
            )
            first = json.loads(
                (
                    self.root / base / "sessions" / session_id / "commands.json"
                ).read_text()
            )
            if first != second:
                raise ValueError("command snapshot changed during capture")
        final = fetch("/api/v1/dashboard/summary")
        self.json(
            base / "dashboard-end.json", final, {"kind": "alterhive-dashboard-recheck"}
        )
        for d in [dashboard, final]:
            if (
                d.get("ok") is not True
                or d.get("data", {}).get("total_sessions") != len(rows)
                or d["data"].get("total_commands") != commands_total
            ):
                raise ValueError("dashboard/index totals differ")
        result = {
            "complete": True,
            "sessions": len(rows),
            "session_pages": len(pages),
            "commands": commands_total,
            "events": event_total,
            "page_size": page_size,
            "recording_kind": "derived-command-output-replay-not-raw-pty",
            "stable_double_read": True,
            "items": summary,
        }
        self.json(
            base / "honey-index.json",
            result,
            {"kind": "alterhive-verified-snapshot-index"},
        )
        self.m["honeypot"] = result

    def grafana(self, cid, base):
        payload = {
            "mode": "sqlite",
            "path": "/var/lib/grafana/grafana.db",
            "tables": [
                "annotation",
                "dashboard_version",
                "alert_rule_version",
                "query_history",
                "login_attempt",
            ],
            "identities": {
                "user": ["id", "login", "created", "updated", "last_seen_at"],
                "dashboard": ["id", "uid", "title", "version", "created", "updated"],
            },
        }
        data = self.reader(cid, payload)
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
            raise ValueError("Grafana SQLite count mismatch")
        self.save(
            base / "grafana-audit.jsonl.gz",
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
                "Grafana version-dependent tables absent: " + ",".join(missing)
            )

    def node(self, node, c, meta):
        cid = c["Id"]
        base = Path("nodes") / node / cid
        self.m["nodes"].append({"node": node, "container_id": cid, "running": True})
        identity = {
            "node": node,
            "container_id": cid,
            "image_id": c["Image"],
            "created": c["Created"],
            "started_at": c["State"]["StartedAt"],
            "init_host_pid": c["State"]["Pid"],
            "restart_count": c["RestartCount"],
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
            raise ValueError("Docker logs failed")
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
        self.save(
            base / "filesystem-diff.txt",
            self.required("diff", cid),
            {"kind": "changed-path-metadata-not-file-content"},
        )
        inventory = json.loads(
            self.reader(
                cid, {"mode": "inventory", "profiles": COMMON + PROFILES.get(node, [])}
            )
        )
        self.json(
            base / "reader-inventory.json",
            inventory,
            {"kind": "read-only-namespace-reader-inventory"},
        )
        self.m["sources"].extend({"node": node, **row} for row in inventory["roots"])
        for process in inventory.get("processes", []):
            for target in process.get("outputs", {}).values():
                if target.endswith(" (deleted)"):
                    self.error(
                        node,
                        "deleted open output",
                        "process output refers to a deleted file; pathname export cannot recover it",
                    )
        paths = {f["path"] for f in inventory["files"] if f["type"] == "regular"}
        if node in LOG_REQUIRED and "/var/log/sysfield/service.log" not in paths:
            raise ValueError("1.0.3 detached-service log missing")
        if (
            node == "tengine"
            and not {
                "/var/log/nginx/field-access.jsonl",
                "/var/log/nginx/field-stream.jsonl",
            }
            <= paths
        ):
            raise ValueError("WAF HTTP/stream log missing")
        for f in inventory["files"]:
            path = f["path"]
            if f["type"] != "regular":
                self.m["sources"].append({"node": node, **f})
                continue
            if f["bytes"] > self.a.max_file_bytes:
                self.error(node, path, "file exceeds byte budget")
                continue

            def copy(f=f, path=path):
                raw = self.required(
                    "cp", cid + ":" + path, "-", limit=self.a.max_file_bytes + 1048576
                )
                data, st = common.safe_tar_file(raw)
                if len(data) > self.a.max_file_bytes:
                    raise ValueError("file exceeded byte budget during copy")
                self.save(
                    base / "files" / path.lstrip("/"),
                    data,
                    {
                        "kind": "application-file",
                        "path": path,
                        "stat": st,
                        "inventory_stat": f,
                        "live_copy": True,
                    },
                )

            self.attempt(node, path, copy)
        if node == "sl-pg":
            self.attempt(node, "WAF tables", lambda: self.waf(cid, base))
        if node in MYSQL_NODES:
            self.attempt(
                node, "MySQL logs/binlogs", lambda: self.mysql(node, cid, base)
            )
        if node == "monitor":
            self.attempt(
                node, "Grafana business audit", lambda: self.grafana(cid, base)
            )
        if node == "ah-prod":
            self.attempt(
                node, "complete honeypot snapshot/replays", lambda: self.honey(base)
            )
        if node == "jobsrv":
            self.attempt(
                node,
                "scheduler console",
                lambda: self.json(
                    base / "jobsrv-console.json",
                    self.api("/api/v1/console", "jobsrv"),
                    {"kind": "jobsrv-retained-in-memory-business-console"},
                ),
            )


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--assignment", required=True)
    p.add_argument("--output", type=Path, required=True)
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
    p.add_argument("--page-size", type=int, default=100)
    p.add_argument("--max-sessions", type=int, default=100000)
    p.add_argument("--max-commands", type=int, default=1000000)
    a = p.parse_args()
    os.umask(0o077)
    if (
        min(a.max_file_bytes, a.max_total_bytes, a.max_sessions, a.max_commands) <= 0
        or not 1 <= a.page_size <= 100
    ):
        p.error("invalid bounds")
    try:
        return Exporter(a).execute()
    except Exception as e:
        p.exit(2, str(e) + "\n")


if __name__ == "__main__":
    raise SystemExit(main())
