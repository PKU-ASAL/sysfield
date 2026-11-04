# @sysfield/website

Astro 静态主站，保留现有 React 内容组件与共享 design token。首页、项目、关于及 404 在构建时生成 HTML，只有首页比赛演示通过官方 React integration 作为交互岛加载。

```sh
pnpm --filter @sysfield/website dev
pnpm --filter @sysfield/website build
pnpm --filter @sysfield/website check
```

页面入口在 `src/pages/`，共用 `src/layouts/SiteLayout.astro`。不依赖客户端 Router、认证会话或后端渲染服务。`dist/project.html` 和 `dist/about.html` 对应无扩展名 URL，由 `deploy/nginx.conf` 解析；未知地址返回 404，不回退到首页。

主站与独立 benchmark 复用 `@sysfield/site-shell`。「比赛」始终指向 `/`，只有首页活跃比赛卡片中的参加比赛按钮进入 `/match/auth/continue?choose=1`。中文保留现有文案与亮色 token；英文静态页面位于 `/en/`、`/en/project`、`/en/about`。主题支持亮色、暗色和跟随系统，偏好保存于 `sysfield-website-theme`，不与比赛工作区的主题存储混用。

翻译位于 `src/i18n/en.json`，React 组件通过 locale context 在渲染时翻译，不依赖修改已生成 DOM。主题初始化在 head 中执行以避免闪白；本地存储不可用时回退到系统偏好。benchmark 保持独立中文页面，比赛工作区不受影响。
