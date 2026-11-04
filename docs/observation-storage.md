# 观测存储与维护

本文负责磁盘准备、健康判断及本地封存/压缩。读取授权与证据契约见[架构](architecture.md#观测归档)，操作与下载见[运维指南](operations.md#观测查询与导出)。

## 当前边界

| 能力 | 当前状态 |
| --- | --- |
| 规范写入 | 固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer |
| 封存 | 源周期处理已关闭段，生成摘要侧车，保留 manifest 身份 |
| 本地压缩 | 可选 `archive-worker`；产生压缩副本，保留原始 JSONL |
| 压缩读取 | 可显式启用已验证的本地表示，逻辑 offset 和导出 checkpoint 不变 |
| 健康展示 | 管理端已有 source、容量、封存与压缩状态；不代表零丢失 |
| 远端保全、自动回收 | 尚未实现；接口或队列表字段不等于已启用服务 |

## 观测磁盘安全门槛

默认启用 observe 前，必须将专用持久文件系统直接挂载到 `${CYBERFIELD_DATA_DIR}/campaigns`，且在宿主 mountinfo 中表现为精确挂载点。设备须不同于系统根设备、可写，并且不是 tmpfs、ramfs 或 overlay。普通目录、同系统盘 bind mount 和容器内挂载本身都不能证明独立存储。

运维确认实例归属与挂载后，在挂载根创建 `.cyberfield-observation-volume`，内容与 `CYBERFIELD_OBS_VOLUME_ID` 一致。卷标不是密码，传感器不会自动创建它。已有证据的路径必须先停止写入、备份、迁移并校验，不能直接用空挂载覆盖。

源启动时核验挂载、设备、可写性和卷标。后台容量快照每 5 秒复核，超过 15 秒失去新证据则 readiness 失败；队列回调不做磁盘 I/O。采样存在检测窗口，不是跨系统原子保证。

## 配额与健康

默认值以 [`.env.example`](../.env.example) 和 [Compose](../deploy/compose.yaml) 为准：

| 配置 | 当前默认值 | 含义 |
| --- | --- | --- |
| `CYBERFIELD_OBS_MAX_BYTES` | 8 GiB | 累计 JSONL 配额，不是磁盘大小 |
| `CYBERFIELD_OBS_MIN_FREE_BYTES` | 128 MiB | 剩余空间/配额告警阈值，不触发自动删除 |
| `CYBERFIELD_ARCHIVE_WORK_MAX_BYTES` | 8 GiB | 压缩维护目录预算，包含已发布副本及 staging |
| `CYBERFIELD_OBS_COMPRESSED_ROOT` | 空 | 默认从原始 JSONL 读取 |

低于阈值但仍可写时报告 `archive_near_capacity`；挂载失效、只读、配额/空间耗尽时停止源并保留证据。大盘不自动放宽 JSONL 配额；压缩增加副本，也不会释放源配额。

源内部 `:2113/health` 和 `/metrics` 提供 readiness、reason、容量快照及丢失计数。源不可达、容量过期和 perf reader 未就绪都不能报告 ready。消费者存活、Loki 有数据或压缩队列为空不能证明采集完整。

容量按实测峰值增长率、需要容忍的故障时长、staging 与安全余量规划。早期材料中的 24h/48h/180d 是研究目标，不是当前保留保证。历史丢失不会因源恢复而自动补齐，须保留实际 loss counters 与故障证据。

## 封存与完整性

只有规范源持有归档独占权。源对已关闭段生成 `seal-<sequence>.json`，记录逻辑长度、事件数和 SHA-256；活动段跳过。失败时保留源并重试，不能外部改写 manifest、段文件或游标。

封存不改变事件 ID、sequence 或旧快照字节前缀。封存段完整读取校验摘要；未封存段按 committed watermark 读取，没有额外全段摘要保证。摘要侧车不是抵御恶意磁盘写入者的签名。

## 本地压缩维护进程

Compose 服务名为 `archive-worker`，兼容程序入口为 `cyberfield-archive`。`archive` profile 默认关闭；开启前核对数据库迁移、后端镜像和包含规范源集成的 Tetragon 镜像。在同一实例的 `.env` 中设置 `PROFILES=access observe archive` 后，明确启动/更新压缩服务：

```sh
make config-check
make deploy SERVICE=archive-worker
```

默认 `make deploy` 只更新 `api gateway web`，不会启动该 worker。此操作使用实例解析器确认 project/数据根，不能创建第二个维护实例。后端或源镜像升级先遵循[发布流程](operations.md#应用入口与发布范围)。

worker 只读访问 `campaigns`，在 `observation-consumers/archive/<topology>` 写独立压缩数据与索引。先校验源 manifest、seal 和摘要，再登记持久任务；每段以独立 zstd frame 保存，索引绑定逻辑/物理偏移及校验信息。源 JSONL、seal 与 manifest 始终保留。

维护队列领取使用租约 token，只有有效 claim 能原子登记表示、推进 `sealed → compressed` 并完成任务。崩溃后重试会重新校验已有文件；数据库不可用不阻塞源写入，任务存在也不证明副本有效。

每实例只运行一个本地压缩 worker，输出目录有独占锁。失败临时文件只在受管范围内清理；未知文件、已发布副本和源证据保留。损坏副本必须调查，不能通过删除原件或清空维护目录“恢复健康”。单段校验和慢 I/O 可能超过名义扫描时限，容量及性能需单独验收。

## 启用已验证压缩读取

确认维护目录中的有效副本后，可设置 `CYBERFIELD_OBS_COMPRESSED_ROOT=/data/archive`，更新 `gateway`、`observation-consumer` 和 `process-exporter`；这些消费者只读挂载维护目录。Tetragon 不加载压缩依赖。

- 索引尚未发布时，继续从 canonical JSONL 读取。
- 索引已发布而数据缺失、截断或摘要不匹配时，显式报错，不静默降级成成功或空数据。
- 规范 manifest 仍限定 committed prefix；导出授权、事件 ID、逻辑 offset 和 checkpoint 均不改变。
- ZIP 从有效压缩表示重建时仍保留原 JSONL 条目名及摘要。Loki 还依赖源文件元数据；启用压缩读取不授权删除源。
- 不能为验证重置生产 cursor。性能与恢复演练使用隔离副本和一次性数据库。

## 备份与未来工作

完整备份包含源归档、ownership、seal、两个消费者状态、维护目录及数据库，见[备份与恢复](operations.md#备份与恢复)。远端对象存储当前只有端口与测试替身，没有 S3 适配器、自动上传或 local reclamation。

未来能力及验收条件统一见[存储路线图](roadmap/storage-model.md)，源构建和已知覆盖边界见 [Tetragon 集成](../integrations/tetragon/README.md)。
