---
title: 观测与归档
description: 观测事件如何被采集、授权、存储、封存与读取，以及磁盘与配额的安全门槛。
---

# 观测与归档

本页讲观测归档的模型和约束。导出证据的操作见[观测证据导出](../guides/observation-evidence.md)，检测服务见[检测服务](detection.md)。

## 观测归档

固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer。观测源将事件写入有序 JSONL、manifest 和 segment；消费者只读取已提交前缀。Loki 游标和进程状态保存在 `observation-consumers/loki`。

观测查询是在线视图，规范导出独立于 Loki。导出冻结 manifest 前缀，续传绑定 segment 和字节偏移；完整 checkpoint 才确认 chunk，`complete=true` 才表示快照完成。每个查询和导出 chunk 都重新授权。

已归档比赛的完整取证包由管理员在 `assignment_cleanup=complete` 后提交后台任务生成。任务校验每个 generation 的规范观测，再封装原始 manifest、已提交 segment 和比赛数据库快照；ZIP manifest 记录条目摘要，整包另有 SHA-256。下载凭据只对应单个已完成任务，HTTP Range 支持续传。

蓝队只能访问其 Match 授权的观测租户；不同 Adversarial 配对使用不同租户。管理员 Grafana 视图可以按比赛和 Match 查看全部环境。Grafana 数据源授予整个 Match 租户，不能用默认 LogQL 过滤代替授权。Grafana 当前仅对平台管理员开放，所有非管理员（包括蓝队和既有 cookie）均拒绝；蓝队使用精确 Assignment 授权的观测工作区。管理员在 Grafana 内仍是 Viewer，通过 viewers_can_edit 开放 Explore；网关只允许读取及同源原生查询 POST，拒绝持久写操作。退休历史不因重导入而删除。

赛题移除后，选手不能再读取或导出其环境观测，已签发的观测凭据也会失效。退休记录及观测保留给管理员用于诊断、审计和归档；相同赛题重导入后使用新的 Assignment 与运行身份。

