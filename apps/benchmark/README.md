# @sysfield/benchmark

评测展示组件的独立开发预览。只渲染 `@sysfield/benchmark-view`，不拥有生产路由、导航、页脚或主题存储，不单独部署到 `/benchmark/`。

```sh
pnpm --filter @sysfield/benchmark dev
pnpm --filter @sysfield/benchmark build
```

开发预览可加 `?lang=en` 查看英文组件。实际生产页面由 website 在 `/benchmark/` 和 `/en/benchmark/` 承载，统一管理语言、主题和导航。

组件源码、翻译、交互与 CSS 位于 `packages/benchmark-view/src/`。修改组件后执行根目录 `pnpm build && pnpm test:sites`，验证主站集成。展示组件不依赖会话或私有比赛数据；结果仍为待发布状态。

见[组件说明](../../packages/benchmark-view/README.md)和[前端指南](../../docs/frontend.md)。
