# 内部用户 ID 与外部身份 v2

状态：已批准实施。此版本要求所有旧 CyberField 数据库由运维备份并清库重建；服务不得自动删库或暗中兼容旧 schema。

## 身份模型

- `users.id UUID` 是唯一的内部用户主键，角色和审计权限由 CyberField 控制。姓名、邮箱只用于展示，不授予权限。
- `oidc_identities(issuer, subject, user_id, student_id, profile)` 以 `(issuer, subject)` 唯一识别经过验证的外部身份。`student_id` 是该 issuer 下经验证的外部属性，不能跨 issuer 合并账号；来自 UserInfo 的原始 profile 不提供授权。
- `local_admin_credentials(user_id, username, password_hash)` 将本地管理员绑定到内部用户，不合成 `local:<username>` 学号。
- `browser_sessions.user_id` 指向内部用户，`auth_mode` 限制模式切换后的会话使用；team token 会话仍以比赛和队伍标识独立存在。
- `identity.Principal.SubjectID` 对 user 只承载内部 UUID，对 team/service 仍承载各自的受限标识；界面返回用户 `id` 和可为空的 `student_id`。

## 邀请和绑定

管理员邀请按 `(issuer, student_id)` 保存待验证的学号和邀请人 `user_id`，不提前创建 `users` 行。CSV 导入的队伍保存同样的目标外部身份和可空的 `member_user_id`。OIDC 登录校验 ID token 与 UserInfo 的 issuer、subject、学号后，依据 `(issuer, subject)` 查找或创建用户，再在事务内接受邀请、绑定队伍。新 subject 不能通过相同学号或邮箱自动继承另一个用户的身份；local 与 OIDC 不自动合并。

已登录用户的队伍授权、计分、API 凭据签发者和审计事件引用内部 `user_id`，不能再拿外部学号作为用户主键。队伍 join token 不需要用户账户。

## Schema 断代

用完整 v2 基线替代历史迁移链，并更新 checksum 和架构约束测试。新库可直接创建最终 schema。启动前识别旧迁移记录/旧 schema 并返回明确的需要备份、清库、重建的错误，绝不自动执行 DROP。首次部署新版本前先在独立 tmpfs PostgreSQL 上运行集成与浏览器测试；最后由运维显式清理 CyberField-owned topology 和 CyberField 数据卷并部署，不清理共享 Sysbox 数据或其他 Compose 项目。

## 验收

- OIDC 的 `(issuer, subject)` 登录稳定返回同一 UUID，变化/冲突的学号不获得其他 UUID 的权限；local 超管没有学号但能正常登录与改密。
- 导入/邀请之前不生成用户，OIDC 验证后一次绑定；队伍 token、提交、计分和排行榜不回归。
- 模式切换拒绝旧会话，所有用户 API token 与审计主体使用 UUID；旧 schema 拒启而非被自动清理。
- `go test ./...`、隔离 PostgreSQL 集成、Python 套件、浏览器测试及部署健康检查通过。
