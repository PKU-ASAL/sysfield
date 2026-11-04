# @sysfield/website

Astro 静态主站。`/`、`/project`、`/about`、`/benchmark/`、`/competitions/geekgame-2026` 及对应 `/en/` 页面在构建时生成 HTML；首页环境演示与 benchmark 工作区加载 React 交互岛。

```sh
pnpm --filter @sysfield/website dev
pnpm --filter @sysfield/website build
pnpm --filter @sysfield/website check
```

路由位于 `src/pages/`，公共文档外壳为 `src/layouts/SiteLayout.astro`。赛事内容位于 `src/data/competitions/`，英文翻译统一在 `src/i18n/en.json`。

通过 `@sysfield/site-shell` 统一管理所有公开页面的导航、页脚和偏好控件。评测页嵌入 `@sysfield/benchmark-view`，没有独立外壳或 iframe。比赛导航是概览与赛事列表的下拉菜单；首页赛事卡片和赛事公告提供 `/match/` 入口。主站支持中文、英文、亮色、暗色和跟随系统，不依赖认证会话。

样式边界、目录约定、测试与部署见 [前端指南](../../docs/frontend.md)。根目录执行 `pnpm build && pnpm test:sites` 验证公开页面与比赛入口之间的跳转和展示。
