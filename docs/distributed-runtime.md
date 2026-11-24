# 多宿主运行与接入

本页集中说明 worker 宿主、环境放置、接入网关、子网库存、跨 worker 观测与释放证据。三台服务器（1 控制平面 + 2 worker）的完整操作顺序见[三机部署](guide/three-server-deployment.md)；部署前提见[部署指南](deployment.md)，通用恢复流程见[运维](operations.md)。这些约束不替代目标宿主的实机验收。

## 赛题检查与清理证据

一个环境运行在一个 worker 上，不拆分到多台宿主。发布时根 HCL 必须声明顶层 check；含 `distributed.sysbox.json` 的赛题（要求 Sysbox 把拓扑拆到多台宿主）在导入时被拒绝。Sysbox 负责资源归属、网络预留和 HCL 语义校验。

清理要求所在 worker 的当前 owning-host receipt 与 topology UID、state serial、Run identity 完整匹配。销毁完成只认这份回执：没有所属宿主的协调者 Run 不被接受，回执缺失时空的资源列表也不能证明释放。

资源释放还要求 cleanup-inspection 无活动操作、未结动作或本地资源。缺字段、404 或未知状态均不确认。最终 metadata DELETE 仍由该 worker 的 Sysbox 原子检查；其拒绝会保留平台 cleanup 的重试状态。

## worker 宿主

每个 worker 是一台带**自己一套完整 Sysbox** 的执行宿主：状态库、API、特权 host-supervisor 和 agent 都在这台机器上，不与控制面或其他 worker 共享数据库、签名密钥或 agent 注册。Sysbox 只认拓扑；环境放在哪个 worker 上由 sysfield 决定并记录。

```
控制面（sysfield-match、gateway、比赛数据库）        不运行 Sysbox
   │  worker 清单：名字 → Sysbox API、接入网关、子网库存、观测链路
   ├── worker-01：sysbox-postgres + sysbox-api + sysbox-host + sysbox-agent
   │               access、resource-exporter、tetragon、observation-consumer、observation-reader
   └── worker-02：同上，完全独立
```

单机部署是同一模型的特例：不配置清单时，`SYSFIELD_SYSBOX_URL` 指向的那一套 Sysbox 就是唯一的 worker，名为 `local`。

### 前提

- worker 上有 Docker 与 Compose 插件、Python 3 与 PyYAML、`SYSBOX_IMAGE`、后端发布镜像 `SYSFIELD_IMAGE`、`postgres:16-alpine`，以及与控制面同一版本的 worker 包。worker 不需要仓库 checkout：在控制面的仓库里执行 `python3 scripts/worker_bundle.py --output sysfield-worker.tgz`，把这个包解压到 worker 上的一个目录，下文 worker 上的命令都在该目录执行。包里只有初始化工具、worker 栈和它们的配置，不含环境文件。
- 控制面与每个 worker 之间有一张管理网络。控制面访问 worker 的 Sysbox API、接入网关控制口、子网库存和观测只读服务；worker 访问控制面 `gateway` 的观测写入口（控制面上以 `SYSFIELD_GATEWAY_HOST_ADDR` 监听管理地址）。worker 之间不需要互通。
- worker 的 `/run` 是共享挂载（systemd 宿主的默认状态），host-supervisor 需要它来管理网络命名空间。
- 赛题镜像由 worker 上的 Docker 按赛题声明的来源拉取，worker 需要能访问对应的镜像仓库，或事先载入镜像。

worker 的环境文件：

