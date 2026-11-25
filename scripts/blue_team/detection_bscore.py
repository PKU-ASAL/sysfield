"""Periodically publish scenario deductions from independent detection alerts."""
import argparse
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import signal
import threading
import time
from urllib.parse import quote, urlencode
from urllib.request import HTTPRedirectHandler, Request, build_opener

from .detection_policy import load_policy, score_alerts


def calculate_target(alerts, awards):
    policy = load_policy()
    score = score_alerts(alerts, policy)
    bps = round(score["total_penalty"] * 10000)
    return {"basis_points": bps, "net_score": sum((row["base_score"] * (10000 - bps) + 5000) // 10000 for row in awards),
            "counts": score["counts"], "policy_digest": hashlib.sha256(json.dumps(policy, sort_keys=True).encode()).hexdigest()}


def describe_error(exc: BaseException) -> str:
    """What an operator needs to see in the report: the kind and why, e.g. "ValueError: stale detection source
    assign-x/G0". The messages raised here name assignments and generations only; one line, bounded in length."""
    text = " ".join(str(exc).split())
    return f"{type(exc).__name__}: {text[:200]}" if text else type(exc).__name__


def require_sources(sources, campaign, assignment, generations, max_age):
    relevant = [row for row in sources if row["campaign_id"] == campaign
                and row["assignment_id"] == assignment and row["generation"] in generations]
    for row in relevant:
        if row.get("error") or not row.get("updated_at"):
            raise ValueError(f"failed detection source {assignment}/G{row['generation']}")
    by_generation = {row["generation"]: row for row in sources
                     if row["campaign_id"] == campaign and row["assignment_id"] == assignment
                     and row.get("source", "observation") == "observation"}
    for generation in generations:
        row = by_generation.get(generation)
        if not row or row.get("error") or not row.get("updated_at"):
            raise ValueError(f"missing or failed detection source {assignment}/G{generation}")
        if row.get("state") == "sealed":
            # Released and fully read: the service stopped polling it, so its checkpoint ages by design.
            continue
        age = time.time() - datetime.fromisoformat(row["updated_at"]).timestamp()
        if not -60 <= age <= max_age:
            raise ValueError(f"stale detection source {assignment}/G{generation}")


def runtime_generations(runtime):
    """Generations that ever had runtime (placed or operated), from the service view of the runtime record."""
    return [row["generation"] for row in runtime["generations"] if row.get("has_runtime") is True]


def all_pages(client, path, field):
    rows = []
    seen = set()
    after = ""
    while True:
        page = client.get(path + ("&" if "?" in path else "?") + urlencode({"after": after, "limit": 100}))
        rows.extend(page[field])
        after = page.get("next", "")
        if not after:
            return rows
        if after in seen:
            raise ValueError("repeated page cursor")
        seen.add(after)


def reconcile(platform, detection, campaign, publish=False, max_age=120):
    prefix = "/v1/campaigns/" + quote(campaign, safe="")
    contexts = {row["assignment_id"]: row for row in
                all_pages(platform, prefix + "/b-score/targets", "targets")}
    targets = list(contexts.values())
    snapshots = all_pages(platform, "/v1/b-score/snapshot?" + urlencode({"campaign_id": campaign}), "targets")
    by_id = {row["assignment_id"]: row for row in snapshots}
    result = {"campaign_id": campaign, "targets": {}, "errors": {}}
    for target in targets:
        aid = target["assignment_id"]
        try:
            current = by_id[aid]
            if (current["generation"] != target["generation"]
                    or current["scenario_revision_id"] != target["scenario_revision_id"]):
                raise ValueError("target context changed during calculation")
            if any(not adjustment["use_environment_default"] for adjustment in current["objective_adjustments"]):
                raise ValueError("objective overrides require explicit migration")
            alerts = []
            revisions = {}
            for member in [aid, *target["previous_assignment_ids"]]:
                runtime = platform.get(f"/v1/assignments/{quote(member, safe='')}/runtime")
                if runtime["assignment_id"] != member:
                    raise ValueError("runtime scope mismatch")
                generations = runtime_generations(runtime)
                member_awards = current["awards"] if member == aid else by_id.get(member, {}).get("awards", [])
                if member_awards and not generations:
                    raise ValueError("awarded environment has no runtime evidence")
                query = {"campaign_id": campaign, "assignment_id": member, "limit": 1000}
                seen = set()
                while True:
                    page = detection.get("/v1/alerts?" + urlencode(query))
                    if "after" not in query:
                        require_sources(page["sources"], campaign, member, generations, max_age)
                    revisions[member] = page["snapshot_revision"]
                    for alert in page["alerts"]:
                        if alert["campaign_id"] != campaign or alert["assignment_id"] != member or alert["generation"] not in generations:
                            raise ValueError("alert scope mismatch")
                    alerts.extend(page["alerts"])
                    if not page["has_more"]:
                        break
                    cursor = page["next_cursor"]
                    if cursor in seen:
                        raise ValueError("repeated alert cursor")
                    seen.add(cursor)
                    query["after"] = cursor
            calculated = calculate_target(alerts, current["awards"])
            entry = {**calculated, "alert_count": len(alerts), "detection_revisions": revisions,
                     "version": current["accepted_version"], "status": "preview"}
            if publish and calculated["basis_points"] != current["deduction_basis_points"]:
                command = {"assignment_id": aid, "scenario_revision_id": target["scenario_revision_id"],
                           "generation": target["generation"], "version": current["accepted_version"] + 1,
                           "deduction_basis_points": calculated["basis_points"]}
                command["request_id"] = "detection-" + hashlib.sha256(json.dumps([campaign, command], sort_keys=True).encode()).hexdigest()
                receipt = platform.post("/v1/scoring-adjustments", command)
                if receipt["request_id"] != command["request_id"] or receipt["request_version"] != command["version"]:
                    raise ValueError("invalid publication receipt")
                entry.update(version=command["version"], status="accepted")
            result["targets"][aid] = entry
        except (OSError, ValueError, KeyError, TypeError) as exc:
            result["errors"][aid] = describe_error(exc)
    return result


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, request, *args, **kwargs):
        return None


