---
title: 检测服务
description: 独立检测服务的架构、数据源状态、游标与增量读取，及它与评分器的关系。
---

# 独立告警服务

`services/detection/src/detection` 是独立 Python 服务。使用比赛级
`analysis:observations:read` 凭据发现 Assignment 和历史 generation，经
gateway 读取规范归档。`core` 包含规则与告警模型，`app` 编排逐代消费，
`adapter` 提供 HTTP、归档客户端、业务日志和 SQLite。入口为 `python -m detection`。每场比赛部署一套，部署与运维见[检测与评分](../guides/detector-and-scorer.md)。

## 输入与恢复

请求 `Prefer: sysfield-incremental`，逐行解析 NDJSON。完整 checkpoint 到达后，
在同一 SQLite 事务保存检测结果与游标。中断页不提交，重读按事件 ID 去重。
gateway 和 worker reader 均需增量协议。每轮每代最多读取八页再轮转，
未追到末尾标记 `catching_up`。评分器等待新鲜且无错误的数据源。

gateway 无法验证检测服务存下的导出游标时（例如 gateway 重启后签名密钥变了），返回 `410` 且响应体为
`{"error":"cursor_expired"}`。只有这一种情况会被自愈：检测服务只清掉该来源的断点（生命周期状态、已入库事件、窗口状态和告警都保留），
在同一轮里从头重读；入库按事件 ID 与内容摘要去重、窗口状态可合并，所以重读不会重复计数。每个来源每轮最多重置一次，
从头重读本身再失败就按普通错误记录。`/v1/sources` 的每一行带 `cursor_resets`（累计次数）和 `last_cursor_reset`（最近一次的时间），
重置不算错误。属于别的环境或代次的游标是 `400`，仍是 `rejected`，不会被当成过期；其他状态码、响应体不是这个信号的 `410` 同样保持原来的错误类别。

## 环境接入状态

只读取受信任 generation 目录（`/observations/generations`）列出的代。`pending` 表示还没有任何
捕获，**不是错误**，有两种来源：目录没有列出这一代；或者目录列出了它，但导出返回 404（归档里没有
该拓扑的捕获，网关的 `ErrNotCaptured`）且此前从未读到过数据。平台在创建环境时就会写入代次 0，
所以**从未激活过的环境在目录里也有记录**，只能靠导出的 404 识别。`pending` 的代每轮都会重新
询问，一旦有捕获就变成 `active`。`GET /v1/sources` 每行带 `state`：

| state | 含义 | 轮询 |
| --- | --- | --- |
| `pending` | 目录未列出，或目录列出但导出 404 且从未读到数据 | 每轮复查目录并重新询问导出，业务日志不读 |
| `active` | 代未结束 | 每轮 |
| `draining` | 代已结束（目录写了 `ended_at`，或环境已退役）但未释放，或尚未读到完整检查点 | 每轮 |
| `sealed` | 轮询开始前已观察到代已结束（同上）且已释放，并读到一次完整检查点 | 不再读取，历史仍可查询 |

`error` 是有界类别：`not_found`、`forbidden`、`unavailable`、`unreachable`、`protocol`、
`malformed`、`rejected`，`catching_up` 表示尚未追到末尾。导出 404 只在**从未读到过数据**时才算
`pending`；读到过数据之后再 404 是 `not_found` 错误（归档消失）。没有检查点的失败源状态是
`unknown`。`pending` 没有 `updated_at`，评分器对有运行证据的代仍视为缺数据而不是零告警，所以
**一个跑过却一直没有被捕获的环境会阻止该目标的评分发布，保留原比例**，这是有意的。`sealed` 的检查点按设计不再更新，所以评分器不对它检查
新鲜度，但仍要求无错误且有检查点。旧数据库首次打开时自动补 `state` 列，已有检查点的行视为 `active`。
退役来自环境目录的 `retired`：管理员归档单个环境或下线赛题时置位，重置才会写 `ended_at`。整场比赛归档
目前不会让任何一代进入已结束状态，分析凭据也读不到比赛状态，所以归档后最后一代仍是 `active`。
业务日志对已捕获的代每轮读取（含 `sealed`，因为采集器可能在观测封存之后才落盘），对 `pending` 的代不读取。

环境身份来自授权目录及明确 generation。告警 ID 与去重键包含比赛、Assignment、
generation 和规则身份。不同代次即使容器名相同也保持独立。

遥测按固定窗口（长度取自 `telemetry-rule-policy` 的 `command_windows.window_seconds`，当前 30 秒，命令窗口与网络计分窗口必须等长）
聚合：数据库为每个窗口保存一份可合并的聚合状态（`window_state`），不保存原始事件。
命令类保留每个 `(规则, 容器, exec)` 中 event_id 最小的命中者，连接类保留计数、前 20 个证据、
每 10 秒子窗口的精确不同目标端口和地址集合。任意分批、任意到达顺序得到的告警，等于对同一批事件按 event_id 排序后一次性分析的结果
（`tests/test_telemetry_window.py` 以属性测试守卫）。每批的成本只和新事件数有关，与窗口里已有的事件数无关。
重发和内容变化由 `seen` 表按事件 ID 和内容的 8 字节摘要识别，同一进程被两个 hook 看到时由先看到的一个计数（`executions`）。
原始事件的权威副本是规范归档，检测库只需要在窗口还可能变化时有聚合状态，要重新计算就用新数据目录重放归档。

