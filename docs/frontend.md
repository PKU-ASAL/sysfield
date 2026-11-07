# 前端设计与开发

## 应用与路由

| 应用 | 技术 | 公开路径 | 数据边界 |
| --- | --- | --- | --- |
| website | Astro + React | `/`、`/project`、`/about`、`/competitions/geekgame-2026` 及 `/en/` 对应页面 | 构建时内容；首页环境图为演示 |
| benchmark-view | React 组件 | 主站 `/benchmark/`、`/en/benchmark/` 内嵌 | 当前仅待发布状态，不读取比赛数据库或会话 |
| benchmark | React/Vite | `/benchmark/`、`/en/benchmark/` | 独立公开站点，复用评测组件 |
| match | React/Vite | `/match/` | 经 cookie/CSRF 客户端访问比赛 API |

Astro 生成静态 HTML，React 内容组件在构建时渲染，首页环境演示和 benchmark 工作区作为客户端交互岛加载。公共导航与页脚顺序为“比赛、评测、项目、关于”。导航中的“比赛”展开概览和近期赛事；首页活跃比赛卡片与赛事公告提供比赛平台入口。赛事第一阶段报名链接与第二阶段 sysfield 入口分别维护。

合并部署的生产路由以 `deploy/nginx.conf` 为准，独立部署使用 `deploy/nginx/` 下的配置；旧 `/product` 转向 `/project`，`/evaluation` 转向 `/benchmark/`。修改路由时同步 `scripts/preview-sites.mjs` 和浏览器测试。未知主站页面返回 404，缺失资源不能回退成 HTML。

## 目录与依赖

```text
apps/website/src/
  pages/                 Astro 路由，包括 en/ 和 competitions/
  layouts/               HTML 文档、主题初始化、公共外壳
  data/competitions/     赛事公开文案与信息
  features/portal/       首页、项目、关于、赛事及环境演示
  components/            AgentTree、provenance graph 等局部组件
  i18n/                  中文文案映射与英文翻译
  styles/                主站页面、主题偏好和赛事样式
apps/benchmark/src/     独立评测站，复用共享导航与页脚
packages/
  ui/
    components/          shadcn UI 原语，包名 @sysfield/ui
    design-tokens/       基础主题与品牌变量
    site-shell/          导航、页脚与分类图标
  benchmark/
    view/                Rank、Pareto、筛选与空状态
    schema/              公开结果格式
```

应用不得互相导入源码。仅复用展示组件时优先放入 `site-shell`，低层 UI 原语放入 `ui/components`；业务、认证和比赛请求留在 match。不要为了一个页面引入新的通用包。

## 样式与设计

公共站采用米白底色、北大红强调色和 Geist 字体。主站亮暗主题以 CSS 变量切换，偏好保存在 `sysfield-website-theme`；首屏在 head 初始化以避免闪白。benchmark 同样使用主站的中英文路由和亮暗主题，组件通过 `locale` 接收语言，不读取全局存储；match 的主题与身份状态独立维护。

- `packages/ui/design-tokens/base.css`：Tailwind、字体、UI 语义变量与基础规则。
- `packages/ui/design-tokens/site.css`：公共站品牌及分类色变量。
- `packages/ui/site-shell/src/site.css`：公共站布局、导航、页脚与共享展示规则。
- `website/src/styles/pages.css`：页面样式入口，按序导入 `pages/home.css`、`project.css`、`shared.css`、`about.css`。
- `website/src/styles/appearance.css`：主站主题切换、偏好控件及演示主题适配。
- `website/src/styles/competition.css`：静态赛事公告的窄栏排版。
- `packages/benchmark/view/src/benchmark.css`：评测工作区与结果空状态。

首页演示的 `environment.css` 只负责按序导入 `styles/layout.css`、`scene.css`、`agent.css`、`provenance.css`；组件断点与样式在对应文件维护。

包按 `ui` 与 `benchmark` 分组，包名及 `@sysfield/*` 导入保持稳定。新增包须放入对应分组并满足 `pnpm-workspace.yaml` 的匹配范围。

在所属规则中修改样式，避免在文件尾部不断追加覆盖。公共站样式不能影响 match。Rank 与 Pareto 共用固定结果视口，内容在内部滚动，切换不能移动页脚；骨架仅表达尚无已发布结果，不展示虚构成绩。

## 内容与翻译

中文文案作为翻译键，英文统一位于 `website/src/i18n/en.json`，通过 `useTranslation()` 使用。同一中文在不同位置需要不同英文时，使用 `t(中文, 上下文键)`，对应英文仍统一放入字典；不要在组件内复制双语文案。赛事长文案在 `src/data/competitions/` 维护，由页面负责排版。翻译在渲染时完成，不遍历并替换已生成的 DOM。

添加赛事时同时维护中英文 Astro 路由、公开内容、导航列表和首页赛事信息。不要把宣传描述当作平台已实现能力；实际权限与计分以服务契约为准。

## 组件来源

AgentTree 的唯一维护版本在 website 的 `src/components/agent-tree/`。原独立 `docs/agent-tree` 工程已移除，来源与适配说明保留在组件 README 中。溯源图来源见 `src/components/provenance-graph/README.md`；图标来源见 `public/agent-marks/README.md`。

## 验证与发布

```sh
pnpm build
pnpm check
pnpm lint
pnpm test:sites
pnpm test:benchmark
node scripts/check_docs_links.mjs
```

跨应用测试位于 `tests/browser/`，配置为根目录 `playwright.sites.config.ts`。测试服务器使用 website（含评测页）与 match 的构建产物，不访问真实 Sysbox。首次运行需安装 Playwright Chromium：`pnpm exec playwright install chromium`。

检查桌面和窄屏、中英文、主站亮暗主题、键盘焦点、缺失路由及 Rank/Pareto 高度稳定。构建产物由 `deploy/images/web.Dockerfile` 打包；具体部署与回滚遵循运维指南，不提交本地 `.env`、构建缓存或测试截图。

独立构建、组合启动和生产跨服务器部署见[应用部署](app-deployment.md)。公共链接通过共享 `publicLink` 和构建时 `PUBLIC_*_ORIGIN` 配置；独立 benchmark 资源位于 `/benchmark/assets/`，不会占用其他应用资源路径。
