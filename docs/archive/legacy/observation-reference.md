# 观测归档与交付

固定版本的 Tetragon 集成是 `campaigns/observations` 的唯一 writer。它从 `integrations/tetragon` 的钉选上游源码构建，内嵌规范 `observationsource` 与 `observationarchive`；不另建 WAL、sidecar 实时采集或 Sysbox 采集路径。部署用镜像 digest 和构建记录确认身份。

## 归属与提交

归档 listener 使用有界、不可变的异步 Docker 身份快照，在队列前排除已确认无关容器。未知、过期、共享 namespace、host PID 和瞬时查询失败仍需最终归属判断；短 Docker ID 必须结合完整 ID 与 Docker init namespace 核验。使用 protobuf 的 `process.ns.pid.inum`，不在入队路径做 Docker/`/proc` I/O。未分类 host 负载不得落入比赛归档。

单 writer 按拓扑写有序 JSONL 分段。数据和目录同步、manifest 水位发布完成后才允许消费者读取；缓冲中的事件不在持久保证范围内。归档有容量和单记录上限，耗尽时保留证据并停止新捕获，不自动删除历史。源健康要求实际 perf reader、订阅与 writer 均已就绪。传感器停机、内核/订阅溢出和提交前错误都可能丢事件；消费端恢复不能补回这些事件。

## 消费者与引用

`cyberfield-obs` 和 process-exporter 只读已提交 manifest。前者投递 Loki、登记数据库引用，游标在 `observation-consumers/loki`；后者把进程集合与游标原子保存到专用状态卷。历史 sidecar 进度仅只读导入，不重启旧采集路径。消费者目录同步和状态写入失败应报告未知，不以旧数值或空列表假装健康。

数据库只记录相对实例数据根的拓扑归档目录引用，不存原始事件。登记时从可信 Campaign、Match/Seat、Assignment 与 generation 重派生归属，不能信任调用者给出的路径或拓扑身份。蓝席可以查询或导出本 Match 已授权 generation；红席没有观测读取能力。每次查询和导出 chunk 都重新授权。

## 备份与交付边界

同一次离线快照保存两个数据库、Sysbox home、`campaigns` 归档与 ownership、Loki 游标、process-exporter 状态和已配置的服务身份。正常重启保留游标；不能为了演练清除生产进度。独立恢复副本使用空 Loki 时，按[状态与恢复](../../operations.md)处理该副本的游标与历史 `.loki-offset`，保留 JSONL、manifest 和 `.loki-time`。

在线 Loki 查询和规范归档导出的客户端协议见[观测操作](../../operations.md)。历史设计、压力试验与失败阶段留在[归档](../README.md)；任何“消费者停机后补读成功”都不构成任意负载零丢失证明。
