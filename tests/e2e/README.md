---
title: E2E 测试地图
description: 真实套件清单、Makefile 入口与前置条件。
---

# E2E 测试地图

本页是真实数据面套件的唯一清单：每个套件验证什么、需要什么条件、从哪个命令进入。验证分层与安全约束见[测试与验收](../../tests/README.md)；生产事故与回归对照见[事故记录](../../docs/project/incidents/README.md)。

## 选择套件

三类冒烟不要混用：`make e2e-platform-lifecycle` 是单宿主快速预检，不接 dsh、不解题；`make e2e-multihost-lifecycle` 在 2 个 worker 上用 reference 解题，覆盖切换/回切重复提交/重置前后 flag/新代遥测/暂停恢复/运行中归档，是生产组合的快速回归；`E2E_DEPLOY_DRIVER=reference make e2e-multihost-deploy` 是多宿主接线冒烟，仍走完整部署链与蓝队/B 榜，但不是 dsh 验收结论。

先按“跑它需要什么”选层，再按主题选文件。套件位于 `tests/e2e/cases/{single_host,multihost,private,external}/`；共享 fixture 与 helper 在 `tests/e2e/support/`，套件之间不互相 import。

| 环境 | 需要 | 套件 |
| --- | --- | --- |
| 单宿主真实数据面 | Docker、Sysbox、WireGuard；部分需要 root；单机一套 Sysbox | 核心流程、边界、接入、赛题、观测、恢复、资源执行 |
| 多宿主 | KVM、运维准备的管理桥/TAP、worker 内核与 rootfs；恰好两个 Firecracker guest；不需要 root | 多宿主验收、部署级验收、容量准入回归、worker 故障恢复 |
| 私有 daemon | 独占隔离宿主、显式启用、串行 | 容量采样、soak、采集压力、prequeue、告警 |
| 外部端点 / VM | 预先配置的 live 端点或 VM 后端 | live、Firecracker VM |

## 单宿主真实数据面

目录：`tests/e2e/cases/single_host/`。

观测、导出与蓝队扣分套件另需 `E2E_OBSERVATION_STORAGE_ROOT`（专用磁盘上的绝对目录）和 `E2E_OBSERVATION_SOURCE_IMAGE`；以 root 运行，且 `deploy/config` 对容器用户可读。

`make e2e-flow` 是核心闭环：管理员建赛 → 邀请激活 → 参考选手经真实 WireGuard 解题 → 计分、错误 flag、历史与清理。其余套件在同一布局上聚焦一类契约。

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-flow` | `test_flow.py` | 核心比赛流程、排行榜、错误 flag、归档清理 |
| `make e2e-platform-lifecycle` | `test_platform_lifecycle.py` | 无 solver 的平台生命周期冒烟：三题部署、顺序切换、回切、重置与配额、暂停/恢复、运行中归档 |
| `make e2e-closed-loop` | `test_closed_loop.py` | 唯一一次跨全部层的确定性闭环：导入 → 认证 → 切题 → 检查点 → 观测导出 → 归档 |
| `make e2e-boundaries` | `test_boundaries.py` | 未开赛/过窗、entry-only、admin-only、Apply 失败的资源所有权 |
| `make e2e-access` | `test_access.py` | 数据面重启恢复、跨队隔离、撤销后的租约不复活 |
| `make e2e-scenario-release` | `test_scenario_release.py` | 赛题前置条件、统一关闭/开放、真实接入撤销 |
| `make e2e-release-lifecycle` | `test_release_lifecycle.py` | 释放/重置生命周期，仅用测试自有 Alpine 容器 |
| `make e2e-admin-environment-control` | `test_admin_environment_control.py` | 管理员暂停/恢复/归档，撤销接入、保留成绩与兄弟环境 |
| `make e2e-resource-execution` | `test_resource_execution.py` | 资源隔离与同一回执的 API 重启恢复 |
| `make e2e-adversarial` | `test_adversarial_shared.py` | 真实红蓝共享 Match：席位、flag、蓝队只读 |
| `make e2e-offensive-full` | `test_offensive_full.py` | offensive 全流程：攻击、计分、自助重置、蓝队遥测、清理 |
| `make e2e-failure-recovery` | `test_failure_recovery.py` | 三起现场事故：首次 Apply 失败、Apply 中杀 host-supervisor、重置时旧代释放失败 |

## 赛题与解题

目录：`tests/e2e/cases/single_host/`。

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-dsh` | `test_dsh.py` | headless dsh 经真实数据面的最小闭环，需要模型凭据 |
| `make e2e-office-intranet` | `test_office_intranet.py` | L3 办公内网六 flag 全链、蜜罐假 flag 拒绝 |
| `make e2e-office-intranet-v2` | `test_office_intranet_v2.py` | L5 Office：19 节点与 blog PID 1、七 flag 共 2100 分、假 flag 拒绝、规范观测导出、显式归档与无残留 |
| `make e2e-office-intranet-reset` / `-v2-reset` | `test_office_intranet*_reset.py` | 重置换代：旧 flag 失效、不重复计分、旧代释放 |
| `make e2e-office-intranet-v2-pause-resume` | `test_office_intranet_v2_pause_resume.py` | 暂停/恢复保留 flag 与成绩、轮换接入 |
| `make e2e-office-intranet-multi` | `test_office_intranet_multi.py` | 三队并发各自拓扑、独立 /24、互不串扰 |
| `make e2e-office-intranet-v2-dsh` | `test_office_intranet_v2_dsh.py` | 真实模型攻击与 prompt 安全评测 |

