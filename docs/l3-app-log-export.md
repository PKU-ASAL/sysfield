# L3 WAF 和蜜罐日志自动导出

`export_l3_app_logs.py` 在 Docker 宿主机上持续读取
`L3-manufacturing-prod-v2` 的应用日志，存入以队伍名命名的目录。
它不修改赛题容器、不发送测试流量、不改变赛题版本，也不写入 Tetragon 规范归档。
需要 Python 3 标准库和当前用户的 Docker 权限，不依赖 pytest 或额外 Python 包。

## 启动和停止

前台持续运行，按 Ctrl+C 停止：

```sh
python3 /home/hfw/sysenvolve/cyberfield/scripts/export_l3_app_logs.py
```

默认每轮采集结束后等待 30 秒，自动发现新队伍、新容器和 generation；
每 300 秒读取一次每队 SafeLine 数据库的一致性快照。
关闭后执行相同命令会从原目录的检查点继续，不需要重新导出历史记录。

指定目录和比赛：

```sh
python3 /home/hfw/sysenvolve/cyberfield/scripts/export_l3_app_logs.py \
  --output /home/hfw/sysenvolve/cyberfield/work/l3-observation-exports \
  --campaign cf-747a0d6ebd8c8282 \
  --interval 30
```

只执行一轮：

```sh
python3 /home/hfw/sysenvolve/cyberfield/scripts/export_l3_app_logs.py --once
```

首次存在较多历史记录时可增加每文件每轮的批数，快速补齐：

```sh
python3 /home/hfw/sysenvolve/cyberfield/scripts/export_l3_app_logs.py \
  --once --chunks-per-file 64
```

`--once` 返回 0 表示本轮无错误、警告或待导出字节；返回 2 表示仍有积压、
未完成行或异常，检查 `status.json` 后重试，不要删除状态重新开始。

如果需要离开 SSH 后继续运行：

```sh
umask 077
nohup python3 /home/hfw/sysenvolve/cyberfield/scripts/export_l3_app_logs.py \
  > /home/hfw/sysenvolve/cyberfield/work/l3-export-collector.log 2>&1 < /dev/null &
echo "collector PID=$!"
```

停止后台任务前用 `ps -p <PID> -o pid,args` 确认仍是这个采集进程，再执行
`kill -TERM <PID>`；不要对过期 PID 直接发送信号。
脚本会在正在进行的有限时长读取完成后退出。没有安装 systemd 或开机自启动。
同一输出目录有独占锁，不能同时启动两个采集器。

## 输出内容

默认输出目录：

`/home/hfw/sysenvolve/cyberfield/work/l3-observation-exports`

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
p = Path('/home/hfw/sysenvolve/cyberfield/work/l3-observation-exports/team-a/tengine.access.jsonl')
with p.open() as f:
    for line in f:
        event = json.loads(line)
        print(event['attribution']['team_name'], event['record'].get('time'),
              event['record'].get('status'))
PY
```

## 采集范围与归属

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

## 增量和异常行为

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

## 限制和敏感信息

这是周期性导出，不是容器销毁前的强制同步屏障：两次采集间已经轮转删除或随容器销毁的数据
不能恢复。初次运行之前已丢失的日志也不能恢复；停止的容器不在本脚本实时扫描范围内。
若要求重置/销毁绝不丢日志，需要另接入环境清理前的 flush/ack 流程或宿主持久挂载。

当前不采集 Cowrie 下载文件或二进制 tty 录像，不采集 Tetragon 规范归档，也不自动接入平台观测 UI。
旧 revision 未开启 Tengine access log 时会明确报告文件缺失，不会自动改比赛配置。

原始日志和数据库明细可能包含 URI 参数、用户名、口令尝试和请求头等敏感内容。
目录/文件使用私有权限；对外共享请另做脱敏副本。原始文件只当数据处理，不执行其中内容。
