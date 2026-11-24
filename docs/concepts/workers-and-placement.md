---
title: worker 与环境放置
description: 多台 worker 的登记模型、环境放置策略、子网库存、SLA 探测与信任边界。
---

# worker 与环境放置

每台执行宿主运行自己完整的 Sysbox；sysfield 决定环境放在哪台 worker 并记录，worker 的 Sysbox 报告实际存在什么。本页讲这些规则；增减 worker 的操作见[管理 worker](../guides/workers.md)，部署见[分布式部署](../get-started/distributed.md)。

## 赛题检查与清理证据

一个环境运行在一个 worker 上，不拆分到多台宿主。发布时根 HCL 必须声明顶层 check；含 `distributed.sysbox.json` 的赛题（要求 Sysbox 把拓扑拆到多台宿主）在导入时被拒绝。Sysbox 负责资源归属、网络预留和 HCL 语义校验。

清理要求所在 worker 的当前 owning-host receipt 与 topology UID、state serial、Run identity 完整匹配。销毁完成只认这份回执：没有所属宿主的协调者 Run 不被接受，回执缺失时空的资源列表也不能证明释放。

资源释放还要求 cleanup-inspection 无活动操作、未结动作或本地资源。缺字段、404 或未知状态均不确认。最终 metadata DELETE 仍由该 worker 的 Sysbox 原子检查；其拒绝会保留平台 cleanup 的重试状态。

## 每台 worker 是一套完整的执行宿主

每个 worker 是一台带**自己一套完整 Sysbox** 的执行宿主：状态库、API、特权 host-supervisor 和 agent 都在这台机器上，不与控制面或其他 worker 共享数据库、签名密钥或 agent 注册。Sysbox 只认拓扑；环境放在哪个 worker 上由 sysfield 决定并记录。

```
控制面（sysfield-match、gateway、比赛数据库）        不运行 Sysbox
   │  worker 清单：名字 → Sysbox API、接入网关、子网库存、观测链路
   ├── worker-01：sysbox-postgres + sysbox-api + sysbox-host + sysbox-agent
   │               access、resource-exporter、tetragon、observation-consumer、observation-reader
   └── worker-02：同上，完全独立
```

单机部署是同一模型的特例：不配置清单时，`SYSFIELD_SYSBOX_URL` 指向的那一套 Sysbox 就是唯一的 worker，名为 `local`。

### 清单的来源：数据库登记

“worker 清单”的权威来源是数据库表 `workers`（迁移 `042`）：设 `SYSFIELD_WORKER_REGISTRY=database` 后，登记只存在数据库里，用 `./sysfield worker add/list/cordon/uncordon/retire/capacity/adopt` 管理，`api` 与 `gateway` 按登记版本号（epoch）刷新，不必重建服务。worker 状态为 `pending → active ⇄ cordoned → retired`，`retired` 为终态，行永不删除、不可改名。令牌加密存库，密钥派生自 `SYSFIELD_MASTER_KEY`。操作与迁移细节见[管理 worker](../guides/workers.md)。

下文提到的 `SYSFIELD_SYSBOX_WORKERS_JSON`、`SYSFIELD_GATEWAYS_JSON`、`SYSFIELD_SUBNET_INVENTORY_URLS`、`SYSFIELD_OBSERVATION_WORKERS_JSON` 是旧的环境变量登记方式（现在数据库登记渲染出的就是这四份设置）；登记在数据库里且有 worker 时，这些变量被忽略。

## 信任边界

sysfield-match 的数据库、`SYSFIELD_MASTER_KEY` 和控制面的服务身份不在 worker 上。worker 持有的只有它自己的东西：本机 Sysbox 的签名密钥与状态库、接入网关身份、观测链路令牌。被攻破的 worker 可以谎报或破坏它自己承载的环境，但读不到也改不了其他 worker 的 Sysbox 状态。控制面持有每个 worker 的 Sysbox API 令牌，应只保存在私有环境文件中。

## 环境如何分配到 worker

