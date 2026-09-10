# 缺口清单与修复方案

日期：2026-09-07
状态：待评审

本文记录 CyberField 当前的功能缺口与已知问题，按优先级排序，每个附可行修复方向。这是「接下来做什么」的工作清单，不是架构设计——架构差距与未来方向的推演见 `docs/design/architecture-gaps-and-direction.md`。

## P0 — 正确性 / 安全

### 1. grantAccess 不校验窗口时间

`internal/app/access/grant.go` 的 `GrantAccess` 只检查 `state == StateOpen`，从不读 `WindowOpenAt`/`WindowCloseAt`。窗口时间字段存进 DB 但完全没用于访问控制：campaign 一旦 open，闭窗后仍能拿凭证，时间字段是死数据。

**修复**：`GrantAccess` 在 state 检查后增加 `now >= WindowOpenAt && now < WindowCloseAt` 的校验，`clock.Now()` 已有注入（`Clock` 端口）。窗口外拒绝返回 409。这需要 `AssignmentReader`/`CampaignStateReader` 之一补出窗口时间（或 Campaign 已经带上了，确认读路径是否取回）。

### 2. masterKey 空 key 回退

`cmd/cyberfieldd/main.go` 的 `masterKey []byte` 允许为空，注释明说「empty is allowed for dev but means every derived canary shares one key」。生产漏配 `CYBERFIELD_MASTER_KEY` 会让所有队伍 canary 用同一 key，verify-flag 也失效。

**修复**：启动时校验 masterKey 非空（至少 32 字节），空则直接 `run()` 返回错误退出，或引入 `CYBERFIELD_ENV=dev` 显式放行空 key 的开关。二选一，倾向「默认强制、dev 显式豁免」。

## P1 — 契约声明但返回 501

### 3. reset 端点（`POST /v1/assignments/{id}/reset`）

重置环境到不可变基线（generation+1、不复用 topology 名、保留上一代取证）。机制与 `campaign.ActionRebuild` 几乎同构（destroy 当前 generation + 新 generation 名字）。

**修复**：新增 `app/reset` 用例（或复用 reconcile 的 rebuild 路径），HTTP 端点接线。注意 reset 是「运维手动触发」而 rebuild 是「收敛器失败后自动触发」——语义不同但执行路径可共享 `executor.rebuild` 的逻辑。契约里已声明 202。

### 4. observations 端点（`GET /v1/assignments/{id}/observations`）

观测事件引用端点。`observations` 表已建（`migrations/001_init.sql`），但读路径没实现。

**修复**：新增 `app/observations` 用例 + 端点，返回 `observations` 表的有界元数据 + 外部引用。注意设计定位：CyberField **不存原始事件**，只存指向外部观测系统的引用。

### 5. outputs 没透传

`internal/adapter/sysbox/wire.go` 的 `topologyWire` 有 `Nodes` 但注释说「outputs deliberately absent」。接入包 = 题面 + profile + 环境概览（节点/IP），outputs（如 `output "web_ip"`）是环境概览的一部分，目前缺失。

**修复**：`topologyWire` 加 `outputs` 字段，`core` 的 `TopologyStatus` 加 `Outputs map[string]string`，`toCore` 透传。下游 `grantAccess`/HTTP 读路径按需暴露。

## P2 — 运维 / 健壮性

### 6. 归档后 sysbox workspace 残留

sysbox 的 destroy 是「拆资源、不删 HCL/state」（destroy ≠ delete 是有意设计），所以归档后 `cf-*` topology 的 workspace 记录仍留在 sysbox（`has_hcl=true` 永久存在）。CyberField 侧已用 `OutcomeDestroyed` 正确处理死循环，但 sysbox 侧会越积越多。

**修复**：归档收敛完成后，追加调用 sysbox 的 DELETE 端点（删 workspace 元数据），或确认 sysbox 是否有「彻底删除」的通道。这属于 C6 归档的收尾补全。

### 7. wireguard endpoint 默认值陷阱

`CYBERFIELD_WG_ENDPOINT` 默认 `127.0.0.1:39820`，宿主自测可用，但容器参赛者场景下不可达（127.0.0.1 是容器自己）。这次靠手动改宿主机 IP 才通。

**修复**：compose 默认值保持 127.0.0.1（单机自测），但把「容器参赛者需宿主机可达地址」的约束写进 `.env.example`（已补）+ 部署文档，并考虑给 `grantAccess` 返回的 endpoint 加一个「按调用方视角」的显式配置入口。

## P3 — 测试 / 工程

### 8. 「cyberfield-wg 不含比赛词汇」架构测试没写

`access-dataplane.md` 验收清单里的这一项未勾选。`cmd/cyberfield-wg` 源码确实干净，但没有架构测试锁定。

**修复**：`tests/architecture/boundaries_test.go` 增加对 `cmd/cyberfield-wg` 的检查——扫描其源码禁止出现 `campaign`/`assignment`/`team`/`scenario` 等比赛词汇，像 `forbiddenLegacyDirectories` 一样作为硬不变量。

### 9. dsh 源码模式启动慢

容器走 `node --import tsx` 源码模式，首次启动 tsx 编译整套 runtime（~2 分钟）。理想是「捆绑 runtime wheel」，但 PyPI 未发布（`0.0.0.dev0`）。

