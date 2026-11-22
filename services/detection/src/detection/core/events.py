import hashlib
import json
import re
from datetime import datetime, timezone
from ipaddress import ip_address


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


def source_ip(value):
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
