# @sysfield/benchmark

可独立部署的公开评测站，复用 `@sysfield/benchmark-view` 和 `@sysfield/site-shell`，提供导航、语言与主题控件，不依赖比赛会话或私有数据。实际结果仍为待发布状态。

```sh
make dev-benchmark
make build-apps APPS="benchmark"
make deploy-apps APPS="benchmark" PUBLIC_ENV=/absolute/config/public.env
```

入口为 `/benchmark/`、`/en/benchmark/`，生产根路径跳转到中文入口。资源位于 `/benchmark/assets/`。开发仍支持 `?lang=en`。website 保留嵌入式评测页，独立部署时由入口决定评测路径归属。

公开地址、独立域名与统一域名配置见[应用部署](../../docs/app-deployment.md)，组件实现见[评测组件](../../packages/benchmark/view/README.md)。
