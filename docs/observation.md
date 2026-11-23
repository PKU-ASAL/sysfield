# 观测与证据

## 观测归档

固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer。观测源将事件写入有序 JSONL、manifest 和 segment；消费者只读取已提交前缀。Loki 游标和进程状态保存在 `observation-consumers/loki`。

观测查询是在线视图，规范导出独立于 Loki。导出冻结 manifest 前缀，续传绑定 segment 和字节偏移；完整 checkpoint 才确认 chunk，`complete=true` 才表示快照完成。每个查询和导出 chunk 都重新授权。

已归档比赛的完整取证包由管理员在 `assignment_cleanup=complete` 后提交后台任务生成。任务校验每个 generation 的规范观测，再封装原始 manifest、已提交 segment 和比赛数据库快照；ZIP manifest 记录条目摘要，整包另有 SHA-256。下载凭据只对应单个已完成任务，HTTP Range 支持续传。

蓝队只能访问其 Match 授权的观测租户；不同 Adversarial 配对使用不同租户。管理员 Grafana 视图可以按比赛和 Match 查看全部环境。Grafana 数据源授予整个 Match 租户，不能用默认 LogQL 过滤代替授权。Grafana 当前仅对平台管理员开放，所有非管理员（包括蓝队和既有 cookie）均拒绝；蓝队使用精确 Assignment 授权的观测工作区。管理员在 Grafana 内仍是 Viewer，通过 viewers_can_edit 开放 Explore；网关只允许读取及同源原生查询 POST，拒绝持久写操作。退休历史不因重导入而删除。

赛题移除后，选手不能再读取或导出其环境观测，已签发的观测凭据也会失效。退休记录及观测保留给管理员用于诊断、审计和归档；相同赛题重导入后使用新的 Assignment 与运行身份。

