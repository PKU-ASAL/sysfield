# 测试与验收

## 选择验证范围

命令从仓库根目录执行。先运行受影响模块的测试，再完成相应检查；跳过、取消或排队不算通过。

| 修改范围 | 验证 |
| --- | --- |
| 文档 | `pnpm check:docs` |
| 任一前端或共享包 | `pnpm build`、`pnpm check`、`pnpm lint` |
| 比赛 UI | `pnpm --filter @sysfield/match test:browser`、`pnpm --filter @sysfield/match format:check` |
| Go 服务 | `make build-api`、`make test-unit`；并发修改增加 `go test -race` |
| 数据库与迁移 | `make test-db`；它创建并回收一次性 PostgreSQL，不使用部署 `.env` |
| Python / 测试编排 | `python3 -m pytest tests/python tests/e2e/unit -q` |

`make build` 构建服务与前端；`make check` 运行 Go vet、前端 lint/格式/类型检查及文档检查。两者不能代替数据库、浏览器或真实环境测试。

真实数据面验收只在归属明确、空闲的隔离宿主上串行执行，要求已验证的 Sysbox 镜像和独立观测盘，详见下文真实数据面约束。本地开发或文档修改不应触发生产清理。

## 真实数据面

`tests/e2e/unit/` 无需数据面，真实宿主验收另行执行。单元/浏览器预览不证明 Sysbox、WireGuard 或观测源通过实机验收；历史结果从 Git 追溯，重要变化见[变更记录](CHANGELOG.md)。

部署复用 `deploy/compose.yaml`，测试 overlay 为 `tests/e2e/compose.override.yaml`，配置为 `tests/e2e/env/e2e.env`。需要支持 `!override` 的 Compose。测试只使用明确归属的隔离实例，不能继承生产状态或与另一组数据面并行运行。

全流程端到端测试：部署隔离平台 → OAuth 管理员登录 → 邀请激活队伍 → 发布赛题 →
建赛/组队 → 开赛 → 选手接入 → 解题提交 → 计分/排行榜/检查点 → 归档 → 清理校验。

## 套件选择

分层、套件分类与真实环境冲突目录见[真实环境冲突与测试目录](e2e-conflicts.md)。套件映射与参数以 [Makefile](../Makefile)、[测试目录](../tests/e2e/) 和 [.gitea/workflows](../.gitea/workflows/) 为准，避免另维护一份用例数量清单。PR 工作流串行运行核心流程、接入、观测与恢复；其余套件是否启用须核对当前配置。跳过、取消或未调度不算通过。

