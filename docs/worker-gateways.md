# 按 worker 选择接入网关

分布式 topology 的入口由支持 placement 的 Sysbox 指定；接入包沿用 Sysbox 返回的完整节点名。

每个 worker 部署独立 `sysfield-access`，使用独立持久身份和控制令牌。在控制面私有环境中设置 `SYSFIELD_GATEWAYS_JSON`，键为 Sysbox Agent ID，值包含唯一 `id`、控制地址 `url`、至少 32 字符的 `control_token`，以及可选 `scoped` 布尔值。VM/scoped 接入设 `scoped=true`，注册和恢复均要求网关声明 destination scope 强制执行。不得把真实令牌提交到仓库或场景 bundle。

配置非空时，下载接入包先读取 `/v1/topologies/{topology}/placement`，选择绑定 Agent 对应网关；缺失、格式错误或未配置的 placement 均拒绝发包。分片父拓扑的 placement 指向 manifest 指定的 gateway fragment。配置为空保留原单网关 `SYSFIELD_WG_URL` 模式。

迁移 `032` 追加 placement 表和租约路由字段，不修改历史 SQL。地址预留与租约的 topology、Agent、gateway ID/URL/endpoint 同事务写入。注销、重置和后台恢复使用租约保存的原网关，不根据当前 placement 猜测。旧租约缺少路由时不释放地址；管理员应保留原网关配置，直到它的待注销租约完成。配置 URL 与租约 URL 不一致时拒绝请求，防止控制令牌被发送到其他地址。网关必须遵守现有 `/v2` 协议；404 不等于注销成功。
