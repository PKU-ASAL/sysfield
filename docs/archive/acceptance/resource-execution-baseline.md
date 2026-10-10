# R1：资源级执行重构前的事实基线

日期：2026-10-07。CyberField 运行代码基线 `382c468`；本轮仅增加测试、探针和文档，没有修改生产 Go、调度方式、锁或数据库迁移。规划见 [资源级执行设计](../design/2026-10-07-resource-execution-design.md)。

## 结论

值得继续重构，但不能直接把全局锁替换为并发 worker。优先补数据库守卫和严格协议边界，再考虑扩大并发。R1 已完成可控阻塞、源码测试、部署二进制隔离协议实验及消费者契约修正。

已验证的三个关键限制：

1. 一个队伍的慢 Destroy 会阻塞其他队伍共用 gate 的操作，合成基准中等待基本等于外部慢调用时间。
2. 当前 adapter 将缺失/损坏的 destroy receipt 当作同步成功，随后执行 metadata DELETE；这是客户端风险，不是 Sysbox 完成保证。
3. Apply 的 run ID 不是不可变执行实例：相同请求在终态后会复用 ID 并重新执行。Destroy 的持久 key 重放保证不能直接套用到 Apply。

## 证据级别与隔离范围

| 证据 | 实际覆盖 | 不代表 |
| --- | --- | --- |
| Go 通道控制基线、benchmark | 真实 Loop + 内存 store/runtime 替身 + 共享 gate | 生产 HTTP 延迟、真实并发容量 |
| CyberField adapter 测试 | HTTP response/transport 替身，确认当前客户端判断 | Sysbox 服务端执行正确 |
| 相邻 Sysbox 测试 | 指定源码的 API/存储逻辑，含独立 PostgreSQL schema | 部署镜像一定等于该源码 |
| 部署二进制独立进程探针 | 从实际镜像复制的二进制、新工作目录、独立 PostgreSQL、无执行能力的 agent | 真实 Docker/Firecracker 资源操作、fencing、销毁完成 |

现有部署只做 inspect、读取版本/配置类型和复制二进制；没有向它发送 apply/destroy/删除请求。协议探针只操作自己建立的 fixture。

## 实际版本与后端

- CyberField：`382c468`。
- 相邻 Sysbox 源码：`2e612e313f9f0135c7bab48023d759db7f8f47f1`，工作区干净，本轮未修改。
- 实际 API 容器使用 tag：`sysbox:archive-cleanup`。
- 实际镜像 ID：`sha256:3e34c7a0d11dc47f86e8c87fe73f10ab5325c43feab05c444c08e067ca1673a8`；RepoDigests 为空，不能把本地 image ID 宣称为可拉取的 registry digest。
- 镜像 revision、build time、release fingerprint 均为 unknown；CLI 显示 `sysbox dev / commit unknown / go1.26.8`；Go build info 未提供 VCS commit。
- 复制的部署二进制 SHA-256：`7c284bd5fee2f1a00623ac23e161fb769077ea6c32b4a6a96a63a9883ed340db`。
- 实际 API 和 agent 均通过环境覆盖配置 PostgreSQL；没有输出连接串或生产密码。

结论：可以用上述 image ID/二进制哈希固定本次行为证据，但不能声称它与相邻源码 commit 一一对应。新执行模式发布前仍需带可追溯版本/镜像信息的正式依赖基线。

## 全局锁阻塞基线

新增 `internal/app/reconcile/isolation_test.go`。显式启用时用 channel 将队伍 A 的 Destroy 停在外部步骤，确认另一个队伍已经尝试拿共享 gate，然后释放 A 并记录结果。没有把“必须跨队阻塞”写成永久业务断言；后续实现可替换执行路径继续比较。

基准 `BenchmarkGlobalGateIsolation`：1/10/50 队伍，8 个并发 gate-protected 读取，一个人为 2ms 的慢 Destroy，每组 30 次。1 队伍时请求针对该队，10/50 时针对其他队。请求是模拟应用临界区中的简单读取，不是匿名 HTTP GET；普通不拿 gate 的读取不在此结论范围内。其它队伍的观察是无延迟内存调用，故队伍数增长不会线性增加远程延迟。

CPU：Intel Core i7-9700；linux/amd64，Go 1.26.1。一次受控采样：

