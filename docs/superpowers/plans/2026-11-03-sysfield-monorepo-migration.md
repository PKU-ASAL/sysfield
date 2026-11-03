# sysfield monorepo 迁移计划

**Goal:** 将当前项目整理为三个前端应用与一个比赛后端，实现统一 sysfield 品牌及同源路径部署，保留现有比赛行为与历史数据。

**Architecture:** `apps/website`、`apps/benchmark`、`apps/match` 独立构建；后端以单个 Go module 迁入 `services/match`。benchmark 展示版本化公开结果，不复制比赛执行系统。

**Tech Stack:** 现有 React/Vite、shadcn、Go、PostgreSQL；前端采用 pnpm workspace。本轮不同时迁移 Astro/Next，不引入任务编排框架或微服务拆分。

## 当前状态与范围

- 起始分支 `homepage`，新分支 `sysfield-next`。分支创建不会将工作区改动变成提交或备份。
- 当前有大量网站改动及未跟踪素材，也有独立的 `docs/architecture.md` 修改和观测保留计划。逐项审查，禁止 `git add .` 混合归档。
- 本文是分阶段迁移路线及验收门槛，不代表重构已开始。每阶段实施前按最新源码进一步拆成具体文件变更。
- 仓库远端改名、生产部署及持久运行身份调整不在本轮规划动作内。

## 全局约束

- 名称：项目 sysfield；比赛子系统 sysfield-match；评测子系统 sysfield-benchmark。
- 前端包名：`@sysfield/website`、`@sysfield/benchmark`、`@sysfield/match`。
- 主站 `/`；比赛 `/match/`；评测 `/benchmark/`。无尾斜杠地址统一跳转，并保留查询参数。
- 第一轮保留 `/v1`、服务端认证接口、观测网关和 Grafana 的现有代理契约。
- 不修改比赛领域实体 Match、生命周期、席位授权、资源 journal、计分和观测读取规则。
- 历史 SQL 及校验和保持原样；物理移动不等于迁移数据库。
- 不因仓库改名重建持久卷、数据库、Compose project、网络或观测身份。
- 真实环境 E2E 仅在已确认隔离且空闲的主机串行执行；未执行或跳过必须明确记录。

## 目标结构与归属

```text
apps/website/                  静态主站：首页、产品、关于
apps/benchmark/                独立评测展示与未来管理界面
apps/match/                    参赛者与管理员前端
services/match/{cmd,internal,api,migrations}/
services/match/{go.mod,go.sum}
packages/ui/                   真正跨应用使用的基础组件
packages/design-tokens/        视觉变量及字体，不含页面级全局 CSS
packages/benchmark-schema/     公开快照格式及验证
packages/match-client/         存在跨应用消费者时才抽出
 tools/benchmark-publisher/    发布工具（在发布契约阶段创建）
campaigns/                     场景源资产；不移动运行数据
 deploy/                       全系统部署编排
 tests/e2e/                    跨工程验收
 scripts/                      仓库级入口
 docs/                         现有文档先保持链接稳定，再按归属整理
```

应用不可 import 其他应用源码。首页 Agent/provenance 演示归 website；只有确实共用的 UI 放 packages。后端独有测试随服务走，Python 架构/部署契约测试及跨服务 E2E 先留根目录。

## 阶段 0：基线与迁移清单

**涉及：** `web/`、`docs/`、`Makefile`、`.gitea/workflows/test.yaml`、`.gitea/workflows/e2e-dsh.yaml`。

- [ ] 逐项审查当前 diff 和未跟踪文件，区分网站源码、素材源文件、独立文档工作；形成可复现的迁移前提交。不要提交 node_modules、构建产物或全部素材归档。
- [ ] 记录 HEAD、工具版本、前端 lockfile、现有路由和环境变量；选择并锁定经验证的 pnpm 版本，不使用浮动 latest。
- [ ] 运行基线：`make build`、`make check`、`go test ./... -count=1`、`python3 -m pytest tests/python tests/e2e/unit -q`；前端执行 `npm --prefix web run test:browser`。记录已有失败，不把已有失败归因于迁移。
- [ ] 盘点 `web`、根 Go 路径、OpenAPI、迁移目录在 Dockerfile、工作流、Python 测试、运维脚本、文档中的引用。

**出口：** 可恢复基线提交、已知失败清单、文件归属与路由映射；不改变业务行为。

## 阶段 1：抽出 website 和 benchmark，旧 web 暂留为比赛端

**涉及：** `web/src/main.tsx`、`web/src/app/PortalApp.tsx`、`web/src/features/portal/`、`web/src/components/`、新 `apps/` 与 `packages/`。

- [ ] 建立根 `package.json`、`pnpm-workspace.yaml` 及单一根 lockfile；从现有依赖版本迁移，不夹带依赖升级。
- [ ] 按实际使用提取 UI 与 tokens；验证 Tailwind 扫描共享源码、Base UI、React 单实例和公共字体资源解析。
- [ ] website 拆分 home/product/about 页面，移入演示组件及素材；移除全局 AuthProvider 与登录态比赛请求依赖。
- [ ] 首页活跃比赛区域改为维护的公开赛事数据，只有真实已配置的数据才显示；无配置使用明确空状态，不伪造比赛。
- [ ] benchmark 迁入独立应用，保留 Rank/Pareto、维度选择与统一未发布状态。
- [ ] 各应用导出自己的构建目录；让旧 `web/` 继续承载比赛工作区并通过同源路由访问，避免中间版本丢失页面。

**验收：** 三个构建可运行；主站和公开 benchmark 无需会话 API 即可显示；原参赛端测试保持通过。主站与 benchmark 的顶部导航通过正常链接跨应用跳转。

## 阶段 2：比赛前端迁入 apps/match，落地同源路由

