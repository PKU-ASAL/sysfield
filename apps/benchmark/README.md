# @sysfield/benchmark

独立 React/Vite 公开评测展示，挂载于 `/benchmark/`，源码位于 `src/features/benchmark/`。当前展示 Rank、Pareto 与待发布状态；不访问认证会话、比赛数据库或实时比赛结果。

```sh
pnpm --filter @sysfield/benchmark dev
pnpm --filter @sysfield/benchmark build
pnpm --filter @sysfield/benchmark check
```

Rank 支持表格内部滚动，Pareto 横轴可切换耗时和成本。两个视图保持相同结果区域高度。当前为中文亮色界面，与主站共享 design tokens、导航、页脚和分类图标。

未来公开结果使用 `packages/benchmark-schema` 定义的格式，经审核后由 [离线发布工具](../../tools/benchmark-publisher/README.md) 发布；工具存在不代表 UI 已接入数据。

布局约定见 [前端指南](../../docs/frontend.md)，生产路由见 `deploy/nginx.conf`。根目录 `pnpm test:sites` 运行跨应用浏览器测试，`pnpm test:benchmark` 验证发布格式与工具。