```dotenv
SYSFIELD_NODE_ROLE=worker
COMPOSE_PROJECT_NAME=sysfield-worker
SYSFIELD_DATA_DIR=/var/lib/sysfield-worker
SYSFIELD_IMAGE=<后端发布镜像，与控制面相同>

# 本机的 Sysbox
SYSBOX_IMAGE=<Sysbox 镜像>
SYSBOX_AGENT_ID=worker-01
SYSBOX_API_TOKEN=<本 worker 专用>
SYSBOX_POSTGRES_PASSWORD=<本 worker 专用>
SYSBOX_API_HOST_ADDR=<本机管理地址>
SYSBOX_AGENT_API=http://<本机管理地址>:39876

# 接入网关与子网库存
SYSFIELD_WG_CONTROL_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_WG_PRIVATE_KEY=<本 worker 专用，openssl rand -hex 32>
SYSFIELD_WG_ENDPOINT=<参赛者可达的本机地址>:39820
SYSFIELD_WG_LISTEN_ADDR=<本机管理地址>:39881
SYSFIELD_INVENTORY_HOST_ADDR=<本机管理地址>

# 观测源与观测链路（observe profile；worker 默认 access observe）
PROFILES=access observe
SYSFIELD_TETRAGON_IMAGE=<固定版本的观测源镜像>
SYSFIELD_OBS_VOLUME_ID=<本机观测盘的卷标识>
SYSFIELD_OBSERVATION_LINK_TOKEN=<本 worker 专用，至少 32 字符；与控制面条目一致>
SYSFIELD_OBSERVATION_LINK_HOST_ADDR=<本机管理地址>
SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest
```

