#!/usr/bin/env python3
"""Offline hash, database, pagination, replay and canonical verification for L5."""
import argparse, hashlib, json, sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_l3_forensics import verify as verify_common
from export_l5_forensics import EXPECTED, canonical_json, render_cast, render_html, sid


def verify(root, helper):
    root = root.resolve()
    summary = verify_common(
        root, helper, expected_format="sysfield-l5-retained-forensics-v1"
    )
    m = json.loads((root / "manifest.json").read_text())
    if {n["node"] for n in m["nodes"]} != EXPECTED or len(m["nodes"]) != len(EXPECTED):
        raise ValueError("L5 node coverage mismatch")
    if (
        m["assignment"]["scenario"] != "L5-port-customs-v2"
        or m["assignment"]["scenario_version"] != "1.0.3"
    ):
        raise ValueError("unsupported L5 profile")
    rows = [n for n in m["nodes"] if n["node"] == "ah-prod"]
    base = root / "nodes/ah-prod" / rows[0]["container_id"]
    index = json.loads((base / "honey-index.json").read_text())
    if (
        index != m.get("honeypot")
        or index.get("complete") is not True
        or index.get("stable_double_read") is not True
    ):
        raise ValueError("honeypot snapshot incomplete")

    def pages(pattern, identity=False):
        paths = sorted((base / "sessions").glob(pattern))
        out = []
        total = None
        for i, p in enumerate(paths, 1):
            r = json.loads(p.read_text())
            d = r["data"]
            if (
                r.get("ok") is not True
                or d["page"] != i
                or d["page_size"] != index["page_size"]
            ):
                raise ValueError("bad honey index page")
            if total is None:
                total = d["total"]
            if d["total"] != total or len(d["items"]) != min(
                index["page_size"], max(0, total - (i - 1) * index["page_size"])
            ):
                raise ValueError("honey index truncated/changed")
            out.extend(d["items"])
        if total is None or len(out) != total:
            raise ValueError("missing index pages")
        if identity and len({r["session_id"] for r in out}) != len(out):
            raise ValueError("duplicate session")
        return out

    before = pages("index-start-*.json", True)
    after = pages("index-end-*.json", True)
    if sorted(before, key=lambda r: r["session_id"]) != sorted(
        after, key=lambda r: r["session_id"]
    ):
        raise ValueError("honey index recheck mismatch")
    expected = {sid(r["session_id"]): r for r in before}
    if (
        set(expected) != {r["session_id"] for r in index["items"]}
        or len(expected) != index["sessions"]
    ):
        raise ValueError("session set mismatch")
    commands_total = events_total = 0
    for item in index["items"]:
        session_id = sid(item["session_id"])
        p = base / "sessions" / session_id
        detail = json.loads((p / "detail.json").read_text())
        if hashlib.sha256(canonical_json(detail)).hexdigest() != item["detail_sha256"]:
            raise ValueError("detail digest mismatch")
        commands = json.loads((p / "commands.json").read_text())
        events = json.loads((p / "events.json").read_text())
        data = detail["data"]
        if (
            data["session_id"] != session_id
            or len(commands) != item["commands"]
            or data["command_count"] != len(commands)
            or expected[session_id]["command_count"] != len(commands)
        ):
            raise ValueError("session count mismatch")
        if len(events) != item["events"] or events != (data.get("events") or []):
            raise ValueError("event mismatch")
        paginated = []
        files = sorted(p.glob("commands-page-*.json"))
        if len(files) != item["command_pages"]:
            raise ValueError("command pages missing")
        for i, f in enumerate(files, 1):
            raw = json.loads(f.read_text())
            d = raw["data"]
            if (
                raw.get("ok") is not True
                or d["page"] != i
                or d["page_size"] != index["page_size"]
                or d["total"] != len(commands)
            ):
                raise ValueError("bad command pagination")
            if len(d["items"]) != min(
                index["page_size"], max(0, len(commands) - (i - 1) * index["page_size"])
            ):
                raise ValueError("truncated commands")
            paginated.extend(d["items"])
        if paginated != commands:
            raise ValueError("command sequence mismatch")
        embedded = data.get("commands") or []
        if len(embedded) != len(commands) or any(
            any(a[k] != b[k] for k in ("command", "output", "timestamp"))
            for a, b in zip(embedded, commands)
        ):
            raise ValueError("embedded command mismatch")
        if (p / "replay.cast").read_bytes() != render_cast(session_id, commands) or (
            p / "replay.html"
        ).read_bytes() != render_html(session_id, commands):
            raise ValueError("derived replay does not match evidence")
        commands_total += len(commands)
        events_total += len(events)
    if commands_total != index["commands"] or events_total != index["events"]:
        raise ValueError("aggregate honey counts differ")
    summary["honeypot"] = {
        "verified": True,
        "sessions": len(expected),
        "commands": commands_total,
        "events": events_total,
        "recording_kind": index["recording_kind"],
    }
    return summary


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("directory", type=Path)
    p.add_argument(
        "--observation-helper",
        type=Path,
        default=Path(__file__).with_name("observation_export.py"),
    )
    a = p.parse_args()
    try:
        print(
            json.dumps(
                verify(a.directory, a.observation_helper), ensure_ascii=False, indent=2
            )
        )
    except Exception as e:
        p.exit(2, "verification failed: " + str(e) + "\n")


if __name__ == "__main__":
    main()
