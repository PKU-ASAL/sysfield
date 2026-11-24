---
title: 资源不足
description: 环境因 worker 资源不足迟迟起不来时：怎么判断、怎么处理、怎么预防。
---

# 资源不足

放置与准入的规则见[worker 与环境放置](../concepts/workers-and-placement.md)。

## 资源执行与诊断

资源意图以数据库 journal 为准。未知受理不能换 key 重试；资源释放必须同时有运行完成与权威库存为空的证据。

管理端环境详情页的“运行位置”，或 `GET /v1/assignments/{assignment_id}/runtime`，给出一个环境在运行层的位置：每一代的拓扑名、所在 worker、最新一条运行日志（意图、状态、Run ID、错误码、尝试次数、已失败的重试次数）和诊断，以及最近一次 reset 请求的状态、旧/新 generation 与失败原因。它只读控制面自己的记录，不访问 worker。重置或清理迟迟不推进时，看最旧的一个诊断不是 `settled` 的代。

每个诊断值的含义、自动动作、人工动作和证据要求见下文的[卡住处置合同](stuck-environments.md#卡住处置合同)。需要判断“该等、该查还是该在 worker 上收尾”时，以该合同为准。

在确认目标实例后，可使用只读诊断工具；地址替换为该实例实际 Sysbox API：

```sh
python3 scripts/runtime_recovery.py \
  --project YOUR_INSTANCE_PROJECT \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/runtime-evidence.json
```

退出码 0 表示检查完成，2 表示存在未知、变化或不完整证据。保留 journal、镜像身份和失败证据，修复供给后由兼容版本恢复。

### 环境因资源不足迟迟起不来

症状：环境一直创建中；`GET /v1/assignments/{id}/runtime` 诊断为 `waiting_for_worker`，错误码 `worker_admission_refused`
（所在 worker 拒绝，日志里是 `capacity admission rejected: <worker>:capacity_cpu_insufficient`，后缀也可能是内存或磁盘）或
`placement_unavailable`（没有可选 worker）。放置只写一次、不会换 worker，所以这个请求会按同一幂等键一直重试，直到所在 worker 有空位。
原因、证据和预防见本节末尾的[为什么会堵，以及预防](#为什么会堵以及预防)。

先判断是真的满了，还是名额被泄露占着（只读）：

1. 列出该 worker 上的活跃环境（口径同控制面 `liveLoad`：已放置且最新运行操作不是已成功的释放），连同队伍和是否 `active`。
   诊断为 `awaiting_cleanup`、`retrying_cleanup`、`needs_recovery` 的环境没有被证明释放，仍占着名额：先按下面的[卡住处置合同](stuck-environments.md#卡住处置合同)
   让清理完成，不要换节点。
2. 对被拒绝的 Assignment 看 `runtime`，确认错误码是准入拒绝，而不是别的失败。

处置按影响从小到大：

| 办法 | 做什么 | 说明 |
| --- | --- | --- |
| 等它自己腾位 | 什么也不做 | 队伍切换赛题时，旧环境进入 `suspend`，释放被证明后名额才还给 worker，被拒绝的请求随后自动被接纳。**每队同一时刻只有一个活跃环境** |
| 腾位 | 暂停或归档该 worker 上空闲的环境（测试队、已放弃的环境） | 管理员单环境暂停可逆；释放被证明后，被拒绝的请求用同一个幂等键自动重试。不改配置，不重启 |
| 指定 worker 重置 | 管理员对被堵住的 Assignment 发起重置，并在请求里带 `placement` | 见下 |

**指定 worker 重置**（管理员）：`POST /v1/assignments/{id}/reset` 的请求体增加 `"placement": {"mode": "require" | "avoid", "worker": "<worker 名>"}`。放置只写一次、不能改，所以这是产生新一代、让新一代按要求放置；旧一代照常清理，释放被证明后才复用其网段和地址。

- `avoid`：新一代不放到该 worker；其他规则不变（上一代若在另一台且能接纳，仍优先留在那里）。
- `require`：新一代只能放到该 worker；它不可用、已 `cordoned` 或已达 `capacity` 时**不会改放别处**，环境以 `placement_unavailable` 等待，直到它能接纳。
- 只有管理员可以带 `placement`（选手带了返回 403）；worker 名必须是已登记的，模式必须是这两个之一（否则 400）。同一个幂等键换了 `placement` 视为不同请求。
- 提示只对这一代有效，随新一代在同一个事务里写入；下一次重置不继承。放置记录写入后以放置记录为准。
- 带 `placement` 的重置是管理员在搬环境，**不计入该队的自助重置次数和冷却**。不带 `placement` 的管理员重置沿用原来的行为：不检查配额，但开始后会计入该队已用次数。
- 状态会丢，和任何重置一样；旧环境所在 worker 不可达时清理证明凭不到，重置会停在清理阶段，见[卡住处置合同](stuck-environments.md#卡住处置合同)（放弃不可达 worker 上残留的确认已实现，接口见[卡住处置](stuck-environments.md#worker-不可达时的重置)；当前只有 API，没有前端或 `sysfield` 命令入口）。

影响全局的办法（不推荐）：给满载 worker `worker cordon` 或 `worker capacity NAME N` 压低上限后再重置。数据库登记下这两条命令对运行中的服务几秒内生效（需要 `--admin` 与 `--reason`）；仍用环境变量登记 worker 的旧实例要改变量并重建 `api` 与 `gateway`。

不要做：换新的幂等键重试；手工删除任务；直接改 `runtime_placements`；在 worker 上手动杀容器（释放必须有运行完成加权威库存为空
的证据）；绕过登记命令直接删改 worker 记录（它上面的拓扑会报错；下线要先 `worker cordon`，环境释放后再 `worker retire`）。

#### SLA 探测与它的告警

多机下每台 worker 用自己的 Blackbox 探测本机环境（见[多宿主运行](../concepts/workers-and-placement.md)）。三条告警：

| 告警 | 含义 | 处置 |
| --- | --- | --- |
| `sysfieldSLAProbeHostUnreachable` | Prometheus 抓不到某台 worker 的 Blackbox（`up==0`，持续 3 分钟）。它名下环境的序列是**缺数据**，不是服务宕机（宕机是 `probe_success==0`） | 看那台 worker 的 `blackbox` 容器和管理地址 |
| `sysfieldSLAWorkerUnprobed` | worker 已登记但没有自己的探测，它的环境完全没有被探测 | 在 worker 上启用 `observe`，或升级后重新 `worker init` 与 `worker add` |
| `sysfieldSLAWorkerUnreadable` | 收集器列不出某台 worker 的环境（它的 Sysbox 不答），目标暂时缺失 | 按[卡住处置合同](stuck-environments.md#卡住处置合同)看这台 worker |

### 为什么会堵，以及预防

**原因。** 早期控制面按“活跃环境个数最少”选 worker，现在放置前直接问各 worker 的 Sysbox“这个环境你现在准入吗”，放不下的不选（见[多宿主运行](../concepts/workers-and-placement.md)），一个拓扑放置后永不更换；worker 的 Sysbox 按自己的 CPU 和内存准入。
回答是一次读数而不是预留：旧版 Sysbox 没有这个接口、没有新鲜清点或读取失败时按“未知”处理（退回按剩余容量或个数），较重的赛题仍可能被放到一台已经放不下的 worker 上；那台 worker 拒绝最后一个环境后，控制面按设计不换 worker，只对同一请求
退避重试，直到它释放 CPU。表现是该队环境一直 `creating`，另一台 worker 却可能是空的。放置规则见[多 worker 运行](../concepts/workers-and-placement.md#环境如何分配到-worker)。

**证据。** 2026-11-22 真实栈 `e2e-multihost-detection`（两台 6 vCPU/6 GiB 的 worker，三队并发）失败：三个队的第三道题 `L2-legacy-portal` 都被放到
`worker-a`，第三个环境被拒绝 35 次（每分钟一次，同一幂等键），约 30 分钟后超时，`worker-b` 上只有较轻的前两道题。当时 harness 登记 worker 没有设置
`capacity`，所以“按个数限流”这一层没有起作用。E2E 因此加了 `worker_capacity` 参数（默认 0，保持“只由 worker 自己准入”，`e2e-worker-admission` 依赖
这一点）；部署和检测套件的共享 fixture 默认每台 2 个，可用 `E2E_WORKER_CAPACITY` 覆盖。

**生产现状（2026-11-22 只读核对，1120 联测）。** `worker-01`、`worker-02` 在 `SYSFIELD_SYSBOX_WORKERS_JSON` 里都只有 `token`，没有 `capacity`，
也没有 `cordoned`；活跃环境个数 5 和 4，分布均衡，没有 `worker_admission_refused` 记录。风险没有发生，但结构上与 E2E 失败时相同。
**2026-11-23 维护者决定接受现状**，暂不配置 `capacity`，也不加阻塞告警。

**如果要预防，做这三件事（当前未采用）：**

1. 给每台 worker 设置 `capacity`：取这台 worker 在最重赛题组合下能同时准入的环境数（worker 的 vCPU、内存除以最重赛题的占用，Sysbox 拒绝日志里有数字，再留余量），
   保守起步，用 `./sysfield worker capacity NAME N --admin <管理员> --reason <原因>` 设置（数据库登记对运行中的服务几秒内生效，不用重启；旧的环境变量登记要改变量并重建 `api`）。超过上限时控制面不选这台、也不记录放置，环境以 `placement_unavailable` 等待，空位出现后放到另一台。已有放置不变。
2. 加告警：apply 处于 `worker_admission_refused` 超过 5 分钟。只读查询：
   ```sql
   SELECT o.topology, o.status, o.last_error, o.attempts, now() - o.updated_at AS since_update
   FROM assignment_runtime_operations o
   WHERE o.intent = 'apply' AND o.last_error = 'worker_admission_refused'
     AND o.status NOT IN ('succeeded', 'handed_off');
   ```
3. 容量规划：新增赛题要在每台 worker 上各实测一个环境的 CPU/内存，再回写 `capacity`；赛题变重时重新核对。

放置现在会先问每台 worker 的 Sysbox 能否接纳这个环境，并优先选剩余资源多的 worker；资源都不够时环境保持等待而不是被拒绝，见[环境如何分配到 worker](../concepts/workers-and-placement.md#环境如何分配到-worker)。
