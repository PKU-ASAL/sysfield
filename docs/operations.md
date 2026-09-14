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

日常使用 `make` 或 `make help` 查看命令。默认 Compose 项目名为 `cyberfield`，配置来自 `.env`，可通过 `PROJECT`、`ENV_FILE` 覆盖。

```sh
make config-check       # 校验配置，不打印密钥
make backup-db          # 备份平台 PostgreSQL
make deploy             # 构建并更新 cyberfieldd、cyberfield-gateway、web
make status             # 查看全栈容器状态
make logs SERVICE=cyberfieldd TAIL=200
make health             # 检查网页入口及 OAuth 后端
make deploy SERVICE=web # 只更新前端
make restart SERVICE=web
```

`deploy` 不启动或重启依赖，要求数据库等基础服务已经运行。更新后端时会额外重启前端 nginx，使其重新解析后端容器 IP（包括 `SERVICE=cyberfieldd`）。`restart` 只重启进程；代码、环境变量或配置更新需要 `deploy`。`health` 默认访问本机 39888，可用 `WEB_URL=https://agentfield.pku.edu.cn` 覆盖；它不代表所有上游已就绪。

首次安装准备好 `.env` 后使用 `make up` 启动全栈。`make down` 停止全栈并保留数据卷，`make down SERVICE=web` 只停止前端。旧的删卷 `make clean` 已禁用；从零清理的旧 `make reset` 会直接删除测试数据与环境，不提供交互确认。赛题、比赛和 CTFd 脚本继续通过 `make scenario/campaign/ctfd` 调用，使用 `ACTION`、`S`、`F` 参数；这些脚本使用固定的 `cyberfield` 项目，不接受 Makefile 的项目覆盖参数。

`backup-db` 生成权限受限的 PostgreSQL custom-format 文件，默认存入 `.cyberfield/backups`（可用 `BACKUP_DIR` 覆盖）；恢复使用 `pg_restore`，先在独立数据库验证。此命令仅备份平台数据库，不包含 CTFd 数据、`.env` 密钥、观测文件及沙箱磁盘，不能视作全平台备份。

已有混用 deploy/cyberfield 项目的环境需先盘点实际容器与网络，再逐服务更新，不直接启动第二套数据库。当前重构新增迁移 013_provisioned_packages，启动后端自动应用。部署后检查 `make health` 和后端日志。

## 认证/API 变更

已删除 `/v1/auth/admin/login` 和 `/v1/admin/tokens`。旧 admin/contestant bearer 用户凭证无效。浏览器登录跳到 `/auth/continue`，再到 UAAA；未登录有明确提示，禁止尝试旧密码回退。

旧 POST package 改为 POST provision + GET package。GET 只读，若失效先重新 provision。批量脚本如需管理员 API，可通过受保护的 Netscape cookie 文件提供一个现有 OAuth 会话：`CYBERFIELD_COOKIE_FILE=/private/path/cookies.txt`，请求域名必须与 cookie 对应。脚本不会自动登录或创建长期用户 token。

依赖旧静态 token 的 headless attack driver、dsh 接入/提交脚本已退役；通用 dsh-web 仍可使用下载的 AGENTS.md 和 wg0.conf，不再提供旧 token 兼容。自动代理身份委托应作为新的受限 OAuth 能力设计，不能重新嵌入永久管理员或队伍凭证。

## 缓存与资源清理

接入包含 WireGuard 私钥，加密存储；切题/reset/撤销会使包失效，归档保留比赛记录并清理资源。从零清理必须先停收敛/销毁拓扑/撤销 peer，再清库，不能先删 assignment 导致孤儿资源。

`/health` 是存活检查，不代表所有上游健康。上线前分别检查 UAAA、CTFd、sysbox、WireGuard 和 PostgreSQL。当前控制面按单实例运行；多副本需要分布式操作协调。
