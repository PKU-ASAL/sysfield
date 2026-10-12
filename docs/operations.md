# 运维指南

本文只描述当前单实例的部署、比赛运行、诊断和恢复。执行生产命令前先确认 Compose project、环境文件、数据根、目标容器及镜像；无法确认归属时停止。Compose 服务与挂载见 [deploy/README.md](../deploy/README.md)，请求字段见 [OpenAPI](../api/cyberfield.v1.yaml)。

## 配置与日常命令

从 `.env.example` 创建受保护的 `.env`，配置主密钥、两个数据库、认证模式、Sysbox、固定 WireGuard 身份/控制凭据、Tetragon 镜像和 Grafana 密码。`CYBERFIELD_AUTH_MODE=oidc|local` 必须明确；本地模式首次启动的管理员密码写入数据库后应从部署配置移除。规范 `CYBERFIELD_AUTH_ORIGIN` 要与浏览器地址一致。不要在日志、赛题或版本库保存密钥。

```sh
./cyberfield config-check --project cyberfield --env-file .env
./cyberfield up --project cyberfield --env-file .env
./cyberfield health
./cyberfield status --project cyberfield --env-file .env
make logs SERVICE=cyberfieldd TAIL=200
```

`make` 是 CLI 的薄别名。CyberField 控制器与 Sysbox API 各只运行一个实例；worker 数量 1–64 只改变并行度，不提供另一套执行协议。浏览器使用 HttpOnly session/CSRF；Agent 凭据绑定 assignment、scope、generation，原文只显示一次。队伍登录 token 只换 session，不能当 API Bearer。

## 比赛运行与重置

管理员导入赛题、建赛、登记队伍，再显式开赛。Offensive 建队时按赛题顺序生成待激活环境；红队首次登录启动不超过并行上限的前几道题，后续按环境切换。Adversarial 由管理员在对局页选择红蓝配对和题目集合，一次生成该对局的环境记录。`committed` 不启动运行资源；队伍页管理准入、名单和登录 token，对局页管理 Match 与只读蓝队观察授权，环境页管理具体题目的状态与重置。旧版空 Offensive Match 可在对局页显式补齐环境。模式、权限和 YAML 见[比赛模型](competition.md)，bundle 的贡献方式见[赛题指南](scenarios.md)。

```sh
./cyberfield scenario import --dir ./my-scenario
./cyberfield campaign up -f campaigns/campaign.example.yaml
./cyberfield campaign status -f campaigns/campaign.example.yaml
./cyberfield campaign down -f campaigns/campaign.example.yaml
```

`campaign down` 只归档，不删除成绩或原始观测。只有 `assignment_cleanup=complete` 才证明 topology、lease、package 和 subnet 已释放。旧 peer 删除未获数据面确认时地址不可复用；不要手动删除 Assignment 或 Sysbox 元数据来缩短等待。

从旧逐题对局升级时，`018_legacy_match_membership.sql` 按不可变席位补齐聚合 Match 归属。同一 Offensive 红队若历史题目有不同蓝席，迁移会拒绝启动并指出比赛与红队，必须先核对历史授权，不能删席位或成绩行来绕过。Adversarial 历史多配对会分成独立 tenant；迁移前 Loki 已写入旧红队 tenant 的在线日志不会自动搬迁，规范 Tetragon 归档及 Assignment 导出仍保留完整证据。需要历史 Explore 可见性时应单独规划受控重建索引，不能清生产消费者游标。

重置需要原因和 `Idempotency-Key`。`reset_max=0` 禁用选手请求；offensive 仅红席可申请，adversarial 的参与席位申请须管理员审批，拒绝审批不消耗额度。`POST /v1/assignments/{id}/reset` 的成功只表示请求持久化；管理员在环境详情查看、批准/拒绝并跟踪状态。运行请求先撤销旧接入和资源，再原子切代；只有新环境 ready 才为成功。分数和历史观测保留。未确认的 journal 或 peer 会阻止切代；不要绕过审批或直接调用旧同步重置。详细历史推导留在[归档](archive/legacy/reset-requests-runbook.md)。

## 资源执行与诊断

Sysbox API 和 agent 使用同一验收镜像。控制面启动前检查 durable Apply、keyed Destroy、cleanup inspection 与 claim replay；不兼容时拒绝启动。Apply 的 key、输入摘要、revision 和 deadline 已持久固定，未知受理复用原 payload。失败 Apply 在新业务意图原子交接前仍占有资源。只有已确认运行结束与权威空库存允许删除元数据，单独 404 不足以判断释放。

资源积压时先看 Prometheus `runtime-operations` job 和 `resource-exporter` 的 `/runtime-metrics`：`cyberfield_runtime_operations` 是未释放所有权的行数，`cyberfield_runtime_oldest_age_seconds` 是最老操作年龄，`cyberfield_runtime_error_operations` 与 `cyberfield_runtime_backoff_operations` 是当前快照 gauge，不是累计重试次数。指标只允许固定 intent/status 标签。诊断不可达或数据库查询失败返回 503，不能按零积压处理。

只读检查未完成 journal 与 Sysbox 回执：

