# 贡献指南

从当前 `dev` 创建短期分支，通常向 `dev` 提交 PR；向 main 发布前由维护者做整体验收。先阅读[架构](docs/concepts/architecture.md)及受影响领域的现行指南，代码助手另遵循 [AGENTS.md](AGENTS.md)。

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

默认部署产物为容器镜像：`make build` 通过实例 Compose 配置构建镜像，`SERVICE=web` 可缩小范围，不启动容器。本地 Go 构建使用 `make build-binary`，输出到 `bin/`（可指定 `BINARY_DIR`）；本地前端构建使用 `make build-web`。旧 `build-api` 已移除。

先按[部署指南](docs/guides/deploy.md)启动后端与依赖（`make up`），再运行前端热更新：

```sh
make dev
```

等价于 `pnpm --filter @sysfield/match dev`，默认监听 `127.0.0.1:5173`，可用 `DEV_HOST` 和 `MATCH_PORT` 覆盖。`make dev` 只提供前端热更新，不是第二套部署方式；认证后端和完整服务仍由 Compose 栈提供。公开网站和评测的开发、发布与浏览器测试由独立的 `sysevolve-project-page` 仓库负责。

根 Go 模块保存赛题构建输入和测试辅助，服务模块位于 `services/match`。`go.work` 连接两个模块，但根目录 `go test ./...` 不会替代服务测试。

## 选择验证范围

按[测试与验收](tests/README.md)选择受影响层的验证，先聚焦再扩展；跳过、取消或未调度不算通过。

CI 的当前执行范围、证据判定和 runner 运维见 [CI 指南](tests/ci/README.md)。本地通过不代表服务器已执行，也不代替受影响的真实环境验收。

## 代码与 PR

详细标准见[代码标准](docs/agents/code-standards.md)，PR 语义变更与评审清单见[编码代理文档](docs/agents/README.md)。本节的规则与它们冲突时，以详细标准为准。

- 比赛基础 UI 位于 `apps/match/src/components/ui`，主题位于 `apps/match/src/styles/tokens.css`，通过 `@/components/ui/*` 引用。保持组件 API，不依赖公共站源码或制品。
- Go 的 core 无 I/O，app 定义用例和端口，adapter 实现外部协议，cmd 只做装配。
- API 改动同步 OpenAPI 与消费者测试。`services/match/tests/contract` 检查业务、认证及探针路由的双向覆盖、唯一 operationId、成功响应结构、路径参数、关键 wire 字段与认证状态码；这些有界检查不替代完整 OpenAPI 规范校验。行内 YAML 的描述含逗号时必须加引号。已发布 SQL 迁移和校验和只能追加，不能重写。
- 不提交 `.env`、凭据、运行状态、私有遥测、生成缓存或测试产物。安全缺陷先联系维护者确认私密报告渠道，避免在公开 PR 中附敏感数据。
- PR 描述说明问题、最终行为、验证结果和未验证范围；目录移动说明兼容路径与部署影响。
- Makefile 目标按 `##@` 分区组织，并写一行“何时使用”；不要新增同义别名。新的部署或运维入口优先扩展现有分区，而不是另起一套命令。
- 使用仓库现有 Forgejo/Gitea 工作流，不绕过保护规则或必需检查。审查后有新提交时，验证必须对应新的提交。

## 文档维护

每个主题只保留一个权威说明：架构解释边界，比赛模型解释规则，部署解释准备与启动，运维解释诊断与恢复，组件 README 说明局部用法。其他位置使用链接，不复制完整流程。

- 产品名使用 **sysfield**，比赛子系统使用 **sysfield-match**。旧实例迁移和持久标识见[命名说明](docs/guides/deploy.md)，不要全局替换。
- 说明当前分支真实具备的能力；规划、赛事方案与演示不能替代实现契约。
- 命令从仓库根执行，注明必要前提。避免私有绝对路径、个人账号、机器瞬时状态和过期测试数字。
- `docs/README.md` 是统一分类索引，根 README 只保留项目入口；不另维护逐文件清单。
- 合并主题时保留完整前提、限制和验证要求，更新仓库内链接、锚点及依赖路径的检查。删除旧文件，不为旧 URL 保留纯跳转页。
- 重复说明、已完成的任务清单和失效操作指南可以删除；Git 历史用于追溯。删除前核对引用、当前替代说明，以及是否承载独立的设计理由或验收证据。
- `docs/` 按读者的问题分目录：`get-started/`（第一次部署）、`concepts/`（设计与不变量）、`guides/`（按任务的操作步骤）、`runbooks/`（处置手册）、`reference/`（配置、迁移、契约）、`development/`、`agents/`（编码代理入口、子系统地图、代码标准与经验）、`project/`（路线图、变更记录、事故）。测试与 CI 文档在 `tests/` 里跟代码放在一起。每页顶部有 `title` 和 `description` 前置信息。`docs/agents/` 不复制产品契约，只做路由、标准和经验沉淀；`guides/` 只放操作步骤，契约仍以 `concepts/` 为准；根 `AGENTS.md` 是对代理的唯一入口。未开工事项和进行中的任务都记在 `docs/project/roadmap.md`。
- `docs/project/incidents/` 只记录真实发生并已定位的生产事故：被破坏的不变量、分层根因、证据、修复与可重复的回归入口。它不是任务看板或历史归档；模板、索引和故障模式矩阵见该目录 README。事故回归优先进入现有套件，不单独维护一次性脚本。
- 完成后更新权威指南及变更记录，删除路线图里对应的行。历史设计、过程和验收原件通过 Git/PR 追溯，不再维护 archive；历史结果不能改写成当前验证结果。
- 运行 `pnpm check:docs`；检查本地链接、目录片段以及示例命令。脚本只验证本地资料，不证明外部网址、线上部署或产品宣传已被验证。

## 许可与来源

项目以**木兰宽松许可证，第 2 版（Mulan PSL v2）**授权，完整条款见根目录 [LICENSE](LICENSE)，官方说明见 <http://license.coscl.org.cn/MulanPSL2>。分发或修改时保留该文件；许可证不要求每个源文件单独署名，但再分发时不得移除或替换许可证声明。

保留引入组件、设计参考和图标的来源及各自许可证；具体说明就近放在组件或资源 README 中。不要把 affectUI 风格的独立还原组件描述成官方源码，也不要给第三方材料套用未经确认的项目许可证。
