# 观测持久投递与引用登记

更新：2026-10-08。基于单一传感器归档、Loki 和 PostgreSQL，不增加第二套 WAL 或消息队列。

## 文件是投递来源

Tetragon 进程内的过滤 exporter 将已核验归属的事件分批追加到 `campaigns/observations/<topology>/events-*.jsonl`。单批最多 256 条或 1 MiB 输入，100 ms 定时触发刷新，EOF 也刷新；磁盘和归属查询耗时不包含在这个缓冲间隔内。单个大事件仍受 64 MiB 上限约束。每批 Sync 数据并原子发布 manifest 水位后才允许消费，缓冲中的事件不在持久保证范围内。新分段使用递增序号，达到大小上限、重启或重新打开时创建新段。旧 `events.jsonl` 和历史 `events-*.jsonl` 仍可向 Loki 补发；升级时必须停止旧 writer，不能让两版同时操作同一目录。

`cyberfield-obs` 只读挂载 `campaigns`，不再订阅实时流、写入归档或持有 Docker socket。Loki 状态由 `CYBERFIELD_OBS_REPLAY_STATE_DIR` 指定，Compose 使用独立可写目录 `observation-consumers/loki`，按 topology/segment 保存：

- `.loki-offset`：已获 Loki 成功响应的字节位置。
- `.loki-time`：没有源时间戳的旧事件使用的固定补充时间。

已有分段旁的历史 sidecar 只读导入；新检查点和补充时间都写入独立状态目录。这是保留历史证据，不是保留旧采集执行路径。

读取和内存批次有界；未完成的 JSONL 尾行不发送、不确认。源事件时间戳保留，不能用重试时间替代。Loki 网络请求由独立消费者执行，不能阻塞源端归档。有积压且本轮推进时立即进入下一次公平有界扫描；仅空闲或错误时等待。

收到 2xx 后，进度通过临时文件 Sync、rename 和目录 Sync 原子替换。网络失败、非成功响应、进程重启时，从最后确认位置继续。损坏记录或检查点产生错误并保留原始文件，不通过跳过数据让队列“变绿”。

交付语义是 **至少一次**：Loki 已接收但响应丢失、或响应成功后进程在保存进度前退出，会重发相同原文与时间戳；不宣称应用级恰好一次。

Loki 流标签包含 topology、event_type 和 segment，避免旧段补发被新段的流时间窗口挤出。部署关闭 `reject_old_samples`，允许从保留的旧原文重建历史；服务端其他配额/非法数据限制仍生效，拒收会保留检查点并记录错误。分段标签会增加流数量，长期容量与保留策略仍需按比赛规模管理。

持久保证从源端 manifest 确认提交开始。传感器停机、内核或内部订阅队列溢出、归属核验失败和首次提交前崩溃造成的事件不能补发。停止 CyberField 消费者不会停止仍在运行的传感器写入。磁盘耗尽、原文手动删除或底层存储损坏也不由重试机制弥补。新采集文件、时间与检查点应作为一组备份，不得随意改写文件内容。

## observations 引用写入

独立于 Loki 的后台任务每轮扫描非空 topology 目录，通过 `POST /v1/observations/references` 登记。每个请求单独限时，一项失败不阻止后续目录；不使用反复从队首开始的共享超时轮次。已成功的引用仍定期幂等登记，因此数据库恢复到较早版本后也会自动补回，而不被本地完成标记永久屏蔽。

写入凭据为独立 `observations` 服务身份，只有 `observations:write` scope。它保存在专用 `cyberfield-observation-identity` 卷，只有控制面与 obs 挂载；采样器的只读身份卷不能读到该写入凭据。浏览器管理员、普通 Agent、sampler 和任意其他 service token 均不能使用此端点。

客户端只传完整 topology 名，不传 assignment ID、文件路径或原始事件。服务端在数据库内找候选后，根据真实 campaign/team/revision/generation 重新派生全名并严格比较。历史 generation 可登记，未来 generation、未知或歧义归属被拒绝。

新增只追加迁移 `004_observation_references.sql`，对 collector 来源施加唯一约束：

```text
assignment_id + source=tetragon-jsonl + external_ref
```

external_ref 为相对于实例数据根的目录 `campaigns/observations/<topology>`；metadata 包含 topology、generation 和 jsonl-directory 格式，原始事件不会进入 PostgreSQL。occurred_at 表示首次登记时间，具体事件发生时间保留在 JSONL 中。目录引用在分段轮转后不失效，也不依赖宿主绝对路径。

已有 `GET /v1/assignments/{id}/observations` 返回这些引用，保留当前资源鉴权。归档不删除历史引用；归档后失效的队伍 session 仍不可用，管理员可读取历史。

## 备份与恢复语义

