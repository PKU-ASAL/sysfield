# 运行指南

部署布局见 [deploy/README](../deploy/README.md)。旧安装更新前参照 [状态迁移与恢复](operations/state-and-recovery.md)。reset/clean 现在归档并等待资源释放，保留成绩和记录，不再直接删除数据库。

本文只描述当前实现。历史方案放在 `docs/archive/`，不属于现行接口或部署流程。

## 配置

复制 `.env.example` 为 `.env`。密钥只放 `.env`，不进入 git、镜像、日志或赛题目录。

必须配置：

- `CYBERFIELD_MASTER_KEY`：保护 canary、比赛码和接入包。
- `CYBERFIELD_AUTH_MODE=oidc|local`：显式选择管理控制台登录方式。
- `oidc` 模式配置 `OAUTH_*`：UAAA OIDC 客户端、issuer、JWKS 和回调地址。
- `local` 模式配置 `CYBERFIELD_AUTH_ORIGIN` 和 `LOCAL_ADMIN_USERNAME`；新数据库首次启动还需 `LOCAL_ADMIN_PASSWORD`（至少 16 字节）。
- PostgreSQL、Sysbox、WireGuard 和 Prometheus 地址。

内置 SLA/process 采样器使用部署拥有的内部身份。API 首次启动在持久 volume 中生成凭据，采样器只读挂载，不需要用户创建 token 或填写环境变量。

### WireGuard 控制口凭据与升级

cyberfieldd 与 cyberfield-wg 必须配置相同的 CYBERFIELD_WG_CONTROL_TOKEN：至少 32 个字符且不含空白，建议用 openssl rand -hex 32 生成，保存在受保护的环境配置中。该凭据独立于主密钥、选手 token 和采样器身份，只授予控制面。不要把它写入接入包、公开日志或离线发行包。

数据面的 info、注册和删除 peer 接口均要求此服务 Bearer；health 保持公开。缺失或格式不合法时进程拒绝启动，错误凭据返回 401。数据面拒绝经 cfwg0 到宿主机的 INPUT 流量，不影响经过 FORWARD 到靶场节点的流量；如需通过隧道访问宿主服务，应另外评估，不能直接放开控制口。宿主其他入口的控制口仍应通过监听地址或防火墙限制，不建议对公网开放。

升级顺序：先备份并配置新凭据，在维护窗口同步重建部署 cyberfieldd 与 cyberfield-wg。默认 make deploy 不包含 WireGuard，需显式选择两个服务；不能只更新一端或保留匿名兼容。轮换凭据同样需要同步重建两个服务。

控制面会周期重放有效租约，数据面重启后既有接入可自动恢复（见下文 R2）。该能力已在隔离栈上完成实机验收（2026-09-29），但升级/轮换仍按维护窗口执行：同步重建两端、不要在比赛中滚动重启；若数据面身份变化，先按现有管理接口撤销旧接入再重新 provision。跨队隔离与隧道到控制口的隔离也已实机验收；多队规模、生产默认恢复周期与真实比赛环境仍需自行确认。

### 地址与目的网段策略升级（R1）

控制面与 WireGuard 数据面现在使用内部 /v2/info 和 /v2/peers 协议，注册请求包含单个隧道源地址、授权目的网段和到期时间；旧协议不会回退接受。删除必须得到 204 确认，404 不代表成功。浏览器的 /v1 接口不变。

地址池为 100.64.0.2–100.64.0.254，共 253 个同时未释放的 peer 槽位，由 PostgreSQL 事务及唯一索引分配。一个 assignment 可有多个 grant，各用不同源地址；正常重复 provision 仍复用缓存包。撤销尚未得到数据面确认时，地址不重新分配。满池返回明确冲突错误，不回退到哈希地址。

