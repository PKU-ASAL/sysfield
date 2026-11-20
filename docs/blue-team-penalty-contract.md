# 蓝队告警扣分与 B 榜同步

本文记录蓝队扣分链路的目标契约。告警仍按业务和主机行为分别检测，最终扣分统一落到**赛题级**：一个赛题先得到业务扣分比例和行为扣分比例，再把两者合并成一个环境级扣分比例，提交给 B 榜。

这份文档描述流程、数据边界和现有接口的目标用法。业务阈值、行为阈值、分类权重和总扣分上限仍在调整，文中的 `[待定]` 是有意保留的策略占位符。策略正式确定前，不应把这些占位符当成比赛规则。

## 先看完整流程

```mermaid
flowchart LR
    B[业务日志] --> BR[业务规则]
    T[主机遥测] --> TR[遥测规则]
    BR --> BA[业务告警]
    TR --> TA[行为告警]
    BA --> L[赛题扣分账本]
    TA --> L
    L --> R[赛题级比例汇总]
    R --> P[发布器]
    P --> S[sysfield B 榜]
```

一次完整处理包含六步：

1. 业务规则从应用、网关、WAF 和蜜罐日志产生业务告警。
2. 遥测规则从 Tetragon 或其他主机事件产生行为告警。
3. 两类告警分别按自己的窗口、身份和证据规则去重，写入同一个 `(campaign_id, team_id)` 账本。
4. 账本保留 Flag、窗口和告警明细，同时计算赛题级 `business_penalty_ratio` 和 `behavior_penalty_ratio`。
5. 发布器读取完整账本和当前有效目标，把两种比例合并成一个环境默认扣分比例。
6. 发布器调用 `POST /v1/scoring-adjustments`，平台异步应用到该赛题的 B 榜分数。

正式扣分来自确定性、可重放的规则。红队 session 关联、模型 agent 和赛后溯源可以帮助解释和复核，但不能直接写入正式扣分比例。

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

目标模型是线性扣分：

```text
total_penalty_ratio = business_penalty_ratio + behavior_penalty_ratio
final_penalty_ratio = min(total_penalty_ratio, total_penalty_cap)
adjusted_score = round(scenario_base_score × (1 - final_penalty_ratio))
```

因此在总扣分上限不生效时：

```text
total_penalty_ratio = 20% + 20% = 40%
adjusted_score = 1000 × (1 - 40%) = 600
```

这里的 400 是扣除的分数，B 榜剩余分数是 600。文档、账本和接口字段必须区分 `penalty` 与 `adjusted_score`，避免把“扣掉 400 分”误读成“剩余 400 分”。

### 上限占位符

总扣分上限暂定为以下配置项，具体数值待定：

```text
business_penalty_cap = [待定]
behavior_penalty_cap = [待定]
total_penalty_cap = [待定]
```

建议最终规则满足：

```text
business_penalty_ratio ≤ business_penalty_cap
behavior_penalty_ratio ≤ behavior_penalty_cap
final_penalty_ratio ≤ total_penalty_cap
0 ≤ final_penalty_ratio ≤ 1
```

如果两个分项比例相加超过总上限，按总上限截断，不产生负分。截断后的比例才是发布器提交给平台的比例；账本应同时保留截断前的分项比例，便于审计。

### 分项扣分标准占位符

告警产出与分数映射分开。以下表格定义了未来策略文件需要填充的内容：

| 分项 | 告警类别 | 有效计数或加权值 | 扣分比例 |
| --- | --- | ---: | ---: |
| 业务 | `scan` | `[待定]` | `[待定]` |
| 业务 | `poc` | `[待定]` | `[待定]` |
| 业务 | `honeypot` | `[待定]` | `[待定]` |
| 行为 | `network_fanout` | `[待定]` | `[待定]` |
| 行为 | `sensitive_access` | `[待定]` | `[待定]` |
| 行为 | `network_scan` | `[待定]` | `[待定]` |
| 行为 | `encoded_staging` | `[待定]` | `[待定]` |
| 行为 | `persistence` | `[待定]` | `[待定]` |

