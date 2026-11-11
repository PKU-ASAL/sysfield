# sysfield 命名与迁移

当前仓库为 `git.pku.edu.cn/oslab/sysfield`。新入口、环境变量、浏览器状态、镜像构建和运行默认值均使用 sysfield；旧仓库历史记录不代表新安装指令。

## 当前名称

| 用途 | 当前入口 |
| --- | --- |
| CLI | `./sysfield`、`scripts/sysfield.py` |
| 比赛 API/控制器 | `sysfield-match`，Compose 服务 `api` |
| 能力网关 | `sysfield-gateway`，服务 `gateway` |
| 接入数据面 | `sysfield-access`，服务 `access` |
| 观测消费者 | `sysfield-observation-consumer`，服务 `observation-consumer` |
| 本地压缩 | `sysfield-archive-worker`，服务 `archive-worker` |
| 配置 | `SYSFIELD_*`，新实例数据目录 `.sysfield/`、数据库默认 `sysfield` |
| 浏览器 | `sysfield_session`、`sysfield_oauth_flow`；主题 `sysfield_match_theme` |
| Go 模块 | 根 `git.pku.edu.cn/oslab/sysfield`，服务追加 `/services/match` |
| 契约与构建 | `services/match/api/sysfield.v1.yaml`、`deploy/images/sysfield.Dockerfile` |

前端 package 名称保持 `@sysfield/*`。比赛前端现在直接部署于独立域名根路径；旧 `/match` 路径已移除，不提供兼容跳转。认证和 API 路径仍为 `/auth/`、`/v1/`。现行部署见[比赛应用部署](app-deployment.md)。

## 有意保留的历史兼容

- 已发布 SQL 内容和校验和、已发布赛题 bundle、镜像 digest、历史报告与观测原文不改写。一次性历史工具 `scripts/retire_legacy_demo.py` 的目标仍限定原 `cyberfield-demo`，不会随品牌更名指向其他实例。
- flag HMAC、接入包加密和比赛码加密的历史域字符串保持不变；改名不能使已存摘要和密文失效。
- 运行资源前缀 `cf-`、凭据前缀和接口 `cfwg0` 保持持久身份，不根据品牌重新分配网络或运行环境。
- 读取器接受旧 `process.cyberfield_node`，新源写 `process.sysfield_node`。双字段不一致时报错；新源清除输入中的两个保留字段后重新归属。
- 观测盘在新卷标不存在时，可验证旧 `.cyberfield-observation-volume`；新标识存在但错误时不能退回旧标识绕过检查。
- 外部 Sysbox 可报告 `sysfield-runtime-v1` 或旧 `cyberfield-runtime-v1`，两者均必须满足同一 durable Apply、Destroy、cleanup、single API 和 claim replay 能力门槛。不会自动更新外部 Sysbox。
- 旧 cookie 不再作为认证凭据；`sysfield_team_session` 不再签发或读取，访问会话入口时与旧 `sysfield_session` 一并清除，用户需要重新登录。旧主题偏好一次性迁入新键。
- 备份工具认识旧控制器/消费者标签和身份文件路径；默认启动拒绝 `CYBERFIELD_*`，避免静默忽略旧配置。

这些兼容点只用于读取既有状态，不是继续提供两套产品入口。旧 `.cyberfield/` 和备份目录仍被 Git/Docker 排除。

## 旧实例升级

升级前停止该实例全部写入者，使用旧兼容版本完成完整离线备份，记录 project、数据根、实际 Docker 卷、数据库身份、镜像 digest 和未完成 journal。不要同时运行两套控制器或 WireGuard，不使用 `down --volumes`。

在私有目录转换配置：

```sh
./sysfield migrate-config --source /private/legacy.env --output /private/sysfield.env
```

工具只创建权限 0600 的新文件，不覆盖源文件、不运行 Docker、不移动数据。它只改配置键，保留原有值与 project/data root；要求源文件明确提供绝对数据根，拒绝混用或重复的新旧键、冲突的实例选择器；含旧变量名的插值必须先人工解析确认，工具不会猜测或输出失效引用。

转换文件为旧默认部署补充数据库身份及四个改名卷的显式映射。**这只是旧默认布局的候选值**：若原实例用自定义卷名、数据库或仅在进程环境中提供配置，必须对照实际容器/备份修正后使用。其他未改名卷仍由原 project 解析；不能改 project 来迁移它们。

重新构建应用和固定版本 Tetragon 镜像，旧二进制不会读取 `SYSFIELD_*`。镜像标签、OIDC client ID、公开 URL 等配置值不由转换工具猜测或替换。部署时明确传入新配置，确认容器挂载的是原卷，而不是新建空库。保留原主密钥、WireGuard 私钥和两种服务身份文件。

恢复后核对数据库、历史成绩、旧接入包读取、归档读取、源 ready 与消费者游标，再进行隔离验收。旧登录会话需重新登录；不要为测试清零生产游标。Prometheus 使用新 `sysfield_*` 指标名，旧历史序列仍保留，但默认图表不拼接跨版本序列。

如希望物理数据库、卷和数据根也不含旧名，应另做离线导出/恢复到新实例，验证后切换；本次源码更名不自动改名或删除任何实际资源。回滚使用原配置、匹配镜像及完整备份，不重写迁移历史。

## 新仓库发布与验收边界

新仓库 CI 的专用宿主标签为 `sysfield-e2e`，需要在新仓库注册合适的 runner 后运行实机套件。源码推送不等于该 runner 已配置或已完成数据面验收。

本迁移验证 Go/前端构建、单元/契约测试、浏览器测试、一次性 PostgreSQL、固定 Tetragon 构建和离线配置转换。未迁移实际数据库、未部署新控制器/传感器，也未执行真实 WireGuard/Sysbox/Tetragon 端到端验收。生产切换前必须在隔离实例演练旧状态恢复与回滚。
