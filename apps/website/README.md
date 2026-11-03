# @sysfield/website

Astro 静态主站，保留现有 React 内容组件与共享 design token。首页、产品、关于及 404 在构建时生成 HTML，只有首页比赛演示通过官方 React integration 作为交互岛加载。

```sh
pnpm --filter @sysfield/website dev
pnpm --filter @sysfield/website build
pnpm --filter @sysfield/website check
```

页面入口在 `src/pages/`，共用 `src/layouts/SiteLayout.astro`。不依赖客户端 Router、认证会话或后端渲染服务。`dist/product.html` 和 `dist/about.html` 对应无扩展名 URL，由 `deploy/nginx.conf` 解析；未知地址返回 404，不回退到首页。

主站与独立 benchmark 复用 `@sysfield/site-shell`。「比赛」始终指向 `/`，只有右上角参加比赛按钮进入 `/match/auth/continue?choose=1`。本轮保持原文案、浅色主题及 token，不加入语言或主题切换。
