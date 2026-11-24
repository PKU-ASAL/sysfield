---
title: 备份、恢复与账号凭据
description: 备份与恢复实例，管理邀请、激活链接与服务凭据。
---

# 备份、恢复与账号凭据

备份只覆盖平台数据库；外部服务和环境资源另行处理。

## 备份与恢复

完整离线备份须覆盖比赛与 Sysbox 两个数据库、Sysbox home、`sysbox-security` 签名密钥及私有配置、`sysbox-agent` 身份/session、`sysbox-host` journal、规范归档及 ownership、消费者游标/状态、取证 ZIP、服务身份与配置。宿主 socket 是运行态，不归档；恢复时重建 `root:32000`、`0750` 的 `sysbox-socket` 目录，由 supervisor 重新创建 socket。

先停止**所选实例**的非数据库写入者，再执行：

```sh
./sysfield state backup --env-file /absolute/path/to/instance.env --destination /absolute/private/new-backup
./sysfield state verify --source /absolute/private/new-backup
```

备份工具兼容旧控制器/exporter 标签；同一角色出现多个候选时拒绝继续。`make backup-db` 只导出比赛数据库，不是完整恢复包；备份中的凭据与其他私有状态同等保护。

恢复到独立实例，保持匹配的配置、镜像和 journal；验证身份、席位、历史、规范归档及消费者状态，再验证新操作。新数据目录或空卷不能替代旧状态，不能把克隆租约接回生产数据面。

## 账号、邀请与服务凭据

账号资格与比赛资格是两道门槛。密码注册可等待审批或核销管理员签发的单次邀请码；首次加入比赛另需比赛码。账号状态、会话与权限规则见[比赛模型](../concepts/competition-model.md#账号与报名)。

### 多选队伍导出激活链接

在比赛队伍页勾选未激活队伍，支持当前页或全部筛选结果；选中数量包含其他分页和筛选前的选择，可用“清空选择”重置。每批最多 500 队。确认后平台重新签发所选队伍邀请，旧的未使用邀请失效；CSV 只包含本次成功签发的队伍，页面显示跳过数量和原因。

后端在事务中重新检查激活状态：已激活、未批准或已有登录凭据的队伍跳过，未选队伍不受影响；不属于本场的 ID 会使整批失败。邀请最多有效 24 小时，不晚于比赛结束。此功能不保存可重复下载的文件，也不自动重试写请求；响应丢失时先核对状态，再次确认会重新签发并使上一批链接失效。CSV 含邀请凭据，通过受保护渠道分发。

### 用命令行签发检测与评分凭据

检测服务（`detector`）和评分服务（`scorer`）的凭据可以不经过管理页，由控制节点上的一次性容器签发，令牌只写进文件，不打印、不经过命令行参数。身份和权限由 profile 固定，不能自己填：

| profile | 服务身份 | 权限 |
| --- | --- | --- |
| `detector` | `detector` | `analysis:observations:read` |
| `scorer` | `scorer` | `scoring:read`、`scoring:adjustment:write` |

```sh
docker compose --project-name <project> --env-file <env 文件> -f deploy/compose.yaml \
  run --rm --no-deps -v /etc/sysfield/detector:/out api \
  issue-service-credential --campaign <比赛 ID> --profile scorer \
  --admin <管理员邮箱或用户 ID> --out /out/scorer-platform-token
```

- 容器内用户是 `app`（UID/GID 10001），写出的文件为 0640，属主 10001:10001，与检测服务容器的缺省用户一致，目录需要允许该用户写入。
- `--admin` 必须是一位**已批准的管理员**：凭据按这位管理员的名义签发，规则与管理页相同，管理员被停用或撤权，凭据随之失效。命令不会创造新的签发者。
- 有效期 `--days` 1 到 30，缺省 30；凭据只绑定 `--campaign` 这一场。
- 幂等：`--out` 已存在且里面是这场比赛、这个 profile 的有效凭据时什么也不做；里面是别的内容时报错且不覆盖，需要先移走。
- 目的文件在签发前先创建；如果写出失败，刚签发的凭据会被立刻吊销，不会留下无人持有的令牌。
- 其他一次性运维子命令（如 `local-admin-reset`）用同样方式运行：同一个镜像、`run --rm --no-deps api <子命令>`。

### 分析服务与 B 榜

管理员在“服务凭据”选择比赛后签发只读分析、B 榜发布或明确的组合权限；全局凭据仅由超级管理员管理。凭据只显示一次；轮换先签发并部署新凭据，再撤销旧凭据。比赛只读分析包含本场保留的历史、退休和 admin-only 遥测，不改变普通蓝队权限。

启用 B 榜时，在比赛成绩页配置稳定的发布服务身份和接收截止时间（不得早于比赛结束）。外部发布方读取目录与证据，计算环境默认或指定 objective 的最终比例后 POST 指令；平台不计算告警数量或阈值。规则：

- 请求必须携带 `deduction_basis_points`，即使比例为 0；
- 省略 `objective_key` 设置环境默认比例；提供它设置单目标覆盖；
- `use_environment_default=true` 且比例为 0 时，该 objective 恢复继承环境默认值；
- 环境和每个 objective 的版本分别递增；重试使用同一个 `request_id` 和 payload；
- 多个检测器在外部合并，由一个权威发布方发送最终比例。

迁移 035 创建 B 配置、指令历史及派生结果，036 增加 objective 比例和独立版本；按正常备份/升级流程执行，不改历史迁移。当前只完成本地数据库、接口与浏览器验证；真实分析模块、生产吞吐和实机数据链路仍需独立验收。
