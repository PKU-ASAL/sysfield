# 比赛演示样式

`../environment.css` 是唯一导入入口，保持以下组合顺序：

1. `layout.css`：演示基础变量、视角切换和列布局。
2. `scene.css`：场景地图、路径、节点说明、图例与播放控制。
3. `agent.css`：红队 AgentTree 的演示适配。
4. `provenance.css`：蓝队溯源图、原始日志与节点图例。

公共 AgentTree 与溯源图组件自身的样式仍位于 `src/components/`。这里仅维护演示适配；主站暗色覆盖仍由 `src/styles/appearance.css` 管理。响应式规则与目标组件放在同一文件，避免新增全局覆盖层。

修改后运行 `pnpm build && pnpm test:sites`，核对红蓝两种视角、完整树形、日志滚动和窄屏布局。
