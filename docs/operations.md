# 运行指南

本文只描述当前实现。历史方案放在 `docs/archive/`，不属于现行接口或部署流程。

## 配置

复制 `.env.example` 为 `.env`。密钥只放 `.env`，不进入 git、镜像、日志或赛题目录。

必须配置：

- `CYBERFIELD_MASTER_KEY`：保护 canary、比赛码和接入包。
- `OAUTH_*`：UAAA OIDC 客户端、issuer、JWKS 和回调地址。
- PostgreSQL、Sysbox、WireGuard 和 Prometheus 地址。

内置 SLA/process 采样器使用部署拥有的内部身份。API 首次启动在持久 volume 中生成凭据，采样器只读挂载，不需要用户创建 token 或填写环境变量。

## 日常命令

```sh
make config-check
make up
make status
make health
make logs SERVICE=cyberfieldd TAIL=200
make backup-db
make deploy
```

`make deploy` 默认更新 `cyberfieldd`、gateway 和 web；更新采样器时显式指定服务。部署保留数据库、WireGuard 和 Sysbox 数据卷。生产操作前先 `make backup-db`。

## 测试

```sh
go vet ./...
go test ./...
make test-db
python3 -m pytest tests/python -q
npm --prefix web run check
npm --prefix web run build
npm --prefix web run test:browser
```

`make test-db` 使用独立的 tmpfs PostgreSQL，并在测试结束后自动删除容器。CI 已有 PostgreSQL service 时使用 `CYBERFIELD_TEST_DATABASE_URL=postgres://... make test-integration`；该目标拒绝在未显式指定测试库时运行。浏览器测试自行构建 Vite preview，不依赖正在运行的开发服务器。

## 赛题与比赛

导入赛题 bundle：

```sh
./cyberfield scenario templates
./cyberfield scenario import --template L1-struts2
./cyberfield scenario import --dir ./my-scenario
./cyberfield scenario import --all --dry-run
```

创建和运行比赛：

```sh
./cyberfield campaign up -f campaigns/campaign.example.yaml
./cyberfield campaign status -f campaigns/campaign.example.yaml
./cyberfield campaign down -f campaigns/campaign.example.yaml
```

`campaign down` 只归档比赛；资源由后台 reconcile 清理。不要直接删除 assignment 或 topology，否则会绕过 lease、package、subnet 和 cleanup 状态。

## 生命周期与清理

比赛状态为：

```text
draft → committed → open → closed → archived
```

提交比赛后不会启动 Sysbox 环境。`committed` 是配置冻结阶段；只有管理员执行“开赛”切换为 `open` 后，后台收敛器才会创建 active assignment 的环境。`archived` 仍会进入收敛器清理历史 topology、lease、接入包和 subnet。

开赛时，active 且尚未终态的 assignment 会统一获得新的 `ready_deadline_at`：当前时间加 `CYBERFIELD_READY_TTL`，并截断到比赛结束时间。环境 reset 使用同一就绪窗口；inactive assignment 在选手激活时开始自己的就绪计时。

结束时间到达后后台自动归档。归档保留比赛配置、队伍、成绩和事件，但异步释放所有 topology generation、Sysbox workspace、WireGuard lease、接入包和 subnet。比赛列表只有在所有 assignment 的 `assignment_cleanup` 为 `complete` 时显示“资源已清理”。

如果清理失败，查看：

```sh
docker compose --project-name cyberfield --env-file .env -f deploy/compose.yaml logs --tail 200 cyberfieldd
```

重点检查 Sysbox topology status、资源清单和 assignment event。缺少 HCL 时不能直接 force delete；系统会先验证资源清单，必要时使用持久 state 触发销毁。

## 认证与 Agent

浏览器使用 UAAA OIDC 和 HttpOnly session。队伍加入 token 只建立队伍 session；它不是 API token。

选手在赛题页面创建 assignment 范围的 Agent opaque token，原文只显示一次。Agent 使用：

```sh
export CYBERFIELD_API_TOKEN='...'
```

网页和 Agent 共用同一个提交用例。网页支持单条／批量 Flag；Agent 调用 `POST /v1/contestant/assignments/{assignment_id}/submit`。Token 具有 scope、资源范围、generation、有效期和撤销状态。

## dsh 测试入口

`deploy/dsh` 是一个共享镜像，含两个 target：`web`（人在环的交互式控制台）和 `headless`（`dsh --profile headless`，供仓库 E2E harness 调用）。

```sh
docker compose --env-file .env -f deploy/dsh/web/compose.yaml up --build
```

选手下载当前 assignment 的 `AGENTS.md`、`wg0.conf` 和 Agent token，在 dsh 工作区中使用。headless 入口由 `tests/e2e/harness/contestants/dsh.py` 驱动，作为 nightly/release 的 `e2e-dsh` 全流程回归；确定性回归 `e2e-platform` 使用 reference 选手。两者分别经 `make e2e-platform` / `make e2e-dsh` 运行，详见 `tests/e2e/README.md`。

## 观测与指标

Grafana 通过 Loki 探索运行日志；Prometheus 保存 SLA、节点和 assignment 资源指标。CyberField 只保存事件账和外部观测引用，不把原始日志写入 PostgreSQL。

平台资源接口和 Grafana 不对公网直接暴露。修改反向代理、端口或服务身份后，重新执行 `make config-check`、`make deploy` 和 `make health`。
