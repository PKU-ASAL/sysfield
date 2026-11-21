#!/usr/bin/env python3
"""Parse native honeypot logs written by the node-02 resident collector.

Collector files live at
``<team>--<id>/<scenario>/蜜罐/assign-…-G<n>/<worker>/<node>/<container>/<source>-<12hex>/<file>``.
Only files under a ``蜜罐`` directory are honeypot evidence.  The source
directory selects the parser; unsupported sources (Docker stdout, error logs)
are skipped.  Parsers only keep attacker actions with a source address and an
occurrence time; startup lines and file headers are dropped here, while
policy-dependent filters (loopback health checks, application accounts) are
applied by ``business_rules``.
"""

from __future__ import annotations

import hashlib
import json
import re
from collections import Counter
from datetime import datetime, timezone
from ipaddress import ip_address
from pathlib import Path
from typing import Any, Callable, Iterator

CATEGORY_DIR = "蜜罐"
# line number, occurrence time (None = unparseable line), interaction fields
Interaction = tuple[int, datetime | None, dict[str, Any]]
_SOURCE_DIGEST = re.compile(r"-[0-9a-f]{12}$")
ASSIGNMENT_DIR = re.compile(r"assign-[\w.-]+-G([0-9]+)", re.ASCII)
HITS = "_var_lib_honeypot_hits.jsonl"
APACHE = "_var_log_cyberfield_apache_access.log"
MYSQL = "_var_lib_mysql_cyberfield-general.log"
ALTERHIVE = "alterhive"
NATIVE_EXPORT_SCHEMA = "sysfield.honeypot-export.v1"
NATIVE_DELTA_ROUTE = "/v2/honeypot/export"
NATIVE_EXPORT_ROUTE = "/v1/honeypot/export"
NATIVE_EXPORT_LIMIT = 32 * 1024 * 1024
NATIVE_DEPTHS = {"touch", "request", "auth", "command"}
NATIVE_LOGS = {
    HITS: "/var/lib/honeypot/hits.jsonl",
    APACHE: "/var/log/cyberfield/apache/access.log",
    MYSQL: "/var/lib/mysql/cyberfield-general.log",
}
SCENARIOS = {
    "L5-manufacturing-prod": ({"L3-manufacturing-prod"}, {
        "honeypot-office": (HITS, "cowrie"),
        "honeypot-dmz": (HITS, "opencanary"),
        "honeypot-dev": (HITS, "opencanary"),
        "honeypot-core": (HITS, "opencanary"),
    }),
    "L5-office-intranet": ({"L5-杉数科技办公内网渗透 v2"}, {
        "blog": (APACHE, "apache"), "blogdb": (MYSQL, "mysql"), "backupdb": (MYSQL, "mysql"),
    }),
    "L5-port-customs": ({"backup-L5-port-customs"}, {"ah-prod": (ALTERHIVE, "alterhive")}),
}


def source_family(source: str) -> str:
    return re.sub(r"\.[1-8]$", "", source)


def source_ip(value: Any) -> str:
    """Canonicalize addresses without interpreting an unbracketed IPv6 tail as a port."""
    if not isinstance(value, str):
        return ""
    value = value.strip()
    if value.lower() == "localhost":
        return "localhost"
    endpoint = re.fullmatch(r"\[([^\]]+)\](?::[0-9]+)?|([^:]+):[0-9]+", value)
    if endpoint:
        value = endpoint[1] or endpoint[2]
    try:
        address = ip_address(value)
    except ValueError:
        return ""
    return str(getattr(address, "ipv4_mapped", None) or address).split("%", 1)[0]


