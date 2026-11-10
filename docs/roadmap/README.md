# 后续工作

这里记录尚未完成的能力，不是使用手册或发布日期承诺。当前行为以[文档导航](../README.md)、源码及 API 契约为准；合入 dev 的功能仍需进入 main 后才属于主线。

- [观测存储](storage-model.md)：远端保全、回收、历史迁移及完整负载验收。
- [统一认证与管理工作区](identity-and-operations.md)：统一本地/UAAA/token 登录、队伍邀请、有界并发提交审计和管理员进度视图的分阶段实施计划，尚未实施。
- Windows guest 观测：离线 ETW 采集不等于规范归档或蓝队工作区已接入，能力与验收边界见[VM 指南](../../deploy/vm/README.md#windows-ad-and-offline-etw)。

用户注册与比赛参与流程已交付，现行规则见[比赛模型](../competition.md#账号与报名)；[原路线图入口](participation-model.md)保留作跳转。

新增规划应说明当前缺口、依赖与验收条件。完成后把实际行为写入对应现行指南，将过程记录归档，不长期维护一份与源码平行的任务清单。
