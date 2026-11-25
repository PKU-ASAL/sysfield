"""The access-audit proxy of the elastic E2E: production's nginx configuration, in front of the stack.

The configuration is not rewritten here. It is read from deploy/nginx/competition.conf.example, so what is
tested is what operators deploy; only the TLS and domain lines (which a test host cannot have) are replaced.
"""
from __future__ import annotations

import json
import re
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
EXAMPLE = ROOT / "deploy/nginx/competition.conf.example"
AUDIT_FIELDS = ("time", "client_ip", "method", "route", "status", "duration_s", "kind", "campaign_id", "team_id", "subject")
HIDDEN_HEADERS = ("Kind", "Campaign", "Team", "Subject", "Route")
LOG_PATH = "/var/log/nginx/sysfield-audit.log"


def render_audit_conf(example: str, *, listen_port: int, upstream_port: int) -> str:
    """The http-context rules (zones, route map, log format) verbatim, and the production server block with
    plain HTTP on listen_port in place of TLS on the public name."""
    marker = example.index("# Host nginx example")
    head = example[:marker]
    blocks = re.findall(r"^server \{\n.*?^\}\n", example[marker:], flags=re.S | re.M)
    tls = [block for block in blocks if "listen 443 ssl;" in block]
    if len(tls) != 1:
        raise ValueError("the example no longer has exactly one TLS server block; update the audit proxy")
    lines = []
    for line in tls[0].splitlines():
        stripped = line.strip()
        if stripped.startswith(("ssl_certificate", "server_name")):
            continue
        line = line.replace("listen 443 ssl;", f"listen {listen_port};")
        line = line.replace("http://127.0.0.1:39888", f"http://127.0.0.1:{upstream_port}")
        lines.append(line)
    conf = head + "\n".join(lines) + "\n"
    required = ["log_format sysfield_audit", f"access_log {LOG_PATH} sysfield_audit if=$sysfield_audit_enabled",
                *(f"proxy_hide_header X-Sysfield-Audit-{name};" for name in HIDDEN_HEADERS), f"listen {listen_port};",
                f"proxy_pass http://127.0.0.1:{upstream_port};"]
    missing = [item for item in required if item not in conf]
    if missing or "ssl_certificate" in conf or "443" in conf:
        raise ValueError(f"the audit proxy configuration lost required lines: {missing}")
    return conf


def parse_audit_log(text: str) -> list[dict]:
    records = []
    for number, line in enumerate(text.splitlines(), 1):
        if not line.strip():
            continue
        try:
            records.append(json.loads(line))
        except json.JSONDecodeError as error:
            raise ValueError(f"audit line {number} is not JSON: {error}") from None
    return records


def expected_failures(records: list[dict], *, route: str, status: int, start: str, end: str) -> list[dict]:
    """Records of ``route`` answered with ``status`` inside [start, end] (ISO times): what a host that was stopped on
    purpose makes the platform answer (the gateway's 503 for observations it cannot read). Nothing outside the window."""
    return [r for r in records if r.get("route") == route and r.get("status") == status and start <= str(r.get("time")) <= end]


# What a worker stopped on purpose makes the platform answer. Both are the designed behaviour, not defects:
# the gateway cannot read a stopped host's observations (503), and the campaign overview cannot be computed while one
# topology exists but is unreachable (500: handlers.go handleListAssignments prefers an honest error to inventing a
# phase). The second one is a known usability gap, tracked separately; here it is only excused inside the window.
OUTAGE_ROUTES = (
    ("GET /v1/assignments/{assignment_id}/observations/export", 503),
    ("GET /v1/campaigns/{campaign_id}/assignments", 500),
)


def outage_failures(records: list[dict], *, start: str, end: str, routes: tuple[tuple[str, int], ...] = OUTAGE_ROUTES) -> list[dict]:
    """Every failure the stopped-worker window excuses: only these (route, status) pairs, only inside [start, end]."""
    found = []
    for route, status in routes:
        found += expected_failures(records, route=route, status=status, start=start, end=end)
    return found


def audit_problems(records: list[dict], text: str, *, campaign_id: str, team_ids: list[str], forbidden: list[str],
                   tolerated: list[dict] | None = None) -> list[str]:
    """What the audit log must satisfy for a competition that three teams played (empty when it does)."""
    problems = []
    if not records:
        return ["the audit log is empty"]
    for index, record in enumerate(records):
        absent = [field for field in AUDIT_FIELDS if field not in record]
        if absent:
            problems.append(f"record {index} lacks {absent}")
            break
    for value in forbidden:
        if value and value in text:
            problems.append("a secret or a path value appears in the audit log")
            break
    ids = [*team_ids, campaign_id]
    for record in records:
        route = str(record.get("route", ""))
        if "?" in route or any(identifier in route for identifier in ids):
            problems.append(f"route {route!r} carries a path value or a query")
            break
    for team in team_ids:
        own = [r for r in records if r.get("team_id") == team and r.get("campaign_id") == campaign_id]
        if not own:
            problems.append(f"no audit record attributes a request to team {team}")
        elif not any(isinstance(r.get("status"), int) and r["status"] < 400 for r in own):
            problems.append(f"team {team} has no successful audited request")
    coarse = sum(1 for r in records if r.get("route") in ("api", "other"))
    if coarse:
        problems.append(f"{coarse} audited requests have only the coarse route class: some process serving /v1 does not state its caller")
    excused = [r for r in (tolerated or [])]
    server_errors = Counter(r["route"] for r in records if isinstance(r.get("status"), int) and r["status"] >= 500 and r not in excused)
    if server_errors:
        problems.append(f"server errors were audited: {dict(server_errors)}")
    return problems


def summarize(records: list[dict]) -> dict:
    """The numbers for the run record (no identities beyond the counts)."""
    return {"records": len(records),
            "by_kind": dict(Counter(r.get("kind") or "" for r in records)),
            "by_status_class": dict(Counter(f"{r['status'] // 100}xx" for r in records if isinstance(r.get("status"), int))),
            "by_route": dict(Counter(r.get("route") for r in records).most_common(25)),
            "requests_per_team": dict(Counter(r["team_id"] for r in records if r.get("team_id")))}