- **谁决定**：sysfield。每个拓扑第一次 apply 之前，控制面选定 worker 并写入 `runtime_placements`（迁移 `037`）；此后这个拓扑的重试、观察、暂停、销毁和清理都只发往这个 worker，记录不会更改。
- **怎么选**：放置前，控制面对每台候选 worker（应答、未 `cordoned`）并行问它的 Sysbox：“这个 revision、带这些输入，你现在准入吗？”（`POST /v1/topologies/{name}/admission-check`，只读，不预留，Sysbox 用与 Apply 相同的算法展开需求并对照自己的台账）。**答“放不下”的 worker 不参与**；答“放得下”的排在“没说”的前面；再按剩余容量比例（CPU 与内存中更紧的一项，读自 `GET /v1/agents/{agent}/capacity`）、环境数、名字。同一 Assignment 的上一代所在的 worker 仍可选时优先留在原处。不可达、`cordoned`、已达 `capacity` 的 worker 不参与。**没有任何 worker 放得下时**不记录放置，环境保持等待（错误码 `placement_unavailable`），资源释放或新 worker 加入后自动放置，不会被放到一台注定拒绝它的 worker 上。
  - **读不到就是“未知”**：旧版 Sysbox 没有这个接口（404）、没有新鲜清点（409）、读取失败，都不排除这台 worker，也不让它变成不可用，只排在已知放得下的之后，最终由它自己的准入把关。全部未知时选择与以前完全一样。
  - **未被接受的放置先等**：这台 worker 上有“已放置、但它的 Sysbox 还没有接受 Apply”的环境（运行操作仍是 `pending` 或 `resupply`）时，它的回答还没算上这个环境，所以暂时不向它放置新的（有它的回答时），等下一轮（对账周期）。开赛时多队同时启动，靠这条避免几个环境读到同一份余量而被放到同一台 worker 上。被它拒绝的 Apply 一直是 `pending`，所以拒绝过的 worker 也暂不接新的，它本来就没有余量。
  - **仍是读数不是预留**：读到和 Apply 之间别的请求可能先被接纳，所以 Sysbox 的准入仍是唯一的判决者；这时与以前一样，环境保持等待，不换 worker。
- **负载怎么算**：已放置且运行日志尚未证明释放的拓扑。清理未完成或失败的环境仍然占着名额。
- **没有可选 worker 时**：不发送任何请求，该环境保持等待并重试，运行日志的错误码为 `placement_unavailable`。
- **选定的 worker 拒绝接纳时**：Sysbox 在执行前按自身 CPU/内存和会话准入拒绝，控制面不换 worker、不改 payload，错误码记为 `worker_admission_refused`，同一请求按退避重试，直到资源释放或就绪截止时间。`capacity` 只限制环境数；省略或为 0 时，每个 worker 的 vCPU/内存必须能同时容纳放置可能送来的全部环境（最坏情况是同一赛题的全部环境落在同一 worker），否则这些环境只能等先前的环境释放。
- **登记字段**：`capacity` 是这个 worker 上环境数的上限，省略或 0 表示只由该 worker 的 Sysbox 按 CPU 和内存做准入；`cordoned: true` 保留已有环境、不再放置新环境，用于下线前排空。
- **不做的事**：不迁移环境，不在 worker 之间拆分一个环境；Sysbox 因资源不足拒绝 apply 时不会改放到别的 worker，需要运维调整 `capacity`（`worker capacity`）或 `cordoned`（`worker cordon`）。

## 子网分配与不可达的 worker

分配新一代的子网前要读各 worker 的库存。数据库登记下，来源按 worker 名保存：某台读不到时，只有它已 `retired`，或有一代已被管理员确认残留且尚未解决，才不再等它；否则分配失败，和以前一样。`cordoned` 的 worker 仍须应答。它名下已占用的子网记录一直保留，不会被借出。手写的地址数组没有名字，永远必须全部应答。

## 多节点子网库存

每个 worker 的 [worker 栈](../../deploy/worker/compose.yaml)运行 `resource-exporter`，只读访问该 worker 的 Docker 库存，监听 `SYSFIELD_INVENTORY_HOST_ADDR` 指定的管理地址。在控制面设置 `SYSFIELD_SUBNET_INVENTORY_URLS` 为全部 worker 库存端点的 JSON 数组，例如 `["http://worker-01:39892/network-subnets","http://worker-02:39892/network-subnets"]`，通过受信任的管理网络访问。新代际分配前取所有来源的已占用 CIDR 并集；任一来源失败、重定向或返回不完整数据，均拒绝分配。默认空配置保留单机 Compose 的 `resource-exporter:39892`；扩容 worker 时必须同时更新来源列表。它补充数据库中保留的代际租约，不替代 Sysbox 的 network lease 和最终准入。

## 按 worker 选择接入网关

每个 worker 部署独立 `sysfield-access`，使用独立持久身份和控制令牌。在控制面私有环境中设置 `SYSFIELD_GATEWAYS_JSON`，键为 worker 名（与 `SYSFIELD_SYSBOX_WORKERS_JSON` 相同），值包含唯一 `id`、控制地址 `url`、至少 32 字符的 `control_token`，以及可选 `scoped` 布尔值。VM/scoped 接入设 `scoped=true`，注册和恢复均要求网关声明 destination scope 强制执行。不得把真实令牌提交到仓库或场景 bundle。

配置非空时，下载接入包先读取控制面自己的放置记录，选择该 worker 对应的网关；没有放置记录或该 worker 没有配置网关时拒绝发包。配置为空保留原单网关 `SYSFIELD_WG_URL` 模式。

迁移 `032` 追加网关路由表和租约路由字段，不修改历史 SQL。地址预留与租约的 topology、worker、gateway ID/URL/endpoint 同事务写入。注销、重置和后台恢复使用租约保存的原网关，不根据当前放置猜测。旧租约缺少路由时不释放地址；管理员应保留原网关配置，直到它的待注销租约完成。配置 URL 与租约 URL 不一致时拒绝操作。

