#!/usr/bin/env python3
"""Verify an offline L3 evidence export without Docker, credentials or network."""
import argparse
import gzip
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import struct


def verify(root, helper, *, expected_format="sysfield-l3-retained-forensics-v1"):
    root = root.resolve()
    m = json.loads((root / "manifest.json").read_text())
    if m["format"] != expected_format or not m["collection_ok"] or m["errors"]:
        raise ValueError(
            "capture was incomplete or unsupported; inspect manifest errors"
        )
    listed = set()
    size = 0
    tables = {}
    binlogs = []
    for entry in m["files"]:
        rel = Path(entry["path"])
        p = root / rel
        if (
            rel.is_absolute()
            or ".." in rel.parts
            or p.resolve() != p
            or not p.is_file()
            or rel.as_posix() in listed
        ):
            raise ValueError("unsafe, missing, duplicate or symlinked evidence path")
        listed.add(rel.as_posix())
        h = hashlib.sha256()
        with p.open("rb") as f:
            for chunk in iter(lambda: f.read(1048576), b""):
                h.update(chunk)
        if h.hexdigest() != entry["sha256"] or p.stat().st_size != entry["bytes"]:
            raise ValueError("evidence checksum/size mismatch: " + rel.as_posix())
        size += entry["bytes"]
        source = entry["source"]
        kind = source["kind"]
        if kind in ("postgres-log-tables", "sqlite-selected-audit-and-identity"):
            actual = {k: 0 for k in source["counts"]}
            with gzip.open(p, "rt") as f:
                for line in f:
                    row = json.loads(line)
                    if row["type"] == "row":
                        actual[row["table"]] += 1
            if actual != source["counts"]:
                raise ValueError("table counts differ")
            tables[rel.as_posix()] = actual
        if kind == "mysql-binary-log":
            raw = p.read_bytes()
            if raw[:4] != b"\xfebin" or len(raw) != source["end_position"]:
                raise ValueError("bad binlog prefix")
            pos = 4
            count = 0
            while pos < len(raw):
                if len(raw) - pos < 19:
                    raise ValueError("truncated binlog header")
                event_size = struct.unpack_from("<I", raw, pos + 9)[0]
                if event_size < 19 or pos + event_size > len(raw):
                    raise ValueError("truncated/invalid binlog event")
                pos += event_size
                count += 1
            binlogs.append({"path": rel.as_posix(), "events": count, "bytes": len(raw)})
    actual_files = {
        p.relative_to(root).as_posix() for p in root.rglob("*") if p.is_file()
    }
    if actual_files != listed | {"manifest.json", "SHA256SUMS"}:
        raise ValueError("unlisted/missing files in evidence directory")
    if size != m["bytes"]:
        raise ValueError("total byte count differs")
    canonical = None
    if m.get("canonical"):
        spec = importlib.util.spec_from_file_location(
            "official_export_verifier", helper
        )
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        snapshot = position = cp = None
        count = 0
        chunks = sorted((root / "canonical").glob("chunk-*.ndjson"))
        for i, p in enumerate(chunks):
            if p.name != f"chunk-{i:08d}.ndjson" or (cp and cp["complete"]):
                raise ValueError("bad canonical chunk order")
            with p.open("rb") as f, open(os.devnull, "wb") as sink:
                cp, position = module.copy_chunk(f, sink, snapshot, position)
            snapshot = cp["snapshot"]
            count += cp["count"]
        if (
            not cp
            or not cp["complete"]
            or len(chunks) != m["canonical"]["chunks"]
            or count != m["canonical"]["records"]
        ):
            raise ValueError("canonical prefix incomplete")
        canonical = {
            "complete": True,
            "chunks": len(chunks),
            "records": count,
            "snapshot": snapshot,
        }
    return {
        "verified": True,
        "assignment": m["assignment"],
        "nodes": len(m["nodes"]),
        "files": len(listed),
        "bytes": size,
        "table_counts": tables,
        "binlog_prefixes": binlogs,
        "canonical": canonical,
        "all_past_actions_recorded": False,
    }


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
        p.exit(2, f"verification failed: {e}\n")


if __name__ == "__main__":
    main()
