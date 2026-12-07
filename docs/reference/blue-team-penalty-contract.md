---
title: 蓝队告警扣分契约
description: 检测服务到 B 榜的现行链路、扣分档位与上限、评分器校验与发布。
---

# 蓝队告警扣分与 B 榜同步

本文是蓝队扣分链路的现行契约：告警如何产生、如何折算成**赛题级**扣分比例、如何发布到 B 榜，以及出错时的行为。

- 扣分策略以 [`scripts/blue_team/alert-scoring-policy.v2.json`](../../scripts/blue_team/alert-scoring-policy.v2.json)（`sysfield.blue-alert-scoring-policy.v2`）为准，本文数值与它一致，`tests/python/test_penalty_doc_matches_policy.py` 守卫两者不漂移。改策略先改该文件并同步本文。
- 告警服务的接入、状态和存储见[独立告警服务](../concepts/detection.md)；B 榜的平台侧规则见[评分与审计](../concepts/scoring-and-audit.md#b-榜派生成绩)。
- 平台不计算告警数量或阈值：检测服务产出告警，评分器按 v2 策略算出比例，平台只接收并应用。

## 先看完整流程

```mermaid
flowchart LR
    T[Tetragon 规范归档] --> D[检测服务]
    L[业务日志，可选] --> D
    D --> A[(告警库 SQLite)]
    A -->|GET /v1/alerts| S[评分器 detection_bscore]
    P0[平台目标与运行记录] --> S
    S -->|POST /v1/scoring-adjustments| P[sysfield 平台]
    P -->|异步应用| B[B 榜]
```

一次完整处理包含六步：

1. 检测服务用比赛级只读分析凭据发现环境及其历史代次，经 gateway 增量读取规范归档；设置业务日志目录时，同时读取业务日志。
2. 遥测规则从主机事件产出 `source=telemetry, category=behavior` 告警；业务规则从应用、网关、WAF 和蜜罐日志产出 `source=business` 的 `scan`、`poc`、`honeypot` 告警。
3. 告警写入告警库。告警身份包含比赛、Assignment、generation 和规则，重放同一输入得到同一结果，迟到事件只更新受影响的窗口。
4. 评分器周期读取平台目标、当前 B 榜快照、每个环境的运行记录，以及检测服务的告警和数据源状态。
5. 评分器按 v2 策略算出每个目标的 `deduction_basis_points`，只有与平台当前值不同才发布。
6. 平台返回 `202` 表示已接收，随后异步应用；只有平台快照里的 `applied_version` 和净分才代表已生效。

正式扣分来自确定性、可重放的规则。红队 session 关联（`red_session_correlation`）、模型 agent 和赛后溯源可以帮助解释和复核，但不计分。

## 赛题级分数模型

假设 Skylark A 榜总分为：

```text
flag1 = 200
flag2 = 300
flag3 = 500
scenario_base_score = 1000
```

告警规则汇总得到：

```text
business_penalty_ratio = 20%
behavior_penalty_ratio = 20%
```

扣分比例由三层上限逐级约束：

```text
category_penalty   = 达到的最高档位比例，不超过该类别上限
business_penalty   = min(business_cap, scan + poc + honeypot 三类比例之和)
behavior_penalty   = behavior 类别比例
final_penalty      = min(global_cap, business_penalty + behavior_penalty)
adjusted_score     = base_score × (10000 − bps) 逐笔四舍五入，bps = round(final_penalty × 10000)
```

未触及任何上限时：

```text
final_penalty = 20% + 20% = 40%
adjusted_score = 1000 × (1 - 40%) = 600
```

这里的 400 是扣除的分数，B 榜剩余分数是 600。文档、报告和接口字段必须区分 `penalty` 与 `adjusted_score`，避免把"扣掉 400 分"误读成"剩余 400 分"。

净分对每笔奖励单独计算：`(base_score × (10000 − bps) + 5000) // 10000`，再求和。扣分比例只由告警决定，奖励只影响净分。

### 上限

| 上限 | 数值 |
| --- | ---: |
| `global_cap`（最终扣分） | 60% |
| `business_cap`（扫描 + POC + 蜜罐） | 35% |
| `behavior` 类别上限 | 25% |

业务三类上限之和恰为 35%，业务与行为上限之和恰为 60%，所以最大扣分正好等于全局上限。最终比例按上限截断，不产生负分。策略校验要求每个档位不超过其类别上限、类别上限不超过全局上限，`global_cap` 在 v2 中固定为 0.6。

### 分项扣分标准

扣分按**类别**映射，而不是按单条规则：达到的最高档位决定该类别的比例。

| 分项 | 类别 | 计数口径 | 窗口 | 档位（计数 → 扣分） | 类别上限 |
| --- | --- | --- | ---: | --- | ---: |
| 业务 | `scan` | 有效告警条数 | 10 秒 | ≥3 → 5%，≥10 → 7%，≥25 → 10% | 10% |
| 业务 | `poc` | 有效告警条数 | 30 秒 | ≥3 → 3%，≥8 → 7%，≥15 → 10% | 10% |
| 业务 | `honeypot` | 有效告警条数 | 30 秒 | ≥1 → 5%，≥3 → 10%，≥5 → 15% | 15% |
| 行为 | `behavior` | 严重度加权和 | 30 秒 | ≥10 → 5%，≥50 → 10%，≥100 → 20%，≥150 → 25% | 25% |

行为类加权：`low`=1、`medium`=2、`high`=3、`critical`=5。遥测规则都产出 `category=behavior`，只通过严重度权重贡献计数，没有各自独立的扣分比例。

有效告警按 `(source, category, dedup_key)` 去重：相同键合并，命中量相加，保留最高严重度。告警的 `window_seconds` 必须等于该类别的窗口；比赛范围内蜜罐窗口固定为 30 秒。比赛范围的输入不得带 `checkpoint_id`、`flag_id` 等 Flag 归属字段，带了会使该目标的计算失败。

这些表格只决定分项比例，不改变发布粒度：无论业务告警来自哪个 Flag、行为告警来自哪个容器，最终都归入该赛题的一个环境默认比例。

## 告警

### 行为告警

遥测规则读取蓝队侧 `process_exec`、带进程信息的 `process_kprobe` 和 `tcp_connect`，按规则、容器和 30 秒窗口聚合。`exec_id` 在 exec 和 kprobe 中重复出现时只计一次。

| 规则 | 严重度 | 匹配内容 |
| --- | --- | --- |
| `sensitive_access` | high | `/flag`、`/etc/passwd`、`/etc/shadow`、`.ssh`、`authorized_keys`、`bash_history` |
| `network_scan` | high | `/dev/tcp`、nmap、masscan、zmap、socat、ncat，扫描脚本，python socket 连接 |
| `encoded_staging` | medium | `base64 -d`、`openssl enc`、`eval(` 及编码后交给 shell 或 python |
| `persistence` | high | `crontab`、`/etc/cron`、`authorized_keys`、`systemctl enable/start`、`nohup … &` |
| 网络 fan-out | 按量分级 | 10 秒子窗口内不同目标端口数：≥20 medium，≥100 high，≥500 critical，压缩到 30 秒行为窗口 |

正常读取预期 Flag 的命令由 allowlist 放行（`/opt/cyberfield/web-flag`、`/opt/sysfield/web-flag` 和 `/flag*`；赛题把 flag 迁到新路径时要同步策略文件，否则合法读取会被计成 `sensitive_access`）；一旦包含管道、重定向、命令串联、编码或外传，就按行为规则重新判断。Jenkins 赛题的启动命令 `echo "$JENKINS_FLAG" > /var/jenkins_home/flag && chmod 644 …` 和对应的 `chmod` 由 `expected_flag_provision_patterns` 按**整条命令完全匹配**放行，只对 `sensitive_access` 生效。规则文件是 `services/detection/src/detection/core/rules/telemetry-rule-policy.v1.json`。

`expected_flag_initializations` 按进程证据识别已知的题目初始化操作。L1-archive-checkin 的 `portal` 节点执行 `/bin/chmod 0444 /flag` 时，只有 Tetragon 的执行事件显示它是 `/bin/sh /opt/sysfield/flaglization.sh` 的直接子进程，且父子进程同属一个容器、UID 均为 0，才豁免该事件的 `sensitive_access`。父进程通过执行 ID 关联，缺少证据时按原规则判定。

### 业务告警

业务规则处理应用、网关、WAF 和蜜罐日志，输出 `source=business`。比赛范围内不按 Flag 归因，聚合键不含 Flag。

| 类别 | 检测窗口与归属 |
| --- | --- |
| 扫描 | 按来源和 10 秒窗口聚合不同 URI path，至少 20 个才产生告警；query 不参与路径计数 |
| POC | 按来源和 30 秒窗口聚合固定利用模式，如 `union select`、`sleep()`、`${…}`、`cmd=`、`jndi:`、`../..`、`sqlmap` |
| 蜜罐 | 按稳定事件身份或交互段聚合，同一来源空闲超过 900 秒就切段，忽略本机回环地址 |

业务链路需要设置 `DETECTOR_BUSINESS_ROOT`，并用 `deploy/detector/compose.business.yaml` 叠加。启用后某一代缺少日志目录会阻止该目标结算，真实的空日志文件可以正常提交零告警。**未启用时只有行为告警，B 榜扣分只来自行为类。** 规则文件是 `services/detection/src/detection/core/rules/business-rule-policy.v1.json`。

### 告警字段

`GET /v1/alerts` 返回的告警包含：

| 字段 | 用途 |
| --- | --- |
| `id` | 稳定的告警身份，重放时用于幂等合并 |
| `campaign_id`、`assignment_id`、`generation` | 环境身份，不同代次即使容器名相同也相互独立 |
| `source`、`category`、`severity` | 来源、类别和严重度 |
| `rule_id`、`rule_version` | 产出告警的规则及其摘要 |
| `window_id`、`window_seconds`、`start_at`、`end_at` | 检测窗口 |
| `dedup_key` | 来源、规则、目标和窗口的稳定合并键 |
| `occurrence_count`、`evidence_count`、`evidence_refs`、`details` | 命中量与证据 |
| `revision`、`operation` | 变更序号，`upsert` 或 `delete` |

计分单位是有效去重告警，而不是原始事件行数：一个扫描器 10 秒内发出 240 个请求可以只产生一条扫描告警，`occurrence_count=240` 是证据，不是 240 次扣分。同一告警 ID 重放时可以更新命中量、严重度和证据，规则身份不会改变。规则文件变更会改变规则摘要，需要用新的数据目录重放，不能混用旧结果。

## 评分器

`scripts.blue_team.detection_bscore` 每轮对比赛里每个计分目标做一次核算，目标之间互不阻塞。

### 读取与校验

| 步骤 | 校验 | 不满足时 |
| --- | --- | --- |
| 读取 `b-score/targets` 和 B 榜快照 | 完整读取分页；目标的 generation 和 `scenario_revision_id` 与快照一致 | `target context changed during calculation` |
| 检查 objective 覆盖 | 所有 objective 都使用环境默认值 | `objective overrides require explicit migration`，不发布 |
| 对目标及其 `previous_assignment_ids` 读取 `runtime` | 返回的 `assignment_id` 与请求一致 | `runtime scope mismatch` |
| 取有运行证据的代次 | 只取有 `operation` 或 `worker` 的代；已有奖励但没有任何运行证据 | `awarded environment has no runtime evidence` |
| 读取 `GET /v1/alerts` 全部分页 | 告警的比赛、Assignment、代次都在范围内；游标不重复 | `alert scope mismatch` / `repeated alert cursor` |
| 校验数据源 | 见下 | 不发布，保留原比例 |

同一赛题经历过多次 Assignment 切换时，评分器把当前 Assignment 与其 `previous_assignment_ids` 的告警合并后一起计分，进度沿用同一份历史。

### 数据源要求

对每个有运行证据的代次，检测服务的数据源必须：

- 存在，且 `error` 为空（`catching_up` 也算有错误，说明还没追到末尾）；
- 已有检查点（`updated_at` 非空）；`pending` 表示检测服务还没有该代数据，**不能当作零告警**；
- 非 `sealed` 时检查点要新鲜（默认 120 秒内）；`sealed`（已释放且完整读取，检测服务不再轮询）按设计不更新，不检查新鲜度，但仍要求无错误且有检查点。

没有运行证据的代次（例如从未部署的题目）不检查，也不会阻塞评分。启用业务链路时，业务数据源同样要求无错误。

### 计算与发布

1. 按 v2 策略计算 `basis_points`，同时得到各类别计数、策略摘要和净分预览。
2. 只有 `basis_points` 与目标当前的 `deduction_basis_points` 不同才发布。
3. 发布指令只包含环境默认比例，不含 `objective_key`：

```json
{
  "request_id": "detection-<sha256>",
  "assignment_id": "assign-example",
  "scenario_revision_id": "sha256:scenario-revision",
  "generation": 0,
  "version": 4,
  "deduction_basis_points": 4000
}
```

`version` 取目标当前 `accepted_version + 1`；`request_id` 是比赛与指令内容的稳定哈希，因此同一个目标、同一个版本和同一个比例重试时身份不变。`deduction_basis_points=4000` 表示扣除 40%，B 榜剩余赛题分数为 600，它始终表示"扣除比例"，不是剩余比例。回执必须带回相同的 `request_id` 和 `request_version`，否则该目标记为错误。

`BSCORE_MODE=preview`（缺省）时评分器只读，不 POST，输出预览结果；只有 `BSCORE_MODE=publish` 才发布。

## 平台接口

### 目标与快照

```http
GET /v1/campaigns/{campaign_id}/b-score/targets?after=...&limit=50
GET /v1/b-score/snapshot?campaign_id=...
GET /v1/assignments/{assignment_id}/runtime
```

目标接口返回符合计分资格的 Assignment、`scenario_revision_id`、generation、蓝队归属、`previous_assignment_ids`、`accepted_version` 和 `applied_version`，不返回进度根、奖励、Flag 或密钥。快照返回每个目标的 `deduction_basis_points`、`applied_basis_points`、已接收与已应用版本、`status`（`current`、`pending`、`stale`、`no_instruction`）、奖励明细，以及按净分排名的 `standings`。运行记录接口只读控制面记录，给出每一代的拓扑和所在 worker。

评分器读取这些接口使用同一张比赛级服务凭据（scope `scoring:read`），不再使用管理员 session。

### 提交赛题级扣分

```http
POST /v1/scoring-adjustments
Authorization: Bearer <campaign-bound scoring:adjustment:write token>
```

管理员先在比赛成绩页配置稳定的发布服务身份 `publisher` 和接收截止时间 `accept_until`（不得早于比赛结束）。比赛归档后仍可在截止前补交。

| 字段 | 约束 |
| --- | --- |
| `request_id` | 幂等键；同一身份、版本和载荷重试必须复用 |
| `assignment_id`、`scenario_revision_id`、`generation` | 当前计分环境的上下文，过期返回 `409` |
| `version` | 单调递增；旧版本和改变内容的重复键被拒绝 |
| `deduction_basis_points` | 0–10000 的整数，表示扣除比例，必填，0 也要显式提交 |
| `objective_key` | 评分器不发送；省略即设置环境默认比例 |

| 状态 | 含义 |
| --- | --- |
| `202` | 已接收或已确认原版本，尚不代表已应用 |
| `400` | 请求无效 |
| `401` / `403` | 凭据无效，或发布方、比赛、蓝队席位不匹配 |
| `409` | 目标上下文过期、版本冲突、重复键载荷改变，或接收窗口已关闭 |
| `429` | 发布方限流，带 `Retry-After` |
| `503` | 存储暂时失败 |

平台异步应用，延迟随目标数量与数据库耗时变化，不承诺固定 SLA。快照中 `accepted_version` 等于 `applied_version` 且状态不是 `pending`，才表示扣分已落到 B 榜。更正使用更高版本，可降为 0。

## 失败与重试

- 每个目标独立核算。一个目标失败只记入该目标的错误，其余目标照常发布。
- 任何失败（读取、校验、网络、非 2xx 回执）都**保留平台上原有比例**，不会发布一个猜测值，也不会把缺数据当成零告警。
- 失败的目标下一轮用同样的确定性 `request_id` 重试；发布方凭据、`accept_until` 或目标上下文问题要由人处理，评分器不会自行绕过。
- 整轮读取失败时报告只有 `errors.poll`。

## 运行与诊断

每场比赛一套检测与评分服务，用 `./sysfield detector up/publish/down/status` 管理，见[检测与评分](../guides/detector-and-scorer.md)和 [deploy/detector/README.md](../../deploy/detector/README.md)。评分器的主要配置：

| 变量 | 含义 |
| --- | --- |
| `BSCORE_PLATFORM_URL`、`BSCORE_DETECTOR_URL`、`BSCORE_CAMPAIGN` | 平台、检测服务地址和比赛 |
| `BSCORE_INTERVAL` | 每轮结束后的等待，默认 3600 秒 |
| `BSCORE_MODE` | `preview`（缺省，只读）或 `publish` |
| `BSCORE_PLATFORM_TOKEN_FILE` | 评分凭据：读平台目标、快照、运行记录并发布，服务身份 `scorer` |
| `BSCORE_DETECTOR_TOKEN_FILE` | 检测服务查询 token |
| `BSCORE_FINAL_CAP_BPS` | 评分器最终合成的总上限（基点），缺省 6000，合法范围 6000–10000；不改检测策略的 `global_cap` |
| `BSCORE_BUSINESS_FILE` | 业务批次文件路径；缺省为空，功能关闭，行为与未设置时完全一致 |

**业务批次（可选）。** 业务告警不经检测服务，由外部按天汇总成批次文件，评分器每轮重读并与实时行为扣分合成：`最终 = min(BSCORE_FINAL_CAP_BPS, 实时行为 + 业务批次)`，再按最终比例重算净分，仍只在值与平台当前值不同时才发布。批次文件是截至批次日的**累计**结果，新批次整体取代旧批次，不逐日相加；新批次无需重启。

```json
{"schema": "sysfield.business-adjustments.v1", "batch_day": "2026-11-28", "generated_at": "…",
 "adjustments": {"<assignment_id>": {"bps": 3500, "scan_poc": 1500, "decoy_enum": 2000}},
 "digest": "<对 adjustments 做规范化 JSON（sort_keys、紧凑分隔符）后的 SHA-256>"}
```

校验：schema、摘要、`scan_poc ≤ 2000`、`decoy_enum ≤ 4000`，且 `bps == min(总上限, scan_poc + decoy_enum)`；任何一项不符，整份文件被忽略。文件缺失或损坏时沿用最近一次成功加载的批次（`/data/business-last-good.json`）；两者都没有时，该目标状态为 `held_business_unavailable`，**不发布**，以免退化成仅行为而撤销已写入的业务扣分。若检测服务自己已返回业务告警，则拒绝合成，防止重复计分。报告新增 `business` 字段（路径、状态、批次日、摘要、条目数）和每个目标的 `behavior_bps`、`business_bps`。批次文件的总上限必须与 `BSCORE_FINAL_CAP_BPS` 一致，否则整份被忽略；评分器仍是平台上该环境默认比例的唯一写入方。

每轮把结果写入 `report.json` 并保留带时间戳的历史文件。`--once` 只跑一轮，存在任何目标错误时退出码为 1。排查按以下顺序进行：

1. 原始事件是否进入规范归档，检测服务 `/v1/sources` 对应代次是 `active` 还是 `pending`，有没有 `error`。
2. 告警是否按预期出现，`window_id`、`dedup_key` 和 `generation` 是否正确。
3. 评分器报告里该目标是否有错误；错误写成 `类型: 原因`（如 `ValueError: stale detection source assign-…/G0`，原因只含 assignment 与代次，单行、最多 200 字），类型对应上文"读取与校验"表。旧版报告只有类型，仍可读取。
4. 是否发布了指令，回执的 `request_id` 与 `request_version` 是否匹配。
5. 平台快照里 `accepted_version`、`applied_version` 和 `status`。

## 验收证据

`make e2e-multihost-detection` 用真实 dsh 验证：三队并发解题和切题、每队一次重置、十二个环境代次都有来自真实被测环境的告警、重启检测服务后告警不丢、评分器发布的比例与测试中独立重算的期望一致、归档后历史告警和观测仍可读且 worker 资源释放。该套件当前只启用行为链路，**业务三类（scan、poc、honeypot）没有被端到端验证**。详见 [E2E 地图](../../tests/e2e/README.md)。