升级必须在维护窗口进行：先用旧版控制面撤销旧接入，确认所有 access_leases 的 deregistered_at 均已填写，再停止旧版本、备份数据库并部署两端。003_access_addresses.sql 对未确认清理的旧租约会拒绝迁移，不能直接手改标记绕过；迁移清除派生接入包缓存，之后需重新 provision。比赛、成绩和历史租约保留。不要混用新旧控制协议或回退为全网段放行。

目标限制在 WireGuard 解密后、进入宿主路由前，以及加密返程前双向执行，检查源/目标、目的 CIDR 和到期时间。数据面仅接受当前 10.204.0.0/14 环境范围内的 IPv4 授权；IPv6 和 IPv4 options 不在此版本支持范围内。原有宿主隔离规则保留。被删除的公钥在当前数据面进程中不能重新注册，新 grant 使用新密钥，防止迟到请求复活已撤销的 peer。

本批没有加入有效 peer 的自动重启恢复（F04），该能力见下文 R2；固定服务器私钥本身不能保留内存 peer，两者都需要配置。双向隔离已在隔离栈上实机验收（2026-09-29）；投放多队前仍应在本单位的实际网络路径上自测一次。

### 数据面重启恢复（R2）

数据面重启后，内存中的 peer 全部丢失。控制面因此周期重放已持久化的有效租约：`CYBERFIELD_ACCESS_RECOVERY_INTERVAL`（默认 30s）到点后，逐条校验租约仍然有效（未撤销、未过期、assignment 仍 active 且 ready、generation 未变更、比赛仍 open 且在窗口内），再把同一公钥、隧道地址、授权网段和到期时间重新注册到数据面。恢复只重放已签发的记录：不生成新密钥、不分配新地址、不重建接入包，因此选手用手里的接入包直接重连，不需要重新 provision。

需要同时满足两个前提，恢复才成立：

- `CYBERFIELD_WG_PRIVATE_KEY` 必须固定。留空时数据面每次启动生成新身份，选手配置里的 server public key 随之失效，恢复无从谈起。因此留空现在是**启动错误**，compose 也会在 config 阶段拒绝空值：升级到本批之前既有部署必须先补一个 `openssl rand -hex 32` 生成的 64 位十六进制私钥。一次性自测确需临时身份时，显式设 `CYBERFIELD_WG_ALLOW_EPHEMERAL_IDENTITY=true`（该值只接受字面 `true`），不要用它跑比赛。
- 控制面与数据面必须都在运行。控制面停机期间数据面重启，要等控制面恢复后的下一轮才补上。

未变更的重放对数据面是空操作：重复投递同一份授权不会重复写设备，也不会在重放期间丢弃该 peer 的过滤规则。已撤销、已过期、已归档、旧 generation 和比赛窗口外的租约不会被恢复；恢复过程中租约失效会被检测到并回撤刚注册的 peer。撤销/过期清理逐项继续并汇总错误，首个失败不再终止整批；每项另有 2s 限时，两个清理循环各自使用独立的 10s 轮预算，因此数据面停止响应时后续项仍会被尝试，被截断的项由待注销扫描重试。

`CYBERFIELD_ACCESS_RECOVERY_INTERVAL` 调小会让恢复更快跟上数据面重启，代价是每轮对每个有效 peer 发一次请求；在数百队规模下不建议低于默认值，配置层拒绝小于 1s 的值。某一轮超过自身周期时会被跳过，并在日志中记为 `access recovery: previous round has not finished`——持续出现说明有持锁操作长时间未返回，恢复本身也停了。

「仅重启数据面、既有接入自动恢复」已在隔离栈上实机验收（2026-09-29，`make e2e-flow` + `make e2e-access` 共 4 个用例全绿）：同一份 wg0.conf 恢复、环境不重建、已撤销不复活。E2E 用的是 2s 恢复周期，生产默认 30s，且数据面慢于单项 2s 预算时的行为未测；数据面身份必须固定这一前提仍然成立。

### 离线部署的本地管理员

