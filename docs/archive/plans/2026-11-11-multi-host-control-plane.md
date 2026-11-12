# 多宿主机集中控制面实施方案

> 状态：待实施的跨仓库方案，不是当前生产部署说明。本文 SQL 为目标逻辑模型，
> 新增 HTTP 字段须在对应 PR 中实现并通过能力协商后才能使用。
> 代码核对：sysfield 本地 dev `911a3f16`；Sysbox 本地 dev `b7c1dd1`；
> 本地缓存的 Sysbox origin/dev 为 `e7057ee`，比本地 dev 多 39 个提交。
> 已补查 origin/dev 的 keyed Apply、scheduler 和架构边界；未 fetch，不能声称是远端最新。
> 本文只读核对源码，未执行多宿主实机验收。先前讨论中“已有单一 Sysbox URL 是缺口”
> 的说法不准确：集中 API 正好保留该 URL，缺口在容量准入、owner 投影、远程网络和观测。

## 目标和边界

本方案把一场比赛部署为一个集中控制面和多台 Sysbox 执行宿主机。控制面运行
`sysfield-match`、PostgreSQL、中央 WireGuard 数据面和可选的流量旁路审计；每台
执行宿主机运行一个 Sysbox Agent、一个 host-supervisor 以及本机 provider。

核心边界是：

```text
Campaign = 一场比赛
Match = 一次红队或红蓝配对
Assignment = Match 中的一套具体题目环境
Topology = Assignment 对应的 Sysbox 资源图
```

一个 Assignment 在当前 generation 对应一个运行 topology；历史 generation 的运行身份继续保留。一个 topology 内部可以有多个 Docker、VM、网络和策略节点，但整个
topology 必须绑定一台 Sysbox Host。36 支队伍的一题一环境部署可以形成约 36 个
Assignment/topology，再把这些 topology 分配到多台宿主机。不得把同一 topology 的
`edge`、`app`、`database` 拆到不同宿主机；跨宿主机拓扑 fragment 不属于本阶段。

本阶段不做以下能力：

- 多个 sysfield 控制器共同写同一个比赛；
- 一个 topology 跨多个宿主机；
- 活动 topology 的透明热迁移；
- 用 Sysbox 的 distributed fragment 功能代替 sysfield 的 Assignment placement；
- 把宿主机 provider socket、Docker socket 或数据库凭据交给 Agent。

## 目标架构

```text
                                      ┌────────────────────────────┐
选手 ── WireGuard 加密 ───────────────▶│ 控制平面 Host                │
                                      │ sysfield-match              │
                                      │ PostgreSQL                   │
                                      │ Sysbox API                   │
                                      │ WireGuard / cfwg0            │
                                      │ 流量旁路审计                  │
                                      └───────────┬────────────────┘
                                                  │ API / Agent command
                              ┌───────────────────┼───────────────────┐
                              │                   │                   │
                       ┌──────▼─────┐     ┌─────▼──────┐     ┌──────▼─────┐
                       │ Sysbox Host│     │ Sysbox Host│     │ Sysbox Host│
                       │ A          │     │ B          │     │ C          │
                       │ Agent      │     │ Agent      │     │ Agent      │
                       │ Supervisor │     │ Supervisor │     │ Supervisor │
                       │ Topology 1 │     │ Topology 13│     │ Topology 25│
                       │ ...        │     │ ...        │     │ ...        │
                       └────────────┘     └────────────┘     └────────────┘
```

WireGuard 在控制平面终止时，解密后的双向流量可以在 `cfwg0` 后接 Panabit、Zeek、
ntopng 或其他旁路采集器。审计工具不参与 sysfield 计分和生命周期；控制平面按
Assignment CIDR 把流量路由到对应宿主机。若 WireGuard 分散在各宿主机终止，则必须
在每台宿主机采集，控制平面上的审计设备看不到内层流量。

## 职责边界

### sysfield-match

- 保存 Campaign、Match、Assignment、generation 和权限事实；
- 注册和管理 Sysbox Host/Agent；
- 提交可信场景需求及可选的宿主约束，保存调度意图和 Sysbox placement 投影；
- Sysbox 是最终 placement 和容量 reservation 的唯一权威，sysfield 不维护第二套容量扣减；
- 为业务重置、暂停、恢复和归档复用现有 Apply/Destroy journal，核对当前运行实例的 owner；
- 为 topology 生成稳定的 topology_name 和 operation key，保存 Sysbox 返回的 placement_revision；
- 管理中央 WireGuard peer、租约、Assignment CIDR 和路由；
- 将 Sysbox 状态投影为 Assignment 状态；
- 通过现有观测授权控制查询和导出。