| 队伍数 | 外部调用平均 | round 平均 | 请求 gate 等待平均 | gate 等待 p95 |
| --- | --- | --- | --- | --- |
| 1 | 2.217 ms | 2.247 ms | 2.227 ms | 2.888 ms |
| 10 | 2.203 ms | 2.271 ms | 2.236 ms | 2.419 ms |
| 50 | 2.174 ms | 2.285 ms | 2.261 ms | 2.332 ms |

结论是结构性阻塞，而非生产规模性能预测。没有从这些数字推导生产 p95 或容量。重复运行应比较数量级、关系与执行交错，不断言相同时间值。

复现：

```sh
CYBERFIELD_RUN_ISOLATION_BASELINE=1 go test -race ./internal/app/reconcile -run TestGlobalGateIsolationBaseline -count=1 -v
go test ./internal/app/reconcile -run '^$' -bench BenchmarkGlobalGateIsolation -benchtime=30x
```

## 部署二进制协议观察

精简、脱敏原始结果：[JSON 证据](../evidence/2026-10-07-sysbox-r1.json)。通过固定端口、持久匿名数据卷的隔离 PostgreSQL 完成，主 API/第二 API 均为本轮临时进程，不接真实 agent。

| 场景 | 观察 | 对后续设计的含义 |
| --- | --- | --- |
| Apply 活跃请求重放 | 202，同 run ID | 活跃合并存在，尚不等于永久幂等 |
| 替身 agent 报告 done 后同请求 Apply | 同 run ID，状态从 done 回到 assigned | run ID 不能唯一标识一次执行尝试 |
| API 重启后重复 Apply | 202，同派生 run ID | 必须结合操作语义，不能仅据 ID 判断没有重执行 |
| keyed Destroy，8 并发重放 | 全部 202，1 个 run ID | 固定 key 可用于受理恢复 |
| 相同 key 改 unsafe 参数 | 409 | 参数必须随意图固定 |
| key 重放跨 API 重启 | 同 run ID | 持久回执能够恢复 |
| 客户端收到回执后丢弃，重启再重放 | 可重新取得回执 | 覆盖客户端未保存回执；不是 TCP 中断点注入 |
| 有 pending run 时 force DELETE metadata | 200 | metadata 删除不是执行完成的证据 |
| metadata 删除后原 key 重放 | 202，同原 run ID | 已登记请求可恢复 |
| metadata 删除后用新 key 首次 Destroy | 400，缺 HCL | 新 keyed 路径不能自动替代所有异常清理路径 |
| 健康 DB 下跨 API 查询新 run | 200 | 本次实际版本可读取持久运行记录 |
| DB 停机，查询已有缓存 run | 200，本次状态 failed | 响应可能来自缓存；200 不证明持久库可用，未进一步归因该失败状态 |
| DB 停机，查询未缓存但已持久化 run | 404 | 404 不证明“从未受理” |
| DB 恢复后查询上述两个 run | 200，原 ID 均存在 | 故障对照有效，没有把数据丢失当成服务端语义 |

命令去重单独在专用测试数据库只读验证：两个 keyed destroy request 各自对应恰好 1 条 `sysbox_agent_commands` 记录。部署二进制没有源码中的 `/commands/list` 端点（404），探针如实记录不可用，未伪装通过该端点验证。

实验校正：早期使用 tmpfs 容器 stop/start 导致数据库重建；另一次动态宿主端口改变导致连接仍访问旧端口。这两轮故障结论全部废弃。最终工具拒绝 tmpfs 和动态端口，且恢复后必须确认原 run 可读才认可实验。初次 revision 误用 base64 而非原始 UTF-8 HCL，返回 400，纠正后重新采样；未把输入错误作为产品缺陷。

## CyberField adapter 的兼容性风险

新增 `internal/adapter/sysbox/protocol_baseline_test.go`。正常 suite 保证 run 404 不触发 metadata 删除、failed/cancelled 返回错误；显式报告记录缺陷，不要求未来保持它：

```sh
CYBERFIELD_SYSBOX_PROTOCOL_REPORT=1 go test ./internal/adapter/sysbox -run TestProtocolLegacyReceiptReport -count=1 -v
```

观察：destroy 的空 body、损坏 JSON、`{}`、空 run_id 均让 Release 返回 nil，并执行一次 metadata DELETE。Apply 对损坏 JSON、`{}`、正常 receipt 都只看 HTTP 成功，不保存回执或查询 run。