**修复**：本地跑 `references/codes/deepseek-harness` 的 `pnpm exec tsx scripts/build-exe-for-python-sdk.ts` + `build-python-release.py` 打 wheel，容器改 `python + wheel` 精简版（去掉 node/tsx/源码树/1.9G node_modules）。

### 10. 参赛者网络隔离是 MVP 妥协

参赛者（dsh 容器）有独立 netns + wg 拨号，但没有「每队严格独立命名空间」的强隔离。

**修复**：后续多队并行时，每队一个独立 contestant 容器实例（compose 横向扩展或编排），或进一步用 netns 隔离。属「多队」大方向的子项，见架构推演文档。

## 观测层 substrate 债（cyberfield 侧可自行落地）

### 11. process_alive 存量盲区 + 观测层 substrate 绑定

**问题（两层）**：

1. **process_alive 存量盲区**：`cmd/process-exporter/main.go` 是纯增量状态机——`liveness.alive` 只消费 tetragon 的 `process_exec/exit` 事件流（`consume`），从不主动看「当前哪些进程活着」。环境 build 时（provisioner exec）启动的关键进程早于 exporter，其 exec 事件早已过去，故永远看不到 → 指标缺失；重启 exporter 后 `alive`/`meta` 清空 → 指标归零（实测 19→0）。

2. **观测层 substrate 绑定**：观测层的「进节点」能力绑死了 docker——`process-exporter` 用 `docker inspect` 反查 `sysbox.topology` label（`dockerTopology`），要做进程存活探测也只能 `docker exec`。换 firecracker/libvirt 等 VM substrate，label/inspect/exec 全不成立。tetragon（eBPF）同样只看共享内核，对 VM 盲。黑盒探测（blackbox 的 external）是 substrate 无关的，internal（进程存活）这条却无 substrate 无关入口。

**根因**：cyberfield 观测层绕过了 sysbox 抽象、直接摸 docker substrate。而 sysbox 早已提供 substrate 无关的一等能力，只是观测层没消费——不是 sysbox 的缺口。

**修复方向**（sysbox 能力已现成，无需新增端点）：

- **进程存活「存量快照」**：消费 sysbox 已有的 guest execution——`POST /v1/topologies/{topology}/nodes/{node}/executions`（创建，argv 传 `pgrep -f <binary+args>`）+ `GET /v1/executions/{execution}`（取 `exit_code`/`stdout`）。`GuestExec` 接口（`pkg/driver/capability.go`）三个 substrate（docker/firecracker/libvirt）都已实现，天然 substrate 无关。tetragon 事件流继续做「增量」。
- **「事件 → topology」路由**：用 sysbox 已有的 `GET /v1/topologies/{topology}/resources`（每个 resource 带 driver + external id）做 substrate 无关反查，逐步去掉 `docker inspect`/label 依赖。这是比进程存活更广的观测层 substrate 债，可分期。

**实施步骤**（晚些时候落地，按此操作）：

第一步（核心，独立可交付）——存量快照：

1. `process-exporter` 新增 sysbox client：加 `--sysbox-url` flag（默认 `host.docker.internal:39876`），封装 `GET /v1/topologies?prefix=cf-`（枚举 topology）+ `POST /v1/topologies/{topology}/nodes/{node}/executions` + `GET /v1/executions/{id}`。
2. `liveness` 加一个 `snapshot map[procKey]bool`（service 级「有/没有」），与事件流的 `alive map[exec_id]procKey` 并存；渲染 `metrics()` 时 `alive = 事件流命中 OR snapshot 命中`。快照探测到的 procKey 也补进 `meta`，使 build 时就启动、事件流从未见过的 service 也能出现在指标里。
3. `main()` 加一个定时 goroutine（启动即跑一次 + 每 30s）：枚举 topology → 逐个 `slaForTopology` 反查 internal → 每个 `(node, service)` 探测 → 刷新 `snapshot`。
4. 探测命令映射：`process.args` 非空 → `pgrep -f "<args>"`；否则 `pgrep -x "<binary>"`。executions 是异步的：创建后轮询 `GET /v1/executions/{id}` 到 `status=completed`（`timeout_seconds=5` 兜底），`exit_code==0` 即存活。
5. compose 给 `cyberfield-process-exporter` 补 `SYSBOX_URL: ${CYBERFIELD_SYSBOX_URL:-http://host.docker.internal:39876}`。

第二步（更大，可分期）——事件路由收敛：`dockerTopology`（`docker inspect` 读 label）改成走 sysbox `GET /v1/topologies/{topology}/resources` 反查（resource 带 driver + external id），逐步去掉 `docker inspect`/label。受 tetragon 对 VM 盲的固有限制，这一步只解决「docker substrate 内的反查方式」，不解决「VM 内进程观测」本身。

**状态**：cyberfield 侧可自行落地（不依赖 sysbox 排期）。列入 P2 观测健壮性待办。

## 明确不做（设计决策，非缺口）

CTFd 集成、内核 WireGuard（接口已留）、MCP / 平台给 agent 工具、独立 gateway、多租户、leader 选举 / 水平扩展、工作流引擎、断言 DSL、Windows/GOAD、前端复杂编排。
