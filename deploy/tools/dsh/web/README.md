# dsh web

`dsh-web` 是交互式 DeepSeek Harness 测试容器。它由操作员单独启动，不属于 sysfield-match 控制面，也不管理比赛或队伍。

镜像固定使用 dsh `0.1.5-rc.3`。不要改回 rc.1；rc.1 的依赖范围会解析出 rc.3 的 Cordis 插件，headless profile 会在 `dsh-sandbox-local` 阶段失败。

## 启动

复制 `.env.dsh.example` 为 `.env.dsh`，填写模型网关密钥。该文件只供 dsh-web
使用，不参与 sysfield-match 平台的 `make up` 或 `make deploy`。

```sh
docker compose --env-file .env.dsh -f deploy/tools/dsh/web/compose.yaml up --build
```

容器端口只映射到宿主 `127.0.0.1:3080`。远程访问使用 SSH tunnel：

```sh
ssh -L 3080:127.0.0.1:3080 <host>
```

从日志复制带访问 token 的 URL，或设置 `DSH_WEB_TOKEN`。默认权限是 `workspace-write + ask`，需要操作员在 UI 中批准危险命令。

## sysfield-match 使用方式

1. 在 sysfield-match 选手页面选择当前 assignment。
2. 下载 `AGENTS.md`、`wg0.conf`，并创建 assignment 范围的 Agent API token。
3. 将这些文件放入 dsh-web 工作区，把 token 设置为 `SYSFIELD_API_TOKEN`。
4. 让 Agent 阅读 `AGENTS.md`，按文档连接 WireGuard、完成任务并调用提交接口。

Agent token 是 opaque Bearer 凭据，具有 scope、assignment、generation 和有效期限制。不要把 token 写入赛题环境、公开仓库、日志或 AGENTS.md。

## Skill

`deploy/tools/dsh/skills/sysfield/SKILL.md` 只说明如何使用当前 assignment 的文档和配置。它不生成 token，也不保存平台身份。平台认证和提交由 sysfield-match session/API token 完成。

## 网络与数据

- 容器使用独立 bridge network，并通过 WireGuard 进入被授权的赛题环境。
- `/dsh-home` 和 `/workspace` 由 Compose 持久化；默认位置是 `/tmp/sysfield-dsh-web-home` 和 `/tmp/sysfield-dsh-web-workspace`。
- 容器需要 `NET_ADMIN` 和 `/dev/net/tun` 才能建立 WireGuard 隧道。
- dsh-web 的 session、workspace 和模型配置属于测试工具，不写入 sysfield-match PostgreSQL。

headless 入口由 `deploy/tools/dsh/headless/run.sh` 提供，只供仓库 E2E harness 调用。
