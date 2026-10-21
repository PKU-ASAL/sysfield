"""唯一栈定义的一致性护栏。

把 deploy/compose.yaml 当作数据来解析，断言它与它的消费者之间不会漂移。这是
"组件只加进一个环境"这类问题的机器可检版本：分层声明、Makefile 的 profile 列表、
参数文件三者必须互相对得上。

手法沿用 tests/python/test_web_proxy_routes.py。
"""

from __future__ import annotations

import pathlib
import re
import sys

import pytest
import yaml

ROOT = pathlib.Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))

COMPOSE = ROOT / "deploy" / "compose.yaml"
E2E_ENV = ROOT / "tests" / "e2e" / "env" / "e2e.env"
ENV_EXAMPLE = ROOT / ".env.example"
MAKEFILE = ROOT / "Makefile"

# 无 profile 的服务永远启动，所以这一组必须是一台无显式 Linux capability 的机器（sysbox-api、resource-exporter 仍需 Docker socket）也能跑起来的控制面。
# 改动这个集合应当是有意的：新增项要么真的无特权，要么进某个 profile。
UNPROFILED_SERVICES = {
    "postgres",
    "cyberfieldd",
    "cyberfield-gateway",
    "web",
    "sysbox-postgres",
    "sysbox-api",
    "resource-exporter",
    "sla-collector",
    "loki",
    "prometheus",
    "grafana",
}

REQUIRED_VAR = re.compile(r"\$\{([A-Z_][A-Z0-9_]*):\?")


def stack() -> dict:
    return yaml.safe_load(COMPOSE.read_text(encoding="utf-8"))


def env_keys(path: pathlib.Path) -> set[str]:
    return set(re.findall(r"(?m)^([A-Z_][A-Z0-9_]*)=", path.read_text(encoding="utf-8")))


def test_the_stack_declares_its_tiers_and_the_makefile_agrees() -> None:
    tiers = stack()["x-cyberfield-tiers"]
    declared = re.search(r"(?m)^PROFILES \?= (.*)$", MAKEFILE.read_text(encoding="utf-8")).group(1).split()
    assert declared == tiers, "Makefile 的 PROFILES 与 x-cyberfield-tiers 必须一致，否则一边启动的层与另一边不同"


def test_every_profile_a_service_uses_is_declared() -> None:
    tiers = set(stack()["x-cyberfield-tiers"]) | set(stack().get("x-cyberfield-optional-tiers", [])) | {"test"}
    for name, service in stack()["services"].items():
        for profile in service.get("profiles", []):
            assert profile in tiers, f"{name} 用了未声明的 profile {profile}"


def test_the_unprofiled_set_is_exactly_the_base_services() -> None:
    services = stack()["services"]
    unprofiled = {n for n, s in services.items() if not s.get("profiles")}
    assert unprofiled == UNPROFILED_SERVICES, (
        "无 profile 的服务集合变了；它必须仍然是一台无显式 Linux capability 的机器（sysbox-api 仍需 Docker socket）能起的控制面"
    )


def test_no_unprofiled_service_declares_linux_privileges() -> None:
    # 这条才是上一条的意义：无显式 Linux capability 的机器（sysbox-api 仍需 Docker socket）上，带这些键的服务根本起不来。
    privileged = (
        "privileged",
        "cap_add",
        "devices",
    )
    for name in UNPROFILED_SERVICES:
        service = stack()["services"][name]
        for key in privileged:
            assert key not in service, f"{name} 无 profile 却需要 {key}"
        assert service.get("network_mode") != "host", f"{name} 无 profile 却用宿主网络"
        assert service.get("pid") != "host", f"{name} 无 profile 却用宿主 PID 命名空间"


def test_every_required_parameter_is_documented_for_production() -> None:
    required = REQUIRED_VAR.findall(COMPOSE.read_text(encoding="utf-8"))
    missing = sorted(set(required) - env_keys(ENV_EXAMPLE))
    assert not missing, f"这些必填参数没有出现在 .env.example: {missing}"


def test_the_e2e_parameter_file_supplies_what_it_must() -> None:
    required = set(REQUIRED_VAR.findall(COMPOSE.read_text(encoding="utf-8")))
    # harness 每次运行生成这两个（随机凭据），所以它们必须不在参数文件里。
    generated = {"CYBERFIELD_MASTER_KEY", "CYBERFIELD_WG_CONTROL_TOKEN", "CYBERFIELD_DATA_DIR"}
    supplied = env_keys(E2E_ENV)
    assert required - generated <= supplied, (
        f"这些必填参数既不在 tests/e2e/env/e2e.env 里，也不是 harness 生成的: "
        f"{sorted(required - generated - supplied)}"
    )
    assert not (supplied & generated), f"参数文件与 harness 生成的键集合重叠: {sorted(supplied & generated)}"
    assert not {k for k in supplied if k.startswith("E2E_")}, (
        "tests/e2e/env/e2e.env 只放常量；随机端口等生成值走进程环境（harness）"
    )


def test_the_topology_is_self_contained() -> None:
    # 生产曾经被 include: 拆成 6 个"看起来能单独跑"的分片，于是每个分片都能长出
    # 自己的真相（新增组件只加一边）。拓扑现在必须自包含。
    text = COMPOSE.read_text(encoding="utf-8")
    assert not re.search(r"(?m)^include:", text), "拓扑必须自包含，不再 include 其它文件"


def test_sysbox_api_and_agent_use_one_image_selector():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    services = config['services']
    assert services['sysbox-api']['image'] == services['sysbox-agent']['image']


def test_tetragon_ring_buffer_has_an_explicit_bounded_capacity():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    assert '--rb-size=1048576' in config['services']['tetragon']['command']


def test_tetragon_subscriber_queue_and_internal_loss_metrics_are_bounded():
    config = yaml.safe_load((ROOT / 'deploy/compose.yaml').read_text())
    sensor = config['services']['tetragon']
    assert '--event-queue-size=262144' in sensor['command']
    assert sensor['environment']['GOGC'] == '200'
    assert sensor['environment']['GOMEMLIMIT'] == '4GiB'
    assert '--metrics-server=:2112' in sensor['command']
    assert 'ports' not in sensor


def test_gateway_creates_exports_in_download_service_group() -> None:
    gateway = stack()["services"]["cyberfield-gateway"]
    assert gateway["user"] == "0:10001"
    assert gateway["cap_drop"] == ["ALL"]
    assert "cap_add" not in gateway


def test_archive_worker_is_opt_in_and_canonical_mount_is_read_only() -> None:
    service = stack()["services"]["cyberfield-archive"]
    assert service["profiles"] == ["archive"]
    assert "archive" not in stack()["x-cyberfield-tiers"]
    assert any(v.endswith(":/data/campaigns:ro") for v in service["volumes"])
    assert any("/observation-consumers/archive:/data/archive" in v for v in service["volumes"])
    assert "ports" not in service
    assert service["cap_drop"] == ["ALL"]