### Sysbox API

- 持久化 Agent 身份、能力、心跳、容量、placement 和 Run；
- 将 Run 调度给指定或满足要求的 Agent；
- 通过 Agent command stream 投递命令；
- 由 Agent claim、renew，并由 host-supervisor 执行；
- 验证 host-supervisor 的签名完成回执；
- 使用共享 PostgreSQL 保存跨机器所需 canonical state、Run 和 placement；本地任务 journal、provider 文件与制品仍在执行宿主；
- 对同一 topology 串行化生命周期操作。

### Sysbox Agent / host-supervisor

- Agent 只持通信身份和 session；
- host-supervisor 持宿主私钥、provider 权限和宿主 journal；
- provider 只在本机创建资源；
- supervisor 返回带 Agent、Run、lease、attempt、revision 和 state serial 的签名回执；
- 宿主进入 draining 后不接收新 placement，但可完成已有 topology。

## Sysfield 数据模型

以下字段是逻辑 schema。字段名应与现有 snake_case SQL 和 JSON 约定保持一致。

### `runtime_hosts`

```sql
CREATE TABLE runtime_hosts (
  id                text PRIMARY KEY,
  agent_id          text NOT NULL UNIQUE,
  name              text NOT NULL,
  status            text NOT NULL CHECK (status IN
                    ('pending','ready','draining','offline','quarantined','disabled')),
  protocol          text NOT NULL,
  version           text NOT NULL,
  capabilities      jsonb NOT NULL,
  labels            jsonb NOT NULL DEFAULT '{}',
  observed_cpu_millis bigint NOT NULL DEFAULT 0,
  observed_memory_bytes bigint NOT NULL DEFAULT 0,
  observed_disk_bytes   bigint NOT NULL DEFAULT 0,
  last_heartbeat_at timestamptz,
  inventory_at      timestamptz,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (id, agent_id)
);
```

`runtime_hosts` 是 sysfield 的宿主投影，不替代 Sysbox 的 Agent canonical store。
状态和容量必须带观测时间；过期 inventory 不能用于新 reservation。

### `assignment_placements`（只读投影及本地工作状态）

```sql
CREATE TABLE assignment_placements (
  id                  text PRIMARY KEY,
  assignment_id       text NOT NULL REFERENCES assignments(id),
  host_id             text NOT NULL REFERENCES runtime_hosts(id),
  agent_id            text NOT NULL,
  topology_name       text NOT NULL,
  topology_uid        text,
  generation          bigint NOT NULL,
  placement_revision  bigint NOT NULL,
  state               text NOT NULL CHECK (state IN
                        ('reserved','applying','ready','suspending','released','blocked')),
  requirements        jsonb NOT NULL,
  reservation_id      text UNIQUE,
  reserved_cpu_millis bigint NOT NULL DEFAULT 0,
  reserved_memory_bytes bigint NOT NULL DEFAULT 0,
  reserved_disk_bytes   bigint NOT NULL DEFAULT 0,
  assigned_at         timestamptz NOT NULL DEFAULT now(),
  released_at         timestamptz,
  FOREIGN KEY (host_id, agent_id) REFERENCES runtime_hosts(id, agent_id),
  UNIQUE (topology_name),
  UNIQUE (assignment_id, generation, placement_revision)
);
```

每个运行实例保留一行历史，禁止覆盖旧 generation 的 owner。当前实例通过 Assignment 当前
topology 和 generation 精确关联；同一实例的 owner 由 Sysbox 保证唯一。`placement_revision`
在重新 placement 时递增；任何旧 Agent 回执都必须带相同 revision，否则只能进入
诊断记录，不能改变 Assignment 状态。

### 既有 operation journal 扩展

现有 `assignment_runtime_operations` 继续保存业务意图；新增字段保存执行
目标和 fencing 信息；以下为逻辑 DDL，正式迁移按下一个编号追加，不使用 IF NOT EXISTS 掩盖漂移：

