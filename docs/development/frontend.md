---
title: 前端
description: 比赛界面的路由、数据请求、组件与主题约定。
---

# 比赛前端设计与开发

本仓库只维护 `apps/match`，使用 React/Vite/TypeScript，挂载于 `/`。公开网站、项目页和 Benchmark 已迁至独立的 `sysevolve-project-page` 仓库。

本文只说明比赛前端如何组织、维护和验证；系统边界见[架构](../concepts/architecture.md)，部署入口见[应用部署](../guides/web-entrance.md#独立域名与应用入口)。

## 目录与依赖

`src/app` 负责路由、身份门禁与布局（`AdminApp.tsx`、`ContestantApp.tsx`）；`src/features` 按领域（`auth`、`campaigns`、`contestant`、`dashboards`、`environments`、`participants`、`platform`）放业务页面与请求。请求经 `src/lib/api.ts` 的 cookie/CSRF 客户端，数据读取用 `src/hooks/use-resource.ts` 的 `useResource` 身份边界，区分加载、空结果与失败状态。

基础组件位于 `apps/match/src/components/ui`，通过 `@/components/ui/*` 导入；跨领域业务组件放在 `src/components` 下（`ui` 之外），如 `data-table.tsx`。字体与基础主题位于 `src/styles/tokens.css`，由 `src/index.css` 引入。Tailwind 扫描本地源码。组件由本仓库独立维护，不依赖公共站或 vendor 制品。来源见[组件说明](../../apps/match/src/components/ui/README.md)。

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

部署见[应用部署](../guides/web-entrance.md#独立域名与应用入口)，禁止提交凭据、运行数据和测试产物。

## 表格分页与队伍选择

客户端分页表格默认每页 10 条，分页栏支持切换为 10、25、50 或 100 条；切换条数、排序或筛选会回到第一页，数据减少时页码收敛到有效范围。

队伍页表头的复选框仅选择当前页未激活队伍；筛选栏的“选择全部筛选结果”选择所有分页内符合筛选条件的未激活队伍，按钮计数是符合条件的队伍数。分页、修改每页条数和筛选不会清除已有选择，已选计数包含其他页和之前筛选下选中的队伍，可用“清空选择”重置。邀请导出的资格与签发规则见[比赛管理](../guides/run-a-competition.md#管理操作确认)。

队伍页使用剩余视口高度展示表格，长列表在表格区域内滚动，表头固定，筛选与分页栏保留在表格外。窄屏或高度不足时允许页面纵向滚动以保持操作可达；列宽超过可用空间时仅表格横向滚动。其他页面默认仍使用内容高度布局。

## 选手赛题路线图

选手“我的对局”默认以路线图展示当前身份可见的非退休 Assignment，并可切换回卡片。图按 Match 分组，只用比赛赛题规则中明确的 `prerequisite_revision_ids` 连边；缺少 Match、前置 Assignment 或规则时显示关系不完整，不猜测依赖。循环关系拒绝连线并提示异常。连线指向后续赛题，多前置关系按全部完成解释，排序不会被当成依赖。

选中赛题仅更新路线高亮和详情，不启动或切换环境。解锁、强制开放/关闭、关闭收敛及管理员暂停均以 `contestant/me` 的服务端决策为准； flag 进度来自授权的 Assignment progress 接口，错误/加载中/空进度均与未完成分开。完成进度不是访问许可。只读蓝队席位不读取红席 flag 进度，继续进入既有观测页面。详情入口沿用原赛题和观测路由；开放的赛题即使处于暂停、关闭收敛或环境归档状态，也保留只读详情入口，运行操作仍由详情页和服务端限制。

路线图的进度读取每轮最多 4 个并发，并随当前选手 Match 身份与 Assignment generation 隔离，15 秒刷新。屏幕窄时图在自身区域内横向滚动，详情面板移到图下方；节点支持键盘方向键及 Home/End 导航。发布状态语义与前置完成定义见[比赛管理](../guides/run-a-competition.md#完成的精确定义)。

## 平台使用 SKILL

选手导航在红席队伍下新增「平台使用 SKILL」页。页面说明 `SYSFIELD_PORTAL_TOKEN` 的能力与泄露风险，提供「下载平台使用 SKILL」按钮，并列出当前账号签发的有效操作凭据及其撤销入口。下载是 `POST /v1/contestant/portal-package`：每次签发新凭据并返回 ZIP（`AGENTS.md`、单个 `skills/sysfield-portal-ops` skill、`.env`），旧凭据不自动撤销；网页端不再次展示原文。加载、无凭据和失败状态分开；ZIP 只存在于下载结果中，不写入页面状态或日志。

## 成绩榜单视图

管理员的队伍进度默认展示检查点矩阵。从排名进入指定队伍时打开紧凑表格并展开该队详情。两种视图共享搜索、快照和游标分页。每页可选 10、25 或 50 队，分页栏显示当前页码与本页队伍数，导出沿用当前页的筛选和条数。本页环境与检查点统计按 Assignment 去重，蓝席与观察者看到对应红席的进度。

比赛概览链接保留当前视图、A/B 榜、队伍筛选及选中的队伍 ID。管理员可以在 A 榜按队名或 ID 查找队伍，查看原始名次、高亮对应趋势，并进入已展开的队伍进度。跨天趋势按浏览器本地时间显示日期。概览的计分规则可展开查看当前策略与算例。

排行榜默认显示 A 榜，B 榜作为相邻标签按需加载。选手 B 榜只展示排名、队伍、分数以及读取/失败状态，不渲染扣减来源、环境明细或配置；这不是后端权限收紧，既有 API 的授权范围保持不变。

管理员在页面顶部选择比赛，比赛概览的 A 榜先显示得分趋势，再显示排名表；B 榜保留扣减与环境明细，明细默认折叠并有独立游标分页。服务配置在对话框打开时读取当前值，编辑期间轮询不覆盖输入；截止时间以本地时区编辑、UTC 提交。只修改发布方时保留原截止时间的秒精度。比赛或角色变化会重置标签与分页，旧响应仍由 useResource 身份边界隔离。