备份同时包含两个数据库、`campaigns` 原文及 `source-ownership` 元数据、独立 `observation-consumers` 游标目录、process-exporter 状态卷、Sysbox home 和已配置的两个服务身份。旧部署未配置 observation identity 时，备份明确记录其不存在，不要求先升级才能备份。

如果保留原 Loki 存储，继续使用其确认进度。恢复到空 Loki 时，先停止**新恢复副本**的 `cyberfield-obs`，然后同时清除该副本中两处 `.loki-offset`：

- `observation-consumers/loki/<topology>/` 下的新游标。
- `campaigns/observations/<topology>/` 中归档分段旁的历史 offset sidecar。

两处 `.loki-time`、JSONL 和 manifest 都保留不动，再启动恢复副本的消费者。`progressFile` 在新 offset 缺失时会从归档旁导入历史 offset；只删除新目录中的 offset 会重新导入旧确认位置，无法向空 Loki 完整补发。这里只修改停止中的恢复副本，不能在运行中的只读归档挂载内执行。正常消费者重启不清除进度，也不能在原实例上重置检查点来假装完成恢复演练。

真实恢复套件使用新 project 和新数据根，先停止原栈并归档回收活跃资源，再还原数据。它不复制正在运行的容器内存或让旧活跃租约与生产数据面抢资源。

## 2026-10 持久消费者

新归档使用递增序号分段，并以 `manifest.json` 原子公布每段已提交的字节水位。
写入顺序为 JSONL Sync、manifest 临时文件 Sync、rename、目录 Sync；消费者不读取
水位之后的完整行或半行。崩溃遗留的未公布文件保留，不复用其序号，不自动删除。
每条新记录带稳定 `event_id`，由 topology、分段、字节位置和原始内容派生；它不作为
Prometheus 标签。单 sensor writer 由文件锁保证；没有第二份源 WAL、复制归档或 capture-consumer 游标。

process-exporter 不再订阅第二条 Tetragon 实时流，也不需要 Docker socket。
它读取同一份已提交归档，按 topology 内的序号处理，并把存活进程集合、服务元数据
和消费位置写入同一个 fsync/rename 快照。快照失败时不发布新的内存状态；重启从快照
恢复后继续处理。相同来源记录由已提交位置去重；exec_id 的集合更新可重放。
SLA 请求失败不会视作空配置，不前进游标；消费者出错时 metrics/health 返回 503，
避免把停止消费后的旧存活值继续当成健康读数。

历史随机命名的 JSONL 缺少可信顺序，不用它们重建进程存活。Loki 保留原有历史段
补发能力；新 manifest 段只读取提交水位。升级应停止旧 collector，保存全部旧文件、
Loki 进度和 process-exporter 状态卷，并在新采集已运行后重建赛题环境，使进程起始
事件进入新归档。不要通过字典顺序推断历史 exec/exit 顺序。

严格主体解析只使用事件对象的 `process`，不从 parent、任意嵌套字段中猜 Docker ID
或 PID。sensor 可只读挂载宿主 `/proc` 用于该主体 PID 的 cgroup 解析；exporter
没有此权限。传感器接收前及首次文件提交前的事件仍可能丢失；本方案不承诺传感器
端到端恰好一次，不解决磁盘丢失，也不自动清理证据来满足磁盘配额。

归档 JSONL 总预算默认 8 GiB，通过传给 sensor 的 `CYBERFIELD_OBS_MAX_BYTES` 配置。首次写入时扫描累计所有保留 JSONL 的实际文件长度，
包括旧随机分段与未公布孤儿段；单 writer 运行期间在每次写入前预留最终编码后的
字节数。超过预算拒绝新捕获并明确报错，保留全部既有证据，不删除未确认记录。
失败写入的预留量保守保留至重启重新盘点；运行时不支持外部直接新增或改写 JSONL。
manifest 限 16 MiB，exporter 状态快照限 64 MiB，读取和保存均检查上限；这些元数据
预算独立于 JSONL 总预算。耗尽时需要运维扩容或按证据保留流程迁出历史数据。

sensor 独占归档写权限；消费者以 UID 0 只读挂载 0600 JSONL / 0700 目录，不以全局可读权限暴露观测内容。只有 sensor 持有只读 Docker socket 与宿主 `/proc`；Loki 游标和 exporter 快照分别挂载可写状态。
进程状态按 `(topology, exec_id)` 隔离，跨拓扑重复 exec_id 不会互相覆盖或移除。

