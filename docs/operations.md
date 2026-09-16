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

首次安装准备好 `.env` 后使用 `make up` 启动全栈。`make down` 停止全栈并保留数据卷，`make down SERVICE=web` 只停止前端。旧的删卷 `make clean` 已禁用；从零清理的旧 `make reset` 会直接删除测试数据与环境，不提供交互确认。赛题和比赛脚本继续通过 `make scenario/campaign` 调用，使用 `ACTION`、`S`、`F` 参数；这些脚本使用固定的 `cyberfield` 项目，不接受 Makefile 的项目覆盖参数。

`backup-db` 生成权限受限的 PostgreSQL custom-format 文件，默认存入 `.cyberfield/backups`（可用 `BACKUP_DIR` 覆盖）；恢复使用 `pg_restore`，先在独立数据库验证。此命令仅备份平台数据库，不包含外部服务数据、`.env` 密钥、观测文件及沙箱磁盘，不能视作全平台备份。

已有混用 deploy/cyberfield 项目的环境需先盘点实际容器与网络，再逐服务更新，不直接启动第二套数据库。当前重构新增迁移 013_provisioned_packages，启动后端自动应用。部署后检查 `make health` 和后端日志。

## 赛题导入与 CLI

`./cyberfield` 不带参数显示帮助，各子命令支持 `--help`。运维命令复用 Makefile：

```sh
./cyberfield deploy
./cyberfield deploy --service web
./cyberfield status
./cyberfield logs --service cyberfieldd web --tail 200
./cyberfield health --web-url https://agentfield.pku.edu.cn
./cyberfield backup-db --backup-dir /private/backups
```

Compose 命令支持 `--project` 和 `--env-file`。CLI 将相对配置/备份路径按调用目录解析，再从仓库根执行 Makefile，因此可以在其他目录调用 CLI。`up` 始终构建服务，`down` 保留数据卷，旧的顶层 `clean` 删卷命令已移除。

只发布赛题（不创建比赛、不开赛、不启动参赛实例）：

```sh
./cyberfield scenario templates
./cyberfield scenario import --template L1-struts2
./cyberfield scenario import --dir ./my-scenario
./cyberfield scenario import --all --dry-run
./cyberfield scenario import --all
```

对应 Makefile：

```sh
make scenario-templates
make scenario-import S=L1-struts2
make scenario-import DIR=./my-scenario
make scenario-import ALL=1 DRY_RUN=1
make scenario-import ALL=1
```

导入脚本在 `scripts/import_scenarios.py`，也可直接调用，例如 `python3 scripts/import_scenarios.py --dir ./my-scenario`。API 默认是本机 `http://127.0.0.1:39880`，可用 `CYBERFIELD_API_URL` 环境变量、CLI `--api-url` 或 Makefile `API_URL` 覆盖。导入沿用现有服务端赛题发布协议，属于可信网络运维接口，与浏览器 OAuth 会话接口不同。

文件夹须是单个 bundle 的根目录，包含非空 `sysbox/` 子目录，`metadata.yaml`、`canary.yaml`、`sla.yaml` 等可选文件与它并列。所有文件按相对路径上传；跳过 `.git` 和 `__pycache__` 目录，不支持符号链接。请使用专门的赛题目录。`--dry-run` 只检查本地目录与文件，不代替服务端对 HCL/YAML 的校验。

`--all` 仅选择 `scripts/lib.py` 的 `SCENARIOS` 中当前 4 个模板，不包含历史 `archive-*`。批量导入先检查全部本地目录；若远端发布中途失败，保留已成功的赛题，输出失败项和完成数量并返回非零状态。相同内容重试幂等。导入后刷新建赛页面即可选择。

`./cyberfield scenario up -s L1-struts2` 仍是完整单题联测：发布、建赛、开赛并等待环境就绪；支持 `--api-url` 和 `--timeout`。只补充赛题库时使用 `scenario import`。

## 认证/API 变更

已删除 `/v1/auth/admin/login` 和 `/v1/admin/tokens`。旧 admin/contestant bearer 用户凭证无效。浏览器登录跳到 `/auth/continue`，再到 UAAA；未登录有明确提示，禁止尝试旧密码回退。

