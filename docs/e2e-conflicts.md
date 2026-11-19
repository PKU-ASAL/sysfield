# 真实环境冲突与测试目录

本页回答两个问题：现有测试套件各在哪一层、能证明什么；真实环境里出现过的分布式冲突分别由哪个用例复现和守住。新增测试时先在这里找到所属类别和冲突行，不要另起一套私有脚本。

原则：**一次真实事故 = 一条冲突记录 + 一个可重复的用例**。记录的是冲突本身（触发条件、控制器应有的行为、证据），不是某次运行的偶然现象。用例只操作本套件自己创建并带标签的资源，不修改数据库、不跳过证据、不对未识别的实例执行清理。

## 1. 验证分层

从下往上，下一层不能替代上一层。

| 层 | 命令 | 能证明 | 不能证明 |
| --- | --- | --- | --- |
| 静态、格式、文档 | `make check`、`pnpm check:docs` | 编译、vet、lint、类型、链接 | 任何运行时行为 |
| 契约 | `make test-contract` | OpenAPI 与消费端双向一致 | 适配器对接真实 Sysbox |
| Go / Python 单元 | `make test-unit`、`python3 -m pytest tests/python tests/e2e/unit -q` | 纯逻辑、状态机、错误分类、harness 投影 | 数据库、容器、网络 |
| 数据库集成 | `make test-db`、`make test-integration` | 迁移、事务、CAS、B 榜 HTTP 闭环 | Sysbox、WireGuard、观测源 |
| 浏览器预览 | `make test-browser` | 生产预览构建下的页面与权限门 | 真实数据面 |
| 真实单机数据面 | `make e2e-*`（除 multihost/vm/live） | Docker/Sysbox/WireGuard/Tetragon/Loki 的真实交互 | 多 worker 放置与网络分区 |
| 多宿主数据面 | `make e2e-multihost*`、`e2e-worker-admission` | Firecracker worker、独立 Sysbox、放置、跨宿主观测与清理 | 物理机 provider、生产规模 |
| 专用/压力 | `E2E_CAPACITY=1`、`E2E_VM`、private daemon 套件 | 容量样本、VM 后端、压力与故障注入 | 常规 CI 回归（需显式启用、串行独占） |
| Sysbox 仓 | `make test-incident-e2e`、hostexec recover/fence | 执行授权、停止回执、本机回收与围栏 | sysfield 比赛语义 |

真实数据面一律串行、在归属明确的空闲宿主上运行；跳过、取消或排队都不算通过。

## 2. 套件清单

### 2.1 核心与边界（单宿主真实数据面）

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-flow` | `tests/e2e/test_flow.py` | 管理员建赛 → 邀请 → 参考选手经真实 WireGuard 解题 → 计分/错误 flag/归档清理 |
| `make e2e-closed-loop` | `tests/e2e/test_closed_loop.py` | 唯一一次跨全部层的确定性闭环：导入 → 认证 → 切换 → 检查点 → 观测导出 → 归档 |
| `make e2e-boundaries` | `tests/e2e/test_boundaries.py` | 未开赛/过窗、entry-only、admin-only、Apply 失败的资源所有权 |
| `make e2e-access` | `tests/e2e/test_access.py` | 数据面重启恢复、跨队隔离、旧租约不复活 |
| `make e2e-scenario-release` | `tests/e2e/test_scenario_release.py` | 赛题前置条件、统一关闭/开放、真实接入撤销 |
| `make e2e-release-lifecycle` | `tests/e2e/test_release_lifecycle.py` | 释放/重置生命周期，仅用测试自有的 Alpine 容器，`E2E_RECONCILE_WORKERS>=2` |
| `make e2e-admin-environment-control` | `tests/e2e/test_admin_environment_control.py` | 管理员暂停/恢复/归档，撤销接入、保留成绩与兄弟环境 |
| `make e2e-resource-execution` | `tests/e2e/test_resource_execution.py` | 资源隔离、同一回执的 API 重启恢复，`E2E_RECONCILE_WORKERS>=2` |
| `make e2e-adversarial` | `tests/e2e/test_adversarial_shared.py` | 真实红蓝共享 Match：席位、flag、蓝队只读与观测 |

### 2.2 赛题与解题

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-offensive-full` | `tests/e2e/test_offensive_full.py` | offensive 全流程：攻击、记分、自助重置、蓝队遥测、清理 |
| `make e2e-office-intranet` / `-v2` | `test_office_intranet*.py` | L3 办公内网六/七 flag 全链、蜜罐假 flag 拒绝 |
| `make e2e-office-intranet-reset` / `-v2-reset` | `test_office_intranet*_reset.py` | 重置换代：旧 flag 失效、不重复计分、旧代释放 |
| `make e2e-office-intranet-v2-pause-resume` | `test_office_intranet_v2_pause_resume.py` | 暂停/恢复保留 flag 与成绩、轮换接入 |
| `make e2e-office-intranet-multi` | `test_office_intranet_multi.py` | 三队并发各自 13 节点拓扑、独立 /24、互不串扰 |
| `make e2e-office-intranet-v2-dsh` | `test_office_intranet_v2_dsh.py` | 真实模型攻击与 prompt 安全评测 |
| `make e2e-dsh` | `tests/e2e/test_dsh.py` | headless dsh 经真实数据面的最小闭环（`e2e-deploy` 的前置） |