本文负责观测授权、磁盘准备、健康判断、本地封存/压缩，以及日志与取证导出；操作与下载见[运维指南](operations.md#观测查询与导出)。

## 当前边界

独立消费者可请求 `Prefer: sysfield-incremental`。完成页返回 `resume_cursor`，
作为下一轮 `cursor` 使用。读取端校验旧 manifest 前缀后扩展到新提交边界，
每页重新授权。gateway 和 worker reader 均须支持此协议；旧 reader 显式拒绝扩展。
缺失或截断 checkpoint 时消费者不得推进。检测消费见[独立告警服务](detection.md)。

导出游标的签名密钥由 `SYSFIELD_MASTER_KEY` 派生（`HMAC-SHA256(主密钥, "sysfield-gateway-cursor-v1")`），不再是每次进程启动随机生成：
gateway 重启后，重启前签发的 `next_cursor` 和 `resume_cursor` 仍然有效，独立消费者保存的断点不会因为重启而作废。
`SYSFIELD_MASTER_KEY` 缺失或短于 32 字节时 gateway 拒绝启动，不会退回随机密钥。**轮换主密钥会让在途游标失效。**
gateway 对无法验签的游标（格式损坏，或由另一把密钥签发）返回 `410 Gone`，体为 `{"error":"cursor_expired"}`：消费者没有做错，
应丢弃保存的断点并从头读取（读取端按事件 ID 加内容摘要去重，重读不会重复计数）。游标验签通过但不属于本次请求的
assignment、拓扑或 generation 仍是 `400 invalid or mismatched export cursor`，这是调用方的错误，不能被当作过期吞掉。
选手和管理员翻页用的观测页游标使用同一把密钥，因此同样跨重启有效；它们的失败状态码不变。

| 能力 | 当前状态 |
| --- | --- |
| 规范写入 | 固定版本 Tetragon 是 `campaigns/observations` 的唯一 writer |
| 封存 | 源周期处理已关闭段，生成摘要侧车，保留 manifest 身份 |
| 本地压缩 | 可选 `archive-worker`；产生压缩副本，保留原始 JSONL |
| 压缩读取 | 可显式启用已验证的本地表示，逻辑 offset 和导出 checkpoint 不变 |
| 健康展示 | 管理端已有 source、容量、封存与压缩状态；不代表零丢失；多宿主时只反映控制面本机 |
| 多宿主读取 | 归档留在产生它的 worker；控制面 `gateway` 授权后经链路令牌联合读取各 worker 的只读服务，见[跨 worker 观测](distributed-runtime.md#跨-worker-观测)；已归档比赛的取证包仍只读本机 |
| 远端保全、自动回收 | 尚未实现；接口或队列表字段不等于已启用服务 |

## 观测磁盘安全门槛

默认启用 observe 前，必须将专用持久文件系统直接挂载到 `${SYSFIELD_DATA_DIR}/campaigns`，且在宿主 mountinfo 中表现为精确挂载点。设备须不同于系统根设备、可写，并且不是 tmpfs、ramfs 或 overlay。普通目录、同系统盘 bind mount 和容器内挂载本身都不能证明独立存储。

运维确认实例归属与挂载后，在挂载根创建 `.sysfield-observation-volume`，内容与 `SYSFIELD_OBS_VOLUME_ID` 一致。卷标不是密码，传感器不会自动创建它。已有证据的路径必须先停止写入、备份、迁移并校验，不能直接用空挂载覆盖。

源启动时核验挂载、设备、可写性和卷标。后台容量快照每 5 秒复核，超过 15 秒失去新证据则 readiness 失败；队列回调不做磁盘 I/O。采样存在检测窗口，不是跨系统原子保证。

## 配额与健康

实例默认启用 `access observe`。统一部署入口从实际 profile 推导 `SYSFIELD_OBSERVATION_EXPECTED` 并传给 API，不以采集源暂时不可达推断“未启用”。健康接口返回 `enabled=false` 时管理页显示“本实例未启用观测采集”并停止轮询；已启用但查询失败返回 503，页面保留最后成功时间和数据，允许重试；正常响应展示源 readiness、容量和维护状态。源 `source_ready=false` 与查询失败不同，仍显示实际原因，不伪装成未启用。

默认值以 [`.env.example`](../.env.example) 和 [Compose](../deploy/compose.yaml) 为准：

| 配置 | 当前默认值 | 含义 |
| --- | --- | --- |
| `SYSFIELD_OBS_MAX_BYTES` | 8 GiB | 累计 JSONL 配额，不是磁盘大小 |
| `SYSFIELD_OBS_MIN_FREE_BYTES` | 128 MiB | 剩余空间/配额告警阈值，不触发自动删除 |
| `SYSFIELD_ARCHIVE_WORK_MAX_BYTES` | 8 GiB | 压缩维护目录预算，包含已发布副本及 staging |
| `SYSFIELD_OBS_COMPRESSED_ROOT` | 空 | 默认从原始 JSONL 读取 |

低于阈值但仍可写时报告 `archive_near_capacity`；挂载失效、只读、配额/空间耗尽时停止源并保留证据。大盘不自动放宽 JSONL 配额；压缩增加副本，也不会释放源配额。

源内部 `:2113/health` 和 `/metrics` 提供 readiness、reason、容量快照及丢失计数。源不可达、容量过期和 perf reader 未就绪都不能报告 ready。消费者存活、Loki 有数据或压缩队列为空不能证明采集完整。

容量按实测峰值增长率、需要容忍的故障时长、staging 与安全余量规划。早期材料中的 24h/48h/180d 是研究目标，不是当前保留保证。历史丢失不会因源恢复而自动补齐，须保留实际 loss counters 与故障证据。

## 封存与完整性

只有规范源持有归档独占权。源对已关闭段生成 `seal-<sequence>.json`，记录逻辑长度、事件数和 SHA-256；活动段跳过。失败时保留源并重试，不能外部改写 manifest、段文件或游标。

封存不改变事件 ID、sequence 或旧快照字节前缀。封存段完整读取校验摘要；未封存段按 committed watermark 读取，没有额外全段摘要保证。摘要侧车不是抵御恶意磁盘写入者的签名。

## 本地压缩维护进程

Compose 服务名为 `archive-worker`，兼容程序入口为 `sysfield-archive-worker`。`archive` profile 默认关闭；开启前核对数据库迁移、后端镜像和包含规范源集成的 Tetragon 镜像。在同一实例的 `.env` 中设置 `PROFILES=access observe archive` 后，明确启动/更新压缩服务：

```sh
make config-check
make deploy SERVICE=archive-worker
```

默认 `make deploy` 只更新 `api gateway web`，不会启动该 worker。此操作使用实例解析器确认 project/数据根，不能创建第二个维护实例。后端或源镜像升级先遵循[发布流程](deployment.md#独立域名与应用入口)。

worker 只读访问 `campaigns`，在 `observation-consumers/archive/<topology>` 写独立压缩数据与索引。先校验源 manifest、seal 和摘要，再登记持久任务；每段以独立 zstd frame 保存，索引绑定逻辑/物理偏移及校验信息。源 JSONL、seal 与 manifest 始终保留。

维护队列领取使用租约 token，只有有效 claim 能原子登记表示、推进 `sealed → compressed` 并完成任务。崩溃后重试会重新校验已有文件；数据库不可用不阻塞源写入，任务存在也不证明副本有效。

每实例只运行一个本地压缩 worker，输出目录有独占锁。失败临时文件只在受管范围内清理；未知文件、已发布副本和源证据保留。损坏副本必须调查，不能通过删除原件或清空维护目录“恢复健康”。单段校验和慢 I/O 可能超过名义扫描时限，容量及性能需单独验收。

## 启用已验证压缩读取

确认维护目录中的有效副本后，可设置 `SYSFIELD_OBS_COMPRESSED_ROOT=/data/archive`，更新 `gateway`、`observation-consumer` 和 `process-exporter`；这些消费者只读挂载维护目录。Tetragon 不加载压缩依赖。

- 索引尚未发布时，继续从 canonical JSONL 读取。
- 索引已发布而数据缺失、截断或摘要不匹配时，显式报错，不静默降级成成功或空数据。
- 规范 manifest 仍限定 committed prefix；导出授权、事件 ID、逻辑 offset 和 checkpoint 均不改变。
- ZIP 从有效压缩表示重建时仍保留原 JSONL 条目名及摘要。Loki 还依赖源文件元数据；启用压缩读取不授权删除源。
- 不能为验证重置生产 cursor。性能与恢复演练使用隔离副本和一次性数据库。

## 证据导出

仅向已授权管理员和观察者提供所属实例、比赛与 Assignment 的证据。导出不补回未记录的历史，不修改赛题、启用新审计或重置消费者游标。授权与完整性规则见上文，操作与下载见[运维指南](operations.md#观测查询与导出)。

### 选择工具

| 用途 | 入口 | 范围 |
| --- | --- | --- |
| L3 持续增量采集 | `scripts/export_l3_app_logs.py` | 应用日志与 SafeLine 表快照，不含 canonical、下载样本或二进制 TTY |
| L3 环境快照 | `scripts/export_l3_forensics.py`、`scripts/verify_l3_forensics.py` | 已审核 `L3-manufacturing-prod-v2` 1.0.20，当前 generation，44 节点 |
| L5 环境快照 | `scripts/export_l5_forensics.py`、`scripts/verify_l5_forensics.py` | 已审核 `L5-port-customs-v2` 1.0.3，当前 generation，27 节点 |
| canonical 导出 | `scripts/observation_export.py` | 已授权 Assignment 的已提交前缀，供快照工具调用 |

版本或拓扑改变后重新核验覆盖范围；导入新 revision 不会自动升级旧环境。工具使用 Python 3 标准库；宿主采集需要实际 Docker 宿主权限。快照还需要蓝席或授权观察者的 `observations:export` credential，管理员密码和队伍登录 token 不能替代。

### 快照采集与验证

在归属明确的目标宿主、仓库根目录执行。以下为 L3；L5 同时替换导出器和 verifier 的文件名。先设置实际 Assignment、数据库容器、gateway 与私有凭据文件路径；输出目录必须尚不存在。

```sh
umask 077
python3 scripts/export_l3_forensics.py \
  --assignment ASSIGNMENT_ID --output /private/evidence/NEW_DIRECTORY \
  --platform-db DATABASE_CONTAINER \
  --gateway-url http://127.0.0.1:39882 \
  --observation-token-file /private/observation-export.token
python3 scripts/verify_l3_forensics.py /private/evidence/NEW_DIRECTORY
```

只有采集和 verifier 都成功后才分发证据。token 文件须是非符号链接的普通文件，权限 0600；不要把原文放进参数、日志或证据包。gateway 默认端口为 39882，控制 API 39880 不是规范导出入口。数据库容器名必须显式核对，不能依赖旧实例默认值。

- 正常退出 0；缺失、超限、API/数据库失败、容器或 generation 变化、checkpoint 不完整返回 2。保留失败 manifest，修复后用新目录重跑。
- 默认单文件/命令上限 256 MiB，总量 8 GiB；`--max-file-bytes`、`--max-total-bytes` 可调整，超限不静默截断。
- `--skip-observations` 仅用于明确的应用限定导出，manifest 记录缺口，不能作为完整证据验收。
- L5 蜜罐分页默认及最大 `--page-size` 为 100；默认最多 100000 会话、每会话 1000000 命令。改变限制不能跳过分页与一致性验证。
- 在重置、归档清理或删除容器前采集。内存会话、轮转日志和采集前丢失的数据无法恢复。

`manifest.json` 记录来源、相对路径、大小、SHA-256、时间、表行数及缺口；原始文件按字节保留，表记录为 gzip JSONL。归属通过平台 Match/Assignment 与完整 Docker 身份交叉核验，结尾复查 generation 和容器清单，不根据 IP、日志 node_id 或队伍名猜测。

文件、数据库事务和 canonical 不是全局原子快照。H2、辅助 DB、TDB 热副本不等于可恢复备份。`collection_ok=true` 仅证明配置范围内仍保留的证据采集成功，canonical 的 `complete=true` 仅证明指定已提交前缀完整，不证明传感器从未丢事件。

### L3 覆盖范围

| 类别 / 节点 | 保留内容 |
|---|---|
| 所有 44 个节点 | 完整容器 ID、镜像 ID、采集时间、文件元数据；Docker stdout/stderr；`/tmp/service-*.log*`；`/var/log` 下普通文件和现存轮转；stdout/stderr 实际落点；Docker 文件变更清单；网络命名空间地址/连接快照；已有 shell/数据库客户端 history |
| tengine | JSON 访问流水、正常请求及早期 403、Nginx 错误；额外 `/usr/local/nginx/logs` 启动错误；TCD/辅助服务日志 |
| sl-pg | SafeLine basic/detail 语义与规则攻击明细、事件/审计/同步日志、策略记录；单个 REPEATABLE READ / READ ONLY 快照、逐表 count 核对；站点与日志配置摘要 |
| sl-detect / sl-luigi / sl-mgt / sl-fvm / sl-chaos | 运行/检测诊断日志；辅助状态 DB 文件与元数据 journal（单独标注 live-state，不冒充攻击事件或一致性备份） |
| portal / supplier / oa / wiki / ticket / fileserver | Nginx / Apache / Flask 访问与错误日志；服务经 exec 启动时日志可能在 `service-main.log` 或 aux，而不是 Docker logs |
| honeypot-office | Cowrie 事件 JSONL、轮转、SSH TTY 录像、已保留下载样本；样本只复制、不执行 |
| honeypot-dev / honeypot-core / honeypot-dmz | OpenCanary 事件、轮转及 DMZ Nginx 访问/运行日志 |
| gogs | 访问/服务/hooks 日志；SQLite action、issue、comment、hook_task、release 等审计/业务记录；脱敏用户/仓库身份；Git commit、ref、reflog 元数据 |
| nexus | `/nexus-data/log` 下运行、request/audit、JVM/karaf 日志及仍保留的轮转 |
| jenkins / ci-build / ci-release | 构建 console、build.xml、变更/轮询信息；构建结果与报告；制品 publish-history、release-decisions、元数据及验证/受理记录 |
| app1 / app2 | 应用运行日志；app1 发布执行日志、checks-guard 与发布状态/历史 |
| bastion / backup / audit-export | 堡垒机受管 SSH 命令审计、相关服务/系统日志与已存在的 history |
| clamav-dmz | clamd/freshclam 日志及 `/var/lib/ws-fmon/events.jsonl` 汇聚事件 |
| langflow | 服务日志、alembic 日志；SQLite trace/span、job、message、transaction、authz_audit_log、flow_version 等保留记录 |
| metabase / sso | 服务与 H2 trace 日志；嵌入式 H2 MVStore 原始状态副本，**不是事务一致性备份**。实际 Metabase 使用 H2，不能把 `db-metabase` 当作其业务数据库 |
| db-core / db-old / db-office / db-portal | 数据库运行日志、general/slow 表中已有记录、实际审计配置；服务器报告大小以内的原始 binlog 完整事件前缀 |
| db-metabase | PostgreSQL 服务日志与实际 statement logging 配置 |
| ovpn / gw_edge / gw_core | OpenVPN 连接状态/运行日志；FRR 运行诊断及现存 logbuf（不是完整 PCAP） |
| edge-panel / news-static / legacy-404 / monitor-demo / kkfileview | 已有服务日志；edge-panel Git reflog；kkFileView/LibreOffice 临时运行日志 |
| 平台当前 Assignment / 比赛 | 生命周期、重置、VPN lease、计分/提交审计、队伍身份事件；不导出无关比赛、平台账号或 credential 表 |
| 官方 canonical | Tetragon 已提交的进程/网络/文件相关观测事件；固定 manifest prefix、连续 cursor、逐 chunk 校验，直到 `complete=true` |

原始文件保持字节不变；压缩表为 JSONL，SQLite binary 字段以 base64 保留。数据库密码表/API token 表不作为业务日志导出。文件不存在、空表、符号链接等状态明确记录。

#### L3 审计盲区

1. 4 台 MySQL 当前 `general_log=OFF`、`slow_query_log=OFF`，但 binlog 开启。binlog 可保留写入变化，**不能重建 SELECT 历史**；默认 PostgreSQL statement audit 也不是完整 SQL 审计。
2. 此版本 OpenCanary 的普通 Error/404 handler 不写请求事件；实际 `/index.html` 登录页请求会写事件。该版本的历史验证区分了这两种情况，不能用“HTTP 404 返回了”代替“蜜罐告警已生成”。
3. ClamAV scan gateway 的 `log_message` 被禁用；`/EVENT` 汇聚可记录，`/SCAN` 不自动生成逐请求访问日志。
4. 部分 Go HTTP handler 没有统一 access middleware；Samba 默认日志不等于 full_audit。现有服务日志/业务记录/规范观测互补，不能承诺完整 L7 请求体、SMB 文件操作或所有操作系统调用。
5. 轮转后已被删除、先前未启用的日志、传感器停机/丢失和未提交记录无法补回。`canonical complete=true` 只证明拿到了对应 committed prefix 的全部记录。
6. 文件、每个数据库事务和 canonical 不是同一个全局原子时刻。H2/辅助 DB/TDB 文件是热拷贝取证材料，不应作为已验证可恢复的数据库备份。
7. history、初始化 binlog 和部分系统日志可能是镜像内的赛题 fixture；应结合时间、完整容器身份、日志内容和 canonical 一起判断，不直接当作选手行为。

若要求上述未记录行为今后也必须可追溯，应另行发布日志增强 revision，评估性能、敏感字段脱敏和留存策略；仅改导出器不会补出不存在的历史日志。

### L5 覆盖范围

| 节点/类别 | 导出内容 |
|---|---|
| 全部 27 节点 | 完整容器/镜像 ID、启动时间、restart count、日志驱动、Docker stdout/stderr、文件变更清单；进程名称/UID/stdout/stderr 落点、网络连接/地址；已保留 `/var/log`、轮转文件、临时服务日志和指定客户端 history；无 shell 节点也枚举 |
| tengine | 80 HTTP JSON 访问、Nginx 错误、TCD/辅助日志；8080 stream 连接元数据；`/usr/local/nginx/logs` |
| sl-pg | SafeLine basic/detail、事件/审计/同步等日志表，逐表 count 核验；站点/记录/策略状态摘要；单个只读 REPEATABLE READ 事务 |
| sl-detect / sl-luigi / sl-mgt / sl-fvm / sl-chaos | 检测/转发/管理服务日志、检测器诊断；存在的辅助状态 DB、metadata journal（标记热状态副本，不冒充一致性备份） |
| ah-prod | 全部保留的会话索引、完整 detail、全部 commands 分页（含 output、timestamp、llm_generated 等原字段）、events、topology、dashboard；Docker 认证/服务事件；每会话派生 `replay.cast` 和离线 `replay.html`；若本地存在原始日志/录像路径也复制 |
| portal | Apache access/error、启动/应用服务日志、已有 history |
| wiki / mail / settlement | HTTP 请求、业务/执行器输出，含 settlement 8080 业务服务与 9999 执行器的同进程输出 |
| iam / oa / dms | 原生进程保留的 Docker 服务/业务事件；现有文件日志；不是所有 handler 都实现统一 HTTP access middleware |
| bastion / opsdesk | 堡垒服务中的证书/授权/SSH 执行审计及 OpenSSH 连接/认证日志；现存 history。不是完整 root shell 审计 |
| jobsrv | Docker 调度业务事件、`/api/v1/console` 保留的内存调度/执行信息 |
| confcenter | Nacos 运行/访问/配置诊断日志、保留轮转、Derby journal |
| monitor | Grafana 服务日志；SQLite annotation、dashboard_version、alert_rule_version、query_history、login_attempt；脱敏 user/dashboard 身份字段；单个只读事务，缺表明确标记 |
| portal-db / coredb / legacy-db | 数据库运行日志、实际审计配置、已有 general/slow 记录；服务器报告大小范围内原始 binlog 完整事件前缀 |
| fileshare | Samba 服务/客户端日志，选定连接/锁/租约 TDB 状态（不包括凭据 TDB），不等同 full_audit |
| ovpn-gw / gw_edge / gw_core | VPN 连接/服务日志与状态、FRR 诊断和保留 logbuf，不是 PCAP |
| 平台 | 仅当前 Assignment/比赛/相关队伍的生命周期、lease、提交/计分/身份审计；不导出无关比赛及 credential 表 |
| canonical | 官方已提交观测前缀；固定 snapshot、连续 cursor、逐 chunk 校验到 `complete=true`；不读写底层 WAL、不修改共享消费者进度 |

文件不存在、空表、跳过的非普通文件均有清单状态。原始文件按字节保留；表记录使用 gzip JSONL。API 回包、清单与回放通过 SHA-256 关联。文件、数据库和 canonical 的采集时间分别记录，不宣称同一个全局原子快照。

#### L5 会话回放

当前固定 AlterHive 镜像仅保留内存会话、命令/输出、事件与拓扑，**没有原始 PTY 按键/终端尺寸/字节流录像接口或录像文件**。同一源 IP 反复 SSH 可能复用一个 session ID，不能把连接数当作会话数。

导出器执行：全量会话分页 → 每会话全部命令分页与完整 detail/events/topology → 再读所有分页和 detail → 对比 ID、总数、内容摘要和 dashboard 总量。发生并发变化即报错，不输出虚假的 `complete=true`。高并发环境可在受控短暂安静时段重试；本工具不会替用户停服务或冻结会话。

每个会话生成：

- `replay.cast`：asciicast v2 格式，按保留命令/输出与秒级时间戳重建；同秒事件使用显式派生次序。
- `replay.html`：独立离线回放页；内容是文本，转义 JSON `<>&`，不执行采集到的 HTML/脚本，也不加载外部资源。

两者均明确标识 **derived-command-output-replay-not-raw-pty**。这满足“回放保留会话”的用途，但**不能称为原始终端录像**。如果赛事强制要求原始按键级录像，需要另行增强 AlterHive 服务并重建其镜像/发布新 revision；历史原始录像无法恢复。本次不改蜜罐交互、策略或赛题攻击路径。

L5 1.0.3 增加部分业务服务 stdout/stderr 与 Tengine stream 连接元数据；需要发布新 revision 并新部署。连接元数据不是 HTTP payload；SQL binlog 不是 SELECT 历史，SSH INFO 日志不是命令录像，Samba 常规日志不是 full_audit。容器内只读采集依赖受审核的读取实现与限定权限，不代表目标受到内核只读挂载保护。升级镜像或拓扑后需重新审核采集边界。

### L3 增量采集

前台持续运行，按 Ctrl+C 停止：

```sh
python3 scripts/export_l3_app_logs.py
```

默认每轮采集结束后等待 30 秒，自动发现新队伍、新容器和 generation；
每 300 秒读取一次每队 SafeLine 数据库的一致性快照。
关闭后执行相同命令会从原目录的检查点继续，不需要重新导出历史记录。

指定目录和比赛：

```sh
python3 scripts/export_l3_app_logs.py \
  --output work/l3-observation-exports \
  --campaign CAMPAIGN_ID \
  --interval 30
```

只执行一轮：

```sh
python3 scripts/export_l3_app_logs.py --once
```

首次存在较多历史记录时可增加每文件每轮的批数，快速补齐：

```sh
python3 scripts/export_l3_app_logs.py \
  --once --chunks-per-file 64
```

`--once` 返回 0 表示本轮无错误、警告或待导出字节；返回 2 表示仍有积压、
未完成行或异常，检查 `status.json` 后重试，不要删除状态重新开始。

如果需要离开 SSH 后继续运行：

```sh
umask 077
nohup python3 scripts/export_l3_app_logs.py \
  > work/l3-export-collector.log 2>&1 < /dev/null &
echo "collector PID=$!"
```

停止后台任务前用 `ps -p <PID> -o pid,args` 确认仍是这个采集进程，再执行
`kill -TERM <PID>`；不要对过期 PID 直接发送信号。
脚本会在正在进行的有限时长读取完成后退出。没有安装 systemd 或开机自启动。
同一输出目录有独占锁，不能同时启动两个采集器。

#### 输出与恢复

默认输出目录：

`work/l3-observation-exports`

```text
l3-observation-exports/
├── status.json                  最近一轮状态、错误、警告和 pending_bytes
├── issues.jsonl                 有异常时追加保存，正常时可能不存在
├── .state.json                  断点与队伍目录映射，不要手工修改或删除
├── .collector.lock              输出目录独占锁
├── team-a/
│   ├── team.json                队伍身份和目录映射
│   ├── tengine.access.jsonl     WAF 请求流水，逐条带队伍归属
│   ├── cowrie.jsonl             SSH 蜜罐事件
│   ├── opencanary.jsonl         dev/core HTTP 蜜罐事件
│   ├── nginx.dmz.mixed.jsonl    DMZ 诱饵访问与运行信息
│   ├── component.diagnostic.jsonl
│   └── <campaign>/<assignment>/g0/<node>/<完整 container_id>/
│       ├── identity.json
│       ├── file-<文件身份摘要>-e0/chunks/<起始字节偏移>/
│       │   ├── records.log      原始日志字节，不修改
│       │   └── metadata.json    来源、队伍、偏移、时间和 SHA-256
│       └── database/           仅 sl-pg
│           ├── latest.json
│           └── <内容 SHA-256>.jsonl.gz
└── team-f/
    └── ...
```

文件只在有对应数据时出现。正常队伍使用原队伍名，中文保留；危险路径字符被替换。
重名/清洗后重名的队伍追加身份摘要后缀，不混合数据；队伍改名后保留原目录位置，
当前名字写入 `team.json` 和新事件。

顶层 JSONL 是方便分析的派生视图，每条包含：

- `attribution`：队伍名和 ID、比赛、Match、Assignment、generation、topology、节点、完整容器 ID；
- `source`：来源类型；
- `record`：原生 JSON 对象，或文本日志的 `message`；
- `event_id`、`raw_ref`、`source_offset`：去重/关联原始证据的位置；
- `captured_at`：采集时间。事件自身的时间保留在 `record` 中。

例如，用 Python 查看最近采集的队伍 WAF 状态码，不输出请求正文：

```sh
python3 - <<'PY'
import json
from pathlib import Path
p = Path('work/l3-observation-exports/team-a/tengine.access.jsonl')
with p.open() as f:
    for line in f:
        event = json.loads(line)
        print(event['attribution']['team_name'], event['record'].get('time'),
              event['record'].get('status'))
PY
```

#### 范围与归属

- Tengine：`/var/log/nginx/field-access.jsonl*` 和组件运行日志。
- Cowrie、OpenCanary：`/var/lib/honeypot/hits.jsonl*`，包括保留的日期/数字轮转文件。
- DMZ Nginx：`/tmp/service-main.log`，不是仅依赖 `docker logs`。
- sl-detect、sl-luigi、sl-mgt：`/tmp/service-main.log`、aux 日志。
- sl-pg：四张 `mgt_*detect_log_basic/detail` 表以及六张事件/审计辅助表。
  每次用 REPEATABLE READ / READ ONLY 事务读取并核对表计数；内容未变化不重复保存 gzip。
  这是数据库全表快照，不是数据库 CDC，默认不导出用户、认证令牌和配置表。

归属来自平台数据库与 Docker labels 的交叉匹配：
`container → topology → assignment_generations → Match red seat → campaign_teams`。
不根据日志里的 IP 或 `node_id` 猜队伍。日志属于某队环境，不等于证明某个人实施了攻击；
健康检查、启动消息和管理操作也会记入，应在分析阶段区分。

#### 增量与异常

文件按容器 ID、设备/inode、截断代次跟踪，只提交完整换行记录。
轮转改名不重复导出同一个 inode，检测到截断/重写会保留旧数据并开启新代次，记录可能有缺口的警告。
原始日志分块先落盘、校验并原子提交，再推进检查点；崩溃后可以恢复已提交分块。
顶层派生 JSONL 也有已提交长度，重启只撤回未确认的派生尾部，不删除原始证据。

默认每文件每轮最多读取 4 个 1 MiB 块，避免一次采集拖垮宿主；
`pending_bytes` 大于 0 时继续运行即可追赶。文件正在写入的末尾半行也可能计入待处理字节。
最大单行需要小于 `--chunk-bytes`（上限 16 MiB），超限不跳过数据，会报错并保留游标。

默认剩余空间低于 1 GiB 时停止推进采集，不删除旧数据。
请结合 `status.json`、`issues.jsonl` 和进程状态监控，不要只看进程存在。
退出后应同时保留整个输出目录，特别是 `.state.json`、原始分块及派生视图。

#### 增量采集限制

这是周期性导出，不是容器销毁前的强制同步屏障：两次采集间已经轮转删除或随容器销毁的数据
不能恢复。初次运行之前已丢失的日志也不能恢复；停止的容器不在本脚本实时扫描范围内。
若要求重置/销毁绝不丢日志，需要另接入环境清理前的 flush/ack 流程或宿主持久挂载。

当前不采集 Cowrie 下载文件或二进制 tty 录像，不采集 Tetragon 规范归档，也不自动接入平台观测 UI。
旧 revision 未开启 Tengine access log 时会明确报告文件缺失，不会自动改比赛配置。

原始日志和数据库明细可能包含 URI 参数、用户名、口令尝试和请求头等敏感内容。
目录/文件使用私有权限；对外共享请另做脱敏副本。原始文件只当数据处理，不执行其中内容。

命令从仓库根执行。默认平台数据库容器名为 `COMPOSE_PROJECT_NAME` + `-postgres-1`（未设置时回退 `sysfield-postgres-1`；新实例示例 `sysfield-match-postgres-1`）；其他实例请显式使用 `--platform-db CONTAINER_NAME`，不要让新平台的采集器连接旧实例。

### 保密与交付

导出目录使用 0700、文件使用 0600。证据可能包含请求、认证信息、命令、下载样本和赛题材料，只交给授权人员，不公开上传或执行捕获内容；共享需要另做脱敏副本，保留原件。归属说明不等于个人行为定性，初始化 fixture、健康检查和管理员操作需分开分析。

传输前记录证据包 SHA-256；传输后核验并在新私有目录解压，再运行对应 verifier。L5 的回放是派生命令/输出回放，不是原始 PTY 录像。真实环境验收需核验日志、分页、并发变化拒绝、回放和 canonical；单元测试不能替代冷启动验收。

## 备份与未来工作

完整备份包含源归档、ownership、seal、两个消费者状态、维护目录及数据库，见[备份与恢复](operations.md#备份与恢复)。远端对象存储当前只有端口与测试替身，没有 S3 适配器、自动上传或 local reclamation。

未来能力及验收条件统一见[存储路线图](ROADMAP.md#观测存储)，源构建和已知覆盖边界见 [Tetragon 集成](../integrations/tetragon/README.md)。

## 比赛分析服务

管理员可签发绑定单场比赛、包含 `analysis:observations:read` 的服务凭据。
它可通过 `GET /v1/campaigns/{campaign_id}/analysis/environments` 分页发现保留环境，
再调用既有 generations、观测查询和归档导出端点；允许本场历史代次、退休及 admin-only 环境。
每次请求仍验证凭据，导出 continuation 仍绑定精确环境和快照。该 scope 不读取 B 榜目标、快照和运行摘要（那是 `scoring:read`，见[评分与审计](scoring-and-audit.md#b-榜派生成绩)）；它也不允许提交 flag、
修改环境、写入 B 榜或访问其他比赛；普通蓝队权限不变。目录归属表示环境红席，不证明事件行为人。