## 跨 worker 观测

每个 worker 的 Tetragon 仍是本机 `campaigns/observations` 的唯一 writer，证据留在产生它的 worker，不回传控制面集中存储。控制面与每个 worker 之间是一条双向使用同一链路令牌的观测链路，令牌只与该 worker 共享，和 `SYSFIELD_MASTER_KEY`、数据库凭据、Sysbox 密钥都无关。

- **worker 读端** `observation-reader`：只读挂载本机归档，以无特权用户监听 `SYSFIELD_OBSERVATION_LINK_HOST_ADDR:39883`，只服务持有链路令牌的调用方，不做业务授权判断，也不面向浏览器。协议是逐条 NDJSON 的已提交记录流，续传绑定快照、segment 与字节偏移，调用方不能给出路径。
- **控制面 `gateway` 读取**：会话、Match、Assignment、席位、generation 和分析凭据的授权与单机完全相同，OpenAPI 路径不变。授权通过后 `gateway` 用联合 reader 读取归档：先问本机，再按名字顺序问每个 worker，记住上次持有该 topology 的来源。持有者靠询问而非 placement 记录找到，所以环境销毁后仍能读到它的归档。任一来源不可达时报错，而不是当作未采集。
- **控制面 `gateway` 写入口** `/internal/observation-ingest`：worker 的 `observation-consumer` 用链路令牌在这里登记观测引用并推送 Loki 事件。它只有这两个写操作，租户由控制面自己的记录推导，worker 不持有观测服务身份，也不直接访问 Loki。登记和推送都不经过用户路由。
- **配置**：控制面私有环境中的 `SYSFIELD_OBSERVATION_WORKERS_JSON`，形如 `{"worker-01":{"url":"http://10.203.254.2:39883","token":"<至少 32 字符>"}}`；每个 worker 的 url 与令牌都不能重复。留空时所有归档都在本机，行为与单机一致。worker 侧的 `SYSFIELD_OBSERVATION_INGEST_URL` 指向控制面 `gateway` 的管理地址。
- **当前限制**：已归档比赛的完整取证包只读控制面本机归档；管理端的观测健康只反映本机的源与容量；链路令牌的轮换需要先停用该 worker 的 observe profile。

## 每台 worker 的服务探测（SLA，迁移 044）

SLA 页的“外部探测”必须发生在环境所在的宿主机：环境网段只在各 worker 上可达，控制面够不着。所以每台 worker 的栈里都有一个 `blackbox`（不属于 `observe`，`worker init --no-observe` 的 worker 也有）（host 网络，**只监听管理地址**，缺省取 `SYSBOX_API_HOST_ADDR`，端口 9115，无令牌、只读，访问控制沿用 `resource-exporter` 的口径：靠管理网）。`worker init` 在启用观测时把 `sla.blackbox_url` 写进 join 文件，`worker add` 探测它是否可达，注册表的 `workers.blackbox_url` 记下它（可空，不是秘密，不进加密的令牌块）。没有这个字段的 worker（没开 `observe`，或在此之前加入）表示没有 SLA 探测，`worker list` 显示 `sla=false`，收集器跳过它。进程存活（`process-exporter`）这次不做。控制面用这个地址的方式：注册表把它放进 Sysbox 清单的 `blackbox` 字段，`Fleet` 随 `/v1/sla-targets` 返回每台 worker 的 `probe_host`；收集器给该 worker 的每个目标带标签 `__meta_sysfield_probe_host`，Prometheus 的 `blackbox` 作业据此把抓取地址改写成这台 worker 自己的 Blackbox（没有这个标签就保持控制面本机的缺省，单机不变）。**已登记但没有探测的 worker**（没开 `observe`、或在此之前加入）的环境控制面够不着，收集器不输出它们的目标，并用 `sla_collector_worker_unprobed` 指标和告警说明，不假装在探测。`/contestant/sla` 不暴露 worker 名（选手不应看到环境在哪台主机上），`worker` 标签只在 Prometheus 里。

## 赛题修订

导入赛题时，控制面把 Sysbox 项目发布到清单里的**每个** worker，并要求它们返回同一个内容摘要；任一 worker 不可达则导入失败。新加入的 worker 没有此前导入的修订，需要重新上传同一份赛题包（内容相同，摘要不变，已有环境不受影响）。

## 行为约束

- 拓扑所在的 worker 从清单中删除后，该拓扑的操作会报错而不是改发别处：它的资源可能还在那台机器上。下线 worker 应先设 `cordoned`，等其上的环境全部清理完成再删除。
- 多于一个 worker 时，没有放置记录的拓扑不会被猜测归属：操作报错；只有每个 worker 的目录都明确表示不存在，才认定它不存在。
- 只有一个 worker 时，没有放置记录的拓扑就在这个 worker 上。这是升级前已有环境的情形。把一个已有环境的单机实例改成多 worker 之前，应先归档并清理完所有环境。
- 一个 worker 上的环境卡住不影响其他 worker，也不影响同一 worker 上的其他拓扑。