多宿主验收是 `make e2e-multihost`：控制面运行在本机，执行宿主是 Firecracker guest，按[多宿主运行](distributed-runtime.md#worker-宿主)的运维步骤加入，然后在 worker 上跑完一场比赛（放置、接入、flag 与 A/B 榜、观测、重置、归档与清理），并要求证据通过验收清单。它需要 KVM、运维预先创建的管理桥与 TAP、worker 内核和 rootfs 制品（见 [worker guest 制品](../deploy/test/worker-vm/README.md)），以及描述这些内容的私有文件 `E2E_WORKER_LAB`（示例见 `tests/e2e/env/worker-lab.example.json`）；不需要 root。guest 没有 KVM，只能运行 Docker 赛题。每次运行在 lab 的 `run_root` 下留下 `evidence.json`，记录每个 worker 实际通过的检查。`run_root` 存放 guest 的磁盘文件，应放在不与其他负载争用的盘上：该盘繁忙时 worker 的 Sysbox 会停顿到执行授权过期，环境启动被取消（运行前可看 `/proc/pressure/io`）。

资源执行验收至少使用两个 worker。依赖私有 daemon 的压力、故障与 soak 测试只能在独占隔离宿主执行，不进入共享数据面任务。保留真实丢失计数，不用传感器存活替代完整性证据。

多宿主上的失败场景是 `make e2e-multihost-failures`，条件与 `e2e-multihost` 相同：环境的首次 Apply 在 worker 上失败后重建并在原 worker 上释放；释放反复失败时在该 worker 上应急销毁，控制面自行推进。
部署级验收是 `make e2e-multihost-deploy`（`tests/e2e/test_multihost_deploy.py`）：条件与 `e2e-multihost` 相同，另需构建 `sysfield-dsh-headless:test` 并提供 `DEEPSEEK_API_KEY`/`LLM_API_KEY`（仓库根存在 `.env.dsh` 时目标会自动加载；`make e2e-dsh CONFIG=.env.dsh` 也可用同一文件）。网关的模型目录与 dsh 内置默认不同时用 `E2E_DSH_MODEL` 指定模型（例如校内网关用 `deepseek-v4-pro`）。两 worker、三支队伍、三道 L1/L2 赛题；每队用 headless dsh 经真实 WireGuard 数据面按顺序解题并切换，蓝队以 observer 环导出被观察环境的归档并校验与 worker 归档前缀一致，A 榜与 B 榜（环境默认扣减 + objective 覆盖）及归档清理都要通过。`E2E_DEPLOY_DRIVER=reference` 只用于无模型凭据时的接线冒烟，不是验收结果；证据写在 lab 的 `run_root/deployment-evidence.json`。

事故重现是 `make e2e-failure-recovery`（`tests/e2e/test_failure_recovery.py`）：在隔离栈上制造曾经让真实环境停摆的三种故障——首次 Apply 在网络建好后失败、Apply 进行中 host-supervisor 进程被杀、重置时旧代释放在 worker 上失败一次——并要求环境重新就绪、旧代在宿主上无残留、运行视图给出诊断。它只用本套件自己创建并打标的 Docker 对象制造障碍，需要 root（接入数据面），单机单 Sysbox。Sysbox 一侧同一批事故的重现是其仓库的 `make test-incident-e2e`。

容量准入回归是 `make e2e-worker-admission`（`tests/e2e/test_worker_admission.py`）：从 `E2E_WORKER_LAB` 派生一个故意缩小到每台 5 vCPU 的 lab（`E2E_ADMISSION_VCPU` 可覆盖），三队三题推进到 3 vCPU 的第三题。第三套环境必然被 worker 在创建 Run 前拒绝；断言 apply 保持 `pending`、错误码 `worker_admission_refused`、诊断 `waiting_for_worker`，没有 `rebuild`、generation 仍为 0，而放得下的两套环境保持就绪。它不归档比赛：第三题按设计一直等待，fixture 销毁整个临时栈，不触碰运行之外的资源。

### 多宿主测试布局

- 控制面层（无 profile 的服务）用 docker compose 运行在宿主上，不需要 root，不运行 Sysbox。
- 每个 worker 是一台 Firecracker guest，自带一套完整的 Sysbox 和 worker 栈；worker 之间、worker 与控制面之间不共享 Sysbox 状态或密钥，控制面的数据库凭据和 `SYSFIELD_MASTER_KEY` 不在 worker 上。套件要求恰好两个 worker，不能用同一宿主上的两个 agent 冒充。
- guest 用 `scripts/worker_bundle.py` 生成的 worker 包部署，不需要仓库 checkout；制品与管理网络见 [worker guest 制品](../deploy/test/worker-vm/README.md)。
- 参赛者客户端是 worker guest 内的一个网络命名空间。guest 不设默认路由，只能到达管理网段。
- guest 内没有 KVM，验收只能用 Docker 赛题。宿主是共享机器，控制面容器与其他项目的负载同处一机；对时序敏感的压力与容量验收不在这套布局内。

worker 的提供方式在 `tests/e2e/infrastructure/`，`WorkerProvider` 只有 `provision/inspect/destroy`，物理机 provider 将来实现同一接口。它只停止和删除记录在本次运行目录 `owner.json` 里、由它自己创建的资源：进程归属由 PID、内核启动时间和命令行中的配置路径共同确认；TAP 和桥属于运维，只检查不创建不删除；按反向顺序回收，清理失败不覆盖原始异常，归属不匹配时拒绝删除。

## 目录与 harness 职责

```
tests/e2e/
  compose.override.yaml 测试差异和 mock-uaaa（复用平台基础定义）
  compose.multihost.yaml 控制面不带本机执行宿主时的测试差异
  env/e2e.env           测试静态参数
  fixtures/             比赛定义（flow、closed-loop、offensive、adversarial、office-intranet）
  harness/              编排、断言与协议实现
  infrastructure/       worker 宿主的提供方式：规格与生命周期、Firecracker、guest 命令通道、lab 配置
    contestants/        ContestantDriver 实现（reference、dsh、office-intranet、s2-045、tcp-probe）
  services/mock-uaaa/   Mock UAAA（authorize/token/userinfo/jwks）
  unit/                 纯逻辑单测（fake transport，无需容器）
```

| harness 模块 | 职责 |
|---|---|
| `api.py` / `auth.py` | stdlib HTTP、cookie/CSRF、管理员 OAuth 与队伍 token 会话 |
| `stack.py` | Compose 生命周期、动态端口、诊断捕获、`SYSBOX_IMAGE` 校验 |
| `multihost.py` | 控制面加远端 worker 的布局：按运维步骤登记、注册并启动 worker 栈，汇总各 worker 的清理断言 |
| `campaign.py` | `CompetitionFlow` 管理员状态机（prepare/open/wait_ready/archive/wait_cleanup）与 fixture 解析 |
| `package.py` | 接入包下载、安全解压、assignment 级 bearer 凭据 |
| `scenario_cli.py` | 真实 `./sysfield scenario import` 与 Netscape cookie 文件 |
| `cleanup.py` | 归档后五项不变量：无 topology/容器/租约/包/网段 |
| `report.py` | stage 记录与脱敏 |
| `wait.py` | 唯一轮询原语（truthy、瞬时错误重试、超时消息） |
| `export.py` | 有界 NDJSON 观测导出：chunk/checkpoint/cursor/snapshot 规则 |
| `progress.py` | 管理员队伍检查点分页/搜索/CSV 与选手逐题进度 |
| `invitations.py` | 邀请预览、单次核销与 Origin 边界 |
| `assignments.py` | 选手 assignment 就绪等待与 flag 提交 |
| `scoreboard.py` | 排行榜行/分数查询 |
| `observability.py` | Tetragon/Loki/文件/Prometheus 探针（复用 `wait.py`） |
| `netns.py` / `wgconf.py` | WireGuard 网络命名空间与配置改写 |
| `recovery.py` / `live.py` | 恢复与 live 客户端 |
| `contestants/` | `ContestantDriver` 实现 |

## 约束

- 唯一 mock 是 UAAA 上游；sysfield-match、PostgreSQL、Sysbox、Docker topology、
  WireGuard、赛题、team token、接入包、Agent token、提交、计分、排行榜、归档
  清理全部用真实实现。
- 每次运行使用唯一 Compose project、动态端口、tmpfs 数据与唯一 campaign ID。
- 每个隔离栈自动生成独立的 WireGuard 控制凭据，仅交给 `api` 和 `access` 服务。
- 成功默认清理；失败保留脱敏日志（team token、API token、WireGuard 私钥、flag
  原文不出现在日志或报告里）。
- `e2e-dsh` 最多两次独立 Agent 尝试，每次新 workspace；不得回退到 reference
  solver。
- 运行需要宿主具备 wg-quick、ip、/dev/net/tun、root 与网络管理能力；套件自行启动数据面。已有 `cfwg0` 时 `Stack.start()` 会
  拒绝启动，避免与开发平台冲突。
- 调试数据面失败时可设置 `E2E_KEEP_STACK=1` 保留失败栈、比赛和 topology；默认测试结束自动归档并删除容器、网络和临时卷。调试完成后必须手动归档/销毁。
- 若需要验证本地 Sysbox 修复，可先构建 `sysbox:sysfield-current`，再通过 `SYSBOX_IMAGE=sysbox:sysfield-current` 传给 E2E；不要把本地镜像名写入默认 Compose 配置。

## 安全清理范围

e2e-clean 只删除严格匹配生成格式的 E2E Compose 项目标签资源，清单读取失败时不开始删除；正常停止容器后再删除，允许 WireGuard 清理防火墙规则。没有该标签的 Sysbox 动态容器、网络和共享 dsh 网络会保留。

需要时先按已知的精确 topology 做归档/销毁，再清理 Compose 栈；不得按全局 cf- 前缀批量删除。命令成功只代表其项目标签资源清理完成，不代表未标记的动态环境全部释放。

## B 榜 API 更新闭环

`services/match/internal/adapter/postgres/bscore_test.go` 中的
`TestBScoreObjectiveUpdateThroughHTTP` 使用真实 HTTP server、服务凭据、PostgreSQL
和生产共用的定时 runner，通过 POST 发布比例并轮询 GET snapshot 等待应用，不手动触发 Tick。
覆盖环境默认、objective 覆盖、恢复默认、显式 0%、幂等冲突、跨比赛重放与撤销拒绝。
奖励由确定性数据库夹具准备，generation 切换也由夹具设置；该测试不证明真实 reset、
Sysbox/WireGuard、双 Firecracker 或外部分析检测链路通过。
随一次性数据库测试 `make test-db` 执行；B 榜页面另有 production-preview 浏览器测试。
