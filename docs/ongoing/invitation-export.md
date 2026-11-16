# 邀请导出工具审查

状态：旧一次性脚本的待验收草案，不是当前发布操作。当前基线 `87768b26` 已有正式的多选队伍邀请导出，日常操作见[运维指南](../operations.md#多选队伍导出激活链接)；本草案仅评估是否还有独立恢复用途，不再作为产品主线重复实施。负责人：本次维护任务；PR：尚未创建。下一步：复核脚本、完成真实 PostgreSQL 并发与中断恢复测试；验收后将必要操作合入运维指南并删除本任务。

`scripts/export_team_invitations.py` 是拥有数据库运维权限的管理员使用的一次性脚本。
原邀请只有摘要，不能恢复；执行会替换选中比赛所有未激活且已批准账号的旧邀请。
已激活账号跳过，不修改登录 token、浏览器会话或 agent 凭据。
这不是可供普通用户调用的接口，`--actor` 用于核对管理员状态和记录审计，数据库访问权限才是脚本的执行权限边界。

需要 Python 3.12 和 psycopg2（Ubuntu 的 `python3-psycopg2` 对应 `/usr/bin/python3`）。
使用现有实例的 libpq 配置（`PGHOST`、`PGPORT`、`PGDATABASE`、`PGUSER`、受保护的 `PGPASSFILE`），
或已有的 `SYSFIELD_DATABASE_URL` 环境变量。不要将数据库密码放进命令参数或提交到仓库。

先核对目标实例的数据库地址、端口与库名。可由具备相应权限的运维账号
通过 PostgreSQL 本地 peer 认证执行下面的命令。脚本需先复制到数据库服务账号可读取的位置；
把 `ADMIN_UUID` 换成实际已批准管理员的 `users.id`，不是用户名，不是随意填写的审计标识。

先预览（不会提交数据库修改）：

```sh
sudo -u postgres env PGPORT=DATABASE_PORT PGDATABASE=sysfield \
  /usr/bin/python3 /absolute/path/to/export_team_invitations.py \
  --campaign CAMPAIGN_ID --actor ADMIN_UUID \
  --origin https://match.example.org
```

实际签发并导出（旧邀请失效）：

```sh
sudo -u postgres env PGPORT=DATABASE_PORT PGDATABASE=sysfield \
  /usr/bin/python3 /absolute/path/to/export_team_invitations.py \
  --campaign CAMPAIGN_ID --actor ADMIN_UUID \
  --origin https://match.example.org --apply \
  --output-dir /var/lib/postgresql/sysfield-invitations-UNIQUE
```

输出目录必须不存在、位于仓库外，父目录须已存在且由受信任的运维账号管理。
脚本创建 `0700` 目录和 `0600` CSV。通过受保护渠道取得文件后分发；不要把文件放进 Web 静态目录、
工单、日志或代码仓库。邀请有效期最多 24 小时且不晚于比赛结束。
只分享正式的 `invitations.csv`。预览与执行间有人激活时，执行重新检查后跳过。

## 中断处理

CSV 先以 `invitations.csv.pending` 写入并 fsync，随后提交数据库，最后发布正式 CSV。
文件系统与数据库无法组成一个原子事务，因此脚本不承诺跨系统 exactly-once，也不会自动重试签发。

- 提交前失败：关闭连接后回滚；残留 `.pending` 不可分发。
- 提交结果未知：保留 `.pending`，不要直接重跑。由管理员在本机对文件内邀请计算 SHA-256，
  与该比赛、队伍对应的 `team_invitations.digest` 及有效状态逐项核验；不要输出原文到日志。
- 数据库已提交但发布失败：文件仍保留在输出目录，核验后恢复发布，不必重新签发。
- 正式 CSV 已发布：重复读取此文件即可，重新执行脚本会产生新邀请并使旧文件失效。

执行期间按 campaign → team → invitation 顺序加锁，在队伍锁后单独读取激活状态；
与现有激活事务互斥。锁等待最多 5 秒，单条 SQL 最多 30 秒。
审计动作是 `reissue_unactivated_invitation`。

本地单元测试覆盖预览、已激活跳过、摘要存储、CSV 权限及公式转义、提交前文件失败、
提交结果未知和成功发布。测试使用数据库协议替身，不等于真实 PostgreSQL 并发验证。
