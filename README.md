# sysfield

sysfield monorepo: static website, benchmark, and the sysfield-match competition platform.

## Development

```sh
corepack enable
corepack prepare pnpm@10.20.0 --activate
pnpm install --frozen-lockfile
pnpm build
pnpm check
pnpm lint
make test-unit
```

- `apps/website`: Astro 静态主站，`/`、`/product`、`/about`；React 仅用于首页交互岛。
- `apps/benchmark`: `/benchmark/`.
- `apps/match`: `/match/`, including administrator routes.
- `services/match`: Go competition services and API contracts.
- `packages`: shared UI, visual tokens and site shell.

Run each application with `pnpm --filter @sysfield/<app> dev`. Production builds can be previewed together using `node scripts/preview-sites.mjs` (port 4188, static routing only). Deployment routing and backend proxies are defined in `deploy/nginx.conf`.

Legacy runtime service names, environment variables, database identities and the backend Go module path remain compatible during migration. Renaming the repository does not rename persistent storage.

## Competition service


CyberField 是红蓝比赛控制面，管理比赛、队伍、定稿对局、赛题环境、接入、计分、重置和观测授权。Go 模块化单体与 React/Vite 使用 PostgreSQL 保存业务状态；Sysbox 收敛拓扑，WireGuard 隔离接入，Tetragon、Prometheus 和 Loki 提供观测。

## 开始

```sh
cp .env.example .env
# 配置主密钥、认证模式、Sysbox/WireGuard 身份与 Grafana 密码
./cyberfield config-check --project cyberfield --env-file .env
./cyberfield up --project cyberfield --env-file .env
./cyberfield health
```

旧实例升级先按[状态与恢复](docs/operations.md)备份和清点挂载；不要把新目录或空卷当作旧数据。

## 比赛流程

```text
导入赛题 → 创建比赛 → 登记队伍与定稿 Match/Seat → 开赛
→ active Assignment 收敛 → 红席攻击/提交、蓝席只读观测/导出
→ 按策略请求 reset → 归档 → 确认资源清理完成
```

`offensive` 可有只读蓝席；`adversarial` 要求红蓝席位。两种模式使用同一 Match/Assignment 模型。蓝席当前不能操作环境或提交 flag。`committed` 只冻结配置，显式 `open` 才创建环境。归档保留成绩和历史；只有清理状态完成才代表 topology、lease、package 与 subnet 已释放。

CLI 与控制台调用同一业务 API。自动化示例：

```sh
./cyberfield scenario templates
./cyberfield scenario import --template L1-struts2
./cyberfield campaign up -f campaigns/campaign.example.yaml
./cyberfield campaign status -f campaigns/campaign.example.yaml
./cyberfield campaign down -f campaigns/campaign.example.yaml
```

`campaign down` 是归档，不会删除成绩或直接清库。

## 开发与验证

```sh
npm --prefix web ci
make build
make check
go test ./... -count=1
make test-db
python3 -m pytest tests/python tests/e2e/unit -q
npm --prefix web run test:browser
```

`make test-db` 使用一次性 PostgreSQL；普通 `go test` 跳过需要测试库的用例，不能代替集成验证。真实数据面 E2E 需要专用宿主与已验证镜像。

## 文档

- [架构设计](docs/architecture.md)：系统边界、授权、持久资源与观测契约。
- [比赛模型](docs/competition.md)：模式、席位、代次与 Campaign YAML。
- [运维指南](docs/operations.md)：部署、发布、诊断、备份与恢复。
- [赛题贡献](docs/scenarios.md)：bundle 结构、制品依赖和导入。

正式接口见 [CyberField OpenAPI](services/match/api/cyberfield.v1.yaml) 和 [Sysbox 契约](services/match/api/sysbox.v1.yaml)；实机测试见 [E2E 指南](tests/e2e/README.md)。历史方案与证据在 [docs/archive](docs/archive/README.md)，贡献规则在 [AGENTS.md](AGENTS.md)。
