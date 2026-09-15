> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# UAAA 接入实施方案

沿用已有 users、campaign_teams.student_id 和比赛准入码。后端完成授权码 + PKCE，OIDC 校验 issuer、audience、RS256、nonce、UserInfo subject。学号字段由环境变量指定，不把不明语义的 sub 自动当作学号。

采用数据库保存的随机 HttpOnly 会话，8 小时过期，身份和权限每次从数据库读取；回调只跳转 /auth/continue，不通过 URL 或浏览器 localStorage 传递 UAAA token。旧管理员密码和队伍 token 入口继续兼容。浏览器写操作需同源 Origin 和会话 CSRF token。

已实现：
- Provider：公开配置与端点校验、PKCE、真实签名测试、UserInfo 字段映射。
- 持久化：一次性 10 分钟登录事务、用户身份绑定、会话、成员查询、准入码查找。
- HTTP：login/callback/session/select/join/logout，以及会话接入现有管理和选手鉴权。
- Web：统一认证按钮、登录中/出错/重试、管理员分流、单比赛自动进入、多比赛选择、比赛码入队。
- 配置：.env.example 文档、.env 实际配置、Go/Compose/nginx/Vite 转发。
- 验证：伪 OIDC 服务完整授权流程、跨站/重放/失效会话/角色隔离、数据库集成、浏览器回归、Docker 本地 smoke。

首位超级管理员由 OAUTH_SUPER_ADMIN_STUDENT_ID 指定。当前实际配置为用户明确指定的学号，不在模板填入个人信息。生产回调使用用户提供的 HTTPS URL；localhost 开发可覆盖 OAUTH_REDIRECT_URL。

范围：接通现有角色和参赛准入；管理员名单编辑属于独立管理功能，本轮不新增其 UI。真实学校账户的最终授权只能由账户本人完成。


## 验证和部署

2026-09-14：`go test ./...` 通过；独立 PostgreSQL 容器中的 OAuth 身份/会话集成测试通过；原 23 项 Web 回归和新增 8 项认证流程测试通过（完整运行有一次冷加载超时，该组单独复查全部通过）。测试覆盖管理员分流、多比赛选择、凭码入队错误、会话过期、CSRF 与跨比赛邀请。

生产已更新 `cyberfield-cyberfieldd-1` 和 `cyberfield-web`，数据库迁移 011 已应用。HTTPS 域名下 `/auth/session` 返回 enabled=true；登录返回 UAAA 授权跳转并包含 S256 PKCE、state、nonce 和已登记的 HTTPS 回调；伪造回调被拒绝。真实账号最终授权和实际 UserInfo claim 尚需账户本人完成验证。

登录入口：`https://agentfield.pku.edu.cn/` 或 `/admin`。已配置的首位超级管理员首次 UAAA 登录后自动获得 super_admin。现有队伍 token / 管理员密码入口保留；OAuth 浏览器使用 HttpOnly 会话，不下发这些长期 token。

开发环境：将 OAUTH_REDIRECT_URL 改成 `http://localhost:39888/auth/oauth/callback`，重新启动后端，并从 `http://localhost:39888` 发起登录。每次部署只启用一个规范 origin，避免回调跨域丢失登录事务 cookie。claim 字段（支持点路径）和 scope 可在 .env 配置；若 UAAA 不返回 student_id，则应确认实际学号字段后调整 OAUTH_STUDENT_ID_KEY，不自动将 sub 当学号。

选手比赛选择会幂等同步 CTFd captain，修复 CSV 导入尚未同步计分账号的问题；失败时可重试。会话过期/撤销后会重新读取登录状态，退出遇到 401 按已退出处理。
