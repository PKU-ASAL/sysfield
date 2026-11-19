# 卡住处置合同

本页回答三个问题：**一次操作最多等多久、超时后归入哪个状态、到那个状态时谁做什么。** 它把散落在控制面、Sysbox 与适配层的预算收在一处；字段与诊断值以 [API 契约](../services/match/api/sysfield.v1.yaml) 与[边界文档](boundaries.md)为准。诊断的唯一判定表在本页第 2 节；如何读取运行视图和只读诊断工具见[日常运维](operations.md#资源执行与诊断)；真实事故的根因与回归见[事故记录](incidents/README.md)。

## 1. 时间预算与超时归宿

部署默认值以 [`.env.example`](../.env.example) 与 [Compose](../deploy/compose.yaml) 为准；括号内是程序在未配置时的回退值。

| 预算 | 部署默认 | 谁设置 / 谁执行 | 超时后的归宿 |
| --- | --- | --- | --- |
| 控制面轮次间隔 | 5 秒（`SYSFIELD_RECONCILE_INTERVAL`） | sysfield | 本轮未完成的操作留到下一轮，不改变状态 |
| 单次适配层请求 | 5 秒 | sysfield 适配层 | 请求失败按可重试处理；不据此推断宿主状态 |
| 单步操作预算 | 10 秒 | sysfield 循环 | 该步骤本轮未推进，下一轮重试 |
| Apply 截止 | `min(ready_deadline, now + SYSFIELD_APPLY_TTL)`，部署 5 分钟（程序回退 12 秒） | sysfield 选择、Sysbox 执行 | Sysbox 以 `convergence_deadline_exceeded` 结束 Run（类别 `unknown`）；控制面判为 `apply_failed`，环境进入等待清理 |
| 环境就绪期限 | 30 分钟（`SYSFIELD_READY_TTL`） | sysfield | 未按期就绪由比赛决策处理；不自动删除资源 |
| 执行命令租约 | 30 秒（`agent.lease.command_ttl`） | Sysbox | 未续期的命令回到可投递；结局未知时保留证据，不重放新 key |
| 命令续期间隔 | 30 秒（`agent.lease.renew_interval`） | Sysbox Agent | 同上 |
| 执行授权上限 | 5 分钟 | Sysbox | 到期即失效；被中断的 Run 失败且不记断言 |
| 无显式截止时的收敛期限 | 15 分钟（`supervisor.converge_timeout`） | Sysbox | `convergence_deadline_exceeded`，类别 `unknown` |
| 宿主巡检间隔 | 30 秒（`supervisor.interval`） | Sysbox | 只更新观测；不推进操作 |
| 清理失败退避 | 30 秒起、加倍、最长 10 分钟；5 次后诊断升级 | sysfield | 不设重试上限；从“重试中”升级为“需要人工”，见下表 |
| `gc` 预览扫描 | 30 秒 | Sysbox 命令 | 扫描失败拒绝输出候选，不返回部分结果 |

**截止时间只有一个。** 控制面把 `deadline_at` 放进 Apply 请求，Sysbox 在执行时强制它；不存在第二套互相竞争的收敛截止。没有显式截止时才使用 `converge_timeout`。

## 2. 诊断 → 自动动作 / 人工动作 / 证据

诊断值由 `GET /v1/assignments/{id}/runtime` 与运行视图给出；它只读，不改变控制器的下一步。

| 诊断 | 自动动作 | 人工动作 | 证据 |
| --- | --- | --- | --- |
| `settled` | 无 | 无 | 终态 Run 或已被新意图接管 |
| `in_progress` | 下一轮继续观察 | 无 | 最近一次运行观察 |
| `waiting_for_worker` | 每轮重试放置或接纳，尚未创建 Run | 检查 worker 清单、`capacity`、`cordoned`、可达性，以及 worker 的 CPU/内存是否已满 | 错误码 `placement_unavailable` 或 `worker_admission_refused` |
| `awaiting_cleanup` | 不再原地重试 Apply；等待重建、重置或归档接手清理 | 决定重建 / 重置 / 归档；必要时在所属 worker 上排查 | 失败 Run 的 `error_class` 与 `error_code`；宿主 `sysbox status <topology>` |
| `retrying_cleanup` | 按退避重新提交释放；每轮先问 worker 是否已释放 | 观察；连续失败时准备介入 | `retries`、最近一次错误、清理回执 |
| `needs_recovery` | 继续重试（不设上限） | 在所属 worker 上检查拓扑；`needs_operator` 类别先解决身份/状态冲突再重试 | `retries ≥ 5` 或 `error_class=needs_operator`；`sysbox status` 的未结动作与最近清理回执 |

`error_class` 是唯一的行为依据：`retryable` 可同身份重试、`terminal` 本次结束、`unknown` 只能观察/恢复、`needs_operator` 自动重放会猜测状态。`error_code` 只用于诊断展示。

## 3. 人工收尾步骤

### 3.1 隔离网络：净空间已建、身份未写回

现象：删除返回“ownership record has no recorded incarnation”；`sysbox status` 显示未结动作，Destroy 反复失败。

1. 在所属 worker 上确认所有权记录与命名空间名（记录路径由网络名派生，`/var/lib/sysbox/networks/` 下）。
2. `ip netns list` 确认该命名空间仍存在，且不属于其他拓扑。
3. 只在该记录确实属于本拓扑、且没有其他方式证明它被替换时，手工 `ip netns delete <name>`。
4. 重新提交 Destroy；成功条件仍是空清理回执。

不要为了让 Destroy 通过而删除所有权记录或放宽坐标校验。

### 3.2 libvirt：目录存在但没有托管记录

现象：`sysbox-lv-*` 目录存在，但没有 `.sysbox-managed.json`（崩溃早于第一次记录写入），无法归属到 owner。

1. `virsh list --all` 确认没有对应域；检查目录里的 `.sysbox-owner.json`（域名与 UUID）。
2. 不能证明归属时不要删除；把它作为未归属残留登记，按主机巡检处理。
3. 有托管记录且 `ready=false`、同 UUID 的域不存在时，正常 Destroy 会清理该目录；`ready=true` 的目录是删域后按策略保留的存储，不属于残留。

### 3.3 提交期授权核对失败

现象：Apply 已经执行成功，但提交时的授权核对失败，控制面看到失败。

按代码路径不会卡住：Run 以失败结束，环境进入 `awaiting_cleanup`，由重建/重置/归档接手。该路径仍缺少真实链路测试，见[实施计划](ongoing/runtime-implementation.md)。