```sql
ALTER TABLE assignment_runtime_operations
  ADD COLUMN host_id text REFERENCES runtime_hosts(id),
  ADD COLUMN agent_id text,
  ADD COLUMN placement_revision bigint,
  -- Run ID 继续使用既有 external_ref，不新增第二个权威字段。
  ADD COLUMN lease_owner text,
  ADD COLUMN attempt integer;
```

操作完成必须同时匹配 Assignment、topology、generation、placement revision、Agent、
Sysbox run 和 operation key。缺少任一锚点时保持 unknown/blocked。

### `resource_requirements` JSON

```json
{
  "schema_version": 1,
  "capabilities": ["docker", "managed_network"],
  "cpu_millis": 8000,
  "memory_bytes": 17179869184,
  "disk_bytes": 107374182400,
  "artifacts": [
    {"kind": "oci", "digest": "sha256:..."}
  ]
}
```

CPU 统一使用 milliCPU，内存和磁盘使用字节；数值必须非负，生产需求禁止静默采用未知值。
场景 revision 发布时验证 requirements，并以制品摘要绑定；选手请求不能修改资源需求。
requirements 只包含资源和制品需求，network/CIDR 是运行实例输入，不写入不可变场景需求。CIDR 必须在
控制平面全局地址分配器中预留，不能由宿主机临时选择。

## Sysfield 与 Sysbox 接口

### 注册、容量和 placement 的权威

复用 Sysbox 当前 Agent 注册和 host 公钥绑定流程，由运维安装匹配版本的 API、Agent、
supervisor。sysfield 不签发 Agent secret、不保存 host 私钥；注册 wire 格式以 Sysbox 当前
接口为准。本方案新增的是调度契约，不另造注册协议。

Sysbox 负责原子容量准入。第一版把准入合入 keyed Apply：同一接纳事务关联 Run、
reservation、placement 与持久投递意图。返回丢失后重试同一 key，不再次扣容量。
sysfield 只读取结果，避免两套数据库分布式事务。

新增 Sysbox 持久记录的逻辑 schema：

| 表/对象 | 字段与约束 |
|---|---|
| CapacityReservation | id text PK；run_id text UNIQUE；topology text；agent_id text；placement_revision bigint；requirements_digest text；cpu_millis/memory_bytes/disk_bytes bigint >= 0；state reserved/allocated/releasing/released；version bigint；created_at/updated_at timestamp |
| HostCapacity | agent_id text PK；allocatable_cpu_millis/memory_bytes/disk_bytes bigint >= 0；observed_at timestamp；version bigint；配额不含宿主系统和观测预留 |
| Placement 扩展 | 复用 workspace/controlstore placement；增加单调 revision 与 reservation_id；同一 topology 的 owner 不可因失联被覆盖 |

容量事务按 agent_id 锁定宿主行，核对管理状态、签名 observation 新鲜度、能力和已占用总量。
reserved/allocated/releasing 全部计入占用；失败或超时不能自动释放。未投递取消需证明无执行，
已执行释放需匹配 cleanup 证据。draining 只阻止新 topology，允许旧 topology 清理和恢复。
第一版 observation 超过 60 秒即不参与新调度，Agent heartbeat 不延长该有效期。

接口状态：

| 接口 | 当前/目标 |
|---|---|
| GET /v1/agents | 已有；目标新增安全容量投影，不返回通信秘密 |
| GET /v1/topologies/{name} | 已有 placement_agent_id；目标增加 placement_revision/reservation_id |
| POST /v1/topologies/{name}/apply | 已有显式 agent_id 及请求指纹绑定；目标增加 requirements 与容量准入 |
| GET /v1/runs/{id} | 已有 Run/Agent/lease；目标增加 placement_revision/reservation_id |
| POST .../destroy、GET .../cleanup-inspection | 沿用现有协议，扩展 owner 一致性核对 |

Sysfield 首次 Apply 可不指定 agent_id，由 Sysbox 在合格节点中选择；需要固定部署时填指定
Agent。恢复同一 topology 必须遵循原 owner。新代次默认固定原 Host，跨 Host 迁移另行审批，
第一版不自动迁移。requirements 和目标约束必须进入请求指纹，重试不能变更。

目标安全容量响应：

