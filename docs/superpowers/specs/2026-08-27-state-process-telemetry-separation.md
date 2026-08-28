# 状态 / 过程 / 观测分离

## 原则

> 状态进 DB，过程有生命周期，观测走日志/监控，三者别混在一个库。

本次重构**不向后兼容**，目标是消除 sysbox 侧把「命令」「事件」「健康观察」混进 PostgreSQL 造成的无界增长与高负载。

## 现状问题

| 表 | 性质 | 清理前数据量 | 问题 |
|---|---|---|---|
| `sysbox_agent_commands` | 过程（命令分发） | 2.9 万 | 命令终态后不删，永久累积 |
| `sysbox_agent_command_events` | 过程（事件流） | 9.8 万 | 事件 append 无保留策略 |
| `sysbox_health` | 观测（健康投影） | 222/拓扑 | upsert，但拓扑销毁后残留 |
| `sysbox_state` / `sysbox_plans` / `sysbox_policies` / `sysbox_revisions` | 状态 | 几十 | 正确，保留 |

根因是**命令/事件只有写入没有生命周期**——命令执行完不删、事件消费完不清理，最终把 PostgreSQL 拖到 76% CPU、累计 181 GB 写入。

## 调研结论（修正初始假设）

- **命令分发不是轮询，是 websocket 实时推送**：agent 用 `/commands/stream` 长连接收命令，api 通过 registry stream + 250ms 兜底推送。websocket 是合理的命令分发机制，问题只在「命令终态后没删」。
- **健康表不是 append，是 upsert**：`ON CONFLICT(topology) DO UPDATE`，每拓扑一行。唯一泄漏是拓扑销毁后残留。

因此**不引入 River / Prometheus**（换血成本大且会引入延迟），改为对现有机制补齐生命周期管理。

## 目标架构

```
控制平面(api) ── websocket 推送命令 ──▶ agent 执行
                                          │
                         命令终态(completed/failed/...) 后 DELETE
                                          │
                         事件 → slog 结构化日志（不落库）

健康投影 → upsert 到 sysbox_health，拓扑销毁时 DELETE

拓扑状态 / plan / policy ──▶ PostgreSQL（持久化）
```

## 技术选型

- **命令**：保留 websocket 推送；命令到达终态后删除记录。
- **事件**：`log/slog` 结构化日志，agent 执行结果直接记日志，不再写 `sysbox_agent_command_events` 表。
- **健康**：保留 upsert 写入（控制平面消费投影数据），拓扑销毁时删除对应行。
- **状态**：`sysbox_state` / `sysbox_plans` / `sysbox_policies` / `sysbox_revisions` 保留在 PostgreSQL。

## 改动

1. **命令终态删除**：`updateCommandFromEvent` 里，命令到达 completed/failed/denied/cancelled 后调用 `DeleteAgentCommand`，非终态仍 `SaveAgentCommand`。
2. **事件改日志**：`RecordCommandEvent` 不再调用 `SaveAgentCommandEvent`，改用 `slog.Info("agent command event", ...)`。
3. **健康销毁清理**：`WorkspaceService.Delete` 里删除 `sysbox_health` 对应拓扑行。

## 验证

- `go build ./...` + `go test ./pkg/api/` 通过。
- PostgreSQL 在跑完完整 E2E 后 CPU/磁盘写入保持平稳，不再随时间线性增长。
- 命令/事件/健康不再无界累积：命令终态即删、事件不落库、拓扑销毁即清健康。