```sh
python3 scripts/runtime_recovery.py \
  --project cyberfield \
  --env-file /absolute/path/to/instance.env \
  --sysbox-url http://127.0.0.1:39876 \
  --limit 10 \
  --evidence /absolute/private/directory/runtime-evidence.json
```

端点必须是该实例唯一的 agent-connected API。`--after` 分页的每一页都是独立快照；输出只含允许公开的 ID、状态、回执和库存计数，证据文件新建为 0600。退出码 0 表示当前首页检查完整，不代表全部操作成功；2 表示未知、变化或部分证据。404、超时、过期 deadline 及单次空库存都不授权手工删除。修复供给后用同一兼容版本和更少 worker 恢复，不删 journal/迁移行，不重试可能已产生副作用的 guest 命令。细节与分类表留在[原诊断手册](archive/legacy/runtime-recovery-diagnostics.md)。

## 观测查询与导出

固定 Tetragon 是 `campaigns/observations` 的唯一 writer；Loki 与 process-exporter 从只读的已提交 manifest 各自追赶。消费者停机可补读归档；传感器停机、内核/队列溢出和提交前错误不能靠重放补齐。启用 observe 时确认 perf reader 就绪，检查 Tetragon 的内核、reader queue 与 gRPC listener 三阶段丢失计数。`cyberfield_observation_replay_diagnostics_available=0` 表示积压快照不可信，不能当零。不要清生产游标来让图表暂时恢复。

Grafana Explore 查询 Loki。蓝席在线 API `GET /v1/assignments/{id}/observations/stream` 接受纳秒 `start`/`end`（最长 24 小时）、可选 `event_type`、1–200 的 `limit`，返回 `pagination`。`has_more=true` 时跟随不透明 cursor，即使本页为空也继续；网关重启、权限变化或组内容改变后从头查询。密集时间戳超出有界预算时显式返回 422，不把失败显示成“暂无日志”。

完整取证用 `GET /v1/assignments/{id}/observations/export`，它从规范归档冻结 manifest 前缀，独立于 Loki。每个 NDJSON chunk 必须完整收到 `type=checkpoint` 才确认；`complete=true` 才说明整个快照完成。断线或 EOF 不代表成功，续传重试上一个已确认 cursor。每个 chunk 重新按席位和 generation 授权；不接受自选文件路径。CLI 会校验 checkpoint、数量与快照身份：

```sh
python3 scripts/observation_export.py \
  --base-url https://your-platform.example \
  --assignment assign-example \
  --token-file /private/path/to/read-token \
  --output /private/path/to/export
```

输出父目录须预先存在；同一命令可续传已完成 chunk，网关重启后使用新输出目录重新遍历。历史分页/导出协议细节和证据在[归档](archive/legacy/observation-operations.md)。

## 发布、备份与恢复

跨宿主发布记录源码提交、本地 image ID 与 registry `@sha256:` digest，不能互相冒充。`CYBERFIELD_IMAGE`、`CYBERFIELD_WEB_IMAGE`、`SYSBOX_IMAGE`、`CYBERFIELD_TETRAGON_IMAGE` 应是一组验收过的版本；Sysbox API/agent 用相同镜像。先在隔离实例跑相关 E2E，生产维护窗口中备份并验证，再启动兼容 Sysbox、控制面和 Web，检查 `/ready`、指标、归档与专门比赛的 ready/provision/归档清理。容器启动不等于发布完成。

旧实例迁移先用 `./cyberfield state preflight` 清点源 Sysbox home、卷和目标目录。`state copy` 仅复制明确归属的 home，不迁移全部容器或镜像。离线完整备份使用 `state backup`，随后 `state verify`；`make backup-db` 只备份平台数据库。备份前停止所有非数据库写入服务，保持两个数据库运行，保存两个 dump、Sysbox home、campaigns 归档及 ownership、消费者游标/进程状态和已配置服务身份。备份含密钥，目录 0700、敏感文件 0600；缓存、镜像和 Loki/Prometheus/Grafana 卷需要单独策略。

恢复演练在独立实例导入两个空数据库、home、campaigns 和服务身份，并验证成绩、身份、观测及接入，不让克隆的旧 lease 连接生产数据面。只有目标 Loki 为空且消费者停机时，才处理**恢复副本**的 Loki 游标和归档旁历史 `.loki-offset`；保留 JSONL、manifest 和 `.loki-time`。正常重启不清进度，绝不在生产原实例做这项清理。操作参数和旧数据布局细节在[归档原手册](archive/legacy/state-and-recovery.md)。

## 验证

```sh
make build
make check
go test ./... -count=1
make test-db
python3 -m pytest tests/python tests/e2e/unit -q
npm --prefix web run test:browser
```

`make test-db` 使用可自动清理的一次性 PostgreSQL；普通 Go 测试跳过集成用例，不能算数据库验证。真实 Docker/Sysbox/WireGuard/Tetragon E2E 在空闲专用宿主串行运行，明确指定经过验收的 `SYSBOX_IMAGE`；浏览器 mock 不证明真实数据面或 Firecracker。入口与依赖见 [E2E 指南](../tests/e2e/README.md)。新增 `/v1` API 同步更新 OpenAPI 与消费者测试；迁移只追加，不修改旧 SQL 或校验和。
