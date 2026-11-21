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

## 表格分页与队伍选择

客户端分页表格默认每页 10 条，分页栏支持切换为 10、25、50 或 100 条；切换条数、排序或筛选会回到第一页，数据减少时页码收敛到有效范围。

队伍页表头的复选框仅选择当前页未激活队伍；筛选栏的“选择全部筛选结果”选择所有分页内符合筛选条件的未激活队伍，按钮计数是符合条件的队伍数。分页、修改每页条数和筛选不会清除已有选择，已选计数包含其他页和之前筛选下选中的队伍，可用“清空选择”重置。邀请导出的资格与签发规则见[比赛管理](competition.md#管理操作确认)。

队伍页使用剩余视口高度展示表格，长列表在表格区域内滚动，表头固定，筛选与分页栏保留在表格外。窄屏或高度不足时允许页面纵向滚动以保持操作可达；列宽超过可用空间时仅表格横向滚动。其他页面默认仍使用内容高度布局。

## 成绩榜单视图

排行榜默认显示 A 榜，B 榜作为相邻标签按需加载。选手 B 榜只展示排名、队伍、分数以及读取/失败状态，不渲染扣减来源、环境明细或配置；这不是后端权限收紧，既有 API 的授权范围保持不变。

管理员在页面顶部选择比赛，A 榜先显示排名再显示趋势；B 榜保留扣减与环境明细，明细默认折叠并有独立游标分页。服务配置在对话框打开时读取当前值，编辑期间轮询不覆盖输入；截止时间以本地时区编辑、UTC 提交。只修改发布方时保留原截止时间的秒精度。比赛或角色变化会重置标签与分页，旧响应仍由 useResource 身份边界隔离。
