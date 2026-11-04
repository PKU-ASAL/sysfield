# AgentTree

主站环境演示使用的唯一维护版本。组件最初来自本仓库已移除的 `docs/agent-tree` 演示工程，是根据 affectUI 公开预览和 API 文档独立还原的实现，**不是 affectUI 官方源码**。原演示可通过 Git 历史查阅。

保留递归树、实测 SVG 连线、折叠、Motion 进出动画和 Radix 状态弹层。生产适配包括模拟指标、460px 容器断点、资源 URL 与几何验证标识；样式断点与连线测量必须同步修改。

- `agent-tree.tsx`、`model.ts`：组件与数据模型。
- `agent-tree.css`、`assets/`：组件样式与本地资源。
- `../../features/portal/environment/`：sysfield 演示数据、回放与主题适配。
- 根目录 `tests/browser/environment-replay.spec.ts`：折叠、连线、计数和回放回归验证。

不依赖独立 demo 工程，不访问真实比赛数据。运行 `pnpm build && pnpm test:sites` 验证。
