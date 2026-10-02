# Tetragon 观测 E2E：2026-09-30

后续更新：2026-10-02 已实现持久补发和 observations 引用登记，并新增完整恢复演练，参见 [后续验收](2026-10-02-replay-recovery-acceptance.md)。以下是 9 月 30 日的原始验收边界。

新增套件：`e2e-observability`。实机结果：**9 passed in 178.77s**，退出码 0，无跳过。代码基线为 94eb596 加本次观测测试与 exporter 恢复修复。

## 运行

```sh
# 在具备 root/网络管理能力的专用 Linux runner 中执行
make test SUITE=e2e-observability PYTHON=python3
```

需要 Docker、WireGuard 工具、ip、/dev/net/tun、内核 BTF（/sys/kernel/btf/vmlinux）以及运行 privileged Tetragon 的能力。套件使用 dataplane、telemetry、host-observer 三层；同一宿主上的数据面和采集测试应独占运行。

共用 deploy/compose.yaml 与测试 overlay，不复制生产服务实现。Tetragon 的运行目录放在测试自己的 state/tetragon-run；Loki、Prometheus、Grafana、process-exporter 的发布端口使用随机回环端口。标准 allinone 默认仍只启用 dataplane。

CI 在同一自托管 job 中先运行 allinone，再运行 observability。SUITE=all 包含两套，Make 的 test 聚合目标禁止并行执行其依赖，即使传入 -j 也不会并发启动两套数据面。

## 九项验收

| 用例 | 验证内容 |
|---|---|
| sensor_policy_and_consumers_ready | Tetragon 健康、cyberfield-provenance 策略 enabled、Loki/Prometheus/exporter 可用 |
| real_exec_exit_file_and_tcp_events_reach_files_and_gateway | 真实 exec/exit、security_file_open、tcp_connect 同时在 topology 文件和授权网关查询中出现；TCP 目的端口为 8080 |
| events_and_queries_remain_team_scoped | 两队都能查到自己的新事件；文件不串队；响应中每条流均属于授权 topology；拒绝跨队、匿名和 event_type 注入 |
| unlabelled_container_events_are_not_archived | 上游原始流确实采到无拓扑标签容器的标记，文件层不收录；另有正向标记证明消费者仍在工作 |
| process_exec_exit_updates_exporter_and_prometheus | 已声明 sleep 进程启动/退出后，exporter 与 Prometheus 的 process_alive 均发生 1→0 变化 |
| fresh_events_resume_after_component_restart[tetragon] | 重启采集器后，新文件/查询事件和新的进程指标恢复 |
| fresh_events_resume_after_component_restart[cyberfield-obs] | 重启文件/Loki 消费者后，新事件恢复，旧标记不能冒充新证据 |
| fresh_events_resume_after_component_restart[cyberfield-process-exporter] | 重启指标消费者后，新进程生命周期仍可观测 |
| loki_outage_keeps_files_and_new_queries_recover | 停止 Loki 时原始文件继续写入、网关报告失败；重启后新查询恢复，故障期文件仍存在 |

所有事件通过平台发布并收敛的两队真实赛题容器产生。fixture 临时复制 L1 bundle 并加入受控进程 SLA 声明；不会修改官方赛题或读取 flag。除现有 mock UAAA 外，没有伪造 Tetragon 事件或 Loki 数据。

## 防止假通过

- 每次行为产生唯一 marker，同时匹配 topology、事件类型与探针函数。文件探针验证 file_arg.path，网络探针验证 sock_arg.dport。
- 网关负向检查遍历全部返回流，不能因外队 topology 标签不匹配而把泄漏忽略掉。
- 外队查询拒绝前，先证明外队自己的事件真实存在。
- 无标签事件排除有上游原始事件和消费者正向对照，不能由采集链路断开而通过。
- 重启后另造新事件与新进程；不依赖重启前数据或陈旧指标。
- 所有等待有截止时间，超时为失败，不降级为 skip。故障注入在 finally 中恢复服务，归档后核对资源再拆栈。

## 实机发现及修复

首轮的字段断言错误：Tetragon v1 输出 file_arg/sock_arg，测试最初使用 file/sock。原始文件已含真实事件，修正解析与单元 fixture 后相应链路通过。

第二轮复现生产缺陷：Tetragon 重启导致 exporter 输入流结束，但 consume 返回后 HTTP 服务仍存活，持续暴露不再更新的指标。独立进程回归也复现 EOF 后不退出。现改为流结束时退出并记录原因，由已有容器 restart 策略重连整个管道。该回归红→绿，随后实机 9 项全绿。

## 证据与回收

本机最终证据目录：`/tmp/cyberfield-observability-20260930-edb3fe82`，含 run.log、results.xml 及测试诊断。该临时目录不是长期证据归档。

测试完成后独立核对：E2E project 容器、网络、卷无残留；Tetragon 和临时 runner 无残留；cfwg0 及参考选手命名空间不存在。测试 fixture 同时验证该比赛的 topology、租约、包和子网回收。

## 回归检查

Go 全量测试和 go vet 通过；Python 模块及 harness 测试 188 通过、2 跳过。新增命令替身验证 make -j4 test SUITE=all 的宿主测试不会并发；未在该单元测试里操作真实 Docker。

## 覆盖边界

- 当前验证 Docker 节点；VM guest 内采集不在本套件内。
- Loki 故障期原始文件留存已验证；历史自动补发尚未实现，也不作为通过条件。
- 数据库 observations 引用写入、蓝队溯源图/检测准确率、长期容量与压力测试不由本套件代替。
- 这是一套真实采集与授权链路验收，不调用模型，不产生模型费用。
