> 当前使用下载的 AGENTS.md / wg0.conf。旧静态 token 接入、观测和提交脚本已移除；认证契约见 ../../docs/operations.md。

# dsh web —— DeepSeek Harness 交互式攻击控制台（平台无关）

把 DeepSeek Harness 的 **web UI**（`dsh web`）容器化，暴露在宿主 `127.0.0.1:3080`。
人在浏览器里看 agent 干活、对每次提权/危险操作审批。

**平台无关**：容器只跑 dsh web，不绑定任何比赛平台。平台接入（wireguard 拨号 /
flag 提交等）由挂载进 `$DSH_HOME/skills` 的 **skill** 提供——skill 教 agent 怎么接入，
agent 用容器里的 bash/脚本真正完成。容器只提供 `NET_ADMIN` + `/dev/net/tun` 等通用
能力，所以同一个 dsh-web 可接任意平台（换个 skill 目录即可）。

## 网络隔离：bridge netns + 端口映射到 loopback

两个安全目标：agent 的 bash **不能看到宿主网络**（否则它能扫宿主内网/其他容器，把
攻击面放大到整台机器），同时 web UI 仍能从宿主浏览器访问。做法：

- 容器用独立 **bridge netns**，agent 只见容器网段 + wg 拨号进的环境网段，看不到宿主。
- dsh web 原生拒绝绑 `0.0.0.0`（防 RCE 暴露网络）。这里 patch 掉该拒绝、让它绑
  `0.0.0.0`，但端口**只映射到宿主 `127.0.0.1`**（loopback），且 token 认证保留——
  暴露面与 host 网络一致，agent 视野却从「宿主全网」收窄到「容器 + 隧道」。
- 远程访问仍用 `ssh -L 3080:127.0.0.1:3080` 转发。

## 用法

```sh
cd <repo 根>
docker compose --env-file .env -f deploy/dsh-web/docker-compose.yaml up --build
```

起好后：

1. 从容器日志复制带 token 的 URL（设 `DSH_WEB_TOKEN` 则 token 固定），浏览器打开。
2. UI 里「选择工作区」→ `/workspace`。
3. 用 `/cyberfield`（示例 skill）或直接下指令，让 agent 接入平台、扫描、攻击、提交。

## 平台接入 = skill

skill 挂载点：`$DSH_HOME/skills`（dsh 的 `skill-filesystem` 扫描该目录），compose 里
默认挂 `deploy/dsh-web/skills/`，可用 `DSH_WEB_SKILLS` 覆盖成你自己的 skill 目录。

每个 skill 是 `<name>/SKILL.md`（frontmatter `name` + `description` + 指令正文），可带
`scripts/` / `references/` 子目录。本目录的 `skills/cyberfield/` 是一个 CyberField 接入
示例，符合 Agent Skills 标准（agentskills.io）：

```
skills/cyberfield/
├── SKILL.md              # 接入 → 攻击 → 提交 → 读观测 的完整指引
└── scripts/
    ├── access.py         # 接入：access → wg 拨号 → 写运行时配置 .cyberfield.json
    ├── submit-flag.py    # 提交：读配置 → verify-flag + CTFd attempt
    └── observe.py        # 观测：读配置 → 经能力网关只读 observations
```

脚本是 skill 的**静态资产**（不内嵌 token/URL）；所有运行时数据（team token、
contestant token、网关地址、flag 映射）由 `access.py` 落到 workspace 的
`.cyberfield.json`，`submit-flag.py`/`observe.py` 从它读——脚本与运行时状态分离。

你自己的平台接入 skill 照这个结构写即可；dsh-web 容器不改。

## 关键设计

| 项 | 说明 |
|---|---|
| 平台无关 | 容器不 require 任何平台 env；平台接入靠 skill |
| `provision.sh`（entrypoint） | 只准备目录 + 打印访问信息 + `exec dsh web --no-open` |
| 访问 token | 设 `DSH_WEB_TOKEN`（base64url）固定 token；不设则每次随机（patch 自 `dsh-client-connection`） |
| 模型 | 内置 `deepseek-official` 路由：`apiKeyEnv=DEEPSEEK_API_KEY`，`baseURL` 被 `$DEEPSEEK_BASE_URL` 覆盖（走 gateway 设 `LLM_BASE_URL`） |
| 权限 | 默认 `workspace-write + ask`；`DSH_PERMISSION_MODE=danger-full-access` 免审批 |
| 网络 | 独立 bridge netns + `NET_ADMIN` + `/dev/net/tun`；web 端口 `127.0.0.1:3080` 映射到宿主 loopback |

## 持久化目录与权限

容器默认 **root 跑**（skill 里的 `wg-quick up` 需要 root + `NET_ADMIN`，非 root 拿不到），
所以 `$DSH_HOME` / `/workspace` 的落盘文件归 root。为不污染仓库，两者默认落在 `/tmp`
（`/tmp/cyberfield-dsh-web-home` / `/tmp/cyberfield-dsh-web-workspace`），用
`DSH_WEB_HOME` / `DSH_WEB_WORKSPACE` 可覆盖到任意绝对路径。

- 查看 agent 的 session/workspace 产物，用 `docker exec dsh-web-dsh-web-1 cat <path>`
  或 `sudo`。
- 清理：默认位置在 `/tmp`，`sudo rm -rf /tmp/cyberfield-dsh-web-*` 即可；自定义位置
  同理按 root-owned 处理。

## 与 deploy/dsh（headless）的区别

| | `deploy/dsh` | `deploy/dsh-web`（本目录） |
|---|---|---|
| 入口 | `attack.py` → `DeepSeekHarness` SDK | `provision.sh` → `dsh web` |
| 平台接入 | 硬编码在 attack.py | skill（可插拔） |
| 人在环 | 否，全自动 | 是，浏览器里审批提权 |
| 网络 | 独立 bridge netns（`172.30.252.0/24`） | 独立 bridge netns（默认 compose 网络） |
| 数据面 | 经 `host.docker.internal` 触达 | 经 `host.docker.internal` 触达 |
