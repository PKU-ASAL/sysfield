---
title: 完整弹性 E2E 报告
description: 真实 dsh 模型解题的完整弹性比赛测试：思路、阶段、断言、证据与验收记录。
---

# 完整弹性 E2E 报告（`make e2e-multihost-elastic`）

本页说明这条测试**为什么这样设计、每一步做什么、断言什么、留下什么证据**，最后是带日期和提交号的验收记录。它是长期维护的说明；“验收记录”一节是某一次运行的快照，不代表当前代码的结论。更短的快速版见[快速版报告](elastic-fast.md)，阶段与资源的设计取舍见 [elastic.md](../elastic.md)。

## 要回答的问题

把近两周新增的部署与运行能力放进**一场真实的比赛**里一起验证，而不是各自单测：

- 一个**空车队**能否只靠运维命令（`worker init`、`worker up`、`worker add`）建起来，且不重启控制面；
- **资源不足**时，放不下的队伍是等待而不是失败，之后**加入第三台 worker**，它被自动承接，放置只发生一次；
- 检测（detector）与评分（scorer）在整个过程中可读，A 榜、B 榜数值与检测一致；
- 每台 worker 自己的**服务探测**（SLA）覆盖它的环境，探测主机失联表现为缺数据加告警，而不是“服务全挂”；
- 访问审计里**每个队伍、每条路由**都有记录，且不泄漏令牌与路径参数；
- 真实的**模型 agent**（dsh）能在三台 worker 上解题，重置后仍能解题。

## 测试对象与环境

| 项 | 内容 |
| --- | --- |
| 控制面 | 本机 Compose：api、web、postgres、gateway、Prometheus、sla-collector；worker 登记在数据库（`SYSFIELD_WORKER_REGISTRY=database`），启动时**没有任何 worker** |
| worker | 3 台 microVM（各 4 vCPU / 4 GiB），其中 `worker-c` 晚启动（`deferred`），Sysbox 镜像带容量与准入接口 |
| 检测与评分 | `./sysfield detector up`，每个比赛一对，先预览再 `publish` |
| 审计入口 | 在 web 前放一个 nginx，使用生产的 `sysfield_audit` 日志格式，仅 HTTP |
| 赛题 | 三个赛题、三支队伍；**最重的赛题排在最前**（3000 mCPU），在 4 vCPU 的 worker 上放一个就只剩约 1000 mCPU，资源不足因此是确定的，不靠偶然的内存压力 |
| 解题 | 真实 dsh 模型 agent（需要模型凭据） |

前置：`.env.dsh`、镜像 `sysfield-dsh-headless:test`、观测源镜像、`sysbox:dev-…`（含容量与准入接口）、实验虚拟机预装 `prom/blackbox-exporter`；宿主机必须空闲（真实栈套件串行，见[测试与验收](../../README.md)）。

## 阶段

阶段名与证据名在完整版和快速版里**完全相同**，代码共用 `tests/e2e/support/dynamic_flows.py`；两者只在“解题”一步不同。

| # | 阶段 | 做什么 | 断言的证据名 |
| --- | --- | --- | --- |
| 1 | 空车队用 `worker add` 加入 | 控制面空车队启动；两台 worker 各自 `init`、`up`，控制面 `add` | `fleet_built_with_worker_add_only` |
| 2 | 审计入口 | 起审计代理；浏览器侧响应不得带 `X-Sysfield-Audit-*` | `audit_headers_hidden_behind_the_proxy` |
| 3 | 建赛并开赛 | 三队登录，各自请求创建环境 | |
| 4 | 资源不足 | 两台 worker 各放一个重题后都装不下第三个；该队 `waiting_for_worker`、没有放置、没有失败，45 秒后仍如此 | `one_team_waits_for_a_worker`、`service_credential_boundaries` |
| 5 | 检测与评分在资源不足期间启动 | 预览模式 | |
| 6 | 第三台 worker 加入 | 虚拟机开机，`init`、`up`、`add`（含赛题回填）；等待的队伍被放到 worker-c；api、gateway 启动时间不变；扩容窗口内榜单与检测每次可读 | `scale_out_without_restart`、`boards_and_detector_readable_during_scale_out` |
| 7 | SLA 探测覆盖每台 worker | 每台 worker 的 Blackbox 在探测自己的环境；`sla_collector_worker_unprobed/error` 为 0 | `sla_probes_run_on_every_worker` |
| 8 | 检测发布 | 评分报告通过门禁后切到发布模式；从未激活的环境在检测里是 `pending`，不拦发布 | `detection_pending_for_never_activated` |
| 9 | **三队解题（dsh）** | 三个模型 agent 在三台 worker 上解题；一队另做一次队内自助重置后再解 | `real_dsh_three_teams_solve_on_three_workers` |
| 10 | 检测与榜单核对 | A 榜等于按提交推算的值；B 榜扣分与检测事件一一对应；**每一代都有告警** | `a_and_b_boards_match_detection` |
| 11 | gateway 重启后检测恢复 | 重启 gateway；来源不得停在错误态，游标重置计数为 0 | `detection_survives_gateway_restart` |
| 12 | 重置到指定 worker | 管理员重置：`require` 一台，再 `avoid` 一台；旧代在原 worker 清理，新代落在目标 worker | `reset_to_a_chosen_worker_and_away_from_one` |
| 13 | 探测主机失联 | 停掉一台 worker 的 Blackbox：该 worker 的序列**缺数据而不是 0**，告警触发，别的 worker 不受影响 | `sla_probe_host_outage_is_missing_data_with_an_alert` |
| 14 | 保存证据 | 事件、告警、归属（栈销毁后仍可查） | |
| 15 | 归档与释放 | 归档比赛，等所有 worker 的清单为空 | `archive_retains_evidence_and_releases_workers` |
| 16 | worker 退役 | `cordon` 再 `retire`，退役后名字不可再用 | `worker_retired_and_name_is_final` |
| 17 | 审计核对 | 每个队伍、每条路由都在审计日志里；无粗粒度路由；无令牌、路径参数、查询串；无意外 5xx | `every_team_and_route_is_in_the_audit_log` |

