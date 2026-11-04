# 2026-10-16 观测实施与验收记录

> 从旧运维指南移入。下文主机状态和验证结论仅对应记录日期，不代表当前环境。

## 整体验收状态（2026-10-16）

累计改动已完成代码 review、API/数据库/浏览器和 disposable PostgreSQL 验证。管理员概况页新增观测健康卡片，显示 source readiness/reason、freshness、归档占用/配额、文件系统可用空间、seal 失败、压缩积压/失败及 catalog 计数；它不把 503、空任务或 Loki 存在误判成健康或无丢失。

当前主机不能做真实验收：存在 `cyberfield-demo`、多组运行中的 Sysbox assignment、WireGuard 数据面和其他容器；没有提供独立空闲主机或 verified `SYSBOX_IMAGE`。按照贡献指南，未停止、清理或复用这些实例。真实账号→报名→配对→环境、Tetragon→seal→压缩→读取及重启/磁盘故障演练必须在另一台空闲隔离主机串行执行，并记录实例归属、镜像 digest、实际 loss counters、capacity 和恢复结果。remote store 仍是接口，local reclamation 仍关闭。

PR #109 的动态赛题迁移使用 `025_campaign_scenario_changes.sql`，避免与已发布 022–024 冲突。通过已验证的升级链迁移，禁止改写旧迁移校验和；开发分支曾单独应用原 022 场景迁移的实例需另行审计升级路径，不删除迁移记录强行升级。