旧 POST package 改为 POST provision + GET package。GET 只读，若失效先重新 provision。批量脚本如需管理员 API，可通过受保护的 Netscape cookie 文件提供一个现有 OAuth 会话：`CYBERFIELD_COOKIE_FILE=/private/path/cookies.txt`，请求域名必须与 cookie 对应。脚本不会自动登录或创建长期用户 token。

依赖旧静态 token 的 headless attack driver、dsh 接入/提交脚本已退役；通用 dsh-web 仍可使用下载的 AGENTS.md 和 wg0.conf，不再提供旧 token 兼容。自动代理身份委托应作为新的受限 OAuth 能力设计，不能重新嵌入永久管理员或队伍凭证。

## 缓存与资源清理

接入包含 WireGuard 私钥，加密存储；切题/reset/撤销会使包失效，归档保留比赛记录并清理资源。从零清理必须先停收敛/销毁拓扑/撤销 peer，再清库，不能先删 assignment 导致孤儿资源。

`/health` 是存活检查，不代表所有上游健康。上线前分别检查 UAAA、sysbox、WireGuard 和 PostgreSQL。当前控制面按单实例运行；多副本需要分布式操作协调。

## 日志分析

Grafana 作为 Loki 的探索界面运行在 `GRAFANA_HOST_PORT`（默认 33000）。首次部署后访问 `http://<host>:33000`，添加 Loki 数据源 `http://loki:3100`，再用 `topology`、`campaign_id`、`assignment_id` 和 `event_type` 标签筛选日志。Grafana 凭据只放在 `.env`，不要提交到仓库。

## Docker 资源采样

`resource-exporter` 通过 Sysbox `/resources` 中的真实容器 ID 调用本机 Docker stats，每 30 秒由 Prometheus 抓取。宿主由 Docker Engine ID 标识，指标包含 `campaign_id/team_id/assignment_id/generation/topology/node/container_id`。仅采集当前 open 比赛的 active Docker 环境；旧代次历史保留在 Prometheus，不写入业务数据库。

- `cyberfield_resource_cpu_seconds_total`：累计 CPU 秒，通过 `rate(...[5m])` 得到使用核数。
- `cyberfield_resource_memory_bytes`：使用量减去 inactive file cache 的工作集。
- `cyberfield_resource_memory_limit_bytes`：Docker 返回的内存上限；未配置配额时可能是宿主上限，不等于预留内存。
- `cyberfield_resource_network_{receive,transmit}_bytes_total`：累计网络字节。
- `cyberfield_resource_sample_success`：单容器采样成功标志。
- `cyberfield_resource_scrape_errors`：本次发现或采样失败数。

管理员平台概况及环境详情的“资源用量”表支持节点、环境和队伍汇总；API 为 `GET /v1/platform/resource-usage?campaign_id=...`，要求管理员 session。缺少 CPU 样本显示暂无采样，至少两次抓取后才可计算速率。Node Exporter 提供宿主 CPU/内存，采样器端口不映射公网。

第一版针对当前单 Docker Engine 部署；多宿主需要逐宿主部署采样器，并提供调度宿主归属。远端容器不能通过本机 socket 查询，不会伪造它们的数据。libvirt/Firecracker 用量、历史趋势 UI 和选手资源查看尚未接入。Docker socket 即便以只读文件挂载仍具有 Docker API 权限，仅可信采样器可以访问。

### 资源历史与峰值

管理员历史接口 `/v1/platform/resource-history` 接受 `campaign_id`、`team_id`、`assignment_id`、RFC3339 `start/end`，最大24小时。时间序列存 Prometheus；接口按同一时刻汇总再计算前端平均/P95/峰值，CPU 使用1分钟 rate，查询网格30秒，不插值填零。峰值 Top10 节点使用峰值时刻的 instant query，不把不同时间的节点最大值相加。

资源抓取间隔更新为15秒；CPU 窗口和30秒历史网格仍可能平滑或漏掉更短突发，不能作为瞬时峰值承诺。并发环境数表示成功采样到的环境，不包括未发现、未运行或非 Docker 的资源。采样覆盖率只针对已经发现并输出 sample_success 的节点，不代表全平台资产覆盖率。环境历史图标记已记录的 create/rebuild/reset 事件；平台与比赛维度暂不聚合跨环境事件。
