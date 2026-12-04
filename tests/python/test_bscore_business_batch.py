"""业务批次文件与实时行为扣分合并：单写入者，业务不被行为轮次覆盖，文件异常不撤销已写入的业务扣分。"""
import hashlib
import json

import pytest

from scripts.blue_team import detection_bscore as ds


def beh_alerts(count):
    return [dict(id=str(i), source="telemetry", category="behavior", severity="high", window_id=f"rule:{i*30}",
                 window_seconds=30, dedup_key=f"rule:{i}") for i in range(count)]


def row(bps, scan_poc=None, decoy_enum=0):
    """测试用批次行：默认全部算在扫描+POC 上（≤2000），超出部分放到诱饵类/枚举。"""
    if scan_poc is None:
        scan_poc = min(bps, ds.SCAN_POC_CAP_BPS); decoy_enum = bps - scan_poc
    return {"bps": bps, "scan_poc": scan_poc, "decoy_enum": decoy_enum}


def write_batch(path, rows, day="2026-11-28", **changes):
    canonical = json.dumps(rows, sort_keys=True, separators=(",", ":"))
    doc = {"schema": ds.BIZ_SCHEMA, "batch_day": day, "generated_at": "2026-11-30T00:00:00+00:00", "adjustments": rows,
           "digest": hashlib.sha256(canonical.encode()).hexdigest(), **changes}
    path.write_text(json.dumps(doc))


# ---------- 合成与上限 ----------
def test_final_is_behavior_plus_business_with_net_recomputed():
    calc = ds.calculate_target(beh_alerts(4), [{"base_score": 100}])          # 行为 500 bps
    out = ds.apply_business(calc, [{"base_score": 100}], 1500)
    assert (out["behavior_bps"], out["business_bps"], out["basis_points"]) == (500, 1500, 2000)
    assert out["net_score"] == 80


def test_default_cap_is_legacy_60_percent():
    calc = ds.calculate_target(beh_alerts(4), [])
    assert ds.apply_business(calc, [], 5900)["basis_points"] == 6000


def test_configurable_cap_80_percent():
    calc = ds.calculate_target(beh_alerts(4), [])
    assert ds.apply_business(calc, [], 5900, 8000)["basis_points"] == 6400          # 500 + 5900 不再被 60% 截断
    assert ds.apply_business(calc, [], 7900, 8000)["basis_points"] == 8000          # 80% 才封顶


def test_final_cap_environment(monkeypatch):
    monkeypatch.delenv("BSCORE_FINAL_CAP_BPS", raising=False)
    assert ds.final_cap_from_environment() == 6000
    monkeypatch.setenv("BSCORE_FINAL_CAP_BPS", "8000"); assert ds.final_cap_from_environment() == 8000
    for bad in ("5999", "10001", "abc"):
        monkeypatch.setenv("BSCORE_FINAL_CAP_BPS", bad)
        with pytest.raises(ValueError): ds.final_cap_from_environment()


def test_no_business_argument_leaves_result_untouched():
    calc = ds.calculate_target(beh_alerts(4), [{"base_score": 10}])
    assert ds.apply_business(calc, [{"base_score": 10}], None) is calc


def test_detector_business_alerts_are_not_added_twice():
    alerts = beh_alerts(1) + [dict(id="b", source="business", category="scan", severity="medium", window_id="w:0",
                                   window_seconds=10, dedup_key="b0")]
    calc = ds.calculate_target(alerts, [])
    assert calc["counts"]["business.scan"] == 1
    with pytest.raises(ValueError, match="twice"):
        ds.apply_business(calc, [], 500)


# ---------- 文件读取：永不抛出，只降级并说明 ----------
def test_loads_valid_batch(tmp_path):
    f = tmp_path / "current.json"; write_batch(f, {"assign-a": row(1200)})
    bps, meta = ds.load_business_adjustments(f)
    assert bps == {"assign-a": 1200} and meta["status"] == "loaded" and meta["batch_day"] == "2026-11-28"


