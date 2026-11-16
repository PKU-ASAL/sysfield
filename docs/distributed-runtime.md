# 多宿主运行与接入

本页集中说明分片检查、worker 接入、子网库存与释放证据。部署前提见[部署指南](deployment.md)，通用恢复流程见[运维](operations.md)。这些约束不替代目标宿主的实机验收。

## 分片检查与清理证据

发布时，每个 manifest fragment 的入口 HCL 都必须声明顶层 check，父文件不能替代子分片检查。未声明 manifest 的普通场景继续要求根 HCL check；Sysbox 负责完整 DAG、资源归属、网络预留和 HCL 语义校验。

分片父拓扑以 `fragment_id/node_name` 展示节点。采用 `contestant_view: entry-only` 时，`contestant_entry_nodes` 必须使用这个完整名称，例如 `entry/entry`；不会按末段节点名模糊匹配或扩大允许网段。

单宿主清理仍要求当前 owning-host receipt 与 topology UID、state serial、Run identity 完整匹配。分布式父 Run 明确带 `coordinator=true`，自身不具有宿主执行权限或宿主签名。

分布式 destroy 完成时，客户端读取公开 `/distributed`，要求其父 Run、key、revision、fence 与期望一致、manifest 中每个 fragment 恰好有一条成功 destroy，以及对应拓扑、Agent、Run 的非空签名证据和 empty cleanup receipt。签名真实性由 Sysbox 在记录子回执前验证；客户端校验完整性和身份绑定，不以父状态 `done` 单独证明释放。

资源释放还要求 cleanup-inspection 无活动操作、未结动作或本地资源，父操作成功，且 `/resource-placements` 明确返回当前拓扑的空数组。缺字段、404、旧 fence、重复/缺失子任务或未知状态均不确认。最终 metadata DELETE 仍由 Sysbox 原子检查；其拒绝会保留平台 cleanup 的重试状态。

## 加入 worker 宿主

每个执行宿主用自己的 host 私钥为回执签名，Sysbox API 按 Agent ID 查公钥核验。公钥路径写在 API 配置里，只在 API 启动时加载，所以增加 worker 是一次配置变更加一次 Sysbox API 重启，应在开赛前或维护窗口完成。

两边各自生成密钥，只交换两个 32 字节的公钥文件，私钥不离开生成它的机器：

| 文件 | 生成方 | 交给 | 位置 |
| --- | --- | --- | --- |
| issuer 公钥 | 控制面 | 每个 worker | `$SYSFIELD_DATA_DIR/sysbox-security/worker/issuer.pub` |
| host 公钥 | 每个 worker | 控制面 | `$SYSFIELD_DATA_DIR/sysbox-security/worker/host.pub` |

`sysbox-security` 目录只有 root 可读，取出公钥需要 root。

### 前提

- worker 上有 Docker 与 Compose 插件、Python 3 与 PyYAML、与控制面相同的 `SYSBOX_IMAGE`，以及与控制面同一版本的 worker 包。worker 不需要仓库 checkout：在控制面的仓库里执行 `python3 scripts/worker_bundle.py --output sysfield-worker.tgz`，把这个包解压到 worker 上的一个目录，下文 worker 上的命令都在该目录执行。包里只有初始化工具、worker 栈和它们的配置，不含环境文件。
- worker 能访问控制面的 Sysbox API、Sysbox PostgreSQL 和 `gateway`。三者在控制面上通过 `SYSBOX_API_HOST_ADDR`、`SYSBOX_POSTGRES_HOST_ADDR`、`SYSFIELD_GATEWAY_HOST_ADDR` 监听管理网络地址，不对外；控制面也要能访问每个 worker 的管理地址。
- worker 的 `/run` 是共享挂载（systemd 宿主的默认状态），host-supervisor 需要它来管理网络命名空间。

worker 的环境文件只需要这些设置，没有可回退的默认值：

