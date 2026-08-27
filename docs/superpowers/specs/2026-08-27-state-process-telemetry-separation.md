# 状态 / 过程 / 观测分离

## 原则

> 状态进 DB，过程走队列，观测走监控，三者别混在一个库。

本次重构**不向后兼容**，目标是消除 sysbox 侧把「命令队列」「事件流」「健康观测」混进 PostgreSQL 造成的无界增长与高负载。

## 现状问题

| 表 | 性质 | 清理前数据量 | 问题 |
|---|---|---|---|
| `sysbox_agent_commands` | 过程（命令队列） | 2.9 万 | 只写不删，命令完成后不消费 |
| `sysbox_agent_command_events` | 过程（事件流） | 9.8 万 | 只写不删，事件无保留策略 |
| `sysbox_runs` | 过程（run 生命周期） | 493 | 终态后不归档 |
| `sysbox_health` | 观测（健康观察） | 222/拓扑 | 监控数据落进关系库 |
| `sysbox_state` / `sysbox_plans` / `sysbox_policies` / `sysbox_revisions` | 状态 | 几十 | 正确，保留 |

根因是 agent 用 **2s 轮询**拉取命令表 + 反复认领 stale run（`claim 409`），每次尝试都写命令/事件，而表没有 retention，最终把 PostgreSQL 拖到 76% CPU、累计 181 GB 写入。

## 目标架构

```
控制平面(api) ── 命令下发 ──▶ River 队列（消费即删）
                                │
                                ▼
                          agent 执行
                                │
                                ▼
                    事件流 → slog 结构化日志 → Loki（带保留）

agent 健康 / 指标 ──────────▶ Prometheus（时序）

拓扑状态 / plan / policy ──▶ PostgreSQL（持久化）
```

## 技术选型

- **命令队列**：River（控制面已在用 `river_job`，Go 原生、PostgreSQL-backed、支持消费即删与重试）。agent 从轮询改为 River worker。
- **事件流**：`log/slog` 结构化日志，agent 执行结果直接记日志，不再写 `agent_command_events` 表。集中收集用 Loki（或退化为 stdout 日志 + 现有日志管线）。
- **健康/指标**：agent 暴露 `/metrics`（Prometheus text 格式），健康观察不再落库。
- **状态**：`sysbox_state` / `sysbox_plans` / `sysbox_policies` / `sysbox_revisions` 保留在 PostgreSQL，作为唯一持久化状态源。

## 表结构变更

**删除**：
- `sysbox_agent_commands`（命令队列 → River）
- `sysbox_agent_command_events`（事件流 → 日志）
- `sysbox_health`（健康 → Prometheus）

**保留**（状态）：
- `sysbox_state`、`sysbox_state_snapshots`、`sysbox_state_locks`
- `sysbox_plans`、`sysbox_policies`、`sysbox_revisions`

**改造**：
- `sysbox_runs` 改为 run 终态后由 River 的完成回调归档/删除（保留最近 N 天或直接删）。

## 分阶段实施

1. **命令分发改 River**：控制面下发命令走 River 队列，agent 用 River worker 消费，消费即删。这是 postgres 高负载的根，优先做。
2. **事件改日志**：agent 命令执行结果改用 `slog` 结构化日志输出，删掉事件表。
3. **健康改 Prometheus**：agent 暴露 `/metrics`，健康观察退出数据库。

## 验证

- PostgreSQL 在跑完完整 E2E 后 CPU/磁盘写入保持平稳，不再随时间线性增长。
- `sysbox_agent_commands` / `sysbox_agent_command_events` / `sysbox_health` 表删除，无残留写入。
- 命令仍能被 agent 正确消费执行（guest_execution / run_assigned 等）。