def fingerprint(*values: Any) -> str:
    return hashlib.sha256(json.dumps(values, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def collector_identity(path: Path) -> dict[str, Any] | None:
    """Return node/source identity for a collector honeypot file, else None."""
    parts = path.parts
    if len(parts) < 8 or parts[-7] != CATEGORY_DIR:
        return None
    assignment, worker, node, container, source, _ = parts[-6:]
    generation = ASSIGNMENT_DIR.fullmatch(assignment)
    if generation is None or not _SOURCE_DIGEST.search(source):
        return None
    return {
        "scenario": parts[-8],
        "collector_assignment": assignment,
        "generation": int(generation[1]),
        "worker": worker,
        "node": node,
        "container_id": container,
        "source": _SOURCE_DIGEST.sub("", source),
    }


def _utc(value: str) -> datetime | None:
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
        return parsed.astimezone(timezone.utc) if parsed.tzinfo else parsed.replace(tzinfo=timezone.utc)
    except (ValueError, OverflowError):
        return None


def _cowrie_depth(eventid: str) -> str:
    if eventid.startswith("cowrie.login."):
        return "auth"
    if eventid.startswith(("cowrie.command.", "cowrie.session.file_", "cowrie.direct-tcpip.")):
        return "command"
    return "touch"


def parse_hits(lines: Iterator[str]) -> Iterator[Interaction]:
    """Cowrie and OpenCanary JSON events from /var/lib/honeypot/hits.jsonl."""
    for number, line in enumerate(lines, 1):
        if not line.strip():
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            yield number, None, {}
            continue
        if not isinstance(event, dict):
            yield number, None, {}
            continue
        event_id = event.get("event_id")
        identity = {"event_id": event_id} if isinstance(event_id, str) and event_id else {}
        eventid = event.get("eventid")
        if isinstance(eventid, str) and eventid.startswith("cowrie."):
            depth = _cowrie_depth(eventid)
            yield number, _utc(str(event.get("timestamp", ""))), {
                "kind": "cowrie", "source_ip": event.get("src_ip"),
                "depth": depth, "action": f"cowrie_{depth}",
                "user": event.get("username"), "fingerprint": fingerprint(event), **identity,
            }
            continue
        logtype = event.get("logtype")
        # OpenCanary 1xxx log types are daemon messages (boot, debug, errors).
        if isinstance(logtype, int) and not isinstance(logtype, bool) and 1000 <= logtype < 2000:
            continue
        if isinstance(logtype, int) and not isinstance(logtype, bool) and logtype >= 2000:
            logdata = event.get("logdata") if isinstance(event.get("logdata"), dict) else {}
            auth = any(key in logdata for key in ("USERNAME", "PASSWORD"))
            yield number, _utc(str(event.get("utc_time", ""))), {
                "kind": "opencanary", "source_ip": str(event.get("src_host") or ""),
                "depth": "auth" if auth else "touch", "action": f"logtype:{logtype}",
                "user": logdata.get("USERNAME"), "fingerprint": fingerprint(event), **identity,
            }
            continue
        yield number, None, {}


def parse_apache_audit(lines: Iterator[str]) -> Iterator[Interaction]:
    """Tab-separated ``cyberfield_audit`` LogFormat used by decoy Apache sites."""
    for number, line in enumerate(lines, 1):
        fields = line.rstrip("\r\n").split("\t")
        if len(fields) != 12:
            if line.strip():
                yield number, None, {}
            continue
        offset = fields[1]
        stamp = f"{fields[0]}{offset[:3]}:{offset[3:]}" if re.fullmatch(r"[+-]\d{4}", offset) else ""
        is_request = fields[4] != "-"
        yield number, _utc(stamp) if stamp else None, {
            "kind": "apache", "source_ip": fields[2],
            "depth": "request" if is_request else "touch",
            "action": "http_request" if is_request else "http_touch",
            "fingerprint": fingerprint(fields),
        }


_MYSQL_LINE = re.compile(r"^(\d{4}-\d\d-\d\dT\S+Z)?\s+(\d+) (Connect|Query|Init DB|Field List|Execute|Prepare|Quit)\t?(.*)$")
_MYSQL_LOGIN = re.compile(r"^(\S+)@(\S+) on ")


def parse_mysql_general(lines: Iterator[str], state: dict | None = None) -> Iterator[Interaction]:
    """MySQL general log: logins and the statements of those connections."""
    state = {} if state is None else state
    connections = state.setdefault("connections", {})
    current = _utc(state["time"]) if state.get("time") else None
    for number, line in enumerate(lines, 1):
        match = _MYSQL_LINE.match(line)
        if not match:
            if re.match(r"^\d{4}-\d\d-\d\dT", line):
                yield number, None, {}
            continue  # banner, column header or a statement continuation line
        if match[1]:
            current = _utc(match[1])
            state["time"] = current.isoformat() if current else None
        connection, command, argument = match[2], match[3], match[4].rstrip("\r")
        identity = fingerprint(current.isoformat() if current else None, connection, command, argument)
        if command == "Connect":
            login = _MYSQL_LOGIN.match(argument)
            if not login:
                continue  # "Access denied ..." follows the attempt already recorded
            connections[connection] = (login[1], login[2])
            yield number, current, {"kind": "mysql", "source_ip": login[2], "depth": "auth",
                                    "action": "connect", "user": login[1], "fingerprint": identity}
        elif command == "Quit":
            connections.pop(connection, None)
        elif connection in connections:
            user, host = connections[connection]
            yield number, current, {"kind": "mysql", "source_ip": host, "depth": "command",
                                    "action": command, "user": user, "fingerprint": identity}


def _first(sources: list[Any], keys: tuple[str, ...]) -> str:
    for source in sources:
        if isinstance(source, dict):
            for key in keys:
                if isinstance(source.get(key), str) and source[key]:
                    return source[key]
    return ""


def parse_alterhive(lines: Iterator[str]) -> Iterator[Interaction]:
    """Read the collector envelope or a trusted export's session detail JSON.

    export_l5_forensics.py validates session_id and the ordered command sequence
    in detail.data, including command/output/timestamp. The collector envelope
    uses index/session/commands and may already have unwrapped detail.data.
    """
    for number, line in enumerate(lines, 1):
        if not line.strip():
            continue
        try:
            snapshot = json.loads(line)
        except json.JSONDecodeError:
            yield number, None, {}
            continue
        yield from _alterhive_snapshot(number, snapshot)


def _alterhive_snapshot(number: int, snapshot: Any) -> Iterator[Interaction]:
    if not isinstance(snapshot, dict):
        yield number, None, {}
        return
    detail = snapshot.get("session", snapshot)
    if isinstance(detail, dict) and detail.get("ok") is True:
        detail = detail.get("data")
    index = snapshot.get("index")
    session = _first([detail], ("session_id",))
    index_id = _first([index], ("session_id",))
    commands = snapshot.get("commands", detail.get("commands") if isinstance(detail, dict) else None)
    if not session or (index_id and index_id != session) or not isinstance(commands, list):
        yield number, None, {}
        return
    holders = [detail, index]
    source = _first(holders, ("source_ip", "src_ip", "client_ip", "remote_ip", "remote_addr", "ip"))
    base = {"kind": ALTERHIVE, "source_ip": source, "user": _first(holders, ("username", "user")) or None}
    started = _utc(_first(holders, ("started_at", "start_time", "created_at", "first_seen")))
    if started or not commands:
        yield number, started, {**base, "depth": "auth", "action": "session", "entry": "session",
                                "fingerprint": fingerprint(session, "session", started.isoformat() if started else None)}
    repeats: Counter[str] = Counter()
    for position, command in enumerate(commands, 1):
        if (not isinstance(command, dict) or not isinstance(command.get("command"), str)
                or not isinstance(command.get("timestamp"), str)):
            yield number, None, {"entry": position}
            continue
        timestamp = _utc(command["timestamp"])
        key = fingerprint(session, timestamp.isoformat() if timestamp else None, command["command"])
        repeats[key] += 1
        yield number, timestamp, {**base, "depth": "command", "action": "command",
                                  "fingerprint": fingerprint(key, repeats[key]), "entry": position}


PARSERS: dict[str, Callable[[Iterator[str]], Iterator[Interaction]]] = {
    HITS: parse_hits, APACHE: parse_apache_audit, MYSQL: parse_mysql_general, ALTERHIVE: parse_alterhive,
}


def parser_for(source: str) -> Callable[[Iterator[str]], Iterator[Interaction]] | None:
    return PARSERS.get(source_family(source))