设置 `CYBERFIELD_AUTH_MODE=local`，清空 `OAUTH_CLIENT_ID`。`CYBERFIELD_AUTH_ORIGIN` 必须与浏览器地址的 scheme、host 和端口完全一致，例如 `https://field.example.org`；明文 HTTP 只允许本机 `localhost`/`127.0.0.1`。首次启动需配置 `LOCAL_ADMIN_USERNAME`（小写字母开头，后续可用小写字母、数字、`_` 和 `-`）及 `LOCAL_ADMIN_PASSWORD`（16 至 1024 字节）。平台将 Argon2id 密码哈希写入 PostgreSQL；没有默认密码。团队仍使用队伍加入 token。

之后重启不会覆盖数据库中的密码。初始化完成后，从 `.env` 移除 `LOCAL_ADMIN_PASSWORD` 并重新创建 `cyberfieldd` 容器，以免后续通过容器配置读到明文密码。管理员在控制台“修改密码”时须输入当前密码；更新后全部本地管理员 session 立即失效。

忘记密码时，由拥有 Docker 管理权限的运维人员在部署主机执行以下命令；新密码通过标准输入传递，不放到命令行参数或 shell 历史中：

```sh
read -rs -p '新密码: ' new_password; printf '\n'
printf '%s\n' "$new_password" | docker compose --project-name cyberfield --env-file .env -f deploy/compose.yaml run --rm --no-deps -T --entrypoint cyberfieldd cyberfieldd local-admin-reset
unset new_password
```

重置同样撤销全部本地管理员 session。`oidc` 和 `local` 模式不自动关联账号；切换模式后旧模式 session 不能访问管理接口。生产环境的 Web 入口应通过 HTTPS 暴露，本地密码环境变量在首次初始化期间可能被具备 Docker 管理权限的人读取，离线归档绝不能包含 `.env`。

## 日常命令

```sh
make config-check
make up
make status
make health
make logs SERVICE=cyberfieldd TAIL=200
make backup-db
make deploy
```

`make deploy` 默认更新 `cyberfieldd`、gateway 和 web；更新采样器时显式指定服务。部署保留数据库、WireGuard 和 Sysbox 数据卷。生产操作前先 `make backup-db`。

### 身份 v2 数据库断代

身份 v2 使用内部 UUID 作为用户主键，OIDC 学号只作为 `(issuer, student_id)` 外部属性。它不兼容历史 `users.student_id` 主键数据库；新后端检测到旧迁移校验和时会拒绝启动，并提示先备份和重建，不会自动删库。

仅从 identity v2 之前的 schema 升级时（本次目录迁移不适用），先归档活动比赛并等待资源清理，执行 `make backup-db`，再显式停止 CyberField 并删除 **CyberField PostgreSQL 数据卷**。不要因此删除共享 Sysbox 数据库、赛题镜像缓存、其他 Compose 项目或未经确认的监控数据。启动新栈后将得到单一 v2 schema 基线，旧比赛、成绩、用户和 session 不会自动导入。

## 测试

```sh
go vet ./...
go test ./...
make test-db
uv run --with pytest --with pyyaml python -m pytest tests/python -q
npm --prefix web run check
npm --prefix web run build
npm --prefix web run test:browser
```

`make test-db` 使用独立的 tmpfs PostgreSQL，并在测试结束后自动删除容器。CI 已有 PostgreSQL service 时使用 `CYBERFIELD_TEST_DATABASE_URL=postgres://... make test-integration`；该目标拒绝在未显式指定测试库时运行。浏览器测试自行构建 Vite preview，不依赖正在运行的开发服务器。

## 赛题与比赛

管理控制台先建赛，在“队伍”页登记队伍并管理登录凭据，再在独立“对局”页为赛题创建 finalized Match。“准入信息”页提供参赛链接与比赛码。offensive 可只设红席，或增加只读蓝席；adversarial 必须同时设红蓝席。已定稿的席位不可后补或改派，需要创建新 Match。开赛后仅 active assignment 收敛；同队其他赛题排队，红席切题会停用旧环境并撤销旧接入。

