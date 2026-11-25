# 2026-11-25 worker 节点 OOM 后拓扑销毁持续失败

- 状态：根因已定位；Sysbox 节点附件缺失修复待发布；生产环境未恢复
- 影响：两台 worker 上各一套 L3 赛题的 G0 无法释放；每套拓扑中一个节点容器被 OOM 杀死，其余节点仍运行，暂停清理反复失败
- 首次发现：2026-11-25 运行位置页面显示需要处理；现场证据核实于 2026-11-25 14:10（UTC+8）
- 组件：worker 容器内存限制；Sysbox 拓扑销毁；sysfield-match 清理重试与诊断
- 回归入口：Sysbox `pkg/provider/network/attachment_absence_test.go`；特权多节点销毁端到端待补

## 期望行为

单个节点因 OOM 或其他原因先于拓扑清理退出时，Sysbox 应区分原附件已不存在、接口索引被复用、身份冲突和查询失败；只有能证明安全时才继续销毁剩余节点，并以权威库存为空证明释放完成。

## 时间线

时间为北京时间。worker-01 对应 HFBOT 的物流恢复赛题，worker-02 对应 xhan 的同一赛题。队伍标识不在此重复记录。

| 时间 | Worker | 观察到的事实 |
|---|---|---|
| 2026-11-24 18:23:01 | worker-02 | `catalog` 容器所在 Docker cgroup 发生 OOM；容器最终状态为 `exit=137`, `OOMKilled=true`，内存限制 1 GiB。 |
| 2026-11-24 23:43:36 | worker-01 | `restore` 容器所在 Docker cgroup 发生 OOM；容器最终状态为 `exit=137`, `OOMKilled=true`，内存限制 256 MiB。 |
| 2026-11-25 07:49 | worker-01 | G0 首次暂停清理交给 worker。 |
| 2026-11-25 11:27 | worker-02 | G0 首次暂停清理交给 worker。 |
| 2026-11-25 14:00 | 两台 worker | Destroy Run 均在节点 attachment 检查处失败，`error_code=observation_unknown`。 |
| 2026-11-25 14:10 | 控制面 | worker-01 的清理 retry 40、worker-02 的 retry 19 均以 `observation_unknown` 失败；等待释放证明。 |

## 症状

- 管理界面显示 Assignment 仍为 `ready`，同时 `suspend_pending`，运行位置诊断显示需要处理。
- worker-01 的 `restore` 与 worker-02 的 `catalog` 已退出；每套拓扑的其他 18 个容器仍在运行。
- agent 对 Run 分配有 ack/started 记录，但报告失败；Sysbox Run 的持久错误指出具体节点的附件链接已不存在。

## 根因

**直接故障（worker 资源限制）。** 两个节点容器都被其 Docker 内存 cgroup 的 OOM killer 杀死。容器状态为 `OOMKilled=true`，且对应时间点的内核日志 cgroup ID 与 Docker 容器 ID 完全匹配。worker-01 的 `restore` 限制为 256 MiB；worker-02 的 `catalog` 限制为 1 GiB。现有证据确认了 cgroup OOM，但不足以判断容器内哪个工作负载或外部操作造成峰值，也不证明单纯提高限制即可避免再次 OOM。

**清理阻断（Sysbox）。** Destroy 在拓扑检查阶段按持久化身份查找附件，worker-01 对 `sysbox_node.restore`、worker-02 对 `sysbox_node.catalog` 都得到 `Link not found`，并将结果分类为 `observation_unknown`，计划未能继续清理同拓扑其余节点。节点容器 OOM 退出与附件查询失败相继发生，符合容器网络命名空间被释放、原 attachment 随之消失的机制；但本次没有独立核验原接口是否已消失、被替换或发生索引复用，因此这段因果链尚未完全证实。

**恢复缺口（跨层）。** sysfield 正确地没有把未知状态当作释放成功，但对相同确定性错误持续新建暂停重试，未自动收敛；管理页展示了需要处理和 Run 标识，尚未给出根因级诊断。worker API 同期还记录了 agent command event 的 `repository record not found`，其与 Destroy Run 的 attachment 错误不是同一错误；目前没有证据表明它导致了 OOM 或 Destroy 失败。

这与 [2026-11-24 节点退出后销毁被拦事故](2026-11-24-node-exit-blocks-destroy.md) 属于同一 Sysbox 附件缺失处理缺口。本次新增证据说明，节点容器的退出原因可以是明确的 OOM，而非正常退出。

## 证据

以下是 worker 上的原始内核日志摘录。cgroup scope 中的 64 位容器 ID 与对应节点容器的 `docker inspect .Id` 完全一致。

worker-02，`catalog`，1 GiB 限制：