@pytest.mark.parametrize("mutate", [
    lambda d: d.update(schema="wrong"), lambda d: d.update(digest="0" * 64),
    lambda d: d["adjustments"]["assign-a"].update(bps=True),
    lambda d: d["adjustments"]["assign-a"].update(scan_poc=2001, bps=2001),          # 扫描+POC 超 20%
    lambda d: d["adjustments"]["assign-a"].update(decoy_enum=4001, bps=6000),        # 诱饵类+枚举超 40%
    lambda d: d["adjustments"]["assign-a"].update(bps=1300),                         # bps 与分项不符
    lambda d: d["adjustments"]["assign-a"].pop("scan_poc"),                          # 缺分项
    lambda d: d["adjustments"]["assign-a"].update(bps="12"), lambda d: d.pop("batch_day")])
def test_invalid_batch_is_ignored_not_raised(tmp_path, mutate):
    f = tmp_path / "current.json"; write_batch(f, {"assign-a": row(1200)})
    doc = json.loads(f.read_text()); mutate(doc)
    if "digest" in doc and doc["digest"] != "0" * 64:   # 让摘要匹配被改动的内容，单独测试字段校验
        doc["digest"] = hashlib.sha256(json.dumps(doc["adjustments"], sort_keys=True, separators=(",", ":")).encode()).hexdigest()
    f.write_text(json.dumps(doc))
    bps, meta = ds.load_business_adjustments(f)
    assert bps == {} and meta["status"] == "ignored" and meta["error"]


def test_batch_valid_up_to_80_percent_only_with_matching_cap(tmp_path):
    f = tmp_path / "current.json"; write_batch(f, {"assign-a": row(6000, 2000, 4000)})
    assert ds.load_business_adjustments(f, 8000)[0] == {"assign-a": 6000}
    f2 = tmp_path / "over.json"; write_batch(f2, {"assign-a": {"bps": 6000, "scan_poc": 2000, "decoy_enum": 4000}})
    assert ds.load_business_adjustments(f2, 6000)[0] == {"assign-a": 6000}           # 60% 上限下仍合法（恰等于上限）


def test_missing_or_corrupt_file_never_raises(tmp_path):
    assert ds.load_business_adjustments(tmp_path / "nope.json")[1]["status"] == "absent"
    f = tmp_path / "bad.json"; f.write_text("{not json")
    assert ds.load_business_adjustments(f)[1]["status"] == "ignored"


# ---------- reconcile：单写入者端到端（假平台/假 detector） ----------
class FakePlatform:
    def __init__(self, current_bps, version=3):
        self.posts = []
        self.target = {"assignment_id": "assign-a", "generation": 0, "scenario_revision_id": "rev", "previous_assignment_ids": []}
        self.snapshot = {"assignment_id": "assign-a", "generation": 0, "scenario_revision_id": "rev", "objective_adjustments": [],
                         "awards": [{"base_score": 100}], "deduction_basis_points": current_bps, "accepted_version": version}

    def get(self, path):
        if "b-score/targets" in path: return {"targets": [self.target], "next": ""}
        if "b-score/snapshot" in path: return {"targets": [self.snapshot], "next": ""}
        if "/runtime" in path: return {"assignment_id": "assign-a", "generations": [{"generation": 0, "has_runtime": True}]}
        raise AssertionError(path)

    def post(self, path, payload):
        self.posts.append(payload)
        return {"request_id": payload["request_id"], "request_version": payload["version"]}


class FakeDetector:
    def __init__(self, behavior): self.behavior = behavior

    def get(self, path):
        from datetime import datetime, timezone
        src = {"campaign_id": "c", "assignment_id": "assign-a", "generation": 0, "source": "observation", "state": "active",
               "updated_at": datetime.now(timezone.utc).isoformat(), "error": None}
        al = [{**a, "campaign_id": "c", "assignment_id": "assign-a", "generation": 0} for a in beh_alerts(self.behavior)]
        return {"alerts": al, "has_more": False, "next_cursor": "", "snapshot_revision": 1, "sources": [src]}


def run(platform, behavior, business, required=True):
    return ds.reconcile(platform, FakeDetector(behavior), "c", publish=True, business=business, business_required=required)


