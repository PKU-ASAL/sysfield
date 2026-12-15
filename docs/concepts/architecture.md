---
title: 架构
description: 系统由哪些部分组成、状态归谁、模块边界与关键不变量。
---

# 架构

sysfield-match 是单实例比赛控制面：它决定一场比赛应该有哪些环境、谁可以访问、成绩和证据归谁；宿主上的 Sysbox 回答环境现在是什么状态，并执行对宿主资源的改动。公开网站与 Benchmark 在独立的 `sysevolve-project-page` 仓库维护，不属于本仓库。

本文只定义**系统由哪些部分组成、各部分的权威和边界、一次环境经过哪些阶段**。业务规则、运维步骤和协议字段由各自指南负责，见文末映射。

## 1. 状态所有权

系统里没有“全局真相”，只有四类各自权威的状态：

| 状态 | 权威 | 生命周期 | 消费者不能做什么 |
| --- | --- | --- | --- |
| 比赛意图与资格 | PostgreSQL（sysfield-match） | 账号、Campaign/Match/Assignment、席位、flag、成绩、重置、观测授权 | 不直接操作宿主资源 |
| 宿主效果 | 每台 worker 的 Sysbox | 拓扑、Run/action journal、执行授权、清理回执 | 不从缓存、单次 404 或推测判断“宿主上有什么” |
| 访问路径 | WireGuard 接入面（worker） | 租约、地址、接入包 | 不在撤销确认前复用地址 |
| 观测证据 | Tetragon 与已提交归档 | 事件身份、manifest、consumer cursor、导出 checkpoint | 不用在线查询替代规范归档，不伪造已提交前缀 |

跨边界的唯一契约见[边界](boundaries.md)。控制面的数据库事务保证比赛状态、事件和资源簿记一起提交；Sysbox 的持久 journal 保证效果有据可查。两者都不假装另一方的状态。

## 2. 组件与模块边界

| 位置 | 职责 | 不承担 |
| --- | --- | --- |
| `apps/match/src/app` | 路由、认证门禁、布局 | 业务规则 |
| `apps/match/src/features` | 业务页面与请求 | 跨 feature 的私有请求副本 |
| `apps/match/src/components/ui`、`styles/tokens.css` | 比赛主题与本地 UI 原语 | 公开站样式 |
| `services/match/internal/core` | 纯业务决策，无 I/O | 数据库、HTTP、driver |
| `services/match/internal/app` | 用例编排与窄端口 | 适配器与数据库驱动导入 |
| `services/match/internal/adapter` | HTTP、PostgreSQL、Sysbox/观测/接入协议 | 业务策略 |
| `services/match/cmd` | 配置与依赖装配 | 业务规则 |
| `services/match/api`、`migrations` | OpenAPI 与追加式 SQL | 未写入契约的行为 |
| 根 Go 模块、`go.work` | 赛题构建输入与测试辅助 | 比赛服务逻辑 |
| `services/detection` | 独立事件消费、规则检测、告警状态与查询 | 比赛资格、奖励、资源释放 |

Detection 通过比赛分析凭据读取规范归档，拥有独立 SQLite 状态。常驻的评分服务（scorer，
`scripts/blue_team/detection_bscore.py`，默认每 3600 秒一轮，比赛中可设为 300）消费告警并提交 B 榜调整，部署和恢复见[独立告警服务](detection.md)。

