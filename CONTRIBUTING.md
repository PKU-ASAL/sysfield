# 贡献指南

从当前 `dev` 创建短期分支，通常向 `dev` 提交 PR；向 main 发布前由维护者做整体验收。先阅读[架构](docs/architecture.md)及受影响领域的现行指南，代码助手另遵循 [AGENTS.md](AGENTS.md)。

## 开发环境

| 工具 | 要求与用途 |
| --- | --- |
| Node.js | 22，与前端 CI 和镜像一致 |
| pnpm | 10.20.0，以根 `package.json` 为准；只维护根锁文件 |
| Go | 1.26.1，以 `go.work` 和两个模块文件为准 |
| Python | 3.12 用于 CI；本地测试需要 `pytest`、`pyyaml` |
| Playwright | 首次运行浏览器测试先安装 Chromium |
| Docker / Compose | 数据库集成与完整部署需要 |

```sh
corepack enable
corepack prepare pnpm@10.20.0 --activate
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
```

可用虚拟环境安装 Python 测试依赖；不要改动系统 Python。`make test-module` 默认使用 uv，也可通过 `PYTHON=python3` 指定已装好依赖的解释器。

## 本地开发与构建

先按[部署指南](deploy/README.md)启动后端与依赖（`make up`），再运行前端热更新：

```sh
make dev
```

等价于 `pnpm --filter @sysfield/match dev`，默认监听 `127.0.0.1:5173`，可用 `DEV_HOST` 和 `MATCH_PORT` 覆盖。`make dev` 只提供前端热更新，不是第二套部署方式；认证后端和完整服务仍由 Compose 栈提供。公开网站和评测的开发、发布与浏览器测试由独立的 `sysevolve-project-page` 仓库负责。

根 Go 模块保存赛题构建输入和测试辅助，服务模块位于 `services/match`。`go.work` 连接两个模块，但根目录 `go test ./...` 不会替代服务测试。

## 选择验证范围

先运行受影响模块的测试，再完成相应检查；跳过、取消或排队不算通过。

| 修改范围 | 验证 |
| --- | --- |
| 文档 | `pnpm check:docs` |
| 任一前端或共享包 | `pnpm build`、`pnpm check`、`pnpm lint` |
| 比赛 UI | `pnpm --filter @sysfield/match test:browser`、`pnpm --filter @sysfield/match format:check` |
| Go 服务 | `make build-api`、`make test-unit`；并发修改增加 `go test -race` |
| 数据库与迁移 | `make test-db`；它创建并回收一次性 PostgreSQL，不使用部署 `.env` |
| Python / 测试编排 | `python3 -m pytest tests/python tests/e2e/unit -q` |

`make build` 构建服务与前端；`make check` 运行 Go vet、前端 lint/格式/类型检查及文档检查。两者不能代替数据库、浏览器或真实环境测试。

真实数据面验收只在归属明确、空闲的隔离宿主上串行执行，要求已验证的 Sysbox 镜像和独立观测盘，见 [E2E 指南](tests/e2e/README.md)。本地开发或文档修改不应触发生产清理。

## 代码与 PR

- 比赛基础 UI 位于 `apps/match/src/components/ui`，主题位于 `apps/match/src/styles/tokens.css`，通过 `@/components/ui/*` 引用。保持组件 API，不依赖公共站源码或制品。
- Go 的 core 无 I/O，app 定义用例和端口，adapter 实现外部协议，cmd 只做装配。
- API 改动同步 OpenAPI 与消费者测试。已发布 SQL 迁移和校验和只能追加，不能重写。
- 不提交 `.env`、凭据、运行状态、私有遥测、生成缓存或测试产物。安全缺陷先联系维护者确认私密报告渠道，避免在公开 PR 中附敏感数据。
- PR 描述说明问题、最终行为、验证结果和未验证范围；目录移动说明兼容路径与部署影响。
- Makefile 目标按 `##@` 分区组织，并写一行“何时使用”；不要新增同义别名。新的部署或运维入口优先扩展现有分区，而不是另起一套命令。
- 使用仓库现有 Forgejo/Gitea 工作流，不绕过保护规则或必需检查。审查后有新提交时，验证必须对应新的提交。

## 文档维护

每个主题只保留一个权威说明：架构解释边界，比赛模型解释规则，部署解释准备与启动，运维解释诊断与恢复，组件 README 说明局部用法。其他位置使用链接，不复制完整流程。

- 产品名使用 **sysfield**，比赛子系统使用 **sysfield-match**。旧实例迁移和持久标识见[命名说明](docs/compatibility.md)，不要全局替换。
- 说明当前分支真实具备的能力；规划、赛事方案与演示不能替代实现契约。
- 命令从仓库根执行，注明必要前提。避免私有绝对路径、个人账号、机器瞬时状态和过期测试数字。
- 稳定指南保持 URL/标题锚点；迁移段落时更新入链或保留简短指向。
- 历史记录保留原名称、路径和结论，不回写成新版本。新方案和验收记录放入 `docs/archive/`；路线图只保留当前差距与验收条件。
- 运行 `pnpm check:docs`；检查本地链接、目录片段以及示例命令。脚本只验证本地资料，不证明外部网址、线上部署或产品宣传已被验证。

## 许可与来源

当前根目录尚未提供统一的 LICENSE。公开可见不等于已授予开源许可；正式开源前需维护者确定项目许可证。此次文档整理不替维护者选择许可证。

保留引入组件、设计参考和图标的来源及各自许可证；具体说明就近放在组件或资源 README 中。不要把 affectUI 风格的独立还原组件描述成官方源码，也不要给第三方材料套用未经确认的项目许可证。
