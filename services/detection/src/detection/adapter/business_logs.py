import json
from pathlib import Path

from ..core.events import canonical, digest


def consume_file(store, scope, path):
    path = Path(path)
    source = "business:" + path.name
    saved = json.loads(store.checkpoint(scope, source) or "{}")
    with path.open("rb") as stream:
        import os
        before = os.fstat(stream.fileno())
        file_id = [before.st_dev, before.st_ino]
        offset = saved.get("offset", 0) if saved.get("file") == file_id else 0
        if before.st_size < offset:
            raise ValueError("business source truncated")
        stream.seek(offset)
        events = []
        for _ in range(4096):
            start = stream.tell()
            raw = stream.readline((1 << 20) + 1)
            if not raw:
                break
            if len(raw) > 1 << 20:
                raise ValueError("business event exceeds limit")
            if not raw.endswith(b"\n"):
                stream.seek(start)
                break
            event = json.loads(raw)
            if not isinstance(event, dict) or not event.get("event_id"):
                raise ValueError("business events require stable identity")
            events.append({**event, "event_id": "business-" + digest([source, event["event_id"]])})
        current = os.fstat(stream.fileno())
        if current.st_size < before.st_size or [path.stat().st_dev, path.stat().st_ino] != file_id:
            raise ValueError("business source changed during read")
        store.consume(scope, events, canonical({"file": file_id, "offset": stream.tell()}), source)


def consume_directory(store, scope, root):
    components = [scope["campaign_id"], scope["assignment_id"], str(scope["generation"])]
    if any(Path(part).name != part or part in (".", "..") for part in components):
        raise ValueError("invalid business directory identity")
    directory = Path(root).joinpath(*components)
    paths = sorted(directory.glob("*.jsonl"))
    if not paths:
        store.failed(scope, "business_source_missing", "business-directory")
        return
    store.consume(scope, [], "present", "business-directory")
    for path in paths:
        try:
            consume_file(store, scope, path)
        except (OSError, ValueError, KeyError, TypeError) as exc:
            store.failed(scope, type(exc).__name__, "business:" + path.name)
