---
title: 弹性 E2E 设计
description: 弹性扩容下完整比赛的真实栈测试：阶段、断言、证据与资源。
---

# 弹性 E2E 设计

状态：已实现并通过（2026-11-24，`make e2e-multihost-elastic`，30 分 31 秒，1 passed）。含空车队启动加全部 `worker add`、按剩余容量分配（重题在前制造真实的资源不足）、SLA 多机探测、审计头、队内重置与 gateway 重启后检测恢复。**与最初设计的差异**：资源不足由 4 vCPU 的 worker 放一个 3000 mCPU 的重题后只剩 1000 制造，不再靠 `capacity=1`；虚拟机规格为 4 vCPU / 4 GiB；不含 `doctor`；第三台容量与另两台相同；管理员重置在检测与榜单核对之后进行。

实现与设计的差异：不含 `doctor`（本 harness 没有实例环境文件）；第三台的容量与另两台相同；管理员重置用 `require` 再 `avoid`，在检测与榜单核对之后进行，以免新代次没有攻击流量而破坏“每代都有告警”的核对。

**快速版**：`make e2e-multihost-failover` 与本流程共用 `tests/e2e/support/dynamic_flows.py`，阶段与证据名相同，只把 dsh 模型解题换成平台参考解题器，并另加 worker 失联与恢复。

## 目标

用一次真实栈运行，把到目前为止的功能串成一场完整比赛：

- 3 支队伍、3 个赛题，起步只有 2 个 worker。
- 资源紧张，其中一支队伍无法创建环境；之后用简化命令加入第三个 worker，不重启任何服务，这支队伍被承接。
- 全程 detector、scorer、A/B 榜可实时读取，数值符合预期。
- 每个队伍、每个环境的访问记录都进入 nginx 审计日志，可事后核对。
- 分布式部署全部走简化流程：`./sysfield worker init/add/up`、`detector up/publish`、`doctor`。
- 日志输出比现有 E2E 更详细，失败时能直接定位阶段。

## 拓扑

| 角色 | 实现 | 说明 |
| --- | --- | --- |
| 控制平面 | 本机 compose（api、web、postgres、gateway） | `workers.backend=database` |
| worker-a / worker-b | 现有 microVM（6 vCPU / 6 GiB） | 开局即在册，`capacity=1`，共 2 个槽位 |
| worker-c | 第三台 microVM，晚启动 | 阶段 4 才开机、加入 |
| detector + scorer | `./sysfield detector up/publish` | 每个 campaign 一个实例 |
| 审计入口 | nginx 容器挂在 `web` 前 | 仅 HTTP，复用 `competition.conf.example` 的 `sysfield_audit` JSON 格式与 `proxy_hide_header` |

三支队伍、三个赛题，槽位 2 < 3 队，因此资源紧张是确定性的，不依赖偶然的内存压力。

## 阶段

1. **起栈**：`worker init` + `worker import` 把 a、b 登记进数据库；`doctor` 必须全绿；`detector up` + `publish`；nginx 审计入口起来。
2. **开赛**：三队登录，各自获取分配并请求创建环境。预期两队运行中，一队保持 `placement_unavailable`（等待，不报错，不被重新放置）。
3. **比赛进行**：两支运行中的队伍提交 flag、发起攻击流量；detector 收到观测；A/B 榜出现数据。轮询线程从此刻开始持续记录榜单与 detector 状态，直到结束。
4. **扩容**：晚启动 worker-c；`./sysfield worker init` → `worker add`（含赛题回填与双重校验）→ `worker up`。过程中 api 不重启，轮询不断。预期等待的那支队伍自动落在 worker-c，放置一次后不再变化。
5. **重置**：对一个队伍在指定 worker 上重置（`placement=require`）；再对另一队使用 `avoid`；旧世代在原 worker 上清理，新世代落在目标 worker，flag 与世代原子更新，旧凭据失效。
6. **收尾演示（步骤 5 的验证）**：cordon worker-a，等其上环境释放后 `worker retire`；确认已退役的名字不可复用、行保留。
7. **结算与审计**：关闭 campaign；核对榜单、scorer 报告、审计日志，保存全部证据。

## 断言

**榜单与检测（全程实时）**

- 轮询间隔 5 s，每次记录 A 榜、B 榜、detector `/v1/sources` 的时间点样本，写入 `timeline.jsonl`。
- 扩容期间任何一次读取都不得失败或出现倒退（分数只增不减，除非有明确扣分事件）。
- 最终 A 榜等于按已知提交数推算的期望值；B 榜扣分与检测事件一一对应。
- detector 能看到三个 worker 上的 source，且 worker-c 的 source 在其环境创建后出现。

**扩容**

- 阶段 2 结束时恰有一队处于 `placement_unavailable`，另两队 `running`。
- 阶段 4 后该队 `running`，其 `runtime_placements` 指向 worker-c，且仅有一行。
- api 进程启动时间在阶段 1 到阶段 7 之间不变（证明未重启）。
- `worker list` 与数据库一致，`doctor` 全绿。

**重置**

- `require` 指向的 worker 不可达时拒绝且不回退；可达时新世代落在目标 worker。
- 旧世代的租约被撤销，旧访问包失效，同一地址不在对端确认注销前复用。

**审计日志**

- 每个队伍、每个环境至少一条记录，字段包含 campaign、team_id、subject、路由类别、状态码、耗时。
- 日志中不得出现路径参数值、查询串、令牌、cookie、flag。
- 浏览器侧响应不得带 `X-Sysfield-Audit-*` 头。
- 记录条数与测试发出的请求数在容差内一致。

## 日志与证据

- 每个阶段开始与结束打印带时间戳的横幅和耗时。
- 阶段失败时自动抓取：各容器日志尾部、`worker list`、`doctor` 输出、数据库中放置与世代快照。
- 产物目录：`timeline.jsonl`、`audit.jsonl`、各阶段日志、`summary.md`。
- 所有命令输出经过脱敏，令牌不写入任何文件。

## 前置条件与实现工作

需要你操作：

- 创建第三个 tap：`sudo ip tuntap add dev sfw-tap03 mode tap user jiandong && sudo ip link set sfw-tap03 master sfw-br01 && sudo ip link set sfw-tap03 up`；之后我同步修改 `deploy/test/worker-vm/prepare-network.py` 的 `TAPS`。
- lab 配置加第三台 worker（`10.203.254.4`，MAC `02:00:00:00:00:03`，`sfw-tap03`）。

需要我实现：

- `WorkerLab` 支持晚启动单台 guest。
- HTTP-only 审计 nginx 容器及日志收集。
- 轮询线程、时间线断言、脱敏与证据收集。
- 步骤 5 `worker retire`、步骤 6 `worker up`。

## 资源与风险

- 内存：三台 6 GiB 的 guest 共 18 GiB，加上控制平面，本机约 14 GiB 空闲，不够。需要把 guest 降到 4 GiB（共 12 GiB），或让 worker-a/b 先用 4 GiB。需要你确认。
- CPU：18 vCPU 对 8 核是超配；建议每台 3 vCPU。
- 时间：预计 60 到 80 分钟，仍然只在全部功能完成后跑一次。
- 风险：第三台晚启动失败会让阶段 4 之后全部失败，所以阶段 4 之前先单独做 guest 启动自检。
