> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# Web UI/UX 实施计划

依据：已批准的 `web-uiux-redesign.md`。在现有工作区迁移功能，保留现有未提交的后端及认证改动。

目标：比赛上下文持久化至 URL；管理任务与选手做题拆成独立页面，补齐操作反馈和移动端布局。

技术：React 18、Vite、React Router 6、shadcn Base UI、Playwright。

- [ ] 路由基础：`web/src/app/routes.tsx` 定义嵌套路由；`AdminApp.tsx` 和 `ContestantApp.tsx` 分别提供身份边界。用 Playwright 验证深链刷新、前进后退、比赛身份不匹配和未知页面。
- [ ] 共享展示和数据：`components/page.tsx` 提供页面标题、加载/失败、分页及确认操作；`hooks/use-resource.ts` 提供带过期响应隔离和离页清理的读取。使用现有 API client，按页面加载。
- [ ] 管理比赛：`features/campaigns/` 提供列表、创建、上下文、概览和赛题；`features/participants/` 提供名单和导入；`features/access/` 提供链接和比赛码；`features/environments/` 提供列表与详情。保留全部现有动作，使用真实链接与确认。
- [ ] 选手做题：`features/contestant/` 提供赛题列表和单题工作区，基础信息独立于榜单；从后端受控 package 读取题面，避免拼接披露档位。验证榜单 503 不影响进入赛题。
- [ ] 成绩与服务：`features/scoreboard/` 与 `features/availability/` 为两种角色共享展示，读取端点分别鉴权。管理端比赛筛选固定为 URL 上下文，时间范围进入 query，未知采样不算正常。
- [ ] 视觉整理：`web/src/index.css` 去除装饰光晕与静态卡片 hover，统一间距与字体、表格和服务时间轴窄屏布局。补充官方 shadcn 组件。
- [ ] 验证：`web/tests/workspace.spec.ts` 使用 API fixtures 覆盖刷新、历史、身份边界、部分导入失败、激活状态与关键空错态；执行 `npm run build` 和浏览器测试。375/768/1440px 截图检查。
- [ ] 独立代码审查：只审阅这轮前端改动和关联需求，修复重要发现，报告实际测试结果。

步骤之间自动继续；用户已批准实施，无需再次询问执行方式。认证 OAuth/memberships/join 保持独立项目，不新增不可用入口。测试关注可观察行为而非组件实现。