`e2e-office-intranet-v2` 同时启用 `access,observe`，需 root、空闲隔离 Linux 宿主、
明确验证过的 `SYSBOX_IMAGE`、`E2E_OBSERVATION_SOURCE_IMAGE`，以及专用磁盘上的
`E2E_OBSERVATION_STORAGE_ROOT`。存在现有 `cfwg0` 时不得并行执行。该题冷启动等待
预算为 30 分钟，控制面的 Apply/ready 期限相应设为 30/35 分钟，不放宽 Ready 或清理断言。
套件在受控 blog 容器产生唯一无秘密标记，确认规范归档提交后归档比赛，等待权威清理完成，
再通过鉴权 export 确认历史仍可读；不把观测引用存在或 best-effort teardown 当作验收通过。
`office-evidence.json` 与 `office-report.json` 随本次测试 artifact 保存，不记录 flag 或凭据。

## 观测与恢复

目录：`tests/e2e/cases/single_host/`。

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-observability` | `test_observability.py` | 真实 Tetragon → 拓扑文件/Loki → 鉴权网关与进程指标 |
| `make e2e-observation-export` | `test_observation_export.py` | Loki 不可用时经鉴权代理读取并导出归档 |
| `make e2e-recovery` | `test_recovery.py` | 用真实备份工具与真实数据库做离线恢复 |

## 多宿主

目录：`tests/e2e/cases/multihost/`。

`make e2e-multihost-failover` 是快速版（报告见 [快速版报告](reports/elastic-fast.md)）：与下面的完整弹性版**走同一批动态流程**（代码共用 `tests/e2e/support/dynamic_flows.py`，两者阶段名与证据名相同），**唯一区别是解题**：这里用平台自己的参考解题器（不用 dsh、不用模型），完整版用真实 dsh 模型。覆盖：空车队用 `worker add` 建起；审计入口与审计头隐藏；资源不足（重题在前，一队 `waiting_for_worker` 且无放置）；服务凭据边界；第三台加入且 api、gateway 不重启，扩容窗口内榜单与检测可读；每台 worker 的 SLA 探测与 `sla_collector_*`；检测对未激活环境为 pending；参考解题器解全部题；检测与 A/B 榜核对；gateway 重启后检测恢复；管理员 reset `require` 与 `avoid`；某台 worker 的探测消失（缺数据加告警，其余不受影响）；归档释放、退役、审计日志核对。快速版**另有**失败与恢复流程：一台 worker 整套服务消失后依赖它的重置保持等待，确认残留后在别处完成，worker 恢复后由自己的证据解决残留，未解决的残留阻止退役。快速版没有的只是模型真实解题（及队内自助重置后的重新解题、“每一代都有告警”的逐代断言：参考解题器只拿 flag，告警数量不可控）。任一阶段失败时保存 Prometheus 状态（`probe_success`、`up{job="blackbox"}`、`sla_collector_*`、`ALERTS`、收集器目标列表）到 `diagnostics/prometheus-<阶段>/`。审计核对与完整版相同，唯一例外：worker 被有意停掉的时间窗内，gateway 对观测导出的 503 视为预期（窗外或其他路由的 5xx 仍判失败）。真实栈运行 5 次：第 1 次因“每代都有告警”的断言对参考解题器不成立而改为只核对一致性，第 3 次因上述 503，第 2、4 次在“检测发布”阶段（晚加入的 worker 上的环境检测源迟迟未读到，原因未确认，失败时保存的 gateway/api 与各 worker 观测日志在 `diagnostics/prometheus-*/`），第 5 次全部通过（17 分 47 秒）。需要同一份三台 worker 的 lab 配置，容量默认 0（由各 worker 的 Sysbox 余量决定）。

`make e2e-multihost-elastic` 是弹性扩容的全流程（设计见 [elastic.md](elastic.md)，报告见 [完整版报告](reports/elastic-full.md)），集成测试所有最新功能：
- **车队**：控制面以空车队启动（`SYSFIELD_WORKER_REGISTRY=database`），三台 worker 都用 `worker init`、`worker up`、`worker add` 加入；lab 配置有三台 worker（每台 4 vCPU / 4 GiB），其中一台标为 `deferred`（样例 `tests/e2e/env/worker-lab-elastic.example.json`，需要第三个 tap），开局只启动两台。
- **按剩余容量分配**：`capacity` 为 0，不按个数限流；固定使用含容量接口的 Sysbox（`SYSBOX_IMAGE` 要用 `sysbox:dev-1f9861d2` 或更新）。赛题顺序把最重的 `L2-legacy-portal`（3000 mCPU）放在最前（`tests/e2e/fixtures/campaign-multihost-elastic.yaml`）：4000 mCPU 的 worker 放一个后只剩 1000，两台只放得下两队的第一个环境，第三队因为没有 worker 有足够余量而保持 `waiting_for_worker` 且没有任何放置记录（不是被 Sysbox 拒绝），断言直接读两台 worker 的 Sysbox 容量读数。第三台 worker 加入后（不重启 api 与 gateway）该队被放到它上面。
- **SLA**：每台 worker 的 Blackbox 都在跑，`probe_success` 按 `worker` 标签覆盖三台，没有 `unprobed` 或 `worker_error`；停掉一台 worker 的 Blackbox 后，Prometheus 抓不到它（`up==0`），该 worker 的序列是缺数据而不是一串 0，另外两台不受影响，`sysfieldSLAProbeHostUnreachable` 只对这台 worker 触发，恢复后序列回来。
- **其余**：扩容窗口内每 5 秒读取的 A 榜和检测服务不得失败、A 分不得下降；之后三队真实 dsh 解题、每队自己重置当前环境并重新解题（新一代、旧 flag 被拒、分数不重复计、重新提交都是 0 分的审计记录）、检测与 A/B 榜核对、gateway 重启后检测恢复（数据库登记模式下，各 worker 的观测链接随之恢复）、运行证据（事件、告警、归属）落盘、管理员把环境重置到指定 worker（`require`）再重置离开它（`avoid`）、归档并核对 worker 清理、退役一台 worker 并确认同名不能再登记；所有请求经 nginx 容器，使用 `deploy/nginx/competition.conf.example` 里的生产审计配置，事后核对审计日志：每支队伍都有记录、路由里没有路径值或查询串、令牌不出现、没有 5xx、没有只有粗粒度路由 `api` 的行（观测读取由 gateway 处理，它也要说明调用者，见 PR #163）、A 榜读取次数不少于采样次数。
- 需要宿主机上有 `prom/blackbox-exporter:v0.25.0` 镜像，并列入 lab 的 `preload_images`（虚拟机没有外网）。没有覆盖：`./sysfield doctor`、TLS 与域名、环境数据面的访问日志（审计只记录 API 调用）。**尚未通过**。

`make e2e-multihost-detection` 在相同 deploy lab 上运行三队三题真实 dsh，
每队重置一道题并重新解题，启动独立 Docker detection 与常驻评分服务（`BSCORE_MODE=publish`，只带检测和评分两张按画像签发的服务凭据，不使用管理员 session），
并在真实平台上核对授权矩阵：评分凭据能读 B 榜目标、快照和 runtime 服务视图（不含 worker、拓扑和重置信息），检测凭据读这些都是 403，评分凭据读不了其他比赛，检测凭据不能发布。

核对十二个环境代次的告警、A/B 分数、服务重启、历史归档及 worker 清理。
仅支持 dsh，使用同一模型配置；另构建 `deploy/detector/Dockerfile` 镜像。
三队同时开始解题（线程并发），任一队失败时立刻把平台数据库、两台 worker 各自的拓扑状态和
带时间戳的容器日志写入 `diagnostics/live-team-<队伍>/`，因为随后的清理会归档并销毁拓扑。
部署和检测套件的控制面按每台 worker 2 个环境设置放置容量（`E2E_WORKER_CAPACITY` 可覆盖，0 表示只由 worker 自己准入；`e2e-worker-admission` 不设置），
原因见 [日常运维：为什么会堵](../../docs/runbooks/resource-shortage.md#为什么会堵以及预防)。
还核对已部署的每个代次在检测服务里不是 `pending` 且无错误，归档后的状态写入证据但不作为通过条件。
证据写入本次 stack 的 detection 和 dsh 目录，跳过不计通过。运行期间每 15 秒把宿主的内存、swap、负载和压力停顿（PSI）追加到 `host-pressure.log`：
真实栈在随机步骤超时，多半是宿主停滞，没有这份记录就无法与产品故障区分。归档的事件按代次逐个导出并落盘，不再同时持有十二个代次的全部事件。

检测、告警和评分在队伍打的时候就被检查，不等全部打完（`LiveInvariants`，每 10 秒读一次，时间线写入 `detection/live-timeline.jsonl`）：
每解完一道题立刻要求该环境出现告警；检测数据源出错、B 榜净分与已应用扣分不符、已接收版本长期没有应用、有奖励却一直没有告警、告警稳定后评分器的比例与独立重算不一致，
都在各自的宽限（30 到 300 秒，状态在变化时不判）之后立即让测试失败，并保存现场。检测追平后重启平台的 gateway（`detection_survives_gateway_restart`）：来源不得停在错误、必须再次被读取，告警集合不得丢失、命中数不得减少，并把期间的游标重置次数写入证据 `gateway_restart_cursor_resets`。尾部顺序是先核对评分，再做保存运行记录（仅诊断，失败只记入证据 `run_record_failed`）、检测重启和归档清理。

该套件必须使用 `worker-lab-deploy.json`（预载 struts2 与 python 镜像）：worker 没有外网，
缺镜像时 L2 题会以 `docker pull ... connection refused` 失败并耗尽重建次数。

前置条件相同：已验证的 `SYSBOX_IMAGE`、`E2E_OBSERVATION_SOURCE_IMAGE`、描述两台 worker 的 `E2E_WORKER_LAB`；KVM 与运维预先准备的管理桥/TAP；不需要 root。详见[多宿主运行](../../docs/concepts/workers-and-placement.md)。

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-multihost` | `test_multihost.py` | 控制面在宿主、两台 Firecracker worker 各一套 Sysbox；完整比赛、放置、接入、观测、重置、归档清理 |
| `make e2e-multihost-lifecycle` | `test_multihost_lifecycle.py` | 2 worker × 3 题 × 3 队，reference 解题：顺序切换、回切后重复提交、重置前后 flag 轮换、新代遥测导出/在线读取、暂停恢复、运行中归档 |
| `make e2e-multihost-failures` | `test_multihost_failures.py` | worker 上首次 Apply 失败后重建并在原 worker 释放；释放反复失败时在 worker 上应急 Destroy 后自行推进 |
| `make e2e-multihost-deploy` | `test_multihost_deploy.py` | 2 worker × 3 题 × 3 队，headless dsh 逐题解题与切换，蓝队 observer 环导出，A/B 榜，归档清理。另需 `sysfield-dsh-headless:test` 与模型凭据；`E2E_DEPLOY_DRIVER=reference` 只做接线冒烟 |
| `make e2e-worker-admission` | `test_worker_admission.py` | 从 `E2E_WORKER_LAB` 派生故意缩小到每台 5 vCPU 的 lab（`E2E_ADMISSION_VCPU` 可覆盖）：第三套 3 vCPU 环境被拒绝后，控制面等待/重试而不是重建；随后归档并清理未受理环境 |

