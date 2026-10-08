# 持久操作诊断

resource-exporter 在已有内部监听器提供 `GET /runtime-metrics`，Prometheus
以 `runtime-operations` job 每 15 秒抓取。端口不发布到宿主机；不要通过公网
反向代理暴露此接口。该接口只查 PostgreSQL，不调用 Docker 或 Sysbox，不随
资源用量采集等待上游。查询上下文最多 5 秒，抓取超时 6 秒。

指标只有固定的 `intent`、`status` 标签，不包含 campaign、team、assignment、
topology、operation key、输入或错误文本。五种 intent 和九种未完成 status 的
空组合明确输出零值，共 180 条序列；Prometheus 自身添加 job/instance 标签。

| 指标 | 含义 |
| --- | --- |
| `cyberfield_runtime_operations` | 仍占有拓扑的 journal 行数，按 intent/status 聚合 |
| `cyberfield_runtime_oldest_age_seconds` | 该组最早操作自创建以来的秒数；空组为零 |
| `cyberfield_runtime_error_operations` | 存在 last_error 的未完成行数，包含正常的 provider_pending 等等待诊断 |
| `cyberfield_runtime_backoff_operations` | 可重试状态中有诊断、且 next_attempt_at 仍在未来的行数 |

这些均为当前快照 gauge，**不是累计错误次数或重试次数**。journal 的 attempts
同时包含状态转换，不能当作 retry counter。最老操作年龄包括重试、等待和暂停，
不能解释成单次 Sysbox 请求延迟，也不能由它推算吞吐或 P99。

查询条件与现有 unfinished-topology 部分索引一致，只聚合未释放所有权的行，
不扫描已完成历史作为输入。`succeeded` 和 `handed_off` 不计入积压；`failed`、
`apply_failed`、`blocked` 仍占有拓扑，必须计入。大量真正未完成操作仍会增加
查询成本；5 秒超时会明确失败，避免无限占用抓取请求。

数据库不可达、超时、迁移未完成或未知枚举值时返回 HTTP 503，不输出伪造零值，
Prometheus 的 `up{job="runtime-operations"}` 变为零。旧序列暂时消失不能说明
积压已清空，必须结合 availability 告警判断。

## 告警处理

`deploy/config/prometheus/runtime-alerts.yml` 已配置三类 runtime warning，以及采集
提交延迟、Loki 重放积压和配额告警：

- 诊断不可用持续 2 分钟：检查 exporter 日志、数据库连接和 schema。先恢复可信
  观测，再判断资源是否为空。
- 失败/阻塞所有权持续 5 分钟：定位 journal 中对应的操作，查看控制器日志和
  Sysbox 的原始 run。失败 Apply 的显式 reset/新业务意图才允许交给清理；不要
  手工改 generation、删除 journal 行或强删 metadata 来消除告警。
- 操作年龄超过 15 分钟并持续 10 分钟：核对固定 Apply deadline、场景允许的
  readiness 时间、provider 连通性、controller 是否推进及 backoff 行数。
  此阈值是初始运维值，应按真实场景预算调整，不是生产容量承诺。

- `cyberfield_observation_last_commit_lag_seconds` 超过 30 秒持续 2 分钟：检查
  sensor 磁盘、归档写入和固定丢失计数器。
- `cyberfield_observation_replay_pending_bytes` 持续非零，由 `pending_since_timestamp_seconds`
  记录首次积压时刻；年龄超过 5 分钟后再持续 5 分钟才告警（约 10 分钟加采样延迟）。
  部分重放成功不会重置积压年龄。检查 Loki 限流/可用性和
  `observation-consumers/loki` 游标；不要删除 checkpoint。
- `cyberfield_observation_archive_bytes / cyberfield_observation_archive_quota_bytes`
  超过 90% 持续 2 分钟：按保留流程扩容或迁移证据，归档不会自动删除。

规则会在 Prometheus 的 Alerts 页面显示；本仓库未凭空添加外部通知接收人。
如果需要通知，使用部署现有的 Alertmanager 接入流程。单控制器、单 Sysbox API
约束不因新增指标改变。旧规则缺失或未挂载会使 Prometheus 配置加载失败，部署时
同时更新配置与 Compose 的规则文件挂载。

## Tetragon 采集丢失

启用 `observe` profile 时，Tetragon 的 `--metrics-server=:2112` 提供内部指标，
Prometheus 每 15 秒通过 `tetragon:2112` 抓取，超时为 5 秒；不发布宿主端口。
抓取配置只保留下列三个固定计数器，不采集按进程、binary 或宿主负载划分的
高基数指标。Prometheus 的 job/instance 标签用于区分采集目标。

| 计数器 | 丢失阶段 |
| --- | --- |
| `tetragon_ringbuf_perf_event_lost_total` | 内核 perf buffer → 用户态读取 |
| `tetragon_ringbuf_queue_lost_total` | ring reader → sensor handler 队列 |
| `tetragon_notify_overflowed_events_total` | 每个 gRPC listener 的有界事件队列 |

三个告警均使用 `increase(counter[5m]) > 0`，没有额外等待窗口：新丢失已实际
发生，需要调查。稳定的历史非零计数不会持续告警；counter reset 本身不视为
新丢失。规则无法检测首次抓取之前或两次抓取之间进程退出所丢失的全部历史，
也不能把累计值关联到某个具体业务事件。零新增计数不等于端到端完整性证明。

Prometheus 在基础栈中也会启动，Tetragon 则是可选服务。因此这里不为 Tetragon
的 `up=0` 或 absent 添加无条件 availability 告警：禁用 `observe` 时，该 scrape
目标不可达是预期状态。启用观测后，运维必须检查 Targets 中该 job 的 `up=1`；
服务不可达时，不能因为丢失告警消失就认定采集正常。

真实诊断曾记录内核 `lost=0`、但 `notify_overflowed_events_total=32459`，证明
两个阶段需要分别观测。该诊断的独立 marker 流及归档均完整，不能据此认定
此前某个缺失事件必然由 listener 溢出导致。定位新故障时先保留计数器前后值，
再比较单次受控 marker 在独立原始流和归档中的事件；只保存该 marker 的数据，
不要归档整个宿主事件流。重复发射不能证明第一次发射未丢失。

部署为每 CPU perf buffer 配置 1 MiB、每 listener 队列配置 65,536 个元素，
用于吸收已观察到的短时峰值。这些容量有界；队列还会持有事件对象，不能把
指针数组大小当成全部内存成本，也不构成零丢失保证。出现持续 listener 溢出
应检查消费者读流、路由和持久化吞吐（包括逐事件 fsync），不要持续盲增缓冲。

## 观测期望与未知诊断

是否启用 observe 来自实例 profile，由 resource-exporter 的独立
`/observation-config` 暴露 `cyberfield_observation_expected`，不依赖观测消费者
在线。采集器、replay 和 process-exporter 同时停止仍会产生 availability 告警；
未启用 observe 的实例不会因此误报。配置诊断端点本身不可用也有独立告警。

`cyberfield_observation_replay_diagnostics_available=0` 表示目录、manifest、
文件或游标无法可信读取；保留的积压数值不是当前完整快照，不能当作零积压。
单纯 Loki 投递失败不会抹掉有效的归档扫描结果。指标只含固定名称，不含队伍、
事件 ID 或错误字符串标签。真实故障验收与模拟时间规则用例见
[观测告警验收](observation-alert-acceptance.md)。
