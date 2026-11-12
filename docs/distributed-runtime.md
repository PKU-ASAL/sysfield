# 分布式检查与清理证据

发布时，每个 manifest fragment 的入口 HCL 都必须声明顶层 check，父文件不能替代子分片检查。未声明 manifest 的普通场景继续要求根 HCL check；Sysbox 负责完整 DAG、资源归属、网络预留和 HCL 语义校验。

分片父拓扑以 `fragment_id/node_name` 展示节点。采用 `contestant_view: entry-only` 时，`contestant_entry_nodes` 必须使用这个完整名称，例如 `entry/entry`；不会按末段节点名模糊匹配或扩大允许网段。

单宿主清理仍要求当前 owning-host receipt 与 topology UID、state serial、Run identity 完整匹配。分布式父 Run 明确带 `coordinator=true`，自身不具有宿主执行权限或宿主签名。

分布式 destroy 完成时，客户端读取公开 `/distributed`，要求其父 Run、key、revision、fence 与期望一致、manifest 中每个 fragment 恰好有一条成功 destroy，以及对应拓扑、Agent、Run 的非空签名证据和 empty cleanup receipt。签名真实性由 Sysbox 在记录子回执前验证；客户端校验完整性和身份绑定，不以父状态 `done` 单独证明释放。

资源释放还要求 cleanup-inspection 无活动操作、未结动作或本地资源，父操作成功，且 `/resource-placements` 明确返回当前拓扑的空数组。缺字段、404、旧 fence、重复/缺失子任务或未知状态均不确认。最终 metadata DELETE 仍由 Sysbox 原子检查；其拒绝会保留平台 cleanup 的重试状态。