这些表格只决定分项比例，不能改变发布粒度。无论业务告警来自哪个 Flag，最终都归入赛题的 `business_penalty_ratio`；无论行为告警来自哪个容器，最终都归入赛题的 `behavior_penalty_ratio`。

## 告警仍然保持细粒度

改成赛题级扣分，不意味着删除 Flag 和窗口信息。告警明细仍需要支持：

- 解释某个 Flag 为什么产生业务告警；
- 区分扫描、POC、蜜罐和不同主机行为；
- 按窗口和稳定身份去重；
- 在迟到事件到达后重放并更新证据；
- 复核某一分项比例由哪些告警贡献。

计分单位仍然是有效去重告警，而不是原始事件行数。一个扫描器在 10 秒内发出 240 个请求，可以产生一条扫描告警；`occurrence_count=240` 是证据，不是 240 次扣分。

标准告警至少包含：

```json
{
  "id": "ba-example",
  "source": "business",
  "category": "scan",
  "severity": "medium",
  "window_id": "scan:1731600000",
  "window_seconds": 10,
  "dedup_key": "business:team-a:flag-01:scan:1731600000",
  "checkpoint_id": "flag-01",
  "occurrence_count": 240,
  "evidence_refs": ["access.jsonl:812"]
}
```

| 字段 | 用途 |
| --- | --- |
| `id` | 稳定的告警身份；重放时用于幂等合并 |
| `source` | `business`、`telemetry`，或仅审计的 `red_session_correlation` |
| `category` | `scan`、`poc`、`honeypot`、`behavior` |
| `severity` | 行为加权使用的严重级别 |
| `window_id`、`window_seconds` | 检测窗口身份和粒度 |
| `dedup_key` | 来源、规则、目标和窗口的稳定合并键 |
| `checkpoint_id` | 业务告警的 Flag 归属；只用于审计和归因 |
| `occurrence_count`、`evidence_refs` | 原始命中量和证据引用 |

同一告警 ID 重放时可以更新命中量、严重级别和证据，但 `id`、`source`、`category`、`window_id`、`dedup_key`、`checkpoint_id` 和 `rule_id` 等身份字段不能改变。身份冲突返回 `400`。

## 两条检测链路

### 业务告警

业务规则处理应用、网关、WAF 和蜜罐日志，输出 `source=business`。当前系统保留以下检测边界：

| 类别 | 检测窗口与归属 |
| --- | --- |
| 扫描 | 按来源、Flag 和 10 秒窗口聚合不同 URI path；query 不参与路径计数 |
| POC | 按来源、Flag 和 30 秒窗口聚合固定利用模式 |
| 蜜罐 | 按稳定事件身份或交互段聚合；交互段的空闲切分沿用现有规则 |

这些规则只负责产出告警。它们不直接修改 B 榜，也不需要为了赛题级扣分而丢弃 `checkpoint_id`。

### 主机行为告警

遥测规则读取蓝队侧 `process_exec`、带进程信息的 `process_kprobe` 和 `tcp_connect`，输出 `source=telemetry, category=behavior`。

现有检测粒度继续保留：网络 fan-out 可以在 10 秒子窗口内判断不同 `(daddr, dport)`，再压缩到 30 秒行为窗口；命令 IOC 按规则、容器和 30 秒窗口聚合。`exec_id` 在 exec 和 kprobe 中重复出现时只计一次。

正常读取预期 Flag 的命令继续由 allowlist 放行；一旦包含管道、重定向、命令串联、编码或外传，就按行为规则重新判断。业务扫描和主机 fan-out 保留各自证据，不自动互相复制。

## 窗口、归因和结算

检测窗口决定告警如何产生，结算窗口决定何时把告警写入账本。当前建议继续使用：

| 类别 | 检测或聚合粒度 | 默认结算等待 |
| --- | --- | ---: |
| 扫描 | 10 秒 | 60 秒 |
| POC | 30 秒 | 60 秒 |
| 蜜罐 | 事件或交互段 | 60 秒 |
| 网络 fan-out | 10 秒检测，30 秒行为窗口 | 60 秒 |
| 命令 IOC | 30 秒 | 60 秒 |