```dotenv
SYSFIELD_NODE_ROLE=worker
COMPOSE_PROJECT_NAME=sysfield-worker
SYSFIELD_DATA_DIR=/var/lib/sysfield-worker
SYSBOX_IMAGE=<与控制面相同>
SYSBOX_AGENT_ID=worker-01
SYSBOX_AGENT_API=http://<控制面管理地址>:39876
SYSBOX_AGENT_STATE_BACKEND=postgres://<账号>:<口令>@<控制面管理地址>:35432/sysbox?sslmode=disable&topology={topology}

# 接入网关与子网库存
SYSFIELD_IMAGE=<后端发布镜像，与控制面相同>
SYSFIELD_WG_CONTROL_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_WG_PRIVATE_KEY=<本 worker 专用，openssl rand -hex 32>
SYSFIELD_WG_ENDPOINT=<参赛者可达的本机地址>:39820
SYSFIELD_WG_LISTEN_ADDR=<本机管理地址>:39881
SYSFIELD_INVENTORY_HOST_ADDR=<本机管理地址>

# 观测源与观测链路（observe profile，默认启用）
SYSFIELD_TETRAGON_IMAGE=<固定版本的观测源镜像>
SYSFIELD_OBS_VOLUME_ID=<本机观测盘的卷标识>
SYSFIELD_OBSERVATION_LINK_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_OBSERVATION_LINK_HOST_ADDR=<本机管理地址>
SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest
```