业务和蜜罐窗口仍保存事件并重算窗口，蜜罐长交互段仍需历史重算；这部分量很小，业务链路启用前不改。
无关遥测不进入数据库。聚合状态不自动回收，它很小（热窗口约几百 KB），长期保留。

数据目录由单实例文件锁保护。规则摘要写入数据库，升级规则需要新数据目录重放，
避免混用旧结果。备份时停止服务，复制整个数据目录并保留游标签名密钥。

## 业务日志

设置 `DETECTOR_BUSINESS_ROOT`（Compose 叠加 `deploy/detector/compose.business.yaml` 时由 `DETECTOR_BUSINESS_DIR` 指向宿主目录并挂到 `/business`），只读挂载规范化 JSONL，路径为
`<root>/<campaign>/<assignment>/<generation>/*.jsonl`。记录包含稳定
`event_id`、带时区 `time` 和 `record`。源采集器在容器删除前保存日志。
每个文件独立游标，只提交完整行。截断或读取期间轮转报错；新 inode 从头
读取并按事件 ID 去重。仅连接 Tetragon 时覆盖范围为主机遥测。

**分层。** `core/rules/business_rules.py` 是纯聚合：只接收已规范化的事件，产出
扫描、POC 和蜜罐告警，不读文件。把各蜜罐的原生日志（Cowrie、OpenCanary、Apache、
MySQL general log、AlterHive）解析成规范化事件的代码在 `adapter/collector/`，只被
离线重放使用（`python -m detection.adapter.collector.logs --logs <文件或目录> --output <结果>`），
服务运行时读的是上面那个规范化 JSONL 目录，不经过这些解析器。**目前没有任何
进程把原生采集器的输出转成这个目录，所以业务链路在生产里没有输入。**
`tests/test_layering.py` 固定了这个边界：核心层不能依赖适配层和编排层，也不能遍历目录。

## 查询

API 使用独立 Bearer token，限定单场比赛。`GET /v1/alerts` 支持
`campaign_id`、`assignment_id`、`generation`、`from`、`to`、`limit`、`after`。
首次查询固定最高变更序号，分页返回该版本的当前告警。末页 `next_cursor`
用于后续变更续读，记录带 `upsert/delete` 和 revision。游标签名并绑定全部过滤条件。
时间采用半开区间，返回相交的告警窗口；严格按交接时刻重算需原始事件过滤。

`GET /healthz` 表示进程响应，`GET /v1/sources` 返回逐代消费状态。查询接口读取最近一次已提交的快照，不等待正在进行的入库批次。
来源错误和积压不能解释为零告警。接口见
[OpenAPI](../../services/detection/api/detection.v1.yaml)。

## 评分与验证

`scripts.blue_team.detection_bscore` 周期读取告警及平台目标、奖励和代次目录，
按历史 Assignment 别名合并进度，使用 v2 策略计算赛题比例，逐笔取整。档位、上限和计数口径见
[扣分契约](../reference/blue-team-penalty-contract.md#分项扣分标准)。
发布使用单调版本及稳定 request ID，平台异步应用。缺证据、目标冲突或存在
objective 覆盖时保留原比例并记录错误。评分器只用一张比赛级服务凭据读写平台，不依赖人工 session。
`accepted` 只表示指令接受，实际成绩以平台 `applied_version` 与净分为准。

单元入口为 `python3 -m pytest services/detection/tests tests/python/test_detection_bscore.py -q`。
`make e2e-multihost-detection` 验证三队三题真实 dsh、每队一次重置、逐代告警、
A/B 榜及归档后的历史证据和资源释放。详见 [E2E 地图](../../tests/e2e/README.md)。

## 比赛分析服务

管理员可签发绑定单场比赛、包含 `analysis:observations:read` 的服务凭据。
它可通过 `GET /v1/campaigns/{campaign_id}/analysis/environments` 分页发现保留环境，
再调用既有 generations、观测查询和归档导出端点；允许本场历史代次、退休及 admin-only 环境。
每次请求仍验证凭据，导出 continuation 仍绑定精确环境和快照。该 scope 不读取 B 榜目标、快照和运行摘要（那是 `scoring:read`，见[评分与审计](scoring-and-audit.md#b-榜派生成绩)）；它也不允许提交 flag、
修改环境、写入 B 榜或访问其他比赛；普通蓝队权限不变。目录归属表示环境红席，不证明事件行为人。
