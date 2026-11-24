---
title: 备份、恢复与账号凭据
description: 备份与恢复实例，管理邀请、激活链接与服务凭据。
---

# 备份、恢复与账号凭据

完整备份覆盖两个数据库与实例数据根下的状态；外部服务和环境资源另行处理，`./sysfield backup-db` 只导出比赛数据库。

## 备份与恢复

完整离线备份须覆盖比赛与 Sysbox 两个数据库、Sysbox home、`sysbox-security` 签名密钥及私有配置、`sysbox-agent` 身份/session、`sysbox-host` journal、规范归档及 ownership、消费者游标/状态、取证 ZIP、服务身份与配置。宿主 socket 是运行态，不归档；恢复时重建 `root:32000`、`0750` 的 `sysbox-socket` 目录，由 supervisor 重新创建 socket。

先停止**所选实例**的非数据库写入者，再执行：

```sh
./sysfield state backup --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./sysfield state verify --source /absolute/private/new-backup
```

备份工具兼容旧控制器/exporter 标签；同一角色出现多个候选时拒绝继续。`./sysfield backup-db` 只导出比赛数据库，不是完整恢复包；备份中的凭据与其他私有状态同等保护。

恢复到独立实例，保持匹配的配置、镜像和 journal；验证身份、席位、历史、规范归档及消费者状态，再验证新操作。新数据目录或空卷不能替代旧状态，不能把克隆租约接回生产数据面。

## 账号、邀请与服务凭据

账号资格与比赛资格是两道门槛。密码注册可等待审批或核销管理员签发的单次邀请码；首次加入比赛另需比赛码。账号状态、会话与权限规则见[比赛模型](../concepts/competition-model.md#账号与报名)。

### 多选队伍导出激活链接

在比赛队伍页勾选未激活队伍，支持当前页或全部筛选结果；选中数量包含其他分页和筛选前的选择，可用“清空选择”重置。每批最多 500 队。确认后平台重新签发所选队伍邀请，旧的未使用邀请失效；CSV 只包含本次成功签发的队伍，页面显示跳过数量和原因。

后端在事务中重新检查激活状态：已激活、未批准或已有登录凭据的队伍跳过，未选队伍不受影响；不属于本场的 ID 会使整批失败。邀请最多有效 24 小时，不晚于比赛结束。此功能不保存可重复下载的文件，也不自动重试写请求；响应丢失时先核对状态，再次确认会重新签发并使上一批链接失效。CSV 含邀请凭据，通过受保护渠道分发。

### 检测与评分服务凭据

检测服务、评分服务的凭据签发（`issue-service-credential`）、轮换，以及 B 榜发布方的凭据与指令规则，见[检测与评分服务](detector-and-scorer.md#用命令行签发检测与评分凭据)和[分析服务与 B 榜](detector-and-scorer.md#分析服务与-b-榜)。