sensor 在内部 `:2113/metrics` 提供 capture_available、archive 和提交诊断；`cyberfield-obs` 的 `:39893/metrics` 转发源端结果，源请求失败时报告不可用。真正就绪必须同时满足内部订阅、归档循环和 perf reader 启动成功，不能由 gRPC 默认健康或消费者存活推断。指标使用固定无 ID 标签：capture_available、
archive_bytes、archive_quota_bytes。Prometheus 直接抓取 `tetragon:2113`；源 EOF、写入失败或 sensor 停止会使 availability 为 0 或 scrape 的 up 为 0。仅停止 CyberField 消费者不改变仍在运行的 sensor 捕获状态。独立告警在 process-exporter 仍在线而捕获中断超过两分钟时
触发，因此 exporter 从空闲归档返回健康不再被误当成采集健康；archive 使用超过90%
持续两分钟也会告警。未启用 observe 时 exporter 不在线，不触发该捕获告警。
捕获和 exporter 同时停止仍应由服务可用性监控处理；该告警不代表首次提交前事件可恢复。

PID fallback 还要求传感器主体的 `process.ns.pid.inum` 与
`/host/proc/<pid>/ns/pid` 一致，读取 cgroup 前后均复核该身份。不匹配、缺失或进程已退出
均拒绝 fallback，不通过相同 PID 数字猜测容器。Tetragon v1.0.0 启用
`--enable-process-ns` 提供此字段；直接可验证的主体 Docker ID 仍优先。
这防止跨容器 PID namespace 的数字碰撞；不承诺识别同 namespace 内外部手动迁移 cgroup。

## 捕获延迟与发布确认

批量提交避免每条事件重复进行三次磁盘同步。路由对每条输入共享同一个主体解析结果，
Docker 查询最多 5 秒；短 ID 正缓存必须绑定可信事件 namespace 与 Docker init namespace，最多 10,000 项、5 分钟。权威不存在或无标签负缓存独立限 10,000 项、30 秒；暂时权限、daemon 或超时错误不缓存为“不属于比赛”。完整容器归属按不可变 ID 持久化，相同记录不重复 fsync，冲突不覆盖。传感器自身仍可能丢事件，归档前积压与丢失不能混为一谈。

`cyberfield_observation_committed_events_total` 是本次进程确认提交的事件数；
`cyberfield_observation_last_commit_lag_seconds` 是最后一批可解析源时间到提交时刻的
延迟，非端到端分位数，也不是空闲期间不断更新的积压年龄。两者不带事件或队伍标签。

manifest rename 后、writer 最终目录 fsync 前存在可见窗口。每个消费者读取并验证
manifest 后也必须完成目录 fsync，失败不返回可消费水位。数据文件和 manifest 临时
文件在 rename 前已 Sync，因此消费者自己的同步确认其读到的版本或更新版本已持久。
该协议依赖单 writer、manifest 只追加和水位不回退；只读 Linux bind mount 上的目录
fsync 已实测支持。历史删除/GC 不属于此协议，不得在运行时回退 manifest。

诊断证据与真实回归结果见 [捕获验收记录](../operations/observation-capture-acceptance.md)。

源端构建固定上游 commit、tarball 校验和、运行镜像 digest，并记录集成树与二进制 hash。详细边界见[源端交付契约](2026-10-07-source-delivery-contract.md)。压力验收需如实保留失败阶段和实际丢失，本文不宣称任意负载零丢失。

## Observation alert evidence

`resource-exporter` serves static `/observation-config` without database or Docker
reads during the request. `cyberfield_observation_expected` is derived by the
instance CLI from the selected `observe` profile, not from another observer's
health. Direct Compose invocations must provide `CYBERFIELD_OBSERVATION_EXPECTED`
explicitly (default false). Failure of this expectation endpoint has its own
2-minute alert; it cannot silently disable monitoring when both consumers stop.

Replay `/replay-metrics` separates committed pending bytes/files, continuous
`pending_since_timestamp_seconds`, last successful durable cursor advancement
(`last_success_timestamp_seconds`) and `last_scan_timestamp_seconds`. A healthy
scan sets `diagnostics_available=1`; read errors, invalid offsets, corrupt
manifests or truncated committed files set it to 0 while retaining prior gauges.
Uncommitted tails and unpublished numbered segments do not count as pending.
These in-memory diagnostics reset on consumer restart; journal and checkpoints
remain authoritative. No progress timestamps imply a completed snapshot.

`CyberFieldObservationCaptureUnavailable` and
`CyberFieldObservationReplayUnavailable` fire after two minutes when observation
is expected, independently of process-exporter availability.
`CyberFieldObservationExpectationUnavailable` identifies a missing expectation
scrape or metric. `CyberFieldObservationReplayBacklog` requires continuous backlog
age greater than 300 seconds, then another five minutes of sustained condition
(approximately ten minutes plus scrape/evaluation delay). Successful partial
batches do not reset that age. Clearing the committed backlog resets it.

Commit-lag alerts require recent committed events as well as high last-commit
latency; a stale last sample during idle time is not new delay evidence. This
condition does not prove the sensor can never stall with no new commits; source
availability and loss alerts remain independent. Failure injection belongs only
in labelled isolated test stacks, never the running competition instance.
