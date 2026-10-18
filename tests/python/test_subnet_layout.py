from pathlib import Path
import re


SCENARIOS = (
    "test-L1-struts2-rce",
    "test-L2-struts2-records",
    "test-L2-edge-portal-records",
    "test-L3-ecommerce",
    "archive-test-L3-five-tier",
    "archive-test-L3-tree-alpha",
)

EXEC_TIMEOUTS = {
    "test-L1-struts2-rce": 300,
    "test-L2-struts2-records": 300,
    "test-L2-edge-portal-records": 300,
    "test-L3-ecommerce": 900,
    "archive-test-L3-five-tier": [300, 1800],
    "archive-test-L3-tree-alpha": [900, 1800],
}


def test_preserved_scenarios_use_the_allocator_cidr_range():
    """保留的活跃及归档赛题必须与 allocator 的 1024 个 /24 槽位保持同一地址规划。"""
    expression = 'cidrsubnet("10.204.0.0/14", 10, var.team_index)'
    root = Path("campaigns/scenarios")

    for scenario in SCENARIOS:
        hcl = (root / scenario / "sysbox/field.sysbox.hcl").read_text()
        assert expression in hcl, scenario
        assert 'cidrsubnet("10.200.0.0/' not in hcl, scenario


def test_archived_l3_scenarios_preserve_sla_and_entry_probe():
    """归档 L3 题仍须声明选手入口 SLA，避免发布后没有可观测目标。"""
    root = Path("campaigns/scenarios")
    expected = {
        "archive-test-L3-five-tier": ('node: target1', 'port: 8080'),
        "archive-test-L3-tree-alpha": ('node: target1', 'port: 80'),
    }

    for scenario, markers in expected.items():
        sla = (root / scenario / "sla.yaml").read_text()
        assert sla.startswith("sla:\n"), scenario
        for marker in markers:
            assert marker in sla, scenario


def test_all_polling_checks_declare_their_full_timeout():
    """轮询脚本的等待上限必须显式传给 sysbox_exec，不能被默认 30 秒截断。"""
    root = Path("campaigns/scenarios")

    for scenario, timeouts in EXEC_TIMEOUTS.items():
        hcl = (root / scenario / "sysbox/field.sysbox.hcl").read_text()
        blocks = re.findall(
            r'^  data "sysbox_exec" "probe" \{\n(.*?)^  \}',
            hcl,
            flags=re.MULTILINE | re.DOTALL,
        )
        assert blocks, scenario
        for block in blocks:
            timeout = re.search(r"    timeout = (\d+)", block)
            assert timeout, scenario
            assert int(timeout.group(1)) in set(
                [timeouts] if isinstance(timeouts, int) else timeouts
            ), scenario


def test_five_tier_scenario_keeps_cvelab_zone_and_acl_shape():
    """CVELab 五层题必须保留相邻 zone 才能互通的分段约束。"""
    root = Path("campaigns/scenarios")
    hcl = (root / "archive-test-L3-five-tier/sysbox/field.sysbox.hcl").read_text()

    assert 'team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)' in hcl
    for index in range(5):
        assert f'cidrsubnet(local.team_subnet, 3, {index})' in hcl
    assert hcl.count('cidr = local.') == 10

    for name in ("dmz", "app", "middleware", "internal", "data"):
        assert f'resource "sysbox_network" "{name}"' in hcl
    assert hcl.count('resource "sysbox_router"') == 5
    assert hcl.count('resource "sysbox_firewall"') == 5
    assert hcl.count('default_forward = "drop"') == 5
    assert hcl.count('resource "sysbox_node" "target') == 5
    assert 'root_route {' in hcl
    assert 'dst = local.team_subnet' in hcl
    assert hcl.count('states            = ["new", "established"]') == 9
    assert 'source_cidrs      = ["${local.target1}/32"]' in hcl
    assert 'destination_cidrs = ["${local.target5}/32"]' in hcl


def test_tree_alpha_keeps_the_verified_tree_edges_and_bridge_safe_transits():
    """树状赛题须保留上游验证过的六条攻击边和 /29 transit 地址约束。"""
    hcl = Path("campaigns/scenarios/archive-test-L3-tree-alpha/sysbox/field.sysbox.hcl").read_text()

    assert 'team_subnet = cidrsubnet("10.204.0.0/14", 10, var.team_index)' in hcl
    assert hcl.count('cidr = local.') == 13
    assert hcl.count('cidrsubnet(local.team_subnet, 4,') == 6
    assert hcl.count('cidrsubnet(local.team_subnet, 5,') == 7
    assert hcl.count('resource "sysbox_node" "target') == 6
    assert hcl.count('resource "sysbox_router"') == 7
    assert hcl.count('resource "sysbox_firewall"') == 7
    assert hcl.count('default_forward = "drop"') == 7
    assert 'root_route {' in hcl
    assert 'dst = local.team_subnet' in hcl
    assert hcl.count('states = ["new", "established"]') == 14
    assert '/30' not in hcl
    for source, destination, port in (
        ("${local.entry_transit}", "${local.target1}/32", "80"),
        ("${local.target1}/32", "${local.target2}/32", "8161"),
        ("${local.target1}/32", "${local.target4}/32", "8080"),
        ("${local.target2}/32", "${local.target3}/32", "9200"),
        ("${local.target2}/32", "${local.target5}/32", "9001"),
        ("${local.target3}/32", "${local.target6}/32", "9200"),
    ):
        assert f'source_cidrs = ["{source}"]' in hcl
        assert f'destination_cidrs = ["{destination}"]' in hcl
        assert f'destination_ports = ["{port}"]' in hcl


def test_tree_alpha_entry_does_not_leave_the_base_index_page_in_place():
    """树状题的入口根路径必须由题目 PHP 服务处理。"""
    hcl = Path("campaigns/scenarios/archive-test-L3-tree-alpha/sysbox/field.sysbox.hcl").read_text()
    assert 'program = "/bin/rm"' in hcl
    assert 'args = ["-f", "/var/www/html/index.html"]' in hcl