选手门户使用同一页面样式，但红席进入赛题/接入/flag/reset 页面，蓝席进入独立观测页。蓝席在 generation 列表中选择 G0/G1，实时查询使用 `/observations/stream?generation=N`，归档导出使用 `/observations/export?generation=N`；导出必须收到完整 checkpoint 才算成功。重置会撤销旧接入、轮换 flag、保留成绩与历史观测；旧 generation 的 flag 不再接受。

导入赛题 bundle：

```sh
./cyberfield scenario templates
./cyberfield scenario import --template L1-struts2
./cyberfield scenario import --dir ./my-scenario
./cyberfield scenario import --all --dry-run
```

创建和运行比赛：

```sh
./cyberfield campaign up -f campaigns/campaign.example.yaml
./cyberfield campaign status -f campaigns/campaign.example.yaml
./cyberfield campaign down -f campaigns/campaign.example.yaml
```

`campaign down` 只归档比赛；资源由后台 reconcile 清理。不要直接删除 assignment 或 topology，否则会绕过 lease、package、subnet 和 cleanup 状态。

管理控制台不再要求手填 `campaign_id`，服务端会生成 `cf-<16 hex>` 内部标识；比赛名称单独用于展示。CLI/自动化仍可显式传入合法的小写资源标识。队伍的内部 `team_id` 同样由服务端生成，名单导入的学号只作为外部身份属性。

身份/资源标识约束迁移会拒绝已有非法 ID，不会自动改名。升级前先查询并处理异常记录；例如旧测试比赛 `测试` 应先归档并清理其 assignment，再执行新后端迁移。迁移完成后，非法 ID 无法再次通过 API 写入。

## 生命周期与清理

比赛状态为：

```text
draft → committed → open → closed → archived
```

提交比赛后不会启动 Sysbox 环境。`committed` 是配置冻结阶段；只有管理员执行“开赛”切换为 `open` 后，后台收敛器才会创建 active assignment 的环境。`archived` 仍会进入收敛器清理历史 topology、lease、接入包和 subnet。

开赛时，active 且尚未终态的 assignment 会统一获得新的 `ready_deadline_at`：当前时间加 `CYBERFIELD_READY_TTL`，并截断到比赛结束时间。环境 reset 使用同一就绪窗口；inactive assignment 在选手激活时开始自己的就绪计时。

结束时间到达后后台自动归档。归档保留比赛配置、队伍、成绩和事件，但异步释放所有 topology generation、Sysbox workspace、WireGuard lease、接入包和 subnet。比赛列表只有在所有 assignment 的 `assignment_cleanup` 为 `complete` 时显示“资源已清理”。

如果清理失败，查看：

```sh
docker compose --project-name cyberfield --env-file .env -f deploy/compose.yaml logs --tail 200 cyberfieldd
```

重点检查 Sysbox topology status、资源清单和 assignment event。缺少 HCL 时不能直接 force delete；系统会先验证资源清单，必要时使用持久 state 触发销毁。

## 认证与 Agent

管理员浏览器使用所选的 OIDC 或本地认证模式建立 HttpOnly session。队伍加入 token 只建立队伍 session；它不是 API token。

选手在赛题页面创建 assignment 范围的 Agent opaque token，原文只显示一次。Agent 使用：

```sh
export CYBERFIELD_API_TOKEN='...'
```

网页和 Agent 共用同一个提交用例。网页支持单条／批量 Flag；Agent 调用 `POST /v1/contestant/assignments/{assignment_id}/submit`。Token 具有 scope、资源范围、generation、有效期和撤销状态。

创建 live E2E 使用的服务凭据时，先准备管理员的受保护 Netscape cookie 文件
（或设置管理员 Bearer token），然后执行：