因此必须把“严格解析并确认销毁结果”作为新执行路径前置；仅扩 worker 会放大这个风险。R1 保留运行行为不变，后续修复需要独立失败测试及兼容策略。

## 源码测试与未解决问题

相邻 Sysbox 的选定测试使用 t.TempDir、httptest 和独立 PostgreSQL schema：23 个顶层测试、2 个子测试通过，0 fail/skip，0.868 秒。选择范围是 DestroyHTTP、PostgresRunDispatch、PostgresDestroyHTTP、ApplyUpsert、ApplyOperation、Sensitive；包括 SQLite/PG 并发登记、重启投递、参数冲突、Apply 终态重试、敏感输入不落盘。该次结果来自工具会话输出，未保存原始日志文件；不能引用不存在的日志。

尚未证明或仍有缺口：请求记录保留期限、跨备份恢复后的 key 保证、Apply 不可变尝试身份及完整受理未知恢复、外部副作用 fencing、首次 keyed destroy 的缺 HCL 恢复。没有真实 provider 执行、没有生产压测；这些应成为 R3/R7 的明确验证任务。

## 保持的 API 成功语义

| API/用例 | 当前成功说明 | 不应被重构弱化/误解 |
| --- | --- | --- |
| 开赛 200 | campaign 已提交 open | 环境仍异步准备 |
| 激活 200 | 选择及旧 lease 撤销意图已提交 | peer 注销可能由后台完成，新环境不保证已 ready |
| reset 202 | 新 generation 已提交；旧代保留取证 | 不是 Sysbox guest 原地 reset，也不代表新代 ready |
| provision 200 | 已准备/复用可读接入包 | 不可改成只排队却返回相同成功响应 |
| package GET 200 | 只读返回当前有效的已准备包 | 不能顺便签发或重建 |
| archive 200 | campaign 已归档 | cleanup=complete 才表示资源回收完成 |

权限仍经当前路由策略与应用 principal 检查；后台 cleanup/expiry 不伪装用户。计分、身份、API wire shape 本轮不变。

## 本轮代码验证

CyberField 的完整 Go 测试和相关 vet 通过；reconcile/Sysbox adapter race 通过。协议报告和阻塞基线以显式环境变量启用并执行。探针安全单测 17 项通过。CyberField 自身 PostgreSQL 集成用例本轮未配置数据库而跳过；此次没有生产 SQL/Go 修改，不把跳过记为数据库验证通过。Sysbox PostgreSQL 源码测试和部署二进制协议实验如上独立执行。

## 下一步决策

- **可开始 R2：**加固跨表生命周期提交条件；继续保留全局锁，先证明没有锁也不会接受过期数据库写入。
- **R3 有条件推进：**严格 receipt、已验证 destroy key、分段查询、实际 consumer contract；优先列出 Sysbox 明确需补的保证。
- **暂不启用 R6 多 worker：**Apply 身份、受理未知恢复、清理证据和接入精确补偿未完整落地。
- 不把本次协议探针包装成“所有 Sysbox 并发保证已验证”。

## 复现、安全和清理

探针：`tests/protocol/sysbox_probe.py --help`。必须显式传 `--confirm-disposable` 和存放一次性 DB URL 的环境变量名。仅允许 localhost，拒绝非空 agent 注册表；故障容器必须有 `cyberfield.r1=true` 标签、运行中、端口匹配、固定宿主端口和持久 fixture 数据卷。17 项离线安全测试验证拒绝路径不会调用 stop/start。

```sh
python3 tests/protocol/sysbox_probe.py \
  --binary /path/to/copied-deployment-sysbox \
  --confirm-disposable \
  --disposable-database-env R1_DISPOSABLE_DATABASE \
  --fault-database-container <dedicated-labelled-postgres> \
  --output /tmp/sysbox-r1-observations.json
```

调用者须创建本轮独占新空库，标签和空 agent 检查不替代资产所有权确认。禁止将生产数据库作为 fixture。config/server.log 可能含测试连接详情，不上传；JSON 输出只允许有限协议字段。本次只提交脱敏证据。

本轮用到的临时 API 由探针进程管理并停止；数据库容器及匿名数据卷在结果核对后按精确名称回收。现有 Sysbox 服务、比赛资源和相邻源码保持不变。
