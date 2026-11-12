# L5 1.0.3 全环境溯源证据导出

## 使用范围

适用于 `L5-port-customs-v2` **1.0.3**，一次快照导出一个 Assignment 的**当前 generation**，核对全部 **27 个节点**。旧的 1.0.2 环境不会因导入新版而自动升级；需用新 revision 新建/部署环境。不能用导出脚本补回原来未记录的历史。

- `scripts/export_l5_forensics.py`：宿主机采集器；复用 `scripts/export_l3_forensics.py` 的有界执行、SafeLine/MySQL、平台归属及 canonical 采集。
- `scripts/l5_forensics_reader.py`：限定容器 PID namespace 的只读路径枚举/SQLite 读取器，支持无 shell 的镜像。
- `scripts/verify_l5_forensics.py`：离线核验器，复用 `scripts/verify_l3_forensics.py` 的哈希、表计数、binlog 完整事件边界和 canonical 校验，追加蜜罐全量分页/回放重建核验。
- `scripts/observation_export.py`：项目原有官方观测导出器，未修改其协议、归属或消费者游标。

仅需 Python 3 标准库。采集必须在实际 Docker 宿主机执行，有 Docker 操作权限，并持有该 Assignment 蓝队/授权观察者签发的 `observations:export` credential。**队伍登录 token、管理员密码不能代替观测 credential。**

## 默认日志与新 revision

L5 的 SafeLine 默认启动链已启用攻击告警落库；应以实际 SQLi 被语义规则拦截且 `mgt_detect_log_basic/detail` 有对应事件为准，不能只用 403 或访问流水证明告警。

1.0.3 未改变 WAF 策略、攻击路径、账户、上游或防火墙。它只补齐：

1. `wiki`、`mail`、`settlement`、`opsdesk`、`portal`、`ovpn-gw` 的服务 stdout/stderr，追加写入 `/var/log/sysfield/service.log`。原先 Docker detached exec 启动的服务输出不一定进入 `docker logs`。
2. Tengine **8080 L4 直通**连接元数据写入 `/var/log/nginx/field-stream.jsonl`。仍然绕过语义 WAF；HTTP 请求路径需结合后端 Apache 日志。80 的 WAF HTTP 日志保持原样。

这些是 bundle 启动脚本/HCL 更改，**不用重新构建镜像**，但必须重新打包、导入不可变 revision 并新部署才能生效。镜像 tag 不等于内容固定，Nacos/Grafana 的既有 tag 是否可复现应看 preflight 与实际 image ID；不要将“本次复用缓存镜像”误称为所有镜像均已 digest 固定。

## 执行

在项目根目录执行；替换 Assignment 和私有 token 文件。输出目录必须尚不存在。

```sh
set -eu
umask 077
BASE="$PWD"
AID=assign-REPLACE_ME
TOKEN_FILE=/absolute/private/path/observation-export.token
OUT="$BASE/work/l5-forensics-${AID}-$(date -u +%Y%m%dT%H%M%SZ)"

python3 "$BASE/scripts/export_l5_forensics.py" \
  --assignment "$AID" --output "$OUT" \
  --gateway-url http://127.0.0.1:39882 \
  --observation-token-file "$TOKEN_FILE"
python3 "$BASE/scripts/verify_l5_forensics.py" "$OUT" > "$OUT.verified.json"
tar -C "$(dirname "$OUT")" -czf "$OUT.tar.gz" "$(basename "$OUT")"
sha256sum "$OUT.tar.gz" > "$OUT.tar.gz.sha256"
```

- 规范观测接口走 **gateway 39882**，不是 control API 39880。部署地址不同时显式修改 `--gateway-url`。
- token 文件要求非符号链接、普通文件、私有权限 0600；不要把 token 明文放命令行、文档或压缩包。
- 默认 `--platform-db sysfield-final-postgres-1`；平台数据库容器名称不同应修改该参数。
- 默认单文件/命令 256 MiB、总输出 8 GiB，可用 `--max-file-bytes`、`--max-total-bytes` 提高。超限报错，不静默截断。
- 蜜罐默认 `--page-size 100`，最大 100；可用 `--page-size 1` 验证跨页。默认最多 100000 会话、每会话 1000000 命令；调整 `--max-sessions`、`--max-commands` 不会跳过分页。
- 正常退出 0；缺失、超限、API/数据库失败、容器重启或归属变化返回 2，保留 manifest 中的错误。排障后用**新的目录**重跑，不覆盖失败样本。
- `--skip-observations` 是明确的应用限定模式，manifest 会记录缺口，**不能作为全量验收成功依据**。
- 在重置、归档清理、容器删除之前采集，尤其是内存中的蜜罐会话和调度器 console。