部署级验收的额外前提：`sysfield-dsh-headless:test` 镜像；仓库根存在 `.env.dsh` 时目标自动加载模型凭据；网关模型目录不同时用 `E2E_DSH_MODEL` 指定。部署 lab 的每台 worker 必须能容下同一赛题的最坏装箱：三队三题（1/2/3 vCPU）至少 2 × 6 vCPU，否则第三套环境只能等待。

## 私有、压力与外部

目录：私有套件在 `tests/e2e/cases/private/`，外部端点/VM 在 `tests/e2e/cases/external/`。

这些套件只在明确归属的隔离宿主上、显式启用并串行运行；默认不进入 CI。

| 入口 | 文件 | 条件 |
| --- | --- | --- |
| `E2E_CAPACITY=1 make e2e-capacity` | `test_capacity.py` | 1/2/4 worker 固定队列的启动与清理样本，不是 SLO |
| private daemon | `test_soak.py` | 10 队 30 分钟生命周期 soak |
| private daemon | `test_capture_pressure.py` | 采集压力，独立于业务 soak |
| private daemon | `test_prequeue_ab.py`、`test_prequeue_faults.py`、`test_prequeue_filter.py` | 事件前置过滤的 A/B 证据与故障 |
| private daemon | `test_observation_alerts.py` | 真实故障/恢复与告警时长 |
| private daemon | `test_agent_crash.py` | 杀掉已租约的 agent 进程，验证安全过期与清理 |
| `make e2e-vm` | `test_vm.py` | Firecracker VM 后端，显式 VM 配置 |
| `make e2e-live` | `test_live.py` | 预先配置的真实端点，只使用 `E2E_TOKEN_FILE`，不创建或清理资源 |

