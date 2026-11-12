# 多节点子网库存

每个运行 worker 同时部署现有 `resource-exporter`，只读访问该 worker 的 Docker 库存。在控制面设置 `SYSFIELD_SUBNET_INVENTORY_URLS` 为全部 worker 库存端点的 JSON 数组，例如 `["http://worker-01:39892/network-subnets","http://worker-02:39892/network-subnets"]`，通过受信任的管理网络访问。新代际分配前取所有来源的已占用 CIDR 并集；任一来源失败、重定向或返回不完整数据，均拒绝分配。默认空配置保留单机 Compose 的 `resource-exporter:39892`；扩容 worker 时必须同时更新来源列表。它补充数据库中保留的代际租约，不替代 Sysbox 的 network lease 和最终准入。