```json
{
  "agent_id": "host-a",
  "admission_state": "ready",
  "observed_at": "2026-11-11T10:00:00Z",
  "allocatable": {"cpu_millis": 64000, "memory_bytes": 137438953472, "disk_bytes": 2147483648000},
  "committed": {"cpu_millis": 24000, "memory_bytes": 51539607552, "disk_bytes": 536870912000}
}
```

该响应是投影，调度提交时仍须重新做原子准入。持久容量属于 Sysbox，镜像和文件存在性
必须在所选 Host 核验，不能用控制面本地镜像缓存代表远程制品已准备。

### Apply

```http
POST /v1/topologies/{topology}/apply
Idempotency-Key: apply:<assignment-id>:<generation>:<placement-revision>:<intent-revision>
```

目标请求（requirements 是拟新增字段，其他字段沿用现有契约）：

```json
{
  "revision": "sha256:<immutable-sysbox-revision>",
  "inputs": {"assignment_id": "assign-01", "generation": "1"},
  "deadline_at": "2026-11-11T10:15:00Z",
  "agent_id": "host-a",
  "requirements": {
    "schema_version": 1,
    "capabilities": ["docker", "managed_network"],
    "cpu_millis": 8000,
    "memory_bytes": 17179869184,
    "disk_bytes": 107374182400
  }
}
```

响应必须是 `202 Accepted`，并返回：

```json
{
  "run_id": "run-uuid",
  "topology": "assign-01-g1",
  "agent_id": "host-a",
  "placement_revision": 1,
  "reservation_id": "reservation-01",
  "status": "queued"
}
```

Apply 成功受理不等于环境 ready。sysfield 必须轮询 Run 和 topology conditions，只有
`Applied=true && Provisioned=true && Asserted=true` 才能激活选手接入。

### Run 查询和完成回执

```http
GET /v1/runs/{run_id}
```

响应至少包含：

```json
{
  "id": "run-uuid",
  "topology": "assign-01-g1",
  "op": "apply",
  "operation": "apply",
  "operation_key": "apply-assign-01-g1",
  "agent_id": "host-a",
  "placement_revision": 1,
  "revision": "sha256:<...>",
  "attempt": 1,
  "lease_owner": "host-a/session-uuid",
  "status": "done",
  "completion_projection": {
    "topology_uid": "topology-uuid",
    "state_serial": 17,
    "resources": [
      {"address": "sysbox_node.edge", "external_id": "container-id", "generation": 1}
    ]
  }
}
```

Sysbox 的 host-supervisor 签名回执必须覆盖 `agent_id`、`run_id`、topology UID、
revision、attempt、lease owner、state serial、observed time 和 completion evidence。
sysfield 只接受与当前 placement 完全匹配的回执。

### 重置、Destroy 与 cleanup

**sysfield 不调用 Sysbox 原生 Reset 来代替现有业务重置。** 保持现有顺序：

1. 持久受理重置请求、审批、锁定参与者槽位；撤销旧 peer、会话范围内凭据和接入包。
2. 在旧 topology 的原 Host 上经现有 journal 暂停/Destroy，确认精确 suspension 记录和 peer 注销。
3. 原子提交新 generation、摘要 flag、历史、checkpoint 和事件。
4. 为新运行 topology 提交 keyed Apply；第一版指定原 Host，容量不足则显式等待/失败。
5. 新环境、接入路径和所需观测达到 ready 后，重置才成功。

业务 generation、Sysbox resource generation、placement revision、Run attempt 是不同计数器，
不能互相赋值。一个 Assignment 可以保留多代 topology 记录，清理按各自 owner 查询。

Destroy 使用既有 `POST /v1/topologies/{name}/destroy` 与持久 Idempotency-Key；
查询 Run `done` 后仍校验 cleanup receipt、当前 state serial、空库存和 unfinished actions。
Sysbox 释放容量；sysfield 撤销路由并等待 peer 注销确认，随后才能释放网络地址。
无效身份、普通 404、超时或 lease 过期不能证明释放。沿用现有受信任 catalog 权威缺席分支。

## 状态转换与失败处理

```text
sysfield 写调度意图与稳定 key
  → Sysbox 原子接纳 Run + placement + capacity + dispatch
  → sysfield 保存返回的 owner 投影
  → Host 执行并提交签名回执
  → 环境条件 + 网络条件 + 观测条件检查
  → 允许当前 Assignment 接入
```