```text
2026-11-24T18:23:01.135699+08:00 VM-1-15-ubuntu kernel: Memory cgroup stats for /system.slice/docker-9e9661cedc5f4341c5615fcda6e8e4c58daa3081840d4f16b11df5fae7aaa593.scope:
2026-11-24T18:23:01.136151+08:00 VM-1-15-ubuntu kernel: Memory cgroup out of memory: Killed process 3908113 (java) total-vm:22317776kB, anon-rss:567532kB, file-rss:16128kB, shmem-rss:0kB, UID:0 pgtables:2128kB oom_score_adj:0
```

worker-01，`restore`，256 MiB 限制：

```text
2026-11-24T23:43:36.050232+08:00 VM-1-8-ubuntu kernel: Memory cgroup stats for /system.slice/docker-202e25134df31c451a26062908404c3b9415b827ced22289cd45ee0fda20ed6e.scope:
2026-11-24T23:43:36.155725+08:00 VM-1-8-ubuntu kernel: Memory cgroup out of memory: Killed process 3297997 (sshd) total-vm:15456kB, anon-rss:1024kB, file-rss:7936kB, shmem-rss:0kB, UID:0 pgtables:72kB oom_score_adj:0
```

Destroy Run 持久化错误原文：

```text
worker-01: observation unknown: sysbox_node.restore: attachment link replaced or absent: Link not found
worker-02: observation unknown: sysbox_node.catalog: attachment link replaced or absent: Link not found
```

该错误只能证明按持久化身份查找链接时返回 `Link not found`；它本身不能区分链接已消失、索引/名称对应关系变化或底层观测状态异常。

容器状态摘录：

```text
restore: state=exited exit=137 oom=true memory_limit=268435456 restart=no
catalog: state=exited exit=137 oom=true memory_limit=1073741824 restart=no
```

控制面在 2026-11-25 14:10 查询到两条最新暂停操作均以 `last_error=observation_unknown` 失败，retry 分别为 40 和 19。Run ID 与拓扑标识保留在对应 worker 的 `sysbox_runs` 中；agent API 原始诊断为 `command event rejected ... error="repository record not found"`，仅作为独立的事件报告异常记录。

agent API 日志原文（worker 日志时间为 UTC）：

```text
2026/11/25 05:59:40 WARN command event rejected command_id=run-18d3b6285466c76c4dc9ebeea4a8ad0aa9245071e90326d0609124fe4433ae02 error="repository record not found"
2026/11/25 06:00:01 WARN command event rejected command_id=run-f566245fdb0354eb448d24ba45c33315b6c048e5c44b14e650e05ce96ead65e7 error="repository record not found"
```

## 修复

- 节点附件缺失的安全处理由 Sysbox 修复：只有确认保存的接口索引、名字和所有权 alias 均不存在，且 bridge/namespace 身份仍可信时，才能把附件视为已不存在并继续清理；索引被占用、身份冲突或查询失败仍须阻断。当前同类补丁状态见前一事故记录及其关联 PR。
- 生产资源侧应复核赛题节点内存限额与 worker 同时运行负载，特别是 `restore` 的 256 MiB 限额；任何限额调整需在维护窗口验证并确保不影响其他节点。
- sysfield 应在多次相同 `observation_unknown` 后显示明确的人工恢复诊断，继续遵守“无 worker 释放证明不释放地址、不复用拓扑”的约束。

本报告记录的是已定位事故；本次排查没有变更线上配置、重试操作或手工删除容器。报告编写时，两套拓扑仍有运行节点且没有释放证明。

## 回归

- **已有判定测试**：Sysbox `pkg/provider/network/attachment_absence_test.go` 覆盖链接完全缺失时可安全视为不存在，以及链接被占用、所有权或命名空间冲突、查询失败时继续阻断。
- **仍需真实栈回归**：在特权隔离栈中运行多节点拓扑，先让一个节点因受控 OOM/退出而消失，再发起 Destroy；断言其余节点全部销毁、worker 权威库存为空、控制面暂停完成。测试需同时覆盖 retry 不把未知结果误判为成功。
- 本次生产事故没有执行修复后验证；单元测试不证明生产清理已恢复。

## 残余风险

- 生产 Sysbox 是否已部署附件缺失修复，需以 worker 实际镜像版本核对；清理完成前不可手工删除剩余节点或修改控制面状态。
- 节点 OOM 的负载来源和适合的内存限额尚未分析；只提高容器上限可能把压力转移到 worker。
- worker API 的 `repository record not found` agent-event 警告需要单独调查其事件关联和持久化路径。
- sysfield 对确定性 `observation_unknown` 的重试升级与人工诊断仍需改进。

## 相关

- [2026-11-24 节点退出后销毁被拦](2026-11-24-node-exit-blocks-destroy.md)
- [卡住的环境处置](../../runbooks/stuck-environments.md)