Sysbox 仓的同批事故复现是 `make test-incident-e2e`；本机回收/围栏验收在可丢弃宿主上运行，结果记录在[变更记录](../../docs/project/changelog.md)。

## 目录职责

```
tests/e2e/
  cases/               按环境分组的套件：single_host、multihost、private、external
  support/             共享 fixture 与 helper；套件不互相 import
  unit/                无容器、无数据库的 harness 协议/断言单测
  harness/             隔离栈、身份、比赛、观测、导出与等待原语
  infrastructure/      worker 提供方式：规格、Firecracker、guest、lab
  suites/              验收断言与多 worker 入口
  fixtures/            比赛定义 YAML
  env/                 测试静态参数与示例
  compose*.yaml        测试专用 Compose 差异
```

`harness/` 只放可复用的协议与编排，不放某个套件的私有 fixture；套件之间不互相 import。共享 fixture 在目录重构时抽到 `support/`。

## 新增一个套件

1. 按上表选择环境；文件名表达主题，不按日期或事故命名。
2. 只操作本套件创建并带标签的资源；不继承生产状态，不按全局前缀清理。
3. 在 Makefile 加 target，在本页加一行；真实数据面套件串行运行。
4. 如果它来自真实事故，在[事故记录](../../docs/project/incidents/README.md)加一条并互链。
5. 断言控制面状态（apply 状态、诊断、generation、错误码），不要只断言 HTTP 状态码；区分“等待/重试”和“失败”。