| 情况 | 必须行为 |
|---|---|
| 接纳回复丢失 | 同 key、同 payload 重试，读取原 Run；不能改 Host |
| 409 指纹/owner 冲突 | 阻断，保留证据；不得自动换 key |
| 无容量、库存过期 | 目标错误码 capacity_insufficient / inventory_stale；无执行前可排队，已接纳请求保留原 Run |
| Host 离线 | 标记不可用并撤销接入；保留 placement/容量/资源所有权 |
| draining | 禁止新 placement；允许已有环境维护与清理 |
| API 重启要求 inputs_required | 从可信 Assignment/master key 重推原输入，重放同请求；不持久化明文 |
| 旧 owner/attempt 回执 | Sysbox fencing 拒绝；sysfield 不推进业务状态 |
| 控制面与 Host 分区 | 不重建另一份环境；恢复后按原 journal 对账 |

错误响应拟保持既有 error 字符串，加稳定 error_code 和可空 run_id。请求格式错误 400、
鉴权失败 401/403、指纹冲突 409、暂不可准入 503；已接纳的执行失败通过 Run 终态报告。

## 网络与流量审计

复用现有 PostgreSQL subnet allocator，并审计所有保留代次占用。控制平面维护全局不重叠的 Assignment CIDR；以下仅为示意，正式地址池沿用配置并做冲突检查：

```text
Assignment 01 → 10.240.1.0/24 → Host A
Assignment 02 → 10.240.2.0/24 → Host A
Assignment 13 → 10.241.1.0/24 → Host B
```

控制面 Host 上将接入与审计放进独立网络/虚机边界，使用独立资源配额和存储，避免影响数据库。
Host 间使用受控三层私网或独立基础设施隧道；第一版不需要二层 VXLAN。
路由必须有管理面的合法下一跳绑定、双向回程、MTU 和逐队 ACL 验收。
选手只连接控制平面的 WireGuard endpoint。控制平面按 Assignment/host route 将流量
转发到对应宿主机，返回路径必须经过同一策略和审计点。

Panabit/Zeek/ntopng 可以作为 `cfwg0` 解密后的旁路设备：

```text
cfwg0 → mirror/tap → traffic auditor
     └────────────→ route to assigned Host
```

旁路审计不是 sysfield canonical observation writer。它应独立保存统计和告警，并在
管理平面以 Host/Assignment 时间范围查询。若未来需要纳入正式取证，必须另定义带
`assignment_id`、generation、peer key、方向、五元组、包数、字节数和 loss counter
的归档适配器，不能绕过现有 manifest/seal/checkpoint 契约。

## 分布式观测：生产必要依赖

中央网络审计仅覆盖经过 WireGuard 的接入流量，看不到远程 Host 内部所有东西向通信，
也不能代替远程进程观测。每个执行 Host 运行固定版本 Tetragon 与本机独立观测盘，
每个 archive namespace 仍只有一个 Tetragon canonical writer，禁止多个传感器并写同一路径。

新增受认证的只读 archive reader：中央 gateway 按已持久绑定的 source_id、Agent、
topology UID 和 generation 读取已提交 manifest 前缀，不接受用户传入 URL 或路径。
续传绑定 source_id、manifest 身份、segment 和 byte offset；每个 chunk 重授权。
消费者游标按 source_id 分开保存。源离线必须报错，不返回成功空数据。

目标源目录 schema：source_id text PK、agent_id text、archive_epoch text、
endpoint_config_ref text、volume_id text、observed_at timestamp、status ready/unavailable。
源归属表绑定运行实例、source_id 和 manifest identity；端点由管理员配置白名单解析。
拓扑迁移不能把旧源游标指向新源。备份同时包含中央数据库和每个 Host 的身份、journal、
canonical archive、ownership、消费者状态。该路径必须单独 PR 验收，不能只接通 Loki 就上线。

## 当前代码差距

### sysfield `dev`（`911a3f16`）

已有：

- Assignment、generation、runtime identity 和 durable operation journal；
- 单一 `SYSFIELD_SYSBOX_URL` 的 Sysbox HTTP adapter；
- Apply/Destroy keyed Run、cleanup receipt 和能力准入；
- 单宿主 WireGuard peer、地址池和 Assignment ACL；
- Tetragon canonical observation archive。

缺少：