def test_business_survives_behavior_rounds_without_flapping():
    """行为从 4 条涨到 10 条：发布值始终是 行为 + 业务，且值一致时不重复发布。"""
    p = FakePlatform(current_bps=2000)                       # 平台已是 行为500 + 业务1500
    run(p, 4, {"assign-a": 1500}); assert p.posts == []     # 一致 -> 不发布
    p.snapshot["accepted_version"] = 3
    run(p, 10, {"assign-a": 1500})                           # 行为 10 条×3=30 -> 5%，仍 500；改到 20 条再看
    p2 = FakePlatform(current_bps=2000); run(p2, 20, {"assign-a": 1500})
    assert p2.posts[-1]["deduction_basis_points"] == 1500 + 1000 and p2.posts[-1]["version"] == 4


def test_missing_batch_without_cache_holds_and_does_not_revoke_business():
    p = FakePlatform(current_bps=2000)
    out = run(p, 4, None, required=True)
    assert p.posts == [] and out["targets"]["assign-a"]["status"] == "held_business_unavailable"


def test_feature_off_matches_legacy_behavior_only_publish():
    p = FakePlatform(current_bps=0)
    run(p, 4, None, required=False)
    assert p.posts[-1]["deduction_basis_points"] == 500


def test_new_batch_takes_effect_next_round_without_restart():
    p = FakePlatform(current_bps=2000)
    run(p, 4, {"assign-a": 1500}); assert p.posts == []
    out = run(p, 4, {"assign-a": 2500})                      # 次日批次：业务升到 25%
    assert p.posts[-1]["deduction_basis_points"] == 3000 and out["targets"]["assign-a"]["business_bps"] == 2500


def test_environment_absent_from_batch_gets_zero_business():
    p = FakePlatform(current_bps=0)
    run(p, 4, {"assign-other": 900})
    assert p.posts[-1]["deduction_basis_points"] == 500


# ---------- main()：文件损坏沿用最近一次成功批次 ----------
def test_main_uses_last_good_batch_when_file_breaks(tmp_path, monkeypatch):
    data = tmp_path / "data"; data.mkdir()
    biz = tmp_path / "current.json"; write_batch(biz, {"assign-a": row(1500)})
    (tmp_path / "tok").write_text("x")
    calls = []

    def fake_reconcile(platform, detection, campaign, publish=False, max_age=120, business=None, business_required=False, cap_bps=6000):
        calls.append((business, business_required)); return {"campaign_id": campaign, "targets": {}, "errors": {}}

    monkeypatch.setattr(ds, "reconcile", fake_reconcile)
    monkeypatch.setattr(ds, "Client", lambda *a, **k: object())
    for k, v in {"BSCORE_DATA": str(data), "BSCORE_PLATFORM_URL": "http://x", "BSCORE_DETECTOR_URL": "http://y", "BSCORE_CAMPAIGN": "c",
                 "BSCORE_PLATFORM_TOKEN_FILE": str(tmp_path / "tok"), "BSCORE_DETECTOR_TOKEN_FILE": str(tmp_path / "tok"),
                 "BSCORE_MODE": "publish", "BSCORE_BUSINESS_FILE": str(biz)}.items():
        monkeypatch.setenv(k, v)
    monkeypatch.setattr("sys.argv", ["x", "--once"])
    assert ds.main() == 0 and calls[-1] == ({"assign-a": 1500}, True)
    biz.write_text("{corrupt")                                   # 文件被写坏
    assert ds.main() == 0 and calls[-1] == ({"assign-a": 1500}, True)   # 沿用上一次成功批次
    report = json.loads((data / "report.json").read_text())
    assert report["business"]["status"] == "cached" and report["business"]["current_file"]["status"] == "ignored"
    (data / "business-last-good.json").unlink(); biz.unlink()    # 既无文件也无缓存
    assert ds.main() == 0 and calls[-1] == (None, True)          # -> reconcile 内会 hold，不降级发布


def test_reconcile_publishes_beyond_60_percent_when_cap_is_80():
    p = FakePlatform(current_bps=0)
    ds.reconcile(p, FakeDetector(20), "c", publish=True, business={"assign-a": 5500}, business_required=True, cap_bps=8000)
    assert p.posts[-1]["deduction_basis_points"] == 1000 + 5500       # 行为 20 条×3=60 -> 10%
    p2 = FakePlatform(current_bps=0)
    ds.reconcile(p2, FakeDetector(20), "c", publish=True, business={"assign-a": 5500}, business_required=True)   # 默认 60%
    assert p2.posts[-1]["deduction_basis_points"] == 6000
