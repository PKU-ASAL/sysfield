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

`deploy/config/prometheus/runtime-alerts.yml` 已配置三类 warning：

- 诊断不可用持续 2 分钟：检查 exporter 日志、数据库连接和 schema。先恢复可信
  观测，再判断资源是否为空。
- 失败/阻塞所有权持续 5 分钟：定位 journal 中对应的操作，查看控制器日志和
  Sysbox 的原始 run。失败 Apply 的显式 reset/新业务意图才允许交给清理；不要
  手工改 generation、删除 journal 行或强删 metadata 来消除告警。
- 操作年龄超过 15 分钟并持续 10 分钟：核对固定 Apply deadline、场景允许的
  readiness 时间、provider 连通性、controller 是否推进及 backoff 行数。
  此阈值是初始运维值，应按真实场景预算调整，不是生产容量承诺。

规则会在 Prometheus 的 Alerts 页面显示；本仓库未凭空添加外部通知接收人。
如果需要通知，使用部署现有的 Alertmanager 接入流程。单控制器、单 Sysbox API
约束不因新增指标改变。旧规则缺失或未挂载会使 Prometheus 配置加载失败，部署时
同时更新配置与 Compose 的规则文件挂载。