前端直接部署在独立域名根路径；认证、API 与观测代理同源。公开站与 Benchmark 不读取比赛会话或私有数据。见[应用部署](../guides/web-entrance.md#独立域名与应用入口)与[前端](../development/frontend.md)。

## 3. 一次环境的生命周期

一次环境从意图到释放只经过一条路径；每一步的权威不同。

1. **意图**：Campaign 进入 `open` 后，红队激活 Assignment。Match、席位、generation、flag 与计分规则由[比赛模型](competition-model.md)定义，管理员流程见[运行一场比赛](../guides/run-a-competition.md)。
2. **放置**：控制面在第一次 apply 前选定 worker，写入 `runtime_placements`（先向各候选 worker 的 Sysbox 做只读准入问询，再选）。此后该拓扑的所有操作只发往这台 worker；不迁移、不拆分。见[worker 与环境放置](workers-and-placement.md)。
3. **收敛**：控制面把不可变 revision、拓扑、幂等键、截止时间和输入摘要交给 Sysbox 的 Apply；未知受理时只重用原 key。Run 以终态、错误类别和清理回执结束。
4. **就绪与访问**：环境 active 且 ready 之后才发放接入包和红队 Agent 提交凭据；切换 Assignment 时原子更新活跃槽位、撤销旧租约、使旧接入包失效并撤销旧提交凭据，数据面注销异步完成。红席还可签发绑定比赛和队伍的选手端操作凭据，用于查看、切换、下载接入包和提交 flag；它不绑定单个 Assignment，随比赛结束失效，提交时仍按目标 Assignment 的 active/ready 校验。
5. **证据**：Tetragon 是规范归档的唯一 writer；蓝队和观察者按当前 Assignment/generation 授权读取与导出。见[观测与证据](observation.md)。
6. **释放**：销毁、暂停、重置与归档先写持久 journal，再由 Sysbox 执行。只有“Run 完成 + 权威库存为空”证明释放；失败按意图层重试，诊断见[卡住处置合同](../runbooks/stuck-environments.md#卡住处置合同)。

## 4. 部署拓扑与规模

- 控制面只有一个实例；worker 数量只改变并行度，不改变协议。
- 每台 worker 运行一套完整、独立的 Sysbox（API、agent、host-supervisor、状态库），不与别的 worker 共享数据库、签名密钥或注册。
- 扩展靠在控制面登记更多 worker（登记保存在数据库的 `workers` 表，`worker add` 无需重启服务，见[管理 worker](../guides/workers.md)）；同一 Match 的不同 Assignment 可以落在不同 worker 上。一个环境只属于一个 worker。
- 明确不支持：一个 Sysbox 跨多台宿主、环境跨 worker 拆分或迁移、一个 API 管理多个 agent、控制面多实例 HA。

## 5. 跨边界契约

- **Sysbox 能力准入**：控制面启动前检查 durable Apply、keyed Destroy、claim replay、清理回执和错误类别协议；先升级 Sysbox，再升级消费者。结构化清单在 `services/match/api/sysbox-runtime-compat.v1.json`，Go 契约测试与只读升级预检共同消费。
- **错误类别**：已创建的 Run 失败时给出 `error_class`（行为依据）与有界 `error_code`（诊断）。Run 创建前的准入拒绝不产生 Run，属于可重试的调度条件，不是 payload 冲突。
- **未知不重放**：结局未知时只允许 observe / recover / 同 key 重试；不允许新 key 或 force。释放只认宿主回执。
- **变更流程**：任何跨边界字段、词汇或语义变化，同时更新[边界](boundaries.md)、OpenAPI、兼容清单与两侧架构测试。

### HTTP 消费者边界

HTTP 对外契约统一在 `services/match/api/sysfield.v1.yaml`：包括比赛 API、浏览器认证和健康探针。Gateway 的观测 stream/export 与控制面共享这一契约；WireGuard 接入与宿主归档读取属于独立内部协议。

报名统一使用 `POST /v1/campaigns/{campaign_id}/join`，不再提供 OIDC 专用报名入口。环境从 Match 的有序 Assignment 或队伍环境列表解析，再以 Assignment ID 操作；不提供比赛、队伍、赛题三元组的“唯一环境”反查。

端点删除须核对前端、操作脚本、服务间调用、外部协议用途及测试消费者。前端未调用不代表没有用途；接入撤销、flag 归属校验、分析目录和取证下载分别有独立能力。列表榜单与历史查询仍保留，前端榜单优先使用一次一致快照的 `/scoreboard/snapshot`；剩余消费者迁移见 [后续工作](../project/roadmap.md#api-端点继续收敛)。

## 6. 非目标

- 不提供公开网站、Benchmark 或社区内容。
- 不把比赛规则、账号、计分或审批放进 Sysbox。
- 不维护第二套与协议竞争的收敛截止、journal 或状态缓存。
- 不承诺跨版本兼容旧产品入口；兼容只用于读取既有持久状态，见[升级与回滚](../guides/upgrade.md#有意保留的历史兼容)。

## 7. 文档权威

| 主题 | 唯一权威 |
| --- | --- |
| sysfield 与 Sysbox 的边界、词汇、跨边界动词 | [边界](boundaries.md) |
| 账号、Match、Assignment、席位与授权 | [比赛模型](competition-model.md) |
| 建赛、生命周期、赛题顺序与切换 | [比赛模型](competition-model.md)、[运行一场比赛](../guides/run-a-competition.md) |
| 计分、审计、队伍进度 | [计分与审计](scoring-and-audit.md) |
| 环境放置、worker、网关、子网库存 | [worker 与环境放置](workers-and-placement.md)、[管理 worker](../guides/workers.md) |
| 诊断、预算与人工收尾 | [卡住处置合同](../runbooks/stuck-environments.md#卡住处置合同) |
| 观测、归档、导出 | [观测与证据](observation.md) |
| 部署、升级与命名迁移 | [部署与运行](../guides/deploy.md)、[升级与回滚](../guides/upgrade.md) |
| 验证分层、套件与事故回归 | [测试与验收](../../tests/README.md)、[E2E 测试地图](../../tests/e2e/README.md)、[事故记录](../project/incidents/README.md) |
