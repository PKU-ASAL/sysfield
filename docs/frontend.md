# 比赛前端设计与开发

本仓库只维护 `apps/match`，使用 React/Vite/TypeScript，挂载于 `/`。公开网站、项目页和 Benchmark 已迁至独立的 `sysevolve-project-page` 仓库。

本文只说明比赛前端如何组织、维护和验证；系统边界见[架构](architecture.md)，部署入口见[应用部署](deployment.md#独立域名与应用入口)。

## 目录与依赖

`src/app` 负责路由、身份门禁与布局；`src/features` 负责业务页面与请求。继续使用 cookie/CSRF 客户端和 `useResource` 身份边界，区分加载、空结果与失败状态。

基础组件位于 `apps/match/src/components/ui`，通过 `@/components/ui/*` 导入；业务组件保留在 `src/components` 上一级。字体与基础主题位于 `src/styles/tokens.css`，由 `src/index.css` 引入。Tailwind 扫描本地源码。组件由本仓库独立维护，不依赖公共站或 vendor 制品。来源见[组件说明](../apps/match/src/components/ui/README.md)。

## 样式与身份

保留现有比赛主题及 `sysfield_match_theme` 偏好；公开站主题与比赛会话互不依赖。不要把公共站导航引入业务路由，也不要在 router 内实现业务规则。

## 验证与发布

```sh
pnpm install --frozen-lockfile
pnpm build
pnpm check
pnpm lint
pnpm --filter @sysfield/match format:check
pnpm --filter @sysfield/match test:browser
```

浏览器测试使用生产预览与模拟 API，不替代真实 Sysbox、WireGuard、Tetragon 验收。`deploy/images/web.Dockerfile` 仅打包比赛前端；代理契约以 `deploy/nginx.conf` 与 `apps/match/vite.config.ts` 为准，缺失资源必须返回 404。旧 `/match` 前缀已移除，前端、登录回跳和静态资源统一使用根路径。

部署见[应用部署](deployment.md#独立域名与应用入口)，禁止提交凭据、运行数据和测试产物。