- Host/Agent、能力、心跳和容量的 sysfield 投影；
- Assignment placement、placement revision 和容量 reservation；
- 按 Agent 固定 Sysbox 请求的 adapter；
- scenario resource requirements 和全局 CIDR 调度；
- Host draining/offline/quarantine 状态；
- 多宿主 WireGuard 路由和中央审计拓扑；
- 远端 Host 的观测归属和容量监控。

当前 `services/match/cmd/sysfield-match/main.go` 只构造一个 Sysbox Client；
`internal/adapter/sysbox` 的接口以 topology name 为主要路由键，没有 Agent/placement
参数。Assignment 表已有 `topology_name`、`generation`、`runtime_identity` 和
`intent_revision`，但没有 host owner。

### Sysbox 本地 `dev`（`b7c1dd1`），补查缓存 `origin/dev`（`e7057ee`）

已有：

- Agent 注册、能力、心跳和 host-supervisor；
- topology placement 和 `placement_agent_id`；
- Agent command stream、Run claim、renew、attempt 和 fencing；
- 签名 host completion receipt；
- 共享 PostgreSQL 的多 API 基础；
- host-local provider、state、checkpoint 和 cleanup 证据。

仍需与 sysfield 对齐：

- Agent capacity/inventory 的稳定版本和字段语义；
- sysfield placement 与 Sysbox placement 的单一 owner 规则；
- 已有显式 agent_id 进入 Apply 指纹；新增容量原子准入与 placement revision 输出契约；
- 统一 topology UID、generation、Run 和 cleanup receipt 映射；
- 多宿主网络下的 underlay、CIDR、MTU 和路由责任；
- 按新 host-supervisor/签名观察模型实现容量准入，旧分支仅参考算法和测试。

### 分支差距

本地 Sysbox `dev` 为 `b7c1dd1`；远端 `multi-node_stage1` 为 `ed9d84a4`，共同基线为
`b1cc43d`。`multi-node_stage1` 相对共同基线新增约 75 个文件、4700 行代码，涉及
capacity、distributed service、network overlay、agent API 和 scheduler；它不是当前
`dev` 的直接后继，且与当前 dev 有约 58 个重叠修改文件。因此不能直接 cherry-pick
整条分支。

`feat/multinode-capacity` 适合提取容量 reservation，`feat/multinode-overlay` 解决
跨宿主 overlay，`feat/multinode-distributed` 解决一个 topology 跨宿主 fragment。
当前目标优先吸收 capacity/placement/fencing；不引入 distributed fragment。
上述行数和重叠文件数量仅描述历史分叉，不能换算为剩余工作量或合并冲突数。

## 预期代码组织

### sysfield

```text
services/match/internal/core/placement/
  model.go              # HostState, PlacementProjection, Requirements, business admission
  decide.go             # pure placement and drain/offline decisions

services/match/internal/app/placement/
  service.go            # register, reserve, bind, release use cases
  ports.go              # HostStore, PlacementStore, CapacityPort

services/match/internal/adapter/postgres/
  runtime_hosts.go
  assignment_placements.go
  host_capacity.go

services/match/migrations/
  <next>_multihost_placement.sql # 合并时分配下一个编号并登记 checksum

services/match/internal/adapter/sysbox/
  agents.go             # Agent/inventory/placement endpoints
  scheduler.go          # 读取 Sysbox 容量/owner；不做第二套容量扣减
  client.go             # common HTTP transport and auth
  operations.go         # keyed Apply/Destroy/Run/cleanup

services/match/internal/app/reconcile/
  placement_reconcile.go # assignment operation uses persisted owner

services/match/cmd/sysfield-match/
  placement_wiring.go   # composition only; no placement policy
```

纯 core 不导入 HTTP、PostgreSQL、Sysbox 或 WireGuard。比赛准入和宿主约束在 app/core，最终容量调度在 Sysbox，
外部协议在 adapter，cmd 只做装配。

### Sysbox

```text
pkg/api/
  agent_service.go
  capacity_admission.go
  scheduler_service.go
  run_service.go

pkg/controlplane/
  model.go              # Agent, Inventory, Requirements, Run
  capacity.go           # 新增资源预算与准入结果；不导入旧 fragment 模型

pkg/agentexec/
  agent.go
  observe.go
  executor.go

pkg/hostsupervisor/
  run_coordinator.go
  observation.go
  signing_key.go

pkg/workspace/
  placement.go
  catalog.go
  cleanup_receipt_evidence.go
```