### 几个设计取舍

- **全程持续采样**：从开赛起，后台线程每隔几秒读一次 A 榜、B 榜和检测来源状态，写入 `elastic-timeline.jsonl`。要求读取不失败、没有超过 60 秒的断档、每队 A 榜分数不倒退。这比“结束时看一次”强得多，因为扩容、重置、失联时才最容易出问题。
- **等待用证据，不用固定睡眠**：Prometheus 序列的“出现”和“消失”都是限时重试（最长 60 秒、间隔 5 秒），失败时错误信息带上最后一次读数，并保存 Prometheus 当时的状态。过期标记要等到下一次抓取才生效，一台 worker 有多个探测目标，所以“失联”要等**每一个**目标都失联。
- **失败要留下能定位的东西**：任一阶段失败，保存 Prometheus 的 `probe_success`、`up`、`ALERTS`、`sla_collector_*`、收集器目标列表，gateway、api 与各 worker 的观测日志（原始尾部、去 BPF 噪声的摘录、容器状态、归档目录树）；评分发布失败时再保存 detector 与 scorer 的日志和评分报告。每项独立保存，取不到写 `[could not capture: …]`，不留空文件。
- **审计的窗口内容忍**只在快速版里需要（见快速版报告）；完整版没有故意停 worker 的阶段，所以审计里**不容忍任何 5xx**。

## 证据

运行结束后在 `<run_root>/<run_id>/elastic-evidence.json`：16 项 `checks`（每项 `passed`）、各阶段耗时、容量读数（`capacity_while_starved`）、放置结果（`placements_after_scale_out`）、B 榜、审计摘要（记录数、按类型、按路由、每队请求数）、重置的放置记录、时间线样本数。pytest 的临时目录里有 `elastic-timeline.jsonl`、`detection/`、`diagnostics/`（失败时）。所有输出脱敏，令牌不落盘。

## 验收记录

表里只列留有证据文件、能逐项核对的通过运行。

| 日期 | 提交 | 结果 | 耗时 | 说明 |
| --- | --- | --- | --- | --- |
| 2026-11-24 | `03c276e8`（dev） | 通过（16 项） | 30 分 31 秒 | 第 6 次运行；之后追加的 SLA 重试与审计细则当时未存在 |
| 2026-11-25 | `cfe985e2`（#176 分支，干净） | 通过（16 项） | **1 小时 8 分 41 秒** | 耗时主要在 dsh 解题（阶段 9 共 3208 秒，其中一次重置后的解题 1421 秒） |

2026-11-25 这次的关键数字：探测主机失联 254 秒、检测发布 1 秒、审计 52096 条记录且全部核对通过、时间线 754 个样本 0 次读取失败、`gateway_restart_cursor_resets` 为 0、B 榜三队基础分 700、扣分后 665/650/650。

**要如实记下的历史**：该分支在到达这次通过之前，完整版在同一天失败过多次——第 7、10 次是 SLA 阶段对 Prometheus 序列做**单次即时查询**，在重置刚结束后读到空（已改为限时重试）；第 9 次是评分发布被拒，错误只记了类型 `ValueError`，当时没留下日志，原因没有查清（已让评分报告带上原因并在失败时保存日志）。

## 已知限制

- **“检测发布”阶段有一个原因未明的间歇失败**：约 12 次运行出现 4 次（检测来源长时间 `pending`，评分被拒），其后连续多次没有复现，用快速失败的探针也没有抓到带完整日志的失败。它**没有被修复**，只是下次出现时有证据可查。
- 完整版只通过了两次（上表），**不要把一次通过当成稳定**。
- 耗时由模型决定，波动大（29 到 69 分钟），不适合作为每次合并的门禁；日常回归用[快速版](elastic-fast.md)。
- 没有覆盖：Firecracker 的失败清理、Windows、多控制面。
