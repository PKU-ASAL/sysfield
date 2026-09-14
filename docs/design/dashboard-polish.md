# Dashboard 与导航优化实施计划

目标：修复比赛切换崩溃，统一现有 Base Nova 设计语言，以官方 shadcn Chart 展示真实数据。

设计选择：沿用蓝色主色、深浅主题和现有任务路由。相比仅更换颜色，此方案同时解决数据上下文与交互；相比整体更换 preset，能保留现有业务组件和正在进行的改动。

技术：React 18 / Vite / Tailwind 4 / shadcn Base UI / Recharts。React Native 技能仅采用可迁移的派生状态、服务端 fallback 与设计系统组织原则，不添加原生模块。

- [x] `web/tests/workspace.spec.ts`：先复现桌面及移动端切换器、榜单比赛过滤、SLA 请求比赛错误。
- [x] `web/src/app/AdminApp.tsx`：菜单 label/items 放入官方 Group，比赛状态使用现有中文映射，切换保留有效任务路径；键盘和移动抽屉验证。
- [x] 用官方 CLI 添加缺少的 chart、toggle-group，审阅生成文件；现有组件不覆盖。
- [x] `score-trend.tsx`：官方 LineChart/ChartContainer/Tooltip/Legend，统一 chart token；保留时间及累计得分语义，支持空值、单点、同名不同比赛。
- [x] `views/scoreboard.tsx`、`views/sla.tsx`：比赛路由决定数据范围，全局入口保留筛选。复用 useResource 处理首次加载、失败、重试和过期请求。趋势/排名独立资源；SLA 每 30 秒刷新。
- [x] 概览统计使用 Card，环境阶段分布使用官方 BarChart；SLA 正常、异常、无采样独立计数，摘要图配文字状态。
- [x] `index.css` 和共享状态组件：统一字体 token，去除持续状态闪烁，保留 reduced-motion；小屏标题工具栏换行，表格局部滚动。
- [x] 运行 `npm run build`、`npx playwright test`；375/768/1440px 和深浅主题截图审查。独立代码评审后修复重要问题。

验收：点击切换器不会白屏；比赛榜单不展示其他比赛；SLA 请求使用当前比赛；图表有轴、tooltip、图例与真实空态；页面不水平溢出；失败可重试且不会把旧比赛结果串入新页面。


验证结果（2026-09-14）：TypeScript/Vite 构建通过，23 项 Playwright 回归通过。检查了 375/768/1440px 的浅色/深色仪表盘截图。独立评审发现并修复了多队伍图表中的单点不可见以及测试主题初始化问题。

范围补充：测试暴露选手端旧入口仍使用聚合请求及管理 API，因此改为 React Router、独立身份读取、选手端 scoreboard/SLA API、独立题面工作区；保留个人成绩、激活和下载功能。图表按需加载，主 JS 从约 900 kB 降至约 510 kB（压缩前）；Vite 仍提示主块略超 500 kB。题面选择只修正前端展示，不改变服务端 API 的题面访问策略。