Sysbox 的 host-local state 和 provider 执行仍归 Sysbox；sysfield 不复制资源状态，
只保存 placement、Run 引用、条件投影和业务生命周期。

## 分阶段和分 PR 计划

PR 依赖顺序：S0-1 → F0-1；S1-1 + F1-1 → S2-1 → F2-1 → F3-1/F3-2；
F3-2 + F4-0 + 可选 F4-1 → S5-1/F5-1。整个多宿主模式在最终验收前默认关闭。

统一测试命令：sysfield `make build`、`make check`、`make test-unit`；迁移另跑
`make test-db`，并发代码进入 services/match 执行 `go test -race ./...`；Python 部分
执行 `python3 -m pytest tests/python tests/e2e/unit -q`。Sysbox 按其目标 dev 的 Makefile
与发布验收入口执行。真实数据面仅在归属明确的隔离宿主串行测试，resource worker 至少 2。
这些是未来 PR 的门槛，本次文档工作不宣称已通过这些运行验收。


每个 PR 都必须有独立的契约测试或数据库测试；跨仓库 PR 按 Sysbox → sysfield adapter
→ sysfield 业务 → 部署验收顺序合并。

### 阶段 0：协议冻结与基线

**PR S0-1：Sysbox 多宿主协议基线**

- 实施前 fetch 并记录远端 dev 精确 SHA，以核验后的 dev 为基线；整理 Agent、inventory、placement、Run 和 receipt 字段；
- 明确采用“一个 topology 一个 Agent”，暂不启用 distributed fragments；
- 发布 versioned capability/compatibility 声明；
- 增加 API schema fixture 和跨版本拒绝测试。

**PR F0-1：sysfield 适配层契约**

- 在 `services/match/api/sysbox.v1.yaml` 增加 Agent、inventory、placement 和 Run 字段；
- 定义 topology UID、Agent ID、placement revision 的映射规则；
- 只增加未启用的接口和 fake，不改变现有单宿主运行路径。

验收：旧单宿主 Sysbox 能继续通过现有兼容检查；新字段缺失时多宿主模式拒绝启动。

### 阶段 1：宿主登记和容量

**PR S1-1：Sysbox capacity admission**

- 在当前 controlstore/persistence/scheduler 上重做 capacity admission；旧 capacity 分支只作参考；
- reservation 绑定 Agent、requirements、topology 和 operation key；
- stale inventory、draining、offline 和 capacity conflict 返回稳定错误码。

**PR F1-1：sysfield Host/Placement schema**

- 新增 runtime_hosts 和 assignment_placements 投影；权威 reservation 迁移只属于 Sysbox；
- 增加 core/app/store 测试；
- 场景发布时解析并固定 `resource_requirements`。

验收：36 个 Assignment 并发 reserve 时无重复 Host ownership、无重复 CIDR、无超卖。

### 阶段 2：固定 owner 的生命周期执行

**PR S2-1：Sysbox explicit owner and fencing**

- Apply/Reset/Destroy Run 返回并校验 `agent_id`、placement revision、lease 和 receipt；
- Agent 断线、旧 attempt、旧 fence 的完成不能推进新 Run；
- 完成 cleanup receipt 后才允许删除 placement。

**PR F2-1：sysfield placement-aware adapter**

- 保留单一中央 SYSFIELD_SYSBOX_URL；扩展现有 app 窄端口和 adapter，携带/读取 owner metadata；
- reconciler 从 assignment placement 读取 Agent，禁止按 topology 名称猜测宿主；
- reset、pause、resume、archive 全部复用同一 owner。

验收：控制器重启、Agent 重启、Apply response 丢失、重复 Run、旧 receipt 和 cleanup
未完成场景均保持可恢复且不跨 Host 误执行。

### 阶段 3：网络和中央 WireGuard

**PR F3-1：全局 Assignment CIDR 和 Host route**

- 扩展已有 subnet allocator，保留历史代次占用；增加可恢复的路由意图及精确回读确认；
- 将 CIDR、Host、generation 和 placement revision 写入持久状态；
- 控制平面路由只允许 peer 到其 Assignment CIDR；
- Host 侧拒绝其他 Assignment 的源/目的流量。

