#!/usr/bin/env python3
"""Export one generation's flag submission snapshot from a trusted operator host.

Run once per refresh and share the resulting file with the blue worker. Set
SYSFIELD_ADMIN_TOKEN only in the exporter's environment.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import re
import sys
import tempfile
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Protocol
from urllib import parse, request

from .platform_publisher import HttpError, HttpTransport, PublisherError


DEFAULT_TOKEN_ENV = "SYSFIELD_ADMIN_TOKEN"
ITEM_FIELDS = (
    "id", "occurred_at", "campaign_id", "team_id", "assignment_id",
    "generation", "objective_key", "result",
)
RFC3339 = re.compile(
    r"([0-9]{4}-[0-9]{2}-[0-9]{2})[Tt]([0-9]{2}:[0-9]{2}:[0-9]{2})"
    r"(?:\.([0-9]+))?([Zz]|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])"
)


class SnapshotError(RuntimeError):
    """Snapshot failure with a diagnostic safe to show to the operator."""


class AuditTransport(Protocol):
    def get_authorized(self, url: str, token: str) -> tuple[int, dict[str, Any]]: ...


class OperatorHttpTransport(HttpTransport):
    def __init__(self, timeout: float, *, session_cookie: bool = False):
        super().__init__(timeout)
        self.session_cookie = session_cookie

    def _read(self, req: request.Request) -> dict[str, Any]:
        # urllib copies ordinary headers onto redirects. Keep the admin token
        # on the original request only.
        bearer = req.headers.pop("Authorization")
        if self.session_cookie:
            req.add_unredirected_header("Cookie", f"sysfield_session={bearer.removeprefix('Bearer ')}")
        else:
            req.add_unredirected_header("Authorization", bearer)
        return super()._read(req)


def _instant(value: object, field: str) -> tuple[datetime, str]:
    match = RFC3339.fullmatch(value) if isinstance(value, str) else None
    if match:
        day, clock, fraction, offset = match.groups()
        try:
            whole_seconds = datetime.fromisoformat(f"{day}T{clock}{offset.upper()}").astimezone(timezone.utc)
            # Keep submicrosecond precision for timestamp comparisons. Right
            # padding with zeroes does not change the represented fraction.
            return whole_seconds, (fraction or "").rstrip("0")
        except (ValueError, OverflowError):
            pass
    raise SnapshotError(f"{field} must be a timezone-qualified RFC3339 timestamp")


def _get_page(transport: AuditTransport, url: str, token: str) -> dict[str, Any]:
    try:
        status, page = transport.get_authorized(url, token)
    except HttpError as exc:
        raise SnapshotError(f"audit request failed (HTTP {exc.status})") from None
    except (PublisherError, OSError, ValueError):
        raise SnapshotError("audit request failed") from None
    if status != 200:
        raise SnapshotError("audit request returned an unexpected HTTP status")
    if not isinstance(page, dict):
        raise SnapshotError("audit response must be an object")
    return page


def export_snapshot(
    *,
    transport: AuditTransport,
    platform_url: str,
    token: str,
    output: Path,
    campaign_id: str,
    team_id: str,
    assignment_id: str,
    generation: int,
    opened_at: str,
    page_size: int = 100,
) -> int:
    """Fetch all audit pages, then replace output and return the item count."""
    opened = _instant(opened_at, "opened_at")
    if any(not value.strip() for value in (campaign_id, team_id, assignment_id)):
        raise SnapshotError("campaign, team and assignment IDs must be non-empty")
    if type(generation) is not int or generation < 0:
        raise SnapshotError("generation must be a non-negative integer")
    if type(page_size) is not int or not 1 <= page_size <= 100:
        raise SnapshotError("page size must be between 1 and 100")
    if not token or any(character.isspace() for character in token):
        raise SnapshotError("a valid operator admin token is required in the environment")
    try:
        base = parse.urlsplit(platform_url)
        valid_url = (base.scheme in {"http", "https"} and base.hostname and base.username is None
                     and not base.query and not base.fragment and not any(c.isspace() for c in platform_url))
    except ValueError:
        valid_url = False
    if not valid_url:
        raise SnapshotError("platform URL must be an HTTP(S) base URL without credentials, a query or a fragment")
    endpoint = f"{platform_url.rstrip('/')}/v1/campaigns/{parse.quote(campaign_id, safe='')}/submissions"
    query: dict[str, str | int] = {"team_id": team_id, "limit": page_size}
    seen_ids: set[str] = set()
    previous_key: tuple[tuple[datetime, str], str] | None = None
    first_by_objective: dict[str, tuple[tuple[tuple[datetime, str], str], dict[str, Any]]] = {}
    while True:
        page = _get_page(transport, f"{endpoint}?{parse.urlencode(query)}", token)
        rows = page.get("items")
        if not isinstance(rows, list) or len(rows) > page_size:
            raise SnapshotError("audit response has an invalid items array")
        if "before" in query and not rows:
            raise SnapshotError("audit pagination returned an empty continuation page")
        for row in rows:
            if not isinstance(row, dict) or not isinstance(row.get("id"), str) or not row["id"].strip():
                raise SnapshotError("audit row has an invalid ID")
            row_id = row["id"]
            occurred = _instant(row.get("occurred_at"), "audit occurred_at")
            key = (occurred, row_id)
            if row_id in seen_ids or (previous_key is not None and key >= previous_key):
                raise SnapshotError("audit pagination repeated a row or broke descending order")
            seen_ids.add(row_id)
            previous_key = key
            if row.get("campaign_id") != campaign_id or row.get("team_id") != team_id:
                raise SnapshotError("audit response contains a row outside the requested campaign or team")
            if not isinstance(row.get("assignment_id"), str) or not isinstance(row.get("result"), str):
                raise SnapshotError("audit row has an invalid assignment or result")
            row_generation = row.get("generation")
            if row_generation is not None and type(row_generation) is not int:
                raise SnapshotError("audit row has an invalid generation")
            if (row["assignment_id"] != assignment_id or row_generation != generation
                    or occurred <= opened or row["result"] != "correct"):
                continue
            objective = row.get("objective_key")
            if not isinstance(objective, str) or not objective.strip():
                raise SnapshotError("successful audit row has an invalid objective key")
            # Newest-first traversal means the last matching row is the first
            # success for the objective, with audit ID breaking timestamp ties.
            first_by_objective[objective] = (key, {field: row[field] for field in ITEM_FIELDS})
        cursor = page.get("next", "")
        if not isinstance(cursor, str):
            raise SnapshotError("audit response has an invalid pagination cursor")
        if cursor == "":
            break
        if not rows or cursor != rows[-1]["id"]:
            raise SnapshotError("audit pagination cursor does not match the last row")
        query["before"] = cursor

    items = [row for _, row in sorted(first_by_objective.values(), key=lambda entry: entry[0])]
    _replace_json(output, {
        "campaign_id": campaign_id,
        "team_id": team_id,
        "assignment_id": assignment_id,
        "generation": generation,
        "opened_at": opened_at,
        "items": items,
    })
    return len(items)


def _replace_json(output: Path, snapshot: dict[str, Any]) -> None:
    try:
        with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=output.parent, delete=False) as stream:
            try:
                json.dump(snapshot, stream, indent=2)
                stream.write("\n")
                stream.flush()
                os.fsync(stream.fileno())
                stream.close()
                os.replace(stream.name, output)
            finally:
                Path(stream.name).unlink(missing_ok=True)
    except (OSError, ValueError):
        raise SnapshotError("could not replace snapshot output") from None


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--platform-url", required=True, help="trusted sysfield base URL")
    parser.add_argument("--campaign-id", required=True)
    parser.add_argument("--team-id", required=True, help="submitting red team ID from the platform audit")
    parser.add_argument("--assignment-id", required=True)
    parser.add_argument("--generation", required=True, type=int)
    parser.add_argument("--opened-at", required=True, help="generation opening time in timezone-qualified RFC3339")
    parser.add_argument("--output", required=True, type=Path, help="snapshot file in an existing directory")
    parser.add_argument("--token-env", default=DEFAULT_TOKEN_ENV, help="operator admin token environment variable name")
    parser.add_argument("--session-cookie", action="store_true", help="send the raw admin session token as sysfield_session")
    parser.add_argument("--page-size", default=100, type=int)
    parser.add_argument("--timeout", default=10.0, type=float, help="HTTP timeout per page in seconds")
    args = parser.parse_args(argv)
    try:
        if not math.isfinite(args.timeout) or args.timeout <= 0:
            raise SnapshotError("timeout must be finite and positive")
        count = export_snapshot(
            transport=OperatorHttpTransport(args.timeout, session_cookie=args.session_cookie),
            platform_url=args.platform_url,
            token=os.environ.get(args.token_env, ""),
            output=args.output,
            campaign_id=args.campaign_id,
            team_id=args.team_id,
            assignment_id=args.assignment_id,
            generation=args.generation,
            opened_at=args.opened_at,
            page_size=args.page_size,
        )
    except SnapshotError as exc:
        print(f"snapshot export failed: {exc}", file=sys.stderr)
        return 1
    print(f"exported {count} flag submission snapshot items")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