worker 默认使用 `--settle-delay=60`，为窗口末尾和迟到事件留出时间。结算延迟不证明来源已经交付全部日志；未锁定账本仍可在下一轮重放中更新。

业务事件继续按提交快照、assignment 和 generation 归因。成功提交后，worker 先对 Flag 进行暂计；宽限期结束后补读观测并写入 `submission_lock`。锁定后的 Flag 不再接受新的正常归因。这个锁只冻结审计归属和告警集合，不改变赛题级发布模型。

主机行为不绑定单个 Flag，直接累计到本队的 `competition` 账本区域。

## 账本结构与版本

账本按 `(campaign_id, team_id)` 隔离，建议保留以下结构：

```json
{
  "schema": "sysfield.blue-penalty-ledger.v2",
  "contract_version": "sysfield.blue-penalty-contract.v2",
  "campaign_id": "campaign-01",
  "team_id": "team-a",
  "version": 13,
  "scenario_base_score": 1000,
  "business_penalty_ratio": 0.20,
  "behavior_penalty_ratio": 0.20,
  "total_penalty_ratio": 0.40,
  "final_penalty_ratio": 0.40,
  "adjusted_score": 600,
  "checkpoints": {},
  "competition": {
    "finalized": false
  }
}
```

`checkpoints` 保留每个 Flag 的告警、窗口、原因和证据；它们是分项比例的解释材料，不再是平台发布的扣分目标。`competition` 保留整场行为告警和最终状态。

正式字段的最终名称待实现确认；迁移期间可以同时返回旧字段，发布器以新字段为准。建议至少区分：

| 字段 | 含义 |
| --- | --- |
| `business_penalty_ratio` | 赛题级业务扣分比例，截断前或策略计算后的分项结果 |
| `behavior_penalty_ratio` | 赛题级行为扣分比例 |
| `total_penalty_ratio` | 两个分项比例之和，用于审计 |
| `final_penalty_ratio` | 应用总上限后的最终发布比例 |
| `adjusted_score` | 赛题 A 榜基分扣除后的剩余分数 |

版本在对外可见的计分投影变化时递增，包括分项比例、最终比例、剩余分数、原因码集合、最终结算状态和关键归因锁定状态。只更新证据或同档内计数不一定递增。

## 账本 HTTP 接口

目标模型继续使用现有账本服务接口，避免让业务规则、遥测规则和平台发布器直接互相调用。

### 提交已关闭窗口

```http
POST /v1/blue/penalty/windows
Content-Type: application/json
```

这个接口同时接收业务和遥测窗口，通过 `scope` 区分账本区域：

| `scope` | 接收内容 | 写入位置 | 新模型的作用 |
| --- | --- | --- | --- |
| `checkpoint` | `business/scan`、`business/poc`、`business/honeypot` | `checkpoints[checkpoint_id]` | 保留 Flag 级审计和归因，汇入赛题业务比例 |
| `competition` | `telemetry/behavior` | `competition` | 累计赛题行为比例 |

请求中的 `checkpoint_id` 仍然必需，因为它决定业务告警的审计归属；它不再意味着平台一定要发布一个 objective 级扣分指令。

请求约束保持：

- `checkpoint_score` 首次写入后不可改变；迁移后它用于保存 Flag 原始分数和审计，不单独决定 B 榜发布值。
- `competition_base_score` 首次设置后不可改变；目标模型改为赛题基分后，建议改名为 `scenario_base_score`，或在兼容期内保留旧字段。
- 相同 `alert.id` 和相同身份内容重复提交幂等；身份字段变化返回 `400`。
- `finalize=true` 标记行为最终结算；它不等同于 checkpoint 的 `submission_lock`。
- 来源、类别、窗口粒度或 scope 不匹配策略时返回 `400`。

### 轮询账本版本

```http
GET /v1/blue/penalty?version=12
```

