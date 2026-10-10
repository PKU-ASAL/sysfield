# 观测交付与恢复

交付从 Tetragon 的规范归档提交开始。归档中的有序 JSONL 和 manifest 是重放来源；Loki、数据库引用与进程指标是下游消费结果，不反过来定义事件是否已被源端捕获。源端约束见[观测源](../../architecture.md)。

## Loki 与进程消费者

`cyberfield-obs` 从只读 manifest 读取已提交水位，Loki 游标保存在 `observation-consumers/loki`。已确认 chunk 才前移游标；超时或失败保留原位置重试。流标签包含拓扑、事件类型与 segment，以允许历史段补发。历史 sidecar 进度可只读导入，不启动第二条实时采集路径。

process-exporter 同样只读归档，把进程集合与游标原子保存到专用状态卷。它恢复后从同一快照继续，不把“消费者在线”误当成源捕获健康。诊断读取失败必须报告未知，不把旧的积压/存活值当成当前零值。

## 归属与授权

控制面只登记相对实例数据根的 `campaigns/observations/<topology>` 目录引用，不把原始事件写入 PostgreSQL。登记时从可信的 Campaign、Match/Seat、Assignment 与 generation 重新推导归属；未知或歧义的目录不能按调用者给出的路径注册。蓝席观测查询和导出每次都重新授权目标 generation；红席无观测读取能力。

在线查询从 Loki 返回有界分页，游标绑定目标、代次和过滤条件，遇到读取失败不能显示成空列表。规范归档导出独立于 Loki，首次请求固定 manifest 前缀；每个完整 checkpoint 只确认该 chunk，`complete=true` 才确认整个快照。续传不能使用调用者自选路径。协议分别见[查询分页](../../operations.md)与[归档导出](../../operations.md)。

## 备份与恢复

同一次离线备份必须包含两个数据库、Sysbox home、`campaigns` 归档和 ownership 元数据、`observation-consumers`、process-exporter 状态卷以及已配置的服务身份。只恢复数据库或只恢复较新的游标都不是一致快照。正常重启保留生产游标；不要为测试在生产实例清除进度。

仅当**独立恢复副本**使用空 Loki 时，在消费者停止后处理该副本的 Loki 进度与历史归档旁 `.loki-offset`，同时保留归档、manifest 与 `.loki-time`，再启动消费者补投。原实例不执行此清理。完整维护步骤见[状态与恢复](../../operations.md)。

历史延迟、补发、容量与故障注入结果保留在[验收记录](../acceptance)和[机器证据](../evidence)。源端提交前的丢失不由消费者重放补齐。