**涉及：** `web/` → `apps/match/`、Vite 配置、三个路由入口、`deploy/` 中静态资源与认证代理配置、浏览器测试。

- [ ] 在与目录移动不同的提交中设置 Vite base 与 Router basename，分别匹配 `/match/`、`/benchmark/`、`/`。
- [ ] 清点硬编码链接、登录继续页、return_to、OAuth 回调、邀请链接、管理员路径和跨应用导航；只改浏览器页面地址，保持服务端接口代理。
- [ ] 配置代理优先级：API/服务端认证/观测路径优先，再 match、benchmark，最后 website。各应用 fallback 到自身入口，资源不存在应返回 404 而非 HTML。
- [ ] 明确旧 `/competitions` 到 `/match/` 的跳转；旧管理员及参赛深链按完整路由清单映射，保留参数，拒绝外部 return_to。旧 `/auth/continue` 浏览器入口跳转到比赛端对应页面。
- [ ] 修改根构建命令、浏览器测试启动方式和工作流缓存；清除旧 web 构建路径及不再使用的 npm lockfile。

**验收：** 深层路由刷新、登录退出、角色选择、旧链接、注册与邀请、页面 404、资源 MIME 类型、匿名访问控制均有浏览器测试。三个应用不会互相接管请求。

## 阶段 3：比赛后端移至 services/match

**涉及：** 根 `go.mod`、`go.sum`、`cmd/`、`internal/`、`api/`、`migrations/`，`deploy/images/cyberfield.Dockerfile`、Makefile、脚本和 CI。

- [ ] 整体移动 Go module，暂时保持 `github.com/pku-asal/cyberfield` 模块路径和二进制名不变，便于区分路径问题和更名问题。
- [ ] 同步 Docker build context/COPY、`go:embed` 迁移、OpenAPI 文件读取、测试 fixture 和代码生成路径。检查跨目录相对路径和运行时 CWD 假设。
- [ ] 根 `make build/check/test` 转发到 `services/match`；明确根 `go test ./...` 不再是后端测试入口。仅一个 module 时不要求引入 go.work。
- [ ] 核对历史迁移文件内容/校验和未变，业务代码无语义差异；运行数据根、挂载位置与备份路径不随源码移动。

**验收：** `cd services/match && go test ./... -count=1`、`make build`、`make check`、Python 契约测试通过；`make test-db` 使用一次性数据库验证迁移。镜像构建与配置校验通过后，另在隔离环境验证运行链路。

## 阶段 4：命名收敛与兼容

**涉及：** 包名、后端 module/import、命令入口、镜像/工作流、README、运维入口、配置解析及测试。

- [ ] 建立 old→new 命名表：主控 `sysfield-match`；gateway/archive/obs/wg 等保留职责后缀；exporter 等通用工具无需强行品牌化。
- [ ] 仓库远端路径确定后再迁移 Go module/import 为新仓库下的服务模块路径，避免猜测仓库所有者大小写或发布地址。
- [ ] 环境变量兼容旧名称；新旧值冲突必须明确报错或按文档化规则处理，不静默改变连接或数据位置。
- [ ] 盘点 Cookie、localStorage、指标名、label、镜像和脚本；对影响会话或观测归属的名称单独测试，不机械替换。
- [ ] 老部署继续沿用原 Compose project、数据库与卷身份。新安装可用新命名，现有实例另提供升级说明。

**验收：** 新旧配置兼容、冲突处理、登录态、观测归属、备份恢复均被验证。远端仓库重命名作为独立管理动作，不自动执行。

## 阶段 5：benchmark 发布契约

**涉及：** `packages/benchmark-schema/`、`tools/benchmark-publisher/`、`apps/benchmark/`。

- [ ] 定义 schemaVersion、benchmarkVersion、releaseId、publishedAt、指标单位、模型与 Agent 标识、公开结果记录。
- [ ] 公开输出使用字段白名单；不复制内部凭据、观测原文和参赛者私密身份。
- [ ] 为版本不匹配、重复记录、无效数值和未获发布资格的记录编写拒绝测试；未定义计分规则时不臆造指标计算。
- [ ] 发布为不可变快照，先上传内容后切换 current 指针；保留旧版本以便回滚。前端缓存策略区分指针与不可变内容。
- [ ] 初期保留空快照，不虚构结果；有真实评测后再接入受控的比赛结果导出。未来管理写入通过服务端或发布流水线实现。

**验收：** 非法快照拒绝、版本可切换、缓存一致性与发布回滚验证通过；公开读取不依赖比赛数据库或登录态。

## 阶段 6：完整验收与交接

- [ ] 三前端生产构建、lint、类型检查、格式检查和浏览器测试。
- [ ] 比赛后端单测、一次性数据库集成、Python 契约测试、文档链接和代理一致性检查。
- [ ] 在隔离空闲环境串行运行真实环境 E2E；记录环境、镜像与实际执行范围。
- [ ] 更新 AGENTS.md、README、架构/运维文档及所有规范命令，保留旧入口兼容说明。
- [ ] 提交按阶段组织；不要把所有变更挤进一次不可审查的改名提交。受保护分支检查通过后再合并。

## 回退与发布

每个阶段使用独立可审查提交。回退代码依赖已记录的基线提交，不使用破坏性清理。上线先完成备份和隔离环境验收；不因前端或目录回退撤销数据库历史。比赛运行期间不顺带切换持久身份或部署新版本。

## 推荐执行次序

基线 → 前端分离 → 路由与部署 → 后端搬迁 → 命名兼容 → 评测发布 → 完整验收。

前三个阶段完成即可获得三个独立前端，后端路径与更名可以随后评审。整个过程只在 sysfield-next 继续，当前线上实例不受分支创建影响。