接口继续返回完整快照，而不是增量。省略 `version` 时 `changed=true`；提供版本时，`changed` 表示请求版本是否与当前账本版本不同。平台发布器必须同时处理业务比例、行为比例、最终比例和目标上下文。

目标响应示意：

```json
{
  "schema": "sysfield.blue-penalty-ledger.v2",
  "contract_version": "sysfield.blue-penalty-contract.v2",
  "campaign_id": "campaign-01",
  "team_id": "team-a",
  "version": 13,
  "changed": true,
  "scenario_base_score": 1000,
  "business_penalty_ratio": 0.20,
  "behavior_penalty_ratio": 0.20,
  "total_penalty_ratio": 0.40,
  "final_penalty_ratio": 0.40,
  "adjusted_score": 600
}
```

### 导出账本

```http
GET /v1/blue/penalty/export
```

导出完整告警、窗口、Flag 归属、行为记录、原因码、证据引用和赛题级汇总，供审计、归档和规则回放使用。导出内容必须能回答：哪些告警构成业务比例，哪些告警构成行为比例，哪些上限被应用，最终发布了多少 bp。

## 平台目标与 B 榜发布

### 刷新目标

发布器继续调用：

```http
GET /v1/campaigns/{campaign_id}/b-score/targets?after=...&limit=50
```

平台返回当前 campaign 中符合计分资格的 assignment、revision、generation、蓝队归属和分页游标。发布器必须完整读取分页，并在使用前验证 campaign、蓝队和目标上下文。

赛题级扣分下，发布器只需要对每个有效环境提交一个**环境默认比例**。本地 `checkpoint_id → objective_key` 映射不再参与正式扣分发布，但迁移期间可以保留用于审计、旧账本兼容和诊断。

需要确认的迁移规则：

- 新发布器不再发送 `objective_key`；
- 已有 objective 级扣分是否需要由平台显式清除，或由环境默认比例覆盖，需要在实现迁移前确定；
- 替代环境沿用 assignment、revision、generation 的目标上下文规则不变；
- reset、restore、fresh 以及退役环境的计分资格规则不变，除非另行修改 B 榜契约。

### 提交赛题级扣分

```http
POST /v1/scoring-adjustments
Authorization: Bearer <campaign-bound scoring:adjustment:write token>
Content-Type: application/json
```

发布器把 `final_penalty_ratio` 转换成 bp，并省略 `objective_key`：

```json
{
  "request_id": "blue-ledger-example",
  "assignment_id": "assignment-01",
  "scenario_revision_id": "sha256:scenario-revision",
  "generation": 0,
  "version": 13,
  "deduction_basis_points": 4000,
  "reason": "blue-business:20%; blue-behavior:20%"
}
```

`deduction_basis_points=4000` 表示扣除 40%，B 榜剩余赛题分数为 600。平台接口中的 `deduction_basis_points` 始终表示“扣除比例”，不是剩余比例。

字段约束保持：

| 字段 | 约束 |
| --- | --- |
| `request_id` | 发布器级幂等键；同一身份、版本和载荷重试必须复用 |
| `assignment_id` | 当前计分环境身份 |
| `scenario_revision_id` | 当前环境 revision |
| `generation` | 当前环境 generation |
| `version` | 账本版本，至少为 1 |
| `deduction_basis_points` | 0–10000 的整数，表示赛题级扣除比例 |
| `objective_key` | 新模型省略；旧格式仅用于迁移和兼容 |
| `reason` | 固定原因码或分项比例摘要，不承载完整证据 |

平台返回 `202` 表示已接收，不代表 B 榜已经应用。发布器保存 `request_id`、`accepted_version` 和 `applied_version`，再通过 B 榜 snapshot 确认应用状态。

### 重试和冲突

每条成功回执立即持久化，剩余目标独立重试。账本版本没有变化时仍需要刷新目标并补发新目标或未完成目标。

