# 观测源与规范归档

固定版本 Tetragon 集成是 `campaigns/observations` 的唯一 writer。构建从 `integrations/tetragon` 的固定上游源码与校验和生成传感器镜像，内嵌仓库中的 `observationsource` 和 `observationarchive` 规范实现；不增加另一份 WAL、sidecar 实时捕获或 Sysbox 内部采集路径。部署以镜像 digest 和构建记录核对版本。

## 归属与队列

事件先经过有界、不可变的异步 Docker 身份快照：已确认无关的容器在入队前排除。未知、过期、共享 namespace、host PID 和瞬时查询失败保留最终归属判断；短 Docker ID 不是独立证据，必须匹配已验证完整 ID 与 Docker init namespace。使用 protobuf 的 `process.ns.pid.inum`，不在队列路径访问 Docker 或 `/proc`。存储前仍核对可信主体归属，不把未分类 host 负载写进比赛归档。

## 提交与容量

一个 writer 持有归档锁，按拓扑写入有序 JSONL 分段。数据同步并发布 manifest 水位后，消费者才能读取；水位之前的缓冲事件不是持久交付。manifest 包含已提交段与字节边界，消费前需完成目录同步。归档容量和单记录大小都有明确上限，磁盘压力应停止新捕获并保留已有证据，不能自动删历史。

源健康必须包含真实 perf reader 就绪、内部订阅与 writer 可用，不能只因 HTTP/消费者在线就宣称采集正常。传感器停机、内核/订阅队列溢出、归档提交前的写入失败可能丢事件；Loki 消费者停机后的补读只证明**已提交归档**可重放。压力报告必须保留失败阶段、实际到达率与丢失计数，不能宣称任意负载零丢失。

## 只读消费者

`cyberfield-obs` 与 process-exporter 只读挂载同一规范归档。前者把已提交记录投递 Loki 并登记数据库引用；后者从 exec/exit 更新进程状态。消费者不持有归档写权限。各自游标与恢复边界见[观测交付](../../architecture.md)，部署和报警见[运行指南](../../operations.md)。

历史实现与实机容量边界保留在[原设计](../design/2026-10-07-source-delivery-contract.md)、[源端验收](../acceptance/source-delivery-acceptance.md)与[证据目录](../evidence)。
