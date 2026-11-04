# sysfield

Agent 攻防竞赛与评测平台。仓库包含公开主站、公开 benchmark 和需要认证的比赛平台 sysfield-match。

## 代码结构

| 目录 | 职责 |
| --- | --- |
| `apps/website` | Astro 静态主站、赛事公告、中英文内容和首页演示 |
| `apps/benchmark` | React/Vite 评测组件开发预览，不单独生产部署 |
| `apps/match` | React/Vite 比赛与管理界面，挂载于 `/match/` |
| `services/match` | Go 模块化单体、API 契约、数据库迁移 |
| `packages/ui` | 基础组件、design tokens、公共站外壳 |
| `packages/benchmark` | 评测展示组件及公开结果格式 |
| `tools/benchmark-publisher` | 经审核的公开结果离线发布工具 |
| `campaigns` | 比赛配置与不可变赛题 bundle |
| `deploy`、`scripts` | 部署资产与运维 CLI |
| `tests` | 跨应用浏览器测试、Python 与隔离环境验收 |

主站负责所有公开页面，包括 `/benchmark/` 与 `/en/benchmark/`；评测工作区由 `packages/benchmark/view` 提供，`apps/benchmark` 仅保留独立开发预览。应用不互相导入源码，公共展示不依赖登录会话或私有比赛数据。当前 benchmark 展示待发布状态，尚未接入真实榜单。

## 本地开发

需要 Node.js 22、pnpm 10.20.0；Go 版本以 `go.work` 和模块文件为准。

```sh
corepack enable
corepack prepare pnpm@10.20.0 --activate
pnpm install --frozen-lockfile
pnpm --filter @sysfield/website dev
```

应用名称为 `@sysfield/website`、`@sysfield/benchmark`、`@sysfield/match`。构建后可运行 `node scripts/preview-sites.mjs`，在端口 4188 联合预览主站（含评测）与比赛 UI；该预览不代理后端。

## 验证

```sh
pnpm build
pnpm check
pnpm lint
pnpm test:sites
pnpm test:benchmark
make test-unit
python3 -m pytest tests/python tests/e2e/unit -q
```

`pnpm test:sites` 需要已构建的 website、match 及 Playwright Chromium。比赛 UI 的独立测试运行 `pnpm --filter @sysfield/match test:browser`。`make check` 另含 Go vet、比赛 UI 格式检查与文档链接检查；`make test-db` 使用一次性 PostgreSQL。普通单元测试不能替代真实数据库与隔离宿主验收。

## 部署

从 `.env.example` 创建权限受保护的 `.env`，按[运维指南](docs/operations.md)配置实例身份、认证、数据库、接入与观测存储，然后执行：

```sh
make config-check
make up
make health
```

Makefile 从 `.env` 读取默认实例和 profiles。公开页面、`/benchmark/` 与 `/match/` 由同一 nginx 入口托管，API 路由见 `deploy/nginx.conf`。

`cyberfield` CLI、`CYBERFIELD_*` 配置、后端 Go 模块路径及既有持久身份仍保留兼容名称。仓库和品牌更名不代表数据库、实例卷或运行数据已经迁移；不要直接删除 `.cyberfield/`。

## 文档

- [文档导航](docs/README.md)：现行指南、规划与历史资料的边界。
- [架构](docs/architecture.md)：应用边界、Match 授权与资源、观测契约。
- [前端设计与开发](docs/frontend.md)：目录、样式、翻译、路由和测试。
- [比赛模型](docs/competition.md)与[比赛运行](docs/campaign.md)：生命周期、席位及管理员流程。
- [运维](docs/operations.md)与[部署](deploy/README.md)：配置、发布、备份与恢复。
- [赛题贡献](docs/scenarios.md)、[API](services/match/api/cyberfield.v1.yaml)、[Sysbox 契约](services/match/api/sysbox.v1.yaml)。
- [贡献约定](AGENTS.md)、[E2E 验收](tests/e2e/README.md)、[历史资料](docs/archive/README.md)。
