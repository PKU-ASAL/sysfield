# 多宿主运行与接入

本页集中说明分片检查、worker 接入、子网库存与释放证据。部署前提见[部署指南](deployment.md)，通用恢复流程见[运维](operations.md)。这些约束不替代目标宿主的实机验收。

## 分片检查与清理证据

发布时，每个 manifest fragment 的入口 HCL 都必须声明顶层 check，父文件不能替代子分片检查。未声明 manifest 的普通场景继续要求根 HCL check；Sysbox 负责完整 DAG、资源归属、网络预留和 HCL 语义校验。

分片父拓扑以 `fragment_id/node_name` 展示节点。采用 `contestant_view: entry-only` 时，`contestant_entry_nodes` 必须使用这个完整名称，例如 `entry/entry`；不会按末段节点名模糊匹配或扩大允许网段。

单宿主清理仍要求当前 owning-host receipt 与 topology UID、state serial、Run identity 完整匹配。分布式父 Run 明确带 `coordinator=true`，自身不具有宿主执行权限或宿主签名。

分布式 destroy 完成时，客户端读取公开 `/distributed`，要求其父 Run、key、revision、fence 与期望一致、manifest 中每个 fragment 恰好有一条成功 destroy，以及对应拓扑、Agent、Run 的非空签名证据和 empty cleanup receipt。签名真实性由 Sysbox 在记录子回执前验证；客户端校验完整性和身份绑定，不以父状态 `done` 单独证明释放。

资源释放还要求 cleanup-inspection 无活动操作、未结动作或本地资源，父操作成功，且 `/resource-placements` 明确返回当前拓扑的空数组。缺字段、404、旧 fence、重复/缺失子任务或未知状态均不确认。最终 metadata DELETE 仍由 Sysbox 原子检查；其拒绝会保留平台 cleanup 的重试状态。

## 登记 worker 宿主

每个执行宿主用自己的 host 私钥为回执签名，Sysbox API 按 Agent ID 查公钥核验。公钥路径写在 API 配置里，只在 API 启动时加载，所以增加 worker 是一次配置变更加一次 Sysbox API 重启，应在开赛前或维护窗口完成。

在控制面实例上：

1. 在 `.env` 的 `SYSBOX_WORKER_AGENT_IDS` 中加入该 worker 的 Agent ID（逗号或空格分隔，不能与本机 `SYSBOX_AGENT_ID` 相同）。
2. 取得该 worker 上生成的 host 公钥（32 字节原始 Ed25519 公钥）。私钥不离开 worker。
3. 导入公钥并更新 API 配置，然后重启 Sysbox API：

   ```sh
   ./sysfield sysbox trust-worker --agent-id worker-01 --host-public-key /private/worker-01-host.pub
   ./sysfield sysbox prepare
   make up SERVICE=sysbox-api
   ./sysfield sysbox check
   ```

行为约束：

- 已导入的公钥不会被替换；同一 Agent ID 提供不同公钥时拒绝。轮换 host 密钥是另一项需要先停用该宿主的操作，本工具不提供。
- 声明的 worker 缺公钥时，`prepare` 不发布 API 配置并以失败退出：API 在所列公钥缺失时拒绝启动。其余内容照常生成，包括 worker 需要先拿到的 issuer 公钥。
- 已发布的 API 配置只有在与“同一份设置加已登记 worker”的推导结果逐字节一致时才会被更新；其他差异仍按配置漂移阻断。更新不触碰签名密钥、宿主身份和已有注册。
- 已被 API 配置信任的 worker 不能通过从列表中删除来撤销，`check` 会报告冲突。下线 worker 需要先清空其上的环境。

本仓库目前只提供控制面一侧的登记。worker 一侧的密钥生成、身份注册和服务启动尚未提供，状态见[进行中任务](ongoing/firecracker-workers.md)。

信任边界：worker 上只有 host-supervisor 持有特权。按 Sysbox 的设计，它直接读写 Sysbox 状态库，用来在执行前自行核对请求、记录在途动作和持有执行锁，因此 worker 持有该库的连接凭据，被攻破的 worker 可以改写其他环境的 Sysbox 状态。sysfield-match 的数据库、`SYSFIELD_MASTER_KEY` 和 Sysbox issuer 私钥不在 worker 上，相对单机部署这是收紧。部署时让 Sysbox 的 PostgreSQL 只监听管理网络，并让 worker 使用独立于 API 的数据库账号，以便单独吊销和审计。

## 按 worker 选择接入网关

分布式 topology 的入口由支持 placement 的 Sysbox 指定；接入包沿用 Sysbox 返回的完整节点名。

每个 worker 部署独立 `sysfield-access`，使用独立持久身份和控制令牌。在控制面私有环境中设置 `SYSFIELD_GATEWAYS_JSON`，键为 Sysbox Agent ID，值包含唯一 `id`、控制地址 `url`、至少 32 字符的 `control_token`，以及可选 `scoped` 布尔值。VM/scoped 接入设 `scoped=true`，注册和恢复均要求网关声明 destination scope 强制执行。不得把真实令牌提交到仓库或场景 bundle。

配置非空时，下载接入包先读取 `/v1/topologies/{topology}/placement`，选择绑定 Agent 对应网关；缺失、格式错误或未配置的 placement 均拒绝发包。分片父拓扑的 placement 指向 manifest 指定的 gateway fragment。配置为空保留原单网关 `SYSFIELD_WG_URL` 模式。

迁移 `032` 追加 placement 表和租约路由字段，不修改历史 SQL。地址预留与租约的 topology、Agent、gateway ID/URL/endpoint 同事务写入。注销、重置和后台恢复使用租约保存的原网关，不根据当前 placement 猜测。旧租约缺少路由时不释放地址；管理员应保留原网关配置，直到它的待注销租约完成。配置 URL 与租约 URL 不一致时拒绝请求，防止控制令牌被发送到其他地址。网关必须遵守现有 `/v2` 协议；404 不等于注销成功。

## 多节点子网库存

每个运行 worker 同时部署现有 `resource-exporter`，只读访问该 worker 的 Docker 库存。在控制面设置 `SYSFIELD_SUBNET_INVENTORY_URLS` 为全部 worker 库存端点的 JSON 数组，例如 `["http://worker-01:39892/network-subnets","http://worker-02:39892/network-subnets"]`，通过受信任的管理网络访问。新代际分配前取所有来源的已占用 CIDR 并集；任一来源失败、重定向或返回不完整数据，均拒绝分配。默认空配置保留单机 Compose 的 `resource-exporter:39892`；扩容 worker 时必须同时更新来源列表。它补充数据库中保留的代际租约，不替代 Sysbox 的 network lease 和最终准入。
