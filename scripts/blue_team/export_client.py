#!/usr/bin/env python3
"""Pull and normalize sysfield observation-export NDJSON.

The gateway export is a bounded, immutable archive stream.  A response may end
with a signed ``next_cursor`` when the byte budget is reached; complete
responses do not need another cursor because the archive snapshot is fixed.
This client keeps a local append-only normalized JSONL cache and de-duplicates
replayed complete snapshots by ``event_id``.
"""

from __future__ import annotations

import hashlib
import json
import os
import tempfile
from pathlib import Path
from typing import Any
from urllib import error, parse, request


SCHEMA = "sysfield.blue-export-client.v1"


class ExportError(RuntimeError):
    """A source could not be read or did not return a valid export stream."""


class HttpExportTransport:
    def __init__(self, timeout: float = 30.0, token: str = ""):
        if timeout <= 0:
            raise ValueError("timeout must be positive")
        self.timeout = timeout
        self.token = token

    def get(self, url: str, cursor: str | None = None) -> list[dict[str, Any]]:
        if not url.strip():
            raise ValueError("export url must be non-empty")
        target = url
        if cursor:
            separator = "&" if "?" in target else "?"
            target = f"{target}{separator}cursor={parse.quote(cursor, safe='')}"
        headers = {"Accept": "application/x-ndjson"}
        if self.token:
            headers["Authorization"] = f"Bearer {self.token}"
        try:
            with request.urlopen(request.Request(target, method="GET", headers=headers), timeout=self.timeout) as response:
                body = response.read()
        except error.HTTPError as exc:
            detail = exc.read(4096).decode("utf-8", errors="replace")
            raise ExportError(f"export GET {exc.code}: {detail[:300]}") from exc
        except (error.URLError, OSError) as exc:
            raise ExportError(f"export GET failed: {exc}") from exc
        try:
            lines = body.decode("utf-8").splitlines()
        except UnicodeDecodeError as exc:
            raise ExportError("export response is not UTF-8") from exc
        frames: list[dict[str, Any]] = []
        for index, line in enumerate(lines, 1):
            if not line.strip():
                continue
            try:
                value = json.loads(line)
            except json.JSONDecodeError as exc:
                raise ExportError(f"invalid export JSON at line {index}") from exc
            if not isinstance(value, dict):
                raise ExportError(f"export frame {index} is not an object")
            frames.append(value)
        return frames


def _normalize_frame(frame: dict[str, Any]) -> dict[str, Any] | None:
    if frame.get("type") == "checkpoint":
        return None
    value = frame.get("event") if frame.get("type") == "event" else None
    if not isinstance(value, dict):
        value = frame
    event = dict(value)
    for key in ("event_id", "sequence", "offset"):
        if key not in event and frame.get(key) not in (None, ""):
            event[key] = frame[key]
    if not isinstance(event.get("event_id"), str) or not event["event_id"]:
        raise ExportError("export event is missing event_id")
    return event


def _event_id(line: str) -> str:
    try:
        value = json.loads(line)
    except json.JSONDecodeError:
        return ""
    return value.get("event_id", "") if isinstance(value, dict) else ""


class ExportCache:
    """Persist export cursors and an append-only normalized event cache."""

    def __init__(self, state_path: Path, output_dir: Path, *, transport: HttpExportTransport | None = None):
        self.state_path = state_path
        self.output_dir = output_dir
        self.transport = transport or HttpExportTransport()

    def _load(self) -> dict[str, Any]:
        if not self.state_path.exists():
            return {"schema": SCHEMA, "sources": {}}
        value = json.loads(self.state_path.read_text(encoding="utf-8"))
        if not isinstance(value, dict) or value.get("schema") != SCHEMA or not isinstance(value.get("sources"), dict):
            raise ExportError("invalid export client state schema")
        return value

    def _save(self, value: dict[str, Any]) -> None:
        self.state_path.parent.mkdir(parents=True, exist_ok=True)
        fd, name = tempfile.mkstemp(prefix=self.state_path.name + ".", dir=self.state_path.parent, text=True)
        try:
            with os.fdopen(fd, "w", encoding="utf-8") as stream:
                json.dump(value, stream, ensure_ascii=False, indent=2)
                stream.write("\n")
                stream.flush()
                os.fsync(stream.fileno())
            os.replace(name, self.state_path)
        finally:
            if os.path.exists(name):
                os.unlink(name)

    def _output_path(self, url: str) -> Path:
        digest = hashlib.sha256(url.encode("utf-8")).hexdigest()[:16]
        return self.output_dir / f"observation-export-{digest}.jsonl"

    def pull_complete(self, urls: list[str]) -> list[Path]:
        """Drain a fresh snapshot before a caller makes an irreversible settlement."""
        remaining = list(urls)
        seen_cursors: set[tuple[str, str]] = set()
        outputs: dict[str, Path] = {}
        restart = True
        while remaining:
            outputs.update(zip(remaining, self.pull_once(remaining, restart=restart), strict=True))
            restart = False
            state = self._load()["sources"]
            next_urls = []
            for url in remaining:
                source = state[url.strip()]
                if source["complete"]:
                    continue
                cursor = source["cursor"]
                if not cursor or (url, cursor) in seen_cursors:
                    raise ExportError("observation snapshot did not complete or advance")
                seen_cursors.add((url, cursor))
                next_urls.append(url)
            remaining = next_urls
        return [outputs[url] for url in urls]

    def pull_once(self, urls: list[str], *, restart: bool = False) -> list[Path]:
        if not urls:
            return []
        state = self._load()
        outputs: list[Path] = []
        for url in urls:
            if not isinstance(url, str) or not url.strip():
                raise ValueError("export urls must be non-empty strings")
            key = url.strip()
            entry = state["sources"].setdefault(key, {"cursor": None, "complete": False, "event_count": 0})
            output = self._output_path(key)
            output.parent.mkdir(parents=True, exist_ok=True)
            seen: set[str] = set()
            if output.exists():
                with output.open("r", encoding="utf-8") as stream:
                    for line in stream:
                        event_id = _event_id(line)
                        if event_id:
                            seen.add(event_id)
            frames = self.transport.get(key, None if restart else entry.get("cursor"))
            next_cursor: str | None = None
            complete = False
            with output.open("a", encoding="utf-8") as stream:
                for frame in frames:
                    if frame.get("type") == "checkpoint":
                        complete = bool(frame.get("complete"))
                        raw_cursor = frame.get("next_cursor")
                        next_cursor = raw_cursor if isinstance(raw_cursor, str) and raw_cursor else None
                        continue
                    event = _normalize_frame(frame)
                    if event is None:
                        continue
                    event_id = event["event_id"]
                    if event_id in seen:
                        continue
                    stream.write(json.dumps(event, ensure_ascii=False, separators=(",", ":")) + "\n")
                    seen.add(event_id)
            entry["cursor"] = next_cursor
            entry["complete"] = complete
            entry["event_count"] = len(seen)
            entry["output"] = str(output)
            outputs.append(output)
        self._save(state)
        return outputs