每个 worker 的观测源只写本机的 `${SYSFIELD_DATA_DIR}/campaigns`，专用观测盘的要求与单机相同，见[观测存储](observation.md#观测磁盘安全门槛)。worker 的 `observation-consumer` 经控制面 `gateway` 的写入口登记引用并推送事件，`observation-reader` 在管理地址上只读提供本机归档；两者都只出示 `SYSFIELD_OBSERVATION_LINK_TOKEN`，控制面在 `SYSFIELD_OBSERVATION_WORKERS_JSON` 中为该 worker 配置同一令牌，见[跨 worker 观测](#跨-worker-观测)。不需要观测的 worker 在环境文件中设 `PROFILES=`。

控制面需要 Sysbox 提供 `/v1/topologies/{topology}/placement`，旧版 Sysbox 镜像没有这个接口，接入包会被拒绝签发。worker 不从源码构建，后端服务使用 `SYSFIELD_IMAGE` 指定的发布镜像。赛题镜像由 worker 上的 Docker 按赛题声明的来源拉取，worker 需要能访问对应的镜像仓库，或事先载入镜像。

`SYSFIELD_NODE_ROLE=worker` 使 `./sysfield sysbox …` 与 `scripts/compose.py` 改用 [worker 栈](../deploy/worker/compose.yaml)；不设置时行为与单机部署相同。

### 步骤

1. 控制面：在 `.env` 的 `SYSBOX_WORKER_AGENT_IDS` 中声明 worker（逗号或空格分隔，不能与本机 `SYSBOX_AGENT_ID` 相同），生成密钥。此时还缺 worker 公钥，命令以失败退出，但 issuer 公钥已经生成。

   ```sh
   ./sysfield sysbox prepare
   ```

2. 每个 worker：导入 issuer 公钥，生成自己的 host 密钥。

   ```sh
   ./sysfield sysbox prepare --issuer-public-key /private/issuer.pub --env-file worker.env
   ```

3. 控制面：导入每个 worker 的 host 公钥，发布 API 配置，启动或重启 Sysbox API。

   ```sh
   ./sysfield sysbox trust-worker --agent-id worker-01 --host-public-key /private/worker-01-host.pub
   ./sysfield sysbox prepare
   make up SERVICE=sysbox-api
   ./sysfield sysbox check
   ```

4. 控制面：把每个 worker 的网关、库存地址和观测链路写入 `.env`（格式见下文三节），然后启动或更新 `api` 与 `gateway`。

   ```dotenv
   SYSFIELD_GATEWAYS_JSON={"worker-01":{"id":"gateway-worker-01","url":"http://<worker 管理地址>:39881","control_token":"<该 worker 的控制令牌>"}}
   SYSFIELD_SUBNET_INVENTORY_URLS=["http://<worker 管理地址>:39892/network-subnets"]
   SYSFIELD_OBSERVATION_WORKERS_JSON={"worker-01":{"url":"http://<worker 管理地址>:39883","token":"<该 worker 的 SYSFIELD_OBSERVATION_LINK_TOKEN>"}}
   ```

5. 每个 worker：注册 agent 身份并启动服务。注册需要 Sysbox API 令牌，只在这一次经进程环境传入，不要写进 worker 的环境文件。

   ```sh
   SYSBOX_API_TOKEN=… ./sysfield sysbox enroll --env-file worker.env
   python3 scripts/compose.py --env-file worker.env -- up -d
   ```

之后在控制面用 `GET /v1/agents` 确认该 worker 为 `online`。给已运行的实例追加 worker 时重复第 2 至 5 步。

### 环境如何分配到 worker

放置由 Sysbox 决定，sysfield-match 只读取结果。Sysbox 按 Agent ID 的顺序选第一个容量足够的在线 worker：先填满第一个，再用下一个，不做均衡。容量取自 worker 上报的 CPU 和内存，需求取自赛题节点声明的 `vcpus` 与 `memory`。环境一旦放置就固定在该 worker 上，reset 后也是。

### 行为约束

- 已导入的公钥不会被替换：同一 Agent ID 提供不同的 host 公钥、worker 上换一个 issuer 公钥，都会被拒绝。轮换密钥是另一项需要先停用该宿主的操作，本工具不提供。
- 声明的 worker 缺公钥时，`prepare` 不发布 API 配置并以失败退出：API 在所列公钥缺失时拒绝启动。其余内容照常生成，包括 worker 需要先拿到的 issuer 公钥。
- 已发布的 API 配置只有在与“同一份设置加已登记 worker”的推导结果逐字节一致时才会被更新；其他差异仍按配置漂移阻断。更新不触碰签名密钥、宿主身份和已有注册。
- 已被 API 配置信任的 worker 不能通过从列表中删除来撤销，`check` 会报告冲突。下线 worker 需要先清空其上的环境。
- worker 不持有 issuer 私钥，也不生成 API 配置。已按控制面初始化的实例不能改作 worker，反之亦然。
- 重复执行不会重复注册；注册结果不明时阻断，不盲目重试。

### 当前范围

worker 栈包含 Sysbox 的 host-supervisor 和 agent、接入网关 `access`、只报告本机子网的 `resource-exporter`、观测源 `tetragon`，以及观测链路的两端 `observation-consumer` 与 `observation-reader`。worker 上的 `resource-exporter` 不连接控制面数据库，因此不提供按 assignment 的资源用量指标，用量面板只覆盖控制面本机。已归档比赛的完整取证包仍只读本机归档，按 worker 展示的观测健康和自包含的 worker 安装包尚未提供，状态见[进行中任务](ongoing/firecracker-workers.md)。控制面可以不启用 `access` profile，即不带本机执行宿主。

### 信任边界

worker 上只有 host-supervisor 持有特权。按 Sysbox 的设计，它直接读写 Sysbox 状态库，用来在执行前自行核对请求、记录在途动作和持有执行锁，因此 worker 持有该库的连接凭据，被攻破的 worker 可以改写其他环境的 Sysbox 状态。sysfield-match 的数据库、`SYSFIELD_MASTER_KEY` 和 Sysbox issuer 私钥不在 worker 上，相对单机部署这是收紧。部署时让 Sysbox 的 PostgreSQL 只监听管理网络，并让 worker 使用独立于 API 的数据库账号，以便单独吊销和审计。

## 按 worker 选择接入网关

分布式 topology 的入口由支持 placement 的 Sysbox 指定；接入包沿用 Sysbox 返回的完整节点名。

每个 worker 部署独立 `sysfield-access`，使用独立持久身份和控制令牌。在控制面私有环境中设置 `SYSFIELD_GATEWAYS_JSON`，键为 Sysbox Agent ID，值包含唯一 `id`、控制地址 `url`、至少 32 字符的 `control_token`，以及可选 `scoped` 布尔值。VM/scoped 接入设 `scoped=true`，注册和恢复均要求网关声明 destination scope 强制执行。不得把真实令牌提交到仓库或场景 bundle。

配置非空时，下载接入包先读取 `/v1/topologies/{topology}/placement`，选择绑定 Agent 对应网关；缺失、格式错误或未配置的 placement 均拒绝发包。分片父拓扑的 placement 指向 manifest 指定的 gateway fragment。配置为空保留原单网关 `SYSFIELD_WG_URL` 模式。

迁移 `032` 追加 placement 表和租约路由字段，不修改历史 SQL。地址预留与租约的 topology、Agent、gateway ID/URL/endpoint 同事务写入。注销、重置和后台恢复使用租约保存的原网关，不根据当前 placement 猜测。旧租约缺少路由时不释放地址；管理员应保留原网关配置，直到它的待注销租约完成。配置 URL 与租约 URL 不一致时拒绝请求，防止控制令牌被发送到其他地址。网关必须遵守现有 `/v2` 协议；404 不等于注销成功。

## 多节点子网库存

每个 worker 的 [worker 栈](../deploy/worker/compose.yaml)运行 `resource-exporter`，只读访问该 worker 的 Docker 库存，监听 `SYSFIELD_INVENTORY_HOST_ADDR` 指定的管理地址。在控制面设置 `SYSFIELD_SUBNET_INVENTORY_URLS` 为全部 worker 库存端点的 JSON 数组，例如 `["http://worker-01:39892/network-subnets","http://worker-02:39892/network-subnets"]`，通过受信任的管理网络访问。新代际分配前取所有来源的已占用 CIDR 并集；任一来源失败、重定向或返回不完整数据，均拒绝分配。默认空配置保留单机 Compose 的 `resource-exporter:39892`；扩容 worker 时必须同时更新来源列表。它补充数据库中保留的代际租约，不替代 Sysbox 的 network lease 和最终准入。

## 跨 worker 观测

每个 worker 的 Tetragon 仍是本机 `campaigns/observations` 的唯一 writer，证据留在产生它的 worker，不回传控制面集中存储。控制面与每个 worker 之间是一条双向使用同一链路令牌的观测链路，令牌只与该 worker 共享，和 `SYSFIELD_MASTER_KEY`、数据库凭据、Sysbox 密钥都无关。

- **worker 读端** `observation-reader`：只读挂载本机归档，以无特权用户监听 `SYSFIELD_OBSERVATION_LINK_HOST_ADDR:39883`，只服务持有链路令牌的调用方，不做业务授权判断，也不面向浏览器。协议是逐条 NDJSON 的已提交记录流，续传绑定快照、segment 与字节偏移，调用方不能给出路径。
- **控制面 `gateway` 读取**：会话、Match、Assignment、席位、generation 和分析凭据的授权与单机完全相同，OpenAPI 路径不变。授权通过后 `gateway` 用联合 reader 读取归档：先问本机，再按名字顺序问每个 worker，记住上次持有该 topology 的来源。持有者靠询问而非 placement 记录找到，所以环境销毁后仍能读到它的归档。任一来源不可达时报错，而不是当作未采集。
- **控制面 `gateway` 写入口** `/internal/observation-ingest`：worker 的 `observation-consumer` 用链路令牌在这里登记观测引用并推送 Loki 事件。它只有这两个写操作，租户由控制面自己的记录推导，worker 不持有观测服务身份，也不直接访问 Loki。登记和推送都不经过用户路由。
- **配置**：控制面私有环境中的 `SYSFIELD_OBSERVATION_WORKERS_JSON`，形如 `{"worker-01":{"url":"http://10.203.254.2:39883","token":"<至少 32 字符>"}}`；每个 worker 的 url 与令牌都不能重复。留空时所有归档都在本机，行为与单机一致。worker 侧的 `SYSFIELD_OBSERVATION_INGEST_URL` 指向控制面 `gateway` 的管理地址。
- **当前限制**：已归档比赛的完整取证包只读控制面本机归档；管理端的观测健康只反映本机的源与容量；链路令牌的轮换需要先停用该 worker 的 observe profile。
