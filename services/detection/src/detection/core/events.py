import hashlib
import json
from datetime import datetime, timezone


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def digest(value):
    return hashlib.sha256(canonical(value).encode()).hexdigest()


def identity(value):
    result = {name: value[name] for name in ("campaign_id", "assignment_id", "generation")}
    if any(not isinstance(result[name], str) or not result[name] for name in ("campaign_id", "assignment_id")):
        raise ValueError("invalid environment identity")
    if type(result["generation"]) is not int or result["generation"] < 0:
        raise ValueError("invalid generation")
    return result


def timestamp(value):
    parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if parsed.tzinfo is None:
        raise ValueError("event time must include timezone")
    return parsed.astimezone(timezone.utc)