```sh
CYBERFIELD_COOKIE_FILE=/run/secrets/cyberfield-admin.cookies \
  ./cyberfield auth create-service \
  --output /run/secrets/cyberfield-e2e-token
```

命令默认创建 subject 为 `e2e-runner`、scope 为 `e2e:run,scenario:publish`、
有效期 29 天的凭据；token 文件权限为 `0600`，原文只在不指定 `--output` 时打印一次。
轮换时使用新输出路径或显式传 `--force`，旧 token 通过管理员凭据接口撤销。

## dsh 测试入口

`deploy/dsh` 是一个共享镜像，含两个 target：`web`（人在环的交互式控制台）和 `headless`（`dsh --profile headless`，供仓库 E2E harness 调用）。

```sh
docker compose --env-file .env.dsh -f deploy/dsh/web/compose.yaml up --build
```

`.env.dsh` 从 `.env.dsh.example` 创建，只给独立的 dsh-web 使用；平台 `.env` 不包含模型密钥。`make test SUITE=e2e-dsh` 不自动读取 `.env.dsh`，需由当前 shell 显式提供 `DEEPSEEK_API_KEY` / `LLM_API_KEY`。

选手下载当前 assignment 的 `AGENTS.md`、`wg0.conf` 和 Agent token，在 dsh 工作区中使用。headless 入口由 `tests/e2e/harness/contestants/dsh.py` 驱动；确定性全流程使用 `e2e-flow` 的 reference 选手。通过 `make test SUITE=e2e-flow`（接入隔离用 `SUITE=e2e-access`）或 `make test SUITE=e2e-dsh` 运行，详见 `tests/e2e/README.md`。

## 观测与指标

Grafana 通过 Loki 探索运行日志；Prometheus 保存 SLA、节点和 assignment 资源指标。CyberField 只保存事件账和外部观测引用，不把原始日志写入 PostgreSQL。

启用观测需固定经过验收的 `CYBERFIELD_TETRAGON_IMAGE`。该镜像在 Tetragon 进程内
过滤并写入唯一的 `campaigns/observations` 归档；不能换回原生未过滤文件导出或
`tetra getevents | cyberfield-obs`。新构建的 source-tree hash、binary hash 和上游 pin
保存在镜像 `/etc/cyberfield-source-build.json`，须与验收候选一致。

sensor 独占 `campaigns` 写权限，挂载 Docker socket 与宿主 `/proc` 用于归属校验。
`cyberfield-obs` 只读该目录，不持有 Docker socket；配置
`CYBERFIELD_OBSERVATION_SOURCE_URL=http://tetragon:2113` 与独立可写的
`CYBERFIELD_OBS_REPLAY_STATE_DIR=/data/observation-consumers/loki`。process-exporter
同样只读归档，其状态保存在专用卷。升级先停止旧 writer，再启动新 sensor，禁止
两个 writer 同时写一个归档。已有历史分段和 sidecar 保留，只读导入已有投递进度。

检查 sensor 内部 `:2113/ready` 和源指标；真正可用要等 perf reader 成功启动。
`:39893/metrics` 由消费者转发这些源诊断，请求失败报告不可用。消费者重启后会追赶
积压；不要清游标使页面暂时看似正常。sensor 停机、首次提交前崩溃或队列溢出的
事件不能靠重放补齐，验收必须记录内核与订阅丢失计数。

备份必须一起保存两个数据库、`campaigns`（包含归档与 `source-ownership`）、
`observation-consumers`、process-exporter 状态卷、Sysbox home 和服务身份。正常重启
保留游标。恢复到空 Loki 时，先停止新恢复副本的消费者，同时清除该副本
`observation-consumers/loki` 内与 `campaigns/observations` 归档旁的历史 `.loki-offset`，
保留两处 `.loki-time`、JSONL 和 manifest，再启动消费者。只清新目录会自动重新导入
归档旁旧 offset，导致历史未向空 Loki 补发。不能对原实例执行此重置。JSONL 默认配额 8 GiB；耗尽停止新捕获并保留证据，不自动删历史。
详见[观测交付与恢复](design/observation-delivery.md)。