| 状态 | 发布器处理 |
| --- | --- |
| `202` | 保存回执，继续观察 `applied_version` |
| `400` | 修正请求或契约，不自动重复提交原请求 |
| `401` / `403` | 检查凭据、campaign 和蓝队归属 |
| `409` | 检查目标上下文、版本和旧 objective 指令；不能手工抬高版本绕过 |
| `429` | 按 `Retry-After` 或下一轮继续 |
| `503` | 保留待发布状态，稍后用同一身份重试 |

如果平台保留旧 objective 级扣分，发布器必须先定义清理或覆盖顺序，再切换到只提交环境默认比例。不能仅凭新环境默认指令假设旧 objective 指令已经消失。

## 运行方式与诊断顺序

账本服务仍可按现有方式启动：

```bash
python -m scripts.blue_team.penalty_contract \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 \
  --team-id team-a \
  --listen 127.0.0.1:39910
```

周期 worker 继续读取本地日志或平台观测导出，运行两类规则并提交已关闭窗口：

```bash
python -m scripts.blue_team.penalty_worker \
  --state /data/blue-penalty/campaign-01-team-a.json \
  --campaign-id campaign-01 \
  --team-id team-a \
  --business-log /data/exports/access.jsonl \
  --telemetry-event /data/exports/events.jsonl \
  --checkpoint-scores /data/blue-penalty/checkpoint-scores.json \
  --competition-base-score 1000 \
  --settle-delay 60 \
  --interval 30
```

在迁移完成前，`--checkpoint-scores` 和 `--competition-base-score` 仍可作为兼容输入；目标契约最终应由一个赛题基分进入账本。`penalty_worker` 的窗口、归因和重放行为不因发布粒度改变。

排查按以下顺序进行：

1. 原始事件是否进入导出或日志输入。
2. 规则是否生成了预期告警，窗口和身份是否正确。
3. 告警是否进入正确的 checkpoint 或 competition 区域。
4. 账本是否正确计算两个赛题级分项比例和最终比例。
5. 发布器是否刷新到完整目标，并提交了不带 `objective_key` 的环境默认指令。
6. 平台是否返回有效 `202` 回执。
7. B 榜 snapshot 的 `accepted_version`、`applied_version` 和分数是否收敛。

没有告警不等于检测正常，没有扣分指令也不等于业务行为没有发生；日志缺失和传感器异常应进入数据质量诊断。

## 实现与验证入口

| 实现 | 职责 |
| --- | --- |
| [business_rules.py](../scripts/blue_team/business_rules.py) | 业务扫描、POC、蜜罐检测 |
| [telemetry_rules.py](../scripts/blue_team/telemetry_rules.py) | 网络 fan-out、命令 IOC 和 allowlist |
| [alert_scoring.py](../scripts/blue_team/alert_scoring.py) | 告警校验、去重、分项计数和比例计算 |
| [penalty_contract.py](../scripts/blue_team/penalty_contract.py) | 账本、窗口合并、版本和 HTTP 服务 |
| [penalty_worker.py](../scripts/blue_team/penalty_worker.py) | 周期分析、提交归因和锁定 |
| [export_client.py](../scripts/blue_team/export_client.py) | 拉取观测导出和事件缓存 |
| [platform_publisher.py](../scripts/blue_team/platform_publisher.py) | 目标刷新、赛题级比例发布和回执 |

规则、账本和发布器回归位于 [Python 测试](../tests/python/)，平台事务与 HTTP 指令由 [bscore_test.go](../services/match/internal/adapter/postgres/bscore_test.go) 验证。`make e2e-blue-team-scoring` 验证真实观测导出到 B 榜的闭环。

## 修改规则

修改检测窗口、告警身份、分项阈值、权重、比例上限或原因码时，需要同时更新策略文件、本契约和对应测试。策略正式发布后应提升 `contract_version` 或策略摘要，保留历史账本的解释依据。

以下内容仍是本契约的明确占位符：

- 业务各类别的有效计数与扣分比例映射；
- 行为各类别的有效计数、严重级别权重与扣分比例映射；
- 业务、行为和总扣分上限；
- 赛题基分字段的最终名称和迁移方式；
- 历史 objective 级指令的清理或覆盖方案。