### 2.3 观测、恢复与容量

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-observability` | `tests/e2e/test_observability.py` | 真实 Tetragon → 拓扑文件/Loki → 鉴权网关与进程指标 |
| `make e2e-observation-export` | `tests/e2e/test_observation_export.py` | Loki 不可用时经鉴权代理读取并导出归档 |
| `make e2e-recovery` | `tests/e2e/test_recovery.py` | 用真实备份工具与真实数据库做离线恢复 |
| `make e2e-failure-recovery` | `tests/e2e/test_failure_recovery.py` | 三起现场事故：首次 Apply 失败、Apply 中杀 host-supervisor、重置时旧代释放失败 |
| `E2E_CAPACITY=1 make e2e-capacity` | `tests/e2e/test_capacity.py` | 1/2/4 worker 固定队列的启动与清理耗时样本，不是 SLO |

### 2.4 多宿主

| 命令 | 文件 | 场景 |
| --- | --- | --- |
| `make e2e-multihost` | `tests/e2e/test_multihost.py` | 控制面在宿主、两个 Firecracker worker 各一套 Sysbox；完整比赛、放置、接入、观测、重置、归档清理 |
| `make e2e-multihost-failures` | `tests/e2e/test_multihost_failures.py` | worker 上首次 Apply 失败后重建并在原 worker 释放；释放反复失败时在 worker 上应急 Destroy 后自行推进 |
| `make e2e-multihost-deploy` | `tests/e2e/test_multihost_deploy.py` | 2 worker × 3 题 × 3 队，headless dsh 逐题解题与切换，蓝队 observer 环导出，A/B 榜，归档清理 |
| `make e2e-worker-admission` | `tests/e2e/test_worker_admission.py` | 故意缩小的 2×5 vCPU lab：第三套 3 vCPU 环境被 worker 拒绝后，控制面等待/重试而不是重建 |

### 2.5 专用、压力与外部

`tests/e2e/test_soak.py`（10 队 30 分钟生命周期）、`test_capture_pressure.py`、`test_prequeue_*.py`、`test_agent_crash.py`、`test_observation_alerts.py` 只允许在私有 daemon 上串行运行。`test_vm.py`（`make e2e-vm`）需要显式 VM 配置；`test_live.py`（`make e2e-live`）只针对预先配置的真实端点，使用 `E2E_TOKEN_FILE`，不创建或清理任何资源。

Sysbox 仓的同批事故复现是 `make test-incident-e2e`；本机回收/围栏的验收在可丢弃宿主上通过 `go test -c -o /tmp/sysbox-fence-observer.test ./pkg/hostexec` 构建后运行，结果记录在[变更记录](CHANGELOG.md)与交接文档中。

## 3. 冲突目录

每行是一个真实出现过的分布式冲突，或由它直接推导出的同类条件。新增事故时先在这里加行，再补用例。

| 冲突 | 触发方式 | 覆盖 | 断言与证据 |
| --- | --- | --- | --- |
| worker 资源准入拒绝（CPU/内存已满） | 三队同时进入 3 vCPU 赛题，单台 worker 只能放一份；Sysbox 在创建 Run 前返回 409 `capacity admission rejected` | `e2e-worker-admission`；Go 适配器/ reconcile 单测 | apply 保持 `pending`、错误码 `worker_admission_refused`、诊断 `waiting_for_worker`；无 `rebuild`、generation 仍为 0；两个放得下的环境保持 ready |
| 容量拒绝被误判为 payload 冲突 | 同上（旧实现把所有 409 当内容冲突） | 同上；`TestSubmitApplyDistinguishesAdmissionRefusalFromPayloadConflict` | 不再出现 `apply_payload_conflict`/`blocked`/重建；payload 冲突仍映射为 `ErrApplyPayloadConflict` |
| 首次 Apply 在 worker 上失败 | 在 worker guest 内创建带标签的障碍容器，让 build 失败 | `e2e-multihost-failures`、`e2e-failure-recovery` | 环境重建并重新 ready；失败的旧代在原 worker 上释放；运行视图诊断可读 |
| Apply 执行中 host-supervisor 被杀 | 在 Apply 进行中杀掉 worker 的 host-supervisor 进程 | `e2e-failure-recovery`；Sysbox `test-incident-e2e` | 旧执行产生停止回执、授权结束；重置/重建不再被 409 挡住 |
| 策略证据身份冲突（netns inode 复用） | 旧证据只按 inode + 策略名识别，新环境命中旧记录 | Sysbox `policy_lifetime_test.go`、policy evidence 单测；`test-incident-e2e` | 证据按命名空间生命周期区分；缺 lifetime 的旧证据直接拒绝，不回退 inode |
| 旧代释放在 worker 上反复失败 | 用外来容器占住网络端点，使 Destroy 失败 | `e2e-multihost-failures`、`e2e-failure-recovery` | 控制面按退避重试；诊断升级为 `needs_recovery`；在原 worker 上应急 Destroy 后自行推进 |
| 切题窗口内新旧环境短暂并存 | 切题先撤销旧租约，数据面 Destroy 异步完成；Sysbox 与放置负载都按未释放计入 | `e2e-multihost`、`e2e-multihost-deploy`、`e2e-worker-admission` | 新环境最终 admit；容量不足时表现为等待而不是失败；旧代最终释放 |
| 没有可选 worker / 已放置 worker 不可达 | 清单为空、全部 cordoned、或放置记录指向已删除的 worker | `e2e-multihost`；placement/适配器单测 | 未放置时不发送请求（`placement_unavailable`）；已放置的拓扑只发往原 worker，不猜测、不改发 |
| 多 worker 下没有放置记录 | 升级前遗留拓扑、清单变化 | 适配器单测；`e2e-multihost` 的清理断言 | 未记录时不猜归属；只有所有 worker 目录都表示不存在才认定不存在 |
| 归档时仍有未完成清理 | 归档时存在未释放拓扑/失败释放 | 各真实套件的 `cleanup_assertions`、`e2e-closed-loop` | 归档后无 topology、容器、租约、包、网段残留 |
| 观测证据缺失/截断/续传失败 | 中断导出、Loki 不可用、manifest 前缀变化 | `e2e-observation-export`、`e2e-observability`、`tests/e2e/unit/test_export.py` | 缺失/截断是错误而不是空结果；续传绑定已提交前缀与偏移 |
| 重置并发、配额与旧包失效 | 玩家/管理员同时请求、旧 token 重放、旧代 flag 提交 | `e2e-office-intranet*reset`、`e2e-failure-recovery`、reset 单测 | 旧 flag 判错、不重复计分；旧会话/包失效；配额与幂等冲突有明确 409 |
| 接入隔离与旧租约 | 数据面重启、跨队请求、撤销后重连 | `e2e-access`、`e2e-boundaries` | 已发放接入恢复、撤销不复活；跨队不可读写 |
| 资源执行 API 重启 | 同一回执下重启控制面/资源执行 API | `e2e-resource-execution`、`e2e-release-lifecycle` | 不换 key、不重复副作用；持久 journal 推进 |
| 观察者/蓝席进度投影串队 | 队伍进度页同时返回观察到的红队 lane | `test_progress.py::test_red_lanes_are_the_teams_own_problems_only`；`e2e-multihost-deploy` | 只统计本队 `role=red` 的 lane；观察者与蓝席 lane 不计入 |

## 4. 新增冲突的步骤

1. **先定性**：属于放置/准入、执行授权与停止回执、释放与清理、观测证据、访问与租约、计分/重置中的哪一类；决定放在单宿主还是多宿主套件。
2. **先复现**：在隔离栈上用它自己的资源制造条件；记录期望的控制面状态（apply 状态、诊断、generation、错误码），而不是只看 HTTP 状态码。
3. **区分“失败”与“等待”**：可重试的容量/可达性条件必须保持 `pending` 并退避；只有不可变 payload 冲突或已验证的收敛失败才进入 `blocked`/重建。
4. **补单测与真实用例**：纯分类逻辑用 Go 单测固定；跨进程/跨宿主的行为放进对应 `e2e-*`，并用 `Evidence`/断言留下可核对的证据。
5. **写回本页**：在上表增加一行，注明套件、触发方式和断言。
6. **保持可重复**：不依赖模型输出；dsh 只用于部署级验收。私有 daemon/压力条件必须显式启用并串行。

## 5. 已知缺口

- **放置只按环境数**：`capacity` 是环境上限，vCPU/内存准入在 worker 的 Sysbox；控制面不会因一次拒绝改放别的 worker。舰队按聚合总量估算仍可能在单台装箱时不足，此时表现为 `waiting_for_worker`，需要运维扩容或腾挪。
- **归档遇到等待中的 apply**：`archiveDurable` 会继续推进该 apply；如果它因容量永远无法被接纳，归档清理会一直等待到 apply 的提供方截止时间，目前没有“证明目录不存在后放弃未受理 apply”的路径。
- **重置没有人工超时**：释放无法证明时 reset 会保持 pending；这是“无证据不放手”的安全语义，但需要运维介入，且没有自动升级为失败状态。
- **部分套件不在 CI**：私有 daemon、容量采样、soak、VM、live 需显式启用；它们的通过只对那次运行有效。
