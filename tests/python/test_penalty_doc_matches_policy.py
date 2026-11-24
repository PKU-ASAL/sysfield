"""The penalty contract quotes the v2 policy numbers; they must not drift from the policy file."""
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
DOC = (ROOT / "docs/reference/blue-team-penalty-contract.md").read_text()
POLICY = json.loads((ROOT / "scripts/blue_team/alert-scoring-policy.v2.json").read_text())


def percent(value):
    return f"{round(value * 100)}%"


def test_every_threshold_and_cap_of_the_policy_is_in_the_contract():
    for category, config in POLICY["categories"].items():
        row = next(line for line in DOC.splitlines() if line.startswith("|") and f"`{category}`" in line and "档位" not in line
                   and "≥" in line)
        for threshold in config["thresholds"]:
            assert f"≥{threshold['min']} → {percent(threshold['penalty'])}" in row, (category, threshold)
        assert row.rstrip(" |").endswith(percent(config["cap"])), (category, row)
        assert f"| {config['window_seconds']} 秒 |" in row, (category, row)


def test_global_and_business_caps_are_in_the_contract():
    assert f"| `global_cap`（最终扣分） | {percent(POLICY['global_cap'])} |" in DOC
    assert f"| `business_cap`（扫描 + POC + 蜜罐） | {percent(POLICY['business_cap'])} |" in DOC


def test_behavior_severity_weights_are_in_the_contract():
    weights = POLICY["categories"]["behavior"]["severity_weights"]
    sentence = "、".join(f"`{name}`={int(weights[name])}" for name in ("low", "medium", "high", "critical"))
    assert sentence in DOC


def test_no_policy_placeholder_is_left():
    assert "待定" not in DOC