平台资源接口和 Grafana 不对公网直接暴露。修改反向代理、端口或服务身份后，重新执行 `make config-check`、`make deploy` 和 `make health`。


## 代码质量与回归门禁

`make check` 包含 Go vet、前端 ESLint（含 Hooks 依赖）、Prettier 格式检查与 TypeScript 检查；`make fmt` 格式化 Go 与前端。Node 需满足 ESLint 10 的要求（Node 22.13+；CI 使用 Node 22）。新增 `/v1` 路由与 OpenAPI 必须同步，契约测试执行双向操作清单检查。

升级包含迁移 005 时，数据库会为已有 inactive assignment 标记待完成暂停，同时持久化旧 lease 撤销并清除旧接入包。地址直到数据面确认删除才释放；准备/清理任务仍由单控制面负责：按队伍协调并发。不要启动多个控制面或 Sysbox API 副本来绕过慢销毁造成的等待。

数据库测试会持久化部分身份 fixture；完整集成套件重复执行应使用新建的一次性测试数据库。未设置 CYBERFIELD_TEST_DATABASE_URL 而跳过的用例不能计入验证通过。真实 E2E 应在专用数据面空闲、cfwg0 不存在时串行运行，禁止影响已有实例。


## 资源执行与升级

资源执行只有持久 journal 一条路径，不再设置 `CYBERFIELD_RESOURCE_EXECUTION`。`CYBERFIELD_RECONCILE_WORKERS` 默认 1，支持 1–64；降低 worker 数仍使用同一个恢复协议。数据库按顺序追加 005–008，不修改已发布迁移校验和。

启动前必须通过 Sysbox 能力握手，包括 durable Apply、keyed Destroy、权威资源检查和 claim replay。API 与 agent 必须运行相同的已验收镜像；旧镜像不会触发降级执行。固定 claim ID 支持同 agent 的有效租约回执重放，不延长原租约。仍只支持一个 CyberField 控制面和一个 agent-connected Sysbox API。

升级、备份、切换和故障恢复见[发布操作说明](operations/resource-execution-rollout.md)。运行积压及告警见[指标说明](operations/runtime-metrics.md)，最终版本与验收结果见[本轮验收](operations/runtime-consolidation-acceptance.md)。不要删除 journal、修改 operation key 或伪造迁移版本来使旧程序运行。

每个真实 E2E 调用必须显式指定已验证的 `SYSBOX_IMAGE`；独立栈串行运行，不占用现有实例的数据面。`make test SUITE=e2e-resource-execution E2E_RESOURCE_WORKERS=4` 验证跨队推进和重启恢复；`make test SUITE=e2e-capacity` 对同一真实负载采样 1/2/4 worker 的就绪与清理耗时。

Tetragon 的 perf ring buffer 固定为每 CPU 1MiB（8 CPU 约 8MiB 加元数据），用于降低场景启动突发流量造成的丢事件；用户态订阅队列限制为 65536 条，另有 payload 内存开销。内部指标端口 2112 不发布到宿主机，Prometheus 监控内核及订阅队列丢失。该设置不能保证零丢失。验收记录应保留传感器 `lost` 统计和单次事件探针结果；不能用重复发送被测事件掩盖丢失。

## 镜像发布与恢复诊断

正式源码发布位置为私有 GitHub 仓库 `PKU-ASAL/cyberfield`，已发布后端、网页与
Sysbox 配套镜像至 GHCR。部署用 `CYBERFIELD_IMAGE`、`CYBERFIELD_WEB_IMAGE` 和
`SYSBOX_IMAGE` 的完整 registry digest 固定版本，API 与 agent 共用同一个
Sysbox digest。操作步骤与备份保留/演练要求见[发布说明](operations/registry-release.md)。
