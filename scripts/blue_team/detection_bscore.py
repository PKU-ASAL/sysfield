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

from .detection_policy import GLOBAL_CAP, load_policy, score_alerts

BIZ_SCHEMA = "sysfield.business-adjustments.v1"
DEFAULT_FINAL_CAP_BPS = round(GLOBAL_CAP * 10000)   # 6000：不设置 BSCORE_FINAL_CAP_BPS 时与旧版一致
SCAN_POC_CAP_BPS = 2000                              # 业务批次分项上限：扫描 10% + POC 10%
DECOY_ENUM_CAP_BPS = 4000                            # 业务批次分项上限：诱饵类 25% 与枚举 15% 合计 40%


def final_cap_from_environment():
    """最终扣分总上限（基点）。只作用于 scorer 最终合成；detector 策略里的 global_cap 不变。"""
    raw = os.environ.get("BSCORE_FINAL_CAP_BPS")
    if raw is None:
        return DEFAULT_FINAL_CAP_BPS
    cap = int(raw)
    if not DEFAULT_FINAL_CAP_BPS <= cap <= 10000:
        raise ValueError(f"BSCORE_FINAL_CAP_BPS must be between {DEFAULT_FINAL_CAP_BPS} and 10000")
    return cap


def calculate_target(alerts, awards):
    policy = load_policy()
    score = score_alerts(alerts, policy)
    bps = round(score["total_penalty"] * 10000)
    return {"basis_points": bps, "net_score": sum((row["base_score"] * (10000 - bps) + 5000) // 10000 for row in awards),
            "counts": score["counts"], "policy_digest": hashlib.sha256(json.dumps(policy, sort_keys=True).encode()).hexdigest()}


def load_business_adjustments(path, cap_bps=DEFAULT_FINAL_CAP_BPS):
    """Read the daily business batch (a file maintained outside the detector). Never raises: any problem degrades to
    behavior-only scoring and is reported, so the real-time behavior deduction is never blocked by this file.
    Returns (bps_by_assignment, meta). The file is re-read every round, so a new batch needs no restart."""
    meta = {"path": str(path), "status": "absent"}
    if not path or not Path(path).is_file():
        return {}, meta
    try:
        doc = json.loads(Path(path).read_text())
        if doc.get("schema") != BIZ_SCHEMA:
            raise ValueError("unexpected schema")
        rows = doc["adjustments"]
        canonical = json.dumps(rows, sort_keys=True, separators=(",", ":"))
        if hashlib.sha256(canonical.encode()).hexdigest() != doc["digest"]:
            raise ValueError("digest mismatch")
        out = {}
        for aid, row in rows.items():
            parts = [row["bps"], row["scan_poc"], row["decoy_enum"]]
            if any(isinstance(v, bool) or not isinstance(v, int) or v < 0 for v in parts):
                raise ValueError(f"invalid bps for {aid}")
            bps, scan_poc, decoy_enum = parts
            if scan_poc > SCAN_POC_CAP_BPS or decoy_enum > DECOY_ENUM_CAP_BPS:
                raise ValueError(f"component cap exceeded for {aid}")
            if bps != min(cap_bps, scan_poc + decoy_enum):
                raise ValueError(f"bps does not match components for {aid}")
            out[aid] = bps
        meta.update(status="loaded", batch_day=doc["batch_day"], generated_at=doc.get("generated_at"),
                    digest=doc["digest"], entries=len(out))
        return out, meta
    except (OSError, ValueError, KeyError, TypeError, AttributeError) as exc:
        meta.update(status="ignored", error=describe_error(exc))
        return {}, meta


def apply_business(calculated, awards, business_bps, cap_bps=DEFAULT_FINAL_CAP_BPS):
    """Final deduction = min(global cap, live behavior + batch business). The detector must not also report business
    alerts for the target, or they would be counted twice; that target is refused instead of guessed."""
    if business_bps is None:
        return calculated
    counts = calculated["counts"]
    if any(counts.get(f"business.{name}", 0) for name in ("scan", "poc", "honeypot")):
        raise ValueError("business alerts present in detector; refusing to add batch business deduction twice")
    behavior_bps = calculated["basis_points"]
    bps = min(cap_bps, behavior_bps + business_bps)
    return {**calculated, "basis_points": bps, "behavior_bps": behavior_bps, "business_bps": business_bps,
            "net_score": sum((row["base_score"] * (10000 - bps) + 5000) // 10000 for row in awards)}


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


def reconcile(platform, detection, campaign, publish=False, max_age=120, business=None, business_required=False,
              cap_bps=DEFAULT_FINAL_CAP_BPS):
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
            if business is not None:
                calculated = apply_business(calculated, current["awards"], business.get(aid, 0), cap_bps)
            entry = {**calculated, "alert_count": len(alerts), "detection_revisions": revisions,
                     "version": current["accepted_version"], "status": "preview"}
            if business_required and business is None:
                # 业务批次文件应当生效却读不到/校验失败：不能降级成“仅行为”再发布，否则会把已写入的业务扣分撤销。保留平台当前值。
                entry["status"] = "held_business_unavailable"
            elif publish and calculated["basis_points"] != current["deduction_basis_points"]:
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
    cap_bps = final_cap_from_environment()
    biz_path = os.environ.get("BSCORE_BUSINESS_FILE", "")   # 空 = 功能关闭，行为与旧版完全一致
    interval = float(os.environ.get("BSCORE_INTERVAL", "3600"))
    if interval <= 0:
        raise ValueError("interval must be positive")
    while not stop.is_set():
        try:
            business, biz_meta = load_business_adjustments(biz_path, cap_bps) if biz_path else (None, None)
            if biz_meta is not None:
                cache = directory / "business-last-good.json"
                if biz_meta["status"] == "loaded":
                    cache.write_text(json.dumps({"bps": business, "meta": biz_meta}))
                else:   # 文件缺失/损坏：沿用最近一次成功加载的批次，行为扣分照常实时发布，业务部分不被撤销
                    try:
                        saved = json.loads(cache.read_text())
                        business, biz_meta = saved["bps"], {**saved["meta"], "status": "cached", "current_file": biz_meta}
                    except (OSError, ValueError, KeyError):
                        business = None
            result = reconcile(platform, detection, os.environ["BSCORE_CAMPAIGN"], publish,
                               business=business, business_required=bool(biz_path), cap_bps=cap_bps)
            if biz_meta is not None:
                result["business"] = biz_meta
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
