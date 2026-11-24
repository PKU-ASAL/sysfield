# @sysfield/match

需要认证的比赛与管理界面，React/Vite 构建，挂载于 `/`。

- `src/app`：路由、认证门禁与布局。
- `src/features`：业务页面与请求；平台管理位于 `features/platform`。
- `src/lib`、`src/hooks`：cookie/CSRF 客户端与资源身份边界。
- `tests`：使用模拟 API 的生产预览浏览器测试。

```sh
pnpm --filter @sysfield/match dev
pnpm --filter @sysfield/match build
pnpm --filter @sysfield/match test:browser
```

基础 UI 原语在 `src/components/ui` 本地维护，主题位于 `src/styles/tokens.css`，不导入 website 或 benchmark 的源码。浏览器测试不替代真实 Sysbox、WireGuard、Tetragon 验收。业务规则见 [比赛模型](../../docs/concepts/competition-model.md)，应用边界见 [架构](../../docs/concepts/architecture.md)。