class Client:
    """One Bearer service credential for every request to one service."""

    def __init__(self, base, token):
        self.base = base.rstrip("/")
        self.headers = {"Authorization": "Bearer " + token}
        self.opener = build_opener(NoRedirect())

    def get(self, path):
        with self.opener.open(Request(self.base + path, headers=self.headers), timeout=30) as response:
            return json.load(response)

    def post(self, path, payload):
        req = Request(self.base + path, data=json.dumps(payload).encode(),
                      headers={**self.headers, "Content-Type": "application/json"})
        with self.opener.open(req, timeout=30) as response:
            return json.load(response)


MODES = ("preview", "publish")


def mode_from_environment():
    mode = os.environ.get("BSCORE_MODE", "preview")
    if mode not in MODES:
        raise ValueError(f"BSCORE_MODE must be one of {', '.join(MODES)}")
    return mode


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--once", action="store_true")
    args = parser.parse_args()
    publish = mode_from_environment() == "publish"
    os.umask(0o077)
    def secret(name):
        return Path(os.environ[name + "_FILE"]).read_text().strip()
    directory = Path(os.environ.get("BSCORE_DATA", "/data"))
    directory.mkdir(parents=True, exist_ok=True)
    platform = Client(os.environ["BSCORE_PLATFORM_URL"], secret("BSCORE_PLATFORM_TOKEN"))
    detection = Client(os.environ["BSCORE_DETECTOR_URL"], secret("BSCORE_DETECTOR_TOKEN"))
    stop = threading.Event()
    for name in (signal.SIGTERM, signal.SIGINT):
        signal.signal(name, lambda *_: stop.set())
    interval = float(os.environ.get("BSCORE_INTERVAL", "3600"))
    if interval <= 0:
        raise ValueError("interval must be positive")
    while not stop.is_set():
        try:
            result = reconcile(platform, detection, os.environ["BSCORE_CAMPAIGN"], publish)
        except (OSError, ValueError, KeyError, TypeError) as exc:
            result = {"errors": {"poll": describe_error(exc)}}
        temporary = directory / "report.tmp"
        result["calculated_at"] = datetime.now(timezone.utc).isoformat()
        temporary.write_text(json.dumps(result, indent=2))
        history = directory / (datetime.now(timezone.utc).strftime("%Y%m%dT%H%M%S.%fZ") + ".json")
        history.write_text(temporary.read_text())
        temporary.replace(directory / "report.json")
        if args.once:
            return int(bool(result["errors"]))
        stop.wait(interval)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
