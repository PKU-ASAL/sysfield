# 应用独立部署与组合部署设计

状态：方案已获确认并实施；本文保留设计基线。当前操作指南见 [应用部署](../../app-deployment.md)。

## 目标与现状

支持 website、benchmark、match 独立构建和启动，或在一台服务器上组合部署；支持公开站点与比赛平台分布在不同服务器。独立域名为默认推荐方式，同时支持统一域名分路径。

目前生产 web 镜像合并 website 和 match，Compose web 依赖比赛后端。benchmark 的生产页面由 website 承载，apps/benchmark 仅是开发预览。实施须同步更新该应用边界及现行文档，不能把已有预览直接视为生产服务。

## 方案选择

采用独立应用镜像与可组合入口。相比仅增加开发命令，它覆盖生产需求；相比把所有应用做成任意路径挂载，保留既有路径可减少认证、资源地址和历史链接的迁移风险。

website 使用根路径；benchmark 保留 /benchmark/ 与 /en/benchmark/；match 保留 /match/。独立域名的根路径分别重定向至对应应用路径。因此独立域名与统一域名可使用相同应用资源，不要求不同构建 base。

独立 benchmark 复用 packages/benchmark/view 和公共展示包，具备生产所需导航、语言、主题、静态资源与错误页。website 继续支持嵌入 benchmark，以兼容现有单站部署；启用独立 benchmark 时，入口代理将评测路径交给独立服务，避免路由归属含糊。

## 部署拓扑

- 独立域名：website 位于 www.example.com；benchmark 位于 benchmark.example.com/benchmark/；match 位于 match.example.com/match/。服务器 A 可运行前两者，服务器 B 运行 match 及其平台依赖。
- 统一域名：www.example.com 的 / 交给 website，/benchmark/ 和 /en/benchmark/ 交给 benchmark，/match/ 及比赛 API、认证和观测相关路由交给比赛入口。
- 单机组合与跨服务器使用相同应用边界。跨服务器上游由显式配置提供，不依赖跨主机的 Compose 服务名解析。

静态资源必须可明确归属应用，避免独立构建的 /assets/ 路径碰撞。对每个应用的构建产物、语言页面、尾斜杠重定向和缺失资源执行验证。

## 链接与认证

公共站点的 website、benchmark、match 入口集中配置，兼容同源相对地址和显式 HTTPS 地址。跨站导航保留语言、比赛参数和必要查询参数。配置在静态构建时注入；修改公开地址需重建相关静态镜像，部署工具必须明确这一点。

match 的浏览器页面与 /auth、/v1、观测网关、Grafana 入口始终由同一公开 origin 承载。保持既有 cookie、CSRF、Origin、OIDC 和安全 return_to 校验，不引入跨域共享 cookie 或宽泛 CORS。公开主站仅链接到比赛入口，不参与比赛认证。

统一域名模式下，入口需转发完整的现有比赛路由集合，并正确保留可信的外部 HTTPS origin；不能仅代理 /match/。跨主机代理信任配置须与当前服务行为核对。

## 命令接口

以下为拟新增接口，不是当前可用命令：

```sh
make dev APPS="website benchmark"
make dev-website
make dev-benchmark
make dev-match
make build-apps APPS="website benchmark match"
make deploy-apps APPS="website benchmark"
make deploy-apps APPS="match"
make stop-apps APPS="website benchmark"
make status-apps APPS="website benchmark match"
make logs-apps APPS="match"
```

APPS 仅接受三个已知名称，去重并拒绝空值或未知项。开发端口明确配置，默认绑定本机；组合开发进程在中断或子进程失败时统一退出。生产通过 Compose 后台运行并配置重启策略。

静态应用启动无需比赛 .env、数据库或运行环境。生产 match 表示比赛平台入口及必要依赖；运行环境与观测仍沿用现有显式配置和实例校验。不能把仅前端启动报告为完整比赛服务就绪。

保留 make up/deploy/down 等既有部署入口及兼容的合并 web 镜像。新入口应复用现有实例解析与 Compose 运维逻辑，不创建第二套比赛状态管理。

## 健康检查与停止边界

website 和 benchmark 使用各自静态健康检查，不调用比赛 /ready。match 继续验证后端 readiness。组合部署逐一验证所选应用，失败时返回非零状态。

停止指定应用只影响该应用容器，不删除持久数据，不归档比赛，不停止未选中的共享依赖。部署不会隐式迁移既有实例或同时启动第二个比赛控制器。

## 验证与交付

先添加能够展示当前缺口的测试，再实现选择器、构建与部署逻辑。覆盖非法名称、应用组合、独立静态部署不读取比赛配置，以及开发进程退出管理。

验证三种单独启动与组合启动、生产镜像构建、静态健康检查和未知页面/资源的 404 行为。浏览器验证两种域名拓扑的跨站导航、语言切换、深链、资源加载与重定向；match 认证与代理必须保留既有契约测试。

按贡献指南运行相关前端、Python、文档与跨应用测试。涉及真实比赛环境的验证须使用明确隔离的实例；未运行的镜像、认证或跨主机验收明确记录为未验证。

更新 Makefile help、README、贡献指南、前端架构、benchmark README 和部署文档，清楚区分开发预览、静态生产部署与完整比赛服务。
