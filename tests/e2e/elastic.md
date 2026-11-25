---
title: 弹性 E2E 设计
description: 弹性扩容下完整比赛的真实栈测试：阶段、断言、证据与资源。
---

# 弹性 E2E 设计

这页记**设计取舍**：目标、拓扑、资源与风险。每一步做什么、断言什么、结果如何，见两份报告：

- [完整版报告](reports/elastic-full.md)：`make e2e-multihost-elastic`，真实 dsh 模型解题。
- [快速版报告](reports/elastic-fast.md)：`make e2e-multihost-failover`，参考解题器，另覆盖 worker 失联与恢复。

两条测试共用 `tests/e2e/support/dynamic_flows.py` 的阶段函数，阶段名与证据名相同。最初的设计写于 2026-11-23；与它的差异：资源不足由 4 vCPU 的 worker 放一个 3000 mCPU 的重题后只剩 1000 制造（不再靠 `capacity=1` 个数限制）；虚拟机规格为 4 vCPU / 4 GiB；不含 `doctor`（harness 没有实例环境文件）；第三台容量与另两台相同；管理员重置用 `require` 再 `avoid`，在检测与榜单核对之后进行，以免新代次没有攻击流量而破坏“每代都有告警”的核对。

## 目标

用一次真实栈运行，把到目前为止的功能串成一场完整比赛：

- 3 支队伍、3 个赛题，起步只有 2 个 worker。
- 资源紧张，其中一支队伍无法创建环境；之后用简化命令加入第三个 worker，不重启任何服务，这支队伍被承接。
- 全程 detector、scorer、A/B 榜可实时读取，数值符合预期。
- 每个队伍、每个环境的访问记录都进入 nginx 审计日志，可事后核对。
- 分布式部署全部走简化流程：`./sysfield worker bundle/init/preflight/up/add`、`detector up/publish`。
- 日志输出比现有 E2E 更详细，失败时能直接定位阶段。

## 拓扑

| 角色 | 实现 | 说明 |
| --- | --- | --- |
| 控制平面 | 本机 compose（api、web、postgres、gateway） | `workers.backend=database` |
| worker-a / worker-b | microVM（4 vCPU / 4 GiB） | 开局即在册，`capacity` 为 0（按 Sysbox 自己的剩余容量准入） |
| worker-c | 第三台 microVM，晚启动 | 资源不足阶段之后才开机、加入 |
| detector + scorer | `./sysfield detector up/publish` | 每个 campaign 一个实例 |
| 审计入口 | nginx 容器挂在 `web` 前 | 仅 HTTP，复用 `competition.conf.example` 的 `sysfield_audit` JSON 格式与 `proxy_hide_header` |

三支队伍、三个赛题；最重的赛题排在最前，在 4 vCPU 的 worker 上放一个就只剩约 1000 mCPU，放不下第三个，因此资源紧张是确定性的，不依赖偶然的内存压力。

## 资源与风险

- 内存：三台 guest 各 4 GiB，共 12 GiB，加上控制平面，本机能容纳。
- CPU：三台各 4 vCPU 共 12 vCPU，对 8 核是超配，靠 guest 多数时间空闲。
- 时间：完整版 30 到 70 分钟（取决于模型），快速版约 19 分钟；真实栈套件必须在空闲宿主机上串行。
- 风险：第三台晚启动失败会让之后的阶段全部失败，所以启动前先做 guest 启动自检。