worker 的 Sysbox API 只发布在 `SYSBOX_API_HOST_ADDR` 上，没有默认值：它能创建和销毁拓扑，不能出现在参赛者可达的地址上。Sysbox 状态库只监听本机回环。专用观测盘的要求与单机相同，见[观测存储](observation.md#观测磁盘安全门槛)；不需要观测的 worker 设 `PROFILES=access`。

`SYSFIELD_NODE_ROLE=worker` 只决定 `./sysfield sysbox …` 与 `scripts/compose.py` 使用 [worker 栈](../deploy/worker/compose.yaml)；Sysbox 的初始化步骤与单机完全相同。

### 步骤

1. 每个 worker：初始化并启动本机的 Sysbox，然后启动其余服务。没有任何密钥需要与控制面或别的 worker 交换。

   ```sh
   ./sysfield sysbox prepare --env-file worker.env
   python3 scripts/compose.py --env-file worker.env -- up -d sysbox-postgres sysbox-api
   ./sysfield sysbox enroll --env-file worker.env
   python3 scripts/compose.py --env-file worker.env -- up -d
   ```

   也可以用 `./sysfield worker init <名字> ...` 生成 `worker.env` 和 join 文件，再用 `./sysfield worker add --from <join 文件>` 在控制面登记（先探测、再写入，不重启服务），见[三机部署](guide/three-server-deployment.md#33-worker-是如何加入控制面的)。下面是命令生成的内容，也是不用命令时手写的做法。

2. 控制面：在私有环境文件中登记每个 worker，然后启动或更新 `api` 与 `gateway`。三个按名字索引的清单使用同一个 worker 名作为键，且必须等于该 worker 的 `SYSBOX_AGENT_ID`；子网库存是地址数组。

   ```dotenv
   # 纯控制面不运行本机 Sysbox，也不运行本机观测源
   PROFILES=
   SYSFIELD_SYSBOX_WORKERS_JSON={"worker-01":{"url":"http://<worker 管理地址>:39876","token":"<该 worker 的 SYSBOX_API_TOKEN>"}}
   SYSFIELD_GATEWAYS_JSON={"worker-01":{"id":"gateway-worker-01","url":"http://<worker 管理地址>:39881","control_token":"<该 worker 的控制令牌>"}}
   SYSFIELD_SUBNET_INVENTORY_URLS=["http://<worker 管理地址>:39892/network-subnets"]
   SYSFIELD_OBSERVATION_WORKERS_JSON={"worker-01":{"url":"http://<worker 管理地址>:39883","token":"<该 worker 的 SYSFIELD_OBSERVATION_LINK_TOKEN>"}}
   ```

   `PROFILES` 不含 `access` 时，控制面不是执行宿主，不运行 Sysbox 和接入网关；不含 `observe` 时不运行本机 Tetragon 与 `observation-consumer`。`gateway`、`loki`、`grafana` 不受 profile 控制，仍会启动；worker 的观测经 `gateway` 写入口进入控制面在线视图。控制面自己也要承载环境时保留 `access observe`，并把本机的 Sysbox 作为一个 worker 写进清单。

控制面启动时逐个核对清单里每个 worker 的 Sysbox 能力，任一不满足即拒绝启动。没有 worker 主动注册或发现流程：`sysbox enroll` 只注册 worker 本机的 Sysbox 身份，加入控制面就是上述静态登记。给运行中的实例追加 worker：先在新 worker 上完成第 1 步，再更新清单并重启 `api`，然后重新导入赛题（见下）。

### 登记保存在数据库里（迁移 042）

**新部署**设 `SYSFIELD_WORKER_REGISTRY=database`：数据库里的登记是唯一来源，控制面以“没有 worker”的状态启动，每台 worker 都用 `worker add` 加入，不需要四个环境变量，也不需要重启服务。

```sh
./sysfield worker add --from worker.join.json --admin <已批准管理员>   # 第一台和以后每一台都一样
./sysfield worker list --admin <管理员>             # 不显示令牌
./sysfield worker cordon worker-02 --admin <管理员> --reason "更换磁盘"
./sysfield worker capacity worker-02 4 --admin <管理员> --reason "按实测容量"
```

- **空车队**：没有任何可服务的 worker 时（一个都没登记，或只有 `pending`），`api` 与 `gateway` 照常启动：不创建环境，放置得到“没有可用 worker”，队伍的环境保持等待，第一台 worker 激活后几秒内自动放置。接入网关映射、子网库存、Sysbox 清单、观测读端此时都是空的，由同一个按 epoch 刷新的机制填入。数据库表尚不可读（`api` 还没迁移）时 `gateway` 按空集从 epoch 0 开始跟随。
- **旧实例迁移**：靠四个环境变量登记 worker、没有设这个开关的实例，用 `./sysfield worker import --admin <已批准管理员>` 一次性迁移：在 api 镜像里运行，读取它当前的四个变量，先核对观测链接数、再逐项核对后写入；之后重建一次 `api` 和 `gateway`，并从环境文件里删除那四个变量（以及旧的 `worker add` 写的受管区块）。`import` 只是迁移工具，生产实例迁完之后会删除它。

- **改动对运行中的服务生效**：`api` 与 `gateway` 每 5 秒比较一次登记的版本号（epoch），有变化就按同一份快照重建 Sysbox 清单、接入网关映射、子网库存和 `gateway` 的观测读端；正在进行的操作用旧的客户端做完。新增的 worker 会先探测，不应答就整体拒绝，旧的继续运行。
- **令牌加密存库**：一个 AES-256-GCM 密文，密钥由 `SYSFIELD_MASTER_KEY` 派生，worker 名作为附加认证数据（密文不能搬到别的行）。读不开（主密钥与数据库不匹配）时 `api` 与 `gateway` 拒绝启动，不会退回旧变量。**主密钥轮换会使这些密文失效**，轮换流程要包含重新登记令牌；数据库备份与主密钥必须分开保管。
- **状态**：`pending`（已登记，不放环境、不读）、`active`、`cordoned`（保留已有环境，不再放新的）、`retired`（终态，永不删除、不能同名重新登记）。退役只能从 `cordoned` 进行，用 `worker retire`：同一事务内持有放置锁，检查这台 worker 上没有尚无释放证明的拓扑（口径同放置的 `liveLoad`）、没有未注销的接入租约；有阻塞项就拒绝，没有“强制”。已确认残留的世代只有在加 `--carry-residue` 时才被放过，记录里写明“带残留退役”，且仍保持“未解决”，只有 worker 自己的释放证据才能解决。每次改动保存操作者、原因和时间，数据库里禁止删除和改名。
- **迁移导入是一次性的、必须精确**：渲染回去的结果与原变量逐项不一致就拒绝，已有 worker 时拒绝，不合并。数据库有 worker 时仍设置的旧变量会被忽略并在日志里提示。
- **新增 worker 不再需要重建任何服务**：

  ```sh
  ./sysfield worker add --from worker.join.json --admin <管理员> [--scenarios <赛题目录>]...
  ```

  命令依次做：探测这台 worker → 登记为 `pending`（不接收环境、不被读取）→ 取出仍可能创建环境的 draft/committed/open 比赛用到的赛题 revision → 把它们发布到这台 worker 并逐个核对 → 才切 `active`。`api` 与 `gateway` 随后几秒内开始使用它，新 worker 先过能力探测，不应答则被拒绝、旧的继续运行。
  - **赛题从哪来**：控制面只记 revision 的 id 和运行时应返回的 revision，**不保存 bundle 文件**，worker 的 Sysbox 也不能回读，所以要给出赛题目录（缺省 `campaigns/scenarios/prod` 与 `test`，必须与建赛时导入的是同一版本）。每个 revision 做两次核对：bundle 的摘要必须等于平台记录的 revision id；worker 返回的运行时 revision 必须等于平台记录的那个。**任何一个对不上，整批停止，worker 保持 `pending`**，不会激活一台缺赛题的 worker。已关闭、已归档比赛的 revision 不回填。
  - 可重复运行：已经 `pending` 的同名 worker 会继续（发布是幂等的），已经在服务的则拒绝。join 文件以只读方式挂进一次性容器，令牌不出现在任何命令行或输出里。
  - 二进制文件：运行时的发布接口只收文本，bundle 的 `sysbox/` 下有非 UTF-8 文件时报错。

### 每台 worker 的服务探测（SLA，迁移 044）

SLA 页的“外部探测”必须发生在环境所在的宿主机：环境网段只在各 worker 上可达，控制面够不着。所以启用 `observe` 的 worker 的栈里多一个 `blackbox`（host 网络，**只监听管理地址**，缺省取 `SYSBOX_API_HOST_ADDR`，端口 9115，无令牌、只读，访问控制沿用 `resource-exporter` 的口径：靠管理网）。`worker init` 在启用观测时把 `sla.blackbox_url` 写进 join 文件，`worker add` 探测它是否可达，注册表的 `workers.blackbox_url` 记下它（可空，不是秘密，不进加密的令牌块）。没有这个字段的 worker（没开 `observe`，或在此之前加入）表示没有 SLA 探测，`worker list` 显示 `sla=false`，收集器跳过它。进程存活（`process-exporter`）这次不做。控制面用这个地址的方式：注册表把它放进 Sysbox 清单的 `blackbox` 字段，`Fleet` 随 `/v1/sla-targets` 返回每台 worker 的 `probe_host`；收集器给该 worker 的每个目标带标签 `__meta_sysfield_probe_host`，Prometheus 的 `blackbox` 作业据此把抓取地址改写成这台 worker 自己的 Blackbox（没有这个标签就保持控制面本机的缺省，单机不变）。**已登记但没有探测的 worker**（没开 `observe`、或在此之前加入）的环境控制面够不着，收集器不输出它们的目标，并用 `sla_collector_worker_unprobed` 指标和告警说明，不假装在探测。`/contestant/sla` 不暴露 worker 名（选手不应看到环境在哪台主机上），`worker` 标签只在 Prometheus 里。

### 子网分配与不可达的 worker

分配新一代的子网前要读各 worker 的库存。数据库登记下，来源按 worker 名保存：某台读不到时，只有它已 `retired`，或有一代已被管理员确认残留且尚未解决，才不再等它；否则分配失败，和以前一样。`cordoned` 的 worker 仍须应答。它名下已占用的子网记录一直保留，不会被借出。手写的地址数组没有名字，永远必须全部应答。

### 环境如何分配到 worker

- **谁决定**：sysfield。每个拓扑第一次 apply 之前，控制面选定 worker 并写入 `runtime_placements`（迁移 `037`）；此后这个拓扑的重试、观察、暂停、销毁和清理都只发往这个 worker，记录不会更改。
- **怎么选**：放置前，控制面对每台候选 worker（应答、未 `cordoned`）并行问它的 Sysbox：“这个 revision、带这些输入，你现在准入吗？”（`POST /v1/topologies/{name}/admission-check`，只读，不预留，Sysbox 用与 Apply 相同的算法展开需求并对照自己的台账）。**答“放不下”的 worker 不参与**；答“放得下”的排在“没说”的前面；再按剩余容量比例（CPU 与内存中更紧的一项，读自 `GET /v1/agents/{agent}/capacity`）、环境数、名字。同一 Assignment 的上一代所在的 worker 仍可选时优先留在原处。不可达、`cordoned`、已达 `capacity` 的 worker 不参与。**没有任何 worker 放得下时**不记录放置，环境保持等待（错误码 `placement_unavailable`），资源释放或新 worker 加入后自动放置，不会被放到一台注定拒绝它的 worker 上。
  - **读不到就是“未知”**：旧版 Sysbox 没有这个接口（404）、没有新鲜清点（409）、读取失败，都不排除这台 worker，也不让它变成不可用，只排在已知放得下的之后，最终由它自己的准入把关。全部未知时选择与以前完全一样。
  - **未被接受的放置先等**：这台 worker 上有“已放置、但它的 Sysbox 还没有接受 Apply”的环境（运行操作仍是 `pending` 或 `resupply`）时，它的回答还没算上这个环境，所以暂时不向它放置新的（有它的回答时），等下一轮（对账周期）。开赛时多队同时启动，靠这条避免几个环境读到同一份余量而被放到同一台 worker 上。被它拒绝的 Apply 一直是 `pending`，所以拒绝过的 worker 也暂不接新的，它本来就没有余量。
  - **仍是读数不是预留**：读到和 Apply 之间别的请求可能先被接纳，所以 Sysbox 的准入仍是唯一的判决者；这时与以前一样，环境保持等待，不换 worker。
- **负载怎么算**：已放置且运行日志尚未证明释放的拓扑。清理未完成或失败的环境仍然占着名额。
- **没有可选 worker 时**：不发送任何请求，该环境保持等待并重试，运行日志的错误码为 `placement_unavailable`。
- **选定的 worker 拒绝接纳时**：Sysbox 在执行前按自身 CPU/内存和会话准入拒绝，控制面不换 worker、不改 payload，错误码记为 `worker_admission_refused`，同一请求按退避重试，直到资源释放或就绪截止时间。`capacity` 只限制环境数；省略或为 0 时，每个 worker 的 vCPU/内存必须能同时容纳放置可能送来的全部环境（最坏情况是同一赛题的全部环境落在同一 worker），否则这些环境只能等先前的环境释放。
- **清单字段**：`capacity` 是这个 worker 上环境数的上限，省略或 0 表示只由该 worker 的 Sysbox 按 CPU 和内存做准入；`cordoned: true` 保留已有环境、不再放置新环境，用于下线前排空。
- **不做的事**：不迁移环境，不在 worker 之间拆分一个环境；Sysbox 因资源不足拒绝 apply 时不会改放到别的 worker，需要运维调整 `capacity` 或 `cordoned`。

### 赛题修订

导入赛题时，控制面把 Sysbox 项目发布到清单里的**每个** worker，并要求它们返回同一个内容摘要；任一 worker 不可达则导入失败。新加入的 worker 没有此前导入的修订，需要重新上传同一份赛题包（内容相同，摘要不变，已有环境不受影响）。

### 行为约束

- 拓扑所在的 worker 从清单中删除后，该拓扑的操作会报错而不是改发别处：它的资源可能还在那台机器上。下线 worker 应先设 `cordoned`，等其上的环境全部清理完成再删除。
- 多于一个 worker 时，没有放置记录的拓扑不会被猜测归属：操作报错；只有每个 worker 的目录都明确表示不存在，才认定它不存在。
- 只有一个 worker 时，没有放置记录的拓扑就在这个 worker 上。这是升级前已有环境的情形。把一个已有环境的单机实例改成多 worker 之前，应先归档并清理完所有环境。
- 一个 worker 上的环境卡住不影响其他 worker，也不影响同一 worker 上的其他拓扑。

### 信任边界

sysfield-match 的数据库、`SYSFIELD_MASTER_KEY` 和控制面的服务身份不在 worker 上。worker 持有的只有它自己的东西：本机 Sysbox 的签名密钥与状态库、接入网关身份、观测链路令牌。被攻破的 worker 可以谎报或破坏它自己承载的环境，但读不到也改不了其他 worker 的 Sysbox 状态。控制面持有每个 worker 的 Sysbox API 令牌，应只保存在私有环境文件中。

## 按 worker 选择接入网关

每个 worker 部署独立 `sysfield-access`，使用独立持久身份和控制令牌。在控制面私有环境中设置 `SYSFIELD_GATEWAYS_JSON`，键为 worker 名（与 `SYSFIELD_SYSBOX_WORKERS_JSON` 相同），值包含唯一 `id`、控制地址 `url`、至少 32 字符的 `control_token`，以及可选 `scoped` 布尔值。VM/scoped 接入设 `scoped=true`，注册和恢复均要求网关声明 destination scope 强制执行。不得把真实令牌提交到仓库或场景 bundle。

配置非空时，下载接入包先读取控制面自己的放置记录，选择该 worker 对应的网关；没有放置记录或该 worker 没有配置网关时拒绝发包。配置为空保留原单网关 `SYSFIELD_WG_URL` 模式。

迁移 `032` 追加网关路由表和租约路由字段，不修改历史 SQL。地址预留与租约的 topology、worker、gateway ID/URL/endpoint 同事务写入。注销、重置和后台恢复使用租约保存的原网关，不根据当前放置猜测。旧租约缺少路由时不释放地址；管理员应保留原网关配置，直到它的待注销租约完成。配置 URL 与租约 URL 不一致时拒绝操作。

## 多节点子网库存

每个 worker 的 [worker 栈](../deploy/worker/compose.yaml)运行 `resource-exporter`，只读访问该 worker 的 Docker 库存，监听 `SYSFIELD_INVENTORY_HOST_ADDR` 指定的管理地址。在控制面设置 `SYSFIELD_SUBNET_INVENTORY_URLS` 为全部 worker 库存端点的 JSON 数组，例如 `["http://worker-01:39892/network-subnets","http://worker-02:39892/network-subnets"]`，通过受信任的管理网络访问。新代际分配前取所有来源的已占用 CIDR 并集；任一来源失败、重定向或返回不完整数据，均拒绝分配。默认空配置保留单机 Compose 的 `resource-exporter:39892`；扩容 worker 时必须同时更新来源列表。它补充数据库中保留的代际租约，不替代 Sysbox 的 network lease 和最终准入。

## 跨 worker 观测

每个 worker 的 Tetragon 仍是本机 `campaigns/observations` 的唯一 writer，证据留在产生它的 worker，不回传控制面集中存储。控制面与每个 worker 之间是一条双向使用同一链路令牌的观测链路，令牌只与该 worker 共享，和 `SYSFIELD_MASTER_KEY`、数据库凭据、Sysbox 密钥都无关。

- **worker 读端** `observation-reader`：只读挂载本机归档，以无特权用户监听 `SYSFIELD_OBSERVATION_LINK_HOST_ADDR:39883`，只服务持有链路令牌的调用方，不做业务授权判断，也不面向浏览器。协议是逐条 NDJSON 的已提交记录流，续传绑定快照、segment 与字节偏移，调用方不能给出路径。
- **控制面 `gateway` 读取**：会话、Match、Assignment、席位、generation 和分析凭据的授权与单机完全相同，OpenAPI 路径不变。授权通过后 `gateway` 用联合 reader 读取归档：先问本机，再按名字顺序问每个 worker，记住上次持有该 topology 的来源。持有者靠询问而非 placement 记录找到，所以环境销毁后仍能读到它的归档。任一来源不可达时报错，而不是当作未采集。
- **控制面 `gateway` 写入口** `/internal/observation-ingest`：worker 的 `observation-consumer` 用链路令牌在这里登记观测引用并推送 Loki 事件。它只有这两个写操作，租户由控制面自己的记录推导，worker 不持有观测服务身份，也不直接访问 Loki。登记和推送都不经过用户路由。
- **配置**：控制面私有环境中的 `SYSFIELD_OBSERVATION_WORKERS_JSON`，形如 `{"worker-01":{"url":"http://10.203.254.2:39883","token":"<至少 32 字符>"}}`；每个 worker 的 url 与令牌都不能重复。留空时所有归档都在本机，行为与单机一致。worker 侧的 `SYSFIELD_OBSERVATION_INGEST_URL` 指向控制面 `gateway` 的管理地址。
- **当前限制**：已归档比赛的完整取证包只读控制面本机归档；管理端的观测健康只反映本机的源与容量；链路令牌的轮换需要先停用该 worker 的 observe profile。
