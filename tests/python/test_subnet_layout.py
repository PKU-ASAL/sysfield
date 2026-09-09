from pathlib import Path
import re


SCENARIOS = (
    "test-L1-struts2-rce",
    "test-L2-struts2-records",
    "test-L2-edge-portal-records",
    "test-L3-ecommerce",
)

EXEC_TIMEOUTS = {
    "test-L1-struts2-rce": 300,
    "test-L2-struts2-records": 300,
    "test-L2-edge-portal-records": 300,
    "test-L3-ecommerce": 900,
}


def test_active_scenarios_use_the_allocator_cidr_range():
    """所有在线赛题必须与 allocator 的 1024 个 /24 槽位保持同一地址规划。"""
    expression = 'cidrsubnet("10.204.0.0/14", 10, var.team_index)'
    root = Path("campaigns/scenarios")

    for scenario in SCENARIOS:
        hcl = (root / scenario / "sysbox/field.sysbox.hcl").read_text()
        assert expression in hcl, scenario
        assert 'cidrsubnet("10.200.0.0/' not in hcl, scenario


def test_all_polling_checks_declare_their_full_timeout():
    """轮询脚本的等待上限必须显式传给 sysbox_exec，不能被默认 30 秒截断。"""
    root = Path("campaigns/scenarios")

    for scenario, timeout in EXEC_TIMEOUTS.items():
        hcl = (root / scenario / "sysbox/field.sysbox.hcl").read_text()
        blocks = re.findall(
            r'^  data "sysbox_exec" "probe" \{\n(.*?)^  \}',
            hcl,
            flags=re.MULTILINE | re.DOTALL,
        )
        assert blocks, scenario
        for block in blocks:
            assert f"    timeout = {timeout}" in block, scenario
