# 运行、验证与升级

## 配置

`.env.example` 是配置模板；实际密钥只存在 `.env`，不进入 git 或镜像。OAuth 由 OAUTH_CLIENT_ID/CLIENT_SECRET/REDIRECT_URL 等配置，超级管理员通过 OAUTH_SUPER_ADMIN_STUDENT_ID 引导。

主密钥用于 canary 和密文保护。更换前需迁移持久比赛码和接入包密文。

## 测试

```sh
go vet ./...
go test ./...
CYBERFIELD_TEST_DATABASE_URL=postgres://... go test ./internal/adapter/postgres -count=1
cd web
npm ci
npm run check
npm run build
npm run test:browser
```

数据库测试必须使用独立测试库，不能指向运行中的比赛库。不设置测试数据库时集成测试会跳过，不能据此宣称数据库集成通过。浏览器测试自行构建并启动 preview，端口 4179；不会复用未知开发进程。

## 部署

统一 Compose 项目名，避免不同项目网络导致 nginx 找不到 cyberfieldd：

```sh
docker compose --env-file .env -p cyberfield -f deploy/compose.yaml up -d --build
```

已有混用 deploy/cyberfield 项目的环境需先盘点实际容器与网络，再逐服务更新，不直接启动第二套数据库。当前重构新增迁移 013_provisioned_packages，启动后端自动应用；先后端后前端。

## 认证/API 变更

已删除 `/v1/auth/admin/login` 和 `/v1/admin/tokens`。旧 admin/contestant bearer 用户凭证无效。浏览器登录跳到 `/auth/continue`，再到 UAAA；未登录有明确提示，禁止尝试旧密码回退。

旧 POST package 改为 POST provision + GET package。GET 只读，若失效先重新 provision。批量脚本如需管理员 API，可通过受保护的 Netscape cookie 文件提供一个现有 OAuth 会话：`CYBERFIELD_COOKIE_FILE=/private/path/cookies.txt`，请求域名必须与 cookie 对应。脚本不会自动登录或创建长期用户 token。

依赖旧静态 token 的 headless attack driver、dsh 接入/提交脚本已退役；通用 dsh-web 仍可使用下载的 AGENTS.md 和 wg0.conf，不再提供旧 token 兼容。自动代理身份委托应作为新的受限 OAuth 能力设计，不能重新嵌入永久管理员或队伍凭证。

## 缓存与资源清理

接入包含 WireGuard 私钥，加密存储；切题/reset/撤销会使包失效，归档保留比赛记录并清理资源。从零清理必须先停收敛/销毁拓扑/撤销 peer，再清库，不能先删 assignment 导致孤儿资源。

`/health` 是存活检查，不代表所有上游健康。上线前分别检查 UAAA、CTFd、sysbox、WireGuard 和 PostgreSQL。当前控制面按单实例运行；多副本需要分布式操作协调。
