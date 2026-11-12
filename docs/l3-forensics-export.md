# L3 1.0.20 全环境溯源证据导出

## 范围与定位

- 适用于已审核的 `L3-manufacturing-prod-v2` **1.0.20**，一次导出一个 Assignment 的**当前 generation**，自动发现并核对 44 个节点。
- `/home/hfw/sysenvolve/sysfield/scripts/export_l3_forensics.py`：宿主机只读快照采集器。与原有 `/home/hfw/sysenvolve/sysfield/scripts/export_l3_app_logs.py` 的持续 WAF/蜜罐增量采集互补，不替换其检查点。
- `/home/hfw/sysenvolve/sysfield/scripts/verify_l3_forensics.py`：离线验证 SHA-256、文件清单、数据库行数、MySQL binlog 完整事件边界和 canonical 连续检查点。
- `/home/hfw/sysenvolve/sysfield/scripts/observation_export.py`：项目原有、未修改的规范观测导出器；新采集器调用它，不新建 WAL、不读取/修改生产消费者游标。
- Python 3 标准库即可。采集时需要 SSH 到实际 Docker 宿主机、Docker 权限，以及该 Assignment 的蓝队/授权观察者 `observations:export` credential。它不是管理员密码，也不是队伍登录 token。
- **仅导出现存、已记录的证据，不能把未启用的审计、已清理的历史或所有过去行为补出来。** `collection_ok=true` 表示本次配置范围采集完整，不代表所有过去行为都有日志。

## 一次完整采集、校验与打包

在 `hfw@100.94.3.89` 执行。下面 Assignment 和 token 文件属于本次新建测试比赛；真实比赛应替换成自己的授权范围。

```sh
set -eu
umask 077
BASE=/home/hfw/sysenvolve/sysfield
AID=assign-d805e524b8741f41
OUT="$BASE/work/l3-forensics-${AID}-$(date -u +%Y%m%dT%H%M%SZ)"
TOKEN_FILE="$BASE/work/l3-waf-forensics-20261111/observation-export.token"

python3 "$BASE/scripts/export_l3_forensics.py" \
  --assignment "$AID" \
  --output "$OUT" \
  --gateway-url http://127.0.0.1:39882 \
  --observation-token-file "$TOKEN_FILE"

python3 "$BASE/scripts/verify_l3_forensics.py" "$OUT" > "$OUT.verified.json"
tar -C "$(dirname "$OUT")" -czf "$OUT.tar.gz" "$(basename "$OUT")"
sha256sum "$OUT.tar.gz" > "$OUT.tar.gz.sha256"
printf 'Evidence: %s\nVerification: %s\n' "$OUT.tar.gz" "$OUT.verified.json"
```

注意：规范观测流的入口是 **gateway 39882**，不是 control API 39880；误用 39880 会返回 404。

- 正常退出码 0；任一采集缺失、身份/generation 改变、超限或 checkpoint 不完整返回 2，并保留失败 manifest，不把失败伪装成空日志。
- 输出目录必须不存在，避免覆盖证据。每次新建带时间的目录；失败目录保留，修复原因后使用新的目录重跑。
- token 文件必须是非符号链接的私有普通文件，权限 0600。到期后以相应蓝队/观察者身份，通过平台 credential 功能重新签发 `observations:export` 权限；不要把 token 放到命令行明文、报告或压缩包中。
- 默认单个命令/文件上限 256 MiB、总量上限 8 GiB；日志量较大时显式提高 `--max-file-bytes` / `--max-total-bytes`。超限报错，不静默截断。
- `--platform-db` 可指定该平台的 PostgreSQL 容器名，默认 `sysfield-final-postgres-1`。
- `--skip-observations` 仅用于明确要求“应用日志限定导出”的场合，会在 manifest 记录缺口；**不用于本次全链路验收**。
- 在重置、归档清理和容器删除前导出。此工具不会自动重启服务、改变日志级别、启用 SQL 审计、删除日志、安装 agent 或修改赛题内容。

## 实际采集内容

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

## 输出与归属

`manifest.json` 是清单：每个文件的相对路径、大小、SHA-256、来源、采集时间、数据库行数、缺失/异常和限制。

```text
<new-output>/
  assignment.json
  manifest.json
  SHA256SUMS
  nodes/<node>/<full-container-id>/
    identity.json
    docker.stdout.log / docker.stderr.log
    files/<original-absolute-path-without-leading-slash>
    waf-events.jsonl.gz / business-audit.jsonl.gz / mysql/ / git/ ...
  platform/
  canonical/export.json
  canonical/chunk-00000000.ndjson ...
```

归属用平台 `Assignment → Match red seat → team` 与完整 Docker topology/container labels 交叉核验；末尾再次校验 generation 和容器清单。IP、日志中的 `node_id` 或队伍名不作为唯一归属依据。

日志属于一个比赛环境，不代表每条都由参赛者产生；启动、健康检查和管理员验收也会留下痕迹。此次验收流量均以 `sysfield-waf-selftest-*` 或 `sysfield-forensics-selftest-*` 标记，不应计为真实选手攻击。

## 明确的审计盲区

1. 4 台 MySQL 当前 `general_log=OFF`、`slow_query_log=OFF`，但 binlog 开启。binlog 可保留写入变化，**不能重建 SELECT 历史**；默认 PostgreSQL statement audit 也不是完整 SQL 审计。
2. 此版本 OpenCanary 的普通 Error/404 handler 不写请求事件；实际 `/index.html` 登录页请求会写事件。本次已实测区分，不能用“HTTP 404 返回了”代替“蜜罐告警已生成”。
3. ClamAV scan gateway 的 `log_message` 被禁用；`/EVENT` 汇聚可记录，`/SCAN` 不自动生成逐请求访问日志。
4. 部分 Go HTTP handler 没有统一 access middleware；Samba 默认日志不等于 full_audit。现有服务日志/业务记录/规范观测互补，不能承诺完整 L7 请求体、SMB 文件操作或所有操作系统调用。
5. 轮转后已被删除、先前未启用的日志、传感器停机/丢失和未提交记录无法补回。`canonical complete=true` 只证明拿到了对应 committed prefix 的全部记录。
6. 文件、每个数据库事务和 canonical 不是同一个全局原子时刻。H2/辅助 DB/TDB 文件是热拷贝取证材料，不应作为已验证可恢复的数据库备份。
7. history、初始化 binlog 和部分系统日志可能是镜像内的赛题 fixture；应结合时间、完整容器身份、日志内容和 canonical 一起判断，不直接当作选手行为。

若要求上述未记录行为今后也必须可追溯，应另行发布日志增强 revision，评估性能、敏感字段脱敏和留存策略；仅改导出器不会补出不存在的历史日志。

## 保密与完整性

完整包可能包含攻击请求头、会话信息、蜜罐密码、命令内容、下载样本、H2 状态及赛题材料。目录 0700、证据文件 0600；只通过受控通道交给授权分析人员，**不要公开上传或直接执行捕获内容**。

传输后用 SHA-256 校验压缩包，再解压到新的私有目录、运行离线 verifier。脚本不覆盖既有目录；失败样本保留以便定位，不把第一次失败导出当成最终成功证据。