本文负责观测授权、磁盘准备、健康判断、本地封存/压缩，以及日志与取证导出；操作与下载见[运维指南](../guides/observation-evidence.md#观测查询与导出)。

## 当前边界

独立消费者可请求 `Prefer: sysfield-incremental`。完成页返回 `resume_cursor`，
作为下一轮 `cursor` 使用。读取端校验旧 manifest 前缀后扩展到新提交边界，
每页重新授权。gateway 和 worker reader 均须支持此协议；旧 reader 显式拒绝扩展。
缺失或截断 checkpoint 时消费者不得推进。检测消费见[独立告警服务](detection.md)。

导出游标的签名密钥由 `SYSFIELD_MASTER_KEY` 派生（`HMAC-SHA256(主密钥, "sysfield-gateway-cursor-v1")`），不再是每次进程启动随机生成：
gateway 重启后，重启前签发的 `next_cursor` 和 `resume_cursor` 仍然有效，独立消费者保存的断点不会因为重启而作废。
`SYSFIELD_MASTER_KEY` 缺失或短于 32 字节时 gateway 拒绝启动，不会退回随机密钥。**轮换主密钥会让在途游标失效。**
gateway 对无法验签的游标（格式损坏，或由另一把密钥签发）返回 `410 Gone`，体为 `{"error":"cursor_expired"}`：消费者没有做错，
应丢弃保存的断点并从头读取（读取端按事件 ID 加内容摘要去重，重读不会重复计数）。游标验签通过但不属于本次请求的
assignment、拓扑或 generation 仍是 `400 invalid or mismatched export cursor`，这是调用方的错误，不能被当作过期吞掉。
选手和管理员翻页用的观测页游标使用同一把密钥，因此同样跨重启有效；它们的失败状态码不变。

| 能力 | 当前状态 |
| --- | --- |
| 规范写入 | 固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer |
| 封存 | 源周期处理已关闭段，生成摘要侧车，保留 manifest 身份 |
| 本地压缩 | 可选 `archive-worker`；产生压缩副本，保留原始 JSONL |
| 压缩读取 | 可显式启用已验证的本地表示，逻辑 offset 和导出 checkpoint 不变 |
| 健康展示 | 管理端已有 source、容量、封存与压缩状态；不代表零丢失；多宿主时只反映控制面本机 |
| 多宿主读取 | 归档留在产生它的 worker；控制面 `gateway` 授权后经链路令牌联合读取各 worker 的只读服务，见[跨 worker 观测](workers-and-placement.md#跨-worker-观测)；已归档比赛的取证包仍只读本机 |
| 远端保全、自动回收 | 尚未实现；接口或队列表字段不等于已启用服务 |

## 观测磁盘安全门槛

默认启用 observe 前，必须将专用持久文件系统直接挂载到 `${SYSFIELD_DATA_DIR}/campaigns`，且在宿主 mountinfo 中表现为精确挂载点。设备须不同于系统根设备、可写，并且不是 tmpfs、ramfs 或 overlay。普通目录、同系统盘 bind mount 和容器内挂载本身都不能证明独立存储。

运维确认实例归属与挂载后，在挂载根创建 `.sysfield-observation-volume`，内容与 `SYSFIELD_OBS_VOLUME_ID` 一致。卷标不是密码，传感器不会自动创建它。已有证据的路径必须先停止写入、备份、迁移并校验，不能直接用空挂载覆盖。

源启动时核验挂载、设备、可写性和卷标。后台容量快照每 5 秒复核，超过 15 秒失去新证据则 readiness 失败；队列回调不做磁盘 I/O。采样存在检测窗口，不是跨系统原子保证。

## 配额与健康

实例默认启用 `access observe`。统一部署入口从实际 profile 推导 `SYSFIELD_OBSERVATION_EXPECTED` 并传给 API，不以采集源暂时不可达推断“未启用”。健康接口返回 `enabled=false` 时管理页显示“本实例未启用观测采集”并停止轮询；已启用但查询失败返回 503，页面保留最后成功时间和数据，允许重试；正常响应展示源 readiness、容量和维护状态。源 `source_ready=false` 与查询失败不同，仍显示实际原因，不伪装成未启用。

默认值以 [`.env.example`](../../.env.example) 和 [Compose](../../deploy/compose.yaml) 为准：

| 配置 | 当前默认值 | 含义 |
| --- | --- | --- |
| `SYSFIELD_OBS_MAX_BYTES` | 8 GiB | 累计 JSONL 配额，不是磁盘大小 |
| `SYSFIELD_OBS_MIN_FREE_BYTES` | 128 MiB | 剩余空间/配额告警阈值，不触发自动删除 |
| `SYSFIELD_ARCHIVE_WORK_MAX_BYTES` | 8 GiB | 压缩维护目录预算，包含已发布副本及 staging |
| `SYSFIELD_OBS_COMPRESSED_ROOT` | 空 | 默认从原始 JSONL 读取 |

低于阈值但仍可写时报告 `archive_near_capacity`；挂载失效、只读、配额/空间耗尽时停止源并保留证据。大盘不自动放宽 JSONL 配额；压缩增加副本，也不会释放源配额。

源内部 `:2113/health` 和 `/metrics` 提供 readiness、reason、容量快照及丢失计数。源不可达、容量过期和 perf reader 未就绪都不能报告 ready。消费者存活、Loki 有数据或压缩队列为空不能证明采集完整。

容量按实测峰值增长率、需要容忍的故障时长、staging 与安全余量规划。早期材料中的 24h/48h/180d 是研究目标，不是当前保留保证。历史丢失不会因源恢复而自动补齐，须保留实际 loss counters 与故障证据。

## 封存与完整性

只有规范源持有归档独占权。源对已关闭段生成 `seal-<sequence>.json`，记录逻辑长度、事件数和 SHA-256；活动段跳过。失败时保留源并重试，不能外部改写 manifest、段文件或游标。

封存不改变事件 ID、sequence 或旧快照字节前缀。封存段完整读取校验摘要；未封存段按 committed watermark 读取，没有额外全段摘要保证。摘要侧车不是抵御恶意磁盘写入者的签名。

## 本地压缩维护进程

Compose 服务名为 `archive-worker`，兼容程序入口为 `sysfield-archive-worker`。`archive` profile 默认关闭；开启前核对数据库迁移、后端镜像和包含规范源集成的 Tetragon 镜像。在同一实例的 `.env` 中设置 `PROFILES=access observe archive` 后，明确启动/更新压缩服务：

```sh
make config-check
make deploy SERVICE=archive-worker
```

默认 `make deploy` 只更新 `api gateway web`，不会启动该 worker。此操作使用实例解析器确认 project/数据根，不能创建第二个维护实例。后端或源镜像升级先遵循[发布流程](../guides/web-entrance.md#独立域名与应用入口)。

worker 只读访问 `campaigns`，在 `observation-consumers/archive/<topology>` 写独立压缩数据与索引。先校验源 manifest、seal 和摘要，再登记持久任务；每段以独立 zstd frame 保存，索引绑定逻辑/物理偏移及校验信息。源 JSONL、seal 与 manifest 始终保留。

维护队列领取使用租约 token，只有有效 claim 能原子登记表示、推进 `sealed → compressed` 并完成任务。崩溃后重试会重新校验已有文件；数据库不可用不阻塞源写入，任务存在也不证明副本有效。

每实例只运行一个本地压缩 worker，输出目录有独占锁。失败临时文件只在受管范围内清理；未知文件、已发布副本和源证据保留。损坏副本必须调查，不能通过删除原件或清空维护目录“恢复健康”。单段校验和慢 I/O 可能超过名义扫描时限，容量及性能需单独验收。

## 启用已验证压缩读取

确认维护目录中的有效副本后，可设置 `SYSFIELD_OBS_COMPRESSED_ROOT=/data/archive`，更新 `gateway`、`observation-consumer` 和 `process-exporter`；这些消费者只读挂载维护目录。Tetragon 不加载压缩依赖。

- 索引尚未发布时，继续从 canonical JSONL 读取。
- 索引已发布而数据缺失、截断或摘要不匹配时，显式报错，不静默降级成成功或空数据。
- 规范 manifest 仍限定 committed prefix；导出授权、事件 ID、逻辑 offset 和 checkpoint 均不改变。
- ZIP 从有效压缩表示重建时仍保留原 JSONL 条目名及摘要。Loki 还依赖源文件元数据；启用压缩读取不授权删除源。
- 不能为验证重置生产 cursor。性能与恢复演练使用隔离副本和一次性数据库。