**PR F3-2：WireGuard 多宿主 E2E**

- 保持中央 `cfwg0` 终止点；
- 测试 36 peer、Host 路由、双向返回、reset、撤销和地址不复用；
- 增加宿主机失联时的 fail-closed 行为。

验收：队伍 A 不能访问队伍 B、控制面管理网段或其他 Host；路由和 firewall 规则重启
后可以从 PostgreSQL placement 重建。

### 阶段 4：远程观测和可选旁路审计

**PR F4-0：多源 canonical archive 读取（生产必需）**

- 涉及 `integrations/tetragon`、`internal/adapter/observationsource`、
  `internal/adapter/observationread`、`cmd/sysfield-gateway`、消费者、deploy 和备份脚本；
- 实现 source registry、每 Host 独立 writer、认证只读读取和按源消费者游标；
- 测试同名 topology 不串源、每 chunk 撤权、源断连、截断、代次重置、完整 ZIP 和恢复；
- 中央同源 API 对浏览器保持不变，缺失源不能假报成功；loss counter 保留实测值。


**PR F4-1：镜像点和审计部署**

- 在控制平面 `cfwg0` 解密路径配置 mirror/TAP；
- 厂商支持 VM/容器、镜像流量格式与吞吐核实后才选择 Panabit；当前未取得支持性证据；
- 审计组件不拥有 sysfield 数据库、Sysbox provider 或业务写权限；
- 验证双向流量、吞吐、重启、磁盘和丢包告警。

此 PR 不改变 sysfield canonical observation。若需要正式归档，另开 PR 定义 flow schema、
loss counter、retention 和导出授权。

### 阶段 5：生产验收

**PR F5-1：多宿主编排验收**

- 2–3 台 Sysbox Host，至少 36 个 Assignment；
- 每个 topology 至少包含 edge/app/database 等多个节点；
- 覆盖容量超限、Host draining、Agent offline、API 重启、数据库短暂不可用、reset、
  archive、cleanup 和重新 placement；
- 使用 `go test -race`、PostgreSQL 集成测试和真实隔离宿主 E2E。

**PR S5-1：Sysbox dev 互操作验收**

- 使用固定 commit 和镜像 digest；
- 运行 Sysbox 的 cross-host run、host fencing、capacity 和 cleanup acceptance；
- 记录各 Host 的 Agent、provider、kernel、network MTU 和镜像身份。

生产放行条件是每个 Assignment 的 topology owner 唯一、所有运行回执可验证、跨队
网络隔离成立、未知操作不会被自动释放、观测和流量审计的丢失计数可见。

## 迁移和发布顺序

1. 先升级 Sysbox API、Agent 和 host-supervisor 到同一已验证版本；
2. 注册 Host，核对 host key、capabilities、inventory 和 provider 镜像；
3. 升级 sysfield 数据库迁移和 API；
4. 只读生成现有 placement 迁移报告；维护窗口内经明确迁移事务写入，不能把“导入”称为只读；
5. 新 Assignment 才启用容量准入；旧实例资源未完成计量或未隔离前禁止混合调度；
6. 现有 topology 继续固定在原 Host，不做在线迁移；
7. 完成隔离环境验收后，才启用多宿主生产配置；
8. 任一 Host identity、journal、placement 或 migration checksum 不一致时阻断启动。

## 最终验收清单

- [ ] 36 个 Assignment 各自只有一个 Host owner；
- [ ] 每个 topology 内的全部节点都在 owner Host；
- [ ] 同一 Assignment 的所有 lifecycle Run 都命中同一 Agent；
- [ ] reservation 不超卖，过期 inventory 不参与调度；
- [ ] Agent 离线、旧 lease 和旧 receipt 不会推进新状态；
- [ ] cleanup receipt 与 topology UID、Run、revision、lease 完全匹配；
- [ ] 中央 WireGuard 解密后的双向流量经过审计镜像点；
- [ ] Assignment CIDR、Host route 和 firewall 规则可重建；
- [ ] 队伍之间、队伍与控制面之间的访问隔离通过真实报文验证；
- [ ] 审计工具故障不会阻断比赛转发，也不会伪造 sysfield 观测 ready；
- [ ] 所有 loss counter、容量快照和未知状态均可查询并保留。