## 覆盖清单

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

## 蜜罐“全部会话与录像”的准确含义

当前固定 AlterHive 镜像仅保留内存会话、命令/输出、事件与拓扑，**没有原始 PTY 按键/终端尺寸/字节流录像接口或录像文件**。同一源 IP 反复 SSH 可能复用一个 session ID，不能把连接数当作会话数。

导出器执行：全量会话分页 → 每会话全部命令分页与完整 detail/events/topology → 再读所有分页和 detail → 对比 ID、总数、内容摘要和 dashboard 总量。发生并发变化即报错，不输出虚假的 `complete=true`。高并发环境可在受控短暂安静时段重试；本工具不会替用户停服务或冻结会话。

每个会话生成：

- `replay.cast`：asciicast v2 格式，按保留命令/输出与秒级时间戳重建；同秒事件使用显式派生次序。
- `replay.html`：独立离线回放页；内容是文本，转义 JSON `<>&`，不执行采集到的 HTML/脚本，也不加载外部资源。

两者均明确标识 **derived-command-output-replay-not-raw-pty**。这满足“回放保留会话”的用途，但**不能称为原始终端录像**。如果赛事强制要求原始按键级录像，需要另行增强 AlterHive 服务并重建其镜像/发布新 revision；历史原始录像无法恢复。本次不改蜜罐交互、策略或赛题攻击路径。

## 安全和采集边界

枚举器使用已核对的本地 nettools image ID、`--pull=never --network none --pid container:<目标ID>`；无宿主 PID namespace、无 Docker socket、无挂载、无目标程序执行。仅赋予读 `/proc/1/root` 所需的 `SYS_PTRACE` / `DAC_OVERRIDE`；SQLite 模式额外使用 `SYS_CHROOT` 将 helper 根切换到已校验的目标根，避免 SQLite 解析 proc symlink 后误读自身文件系统，代码逐路径 `O_RDONLY/O_NOFOLLOW`，跳过符号链接/FIFO/device。`--read-only` 约束 helper 自身根文件系统；**目标只读由审核后的读取代码保证，不是内核级只读挂载**。应像其他 Docker 运维工具一样限制使用权限。

APIs 为定向 GET，不跟随重定向；管理 token 只在内存/stdin 使用。蜜罐地址依赖已审核 1.0.3 的 opsdesk→ah-prod 地址布局；升级拓扑或镜像后应重新审核，而不是删除版本/镜像检查。采集可能产生正常的 API/SQL/进程观测，但不重启、不清空日志、不启用新审计策略、不改变队伍归属。

`collection_ok=true` 只表示配置范围内**当前仍保留**的证据采集成功，不表示所有历史行为都有痕迹：

- 未启用的 SQL general/slow、Samba full_audit、HTTP handler 的缺失 access middleware，不会因导出而补齐。
- binlog 记录写入，不是 SELECT 历史；SSH `LogLevel INFO` 不是命令录像；8080 stream 日志不是 HTTP payload。
- 被删除/轮转丢弃、服务重启丢失的内存、传感器停机或未提交的 canonical 事件无法补回。
- `canonical complete=true` 仅证明该已提交前缀完整，不证明传感器从未丢事件。
- 赛题预置 history/初始化数据、健康检查、管理员验收流量不应误判为参赛者动作。

导出目录 0700、文件 0600。内容可能包含真实提交请求、认证信息、蜜罐命令及赛题敏感材料，只能交给授权人员；不得公开发布或执行捕获内容。传输后校验外层压缩包 SHA-256，再在私有新目录解压并执行离线核验。修改/重打包证据时保留原始包。

## 回归测试

```sh
python3 -m pytest -q \
  tests/python/test_l5_logging.py tests/python/test_l5_forensics.py \
  tests/python/test_export_l3_forensics.py tests/python/test_verify_l3_forensics.py
```

单元测试覆盖 wrapper 追加/参数/退出码/拒绝符号链接、27 节点范围、读取边界、分页完整性、并发变化拒绝、回放数据安全和离线验证。实际验收还需用新 revision 正常创建比赛，等待 ready 后通过网络触发有标记的 80 SQLi、8080 直通和业务请求，从不同源创建多个蜜罐会话，用 `--page-size 1` 导出后核对事件、业务请求、回放与 canonical。单元测试不替代这条冷启动验收链。
