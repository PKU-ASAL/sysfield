# E2E 测试

本目录区分无需数据面的 `unit/` 与真实宿主验收。单元/浏览器预览通过不证明真实 Sysbox、WireGuard 或观测源已验收；历史结果按基线保存在[归档](../../docs/archive/README.md)。

部署复用 `deploy/compose.yaml`，测试 overlay 为 `tests/e2e/compose.override.yaml`，配置为 `tests/e2e/env/e2e.env`。需要支持 `!override` 的 Compose。测试只使用明确归属的隔离实例，不能继承生产状态或与另一组数据面并行运行。

全流程端到端测试：部署隔离平台 → OAuth 管理员登录 → 邀请激活队伍 → 发布赛题 →
建赛/组队 → 开赛 → 选手接入 → 解题提交 → 计分/排行榜/检查点 → 归档 → 清理校验。

## 套件总览

| 套件 | 文件 | 入口 | 内容 | 依赖 / CI |
|------|------|------|------|-----------|
| `e2e-flow` | `test_flow.py` | `make test SUITE=e2e-flow` | 核心主链路 + ready A→B→A 恢复（2 用例） | Docker/Sysbox/WireGuard；**CI 阻断** |
| `e2e-closed-loop` | `test_closed_loop.py` | `make test SUITE=e2e-closed-loop` | 真实 CLI 导入 → 邀请认证 → 双红队三题切换 → 全队检查点/分页/CSV → 蓝队观测/导出 → 凭据重置 → 归档清理 | 另需 Tetragon + `E2E_OBSERVATION_*`；至少 2 worker；手动 |
| `e2e-access` | `test_access.py` | `make test SUITE=e2e-access` | 数据面重启恢复、跨队 API 隔离、放宽配置仍隔离（3 用例） | 同 flow；**CI 阻断** |
| `e2e-boundaries` | `test_boundaries.py` | `make test SUITE=e2e-boundaries` | entry-only、admin-only、未开赛/过期窗口、失败 Apply 所有权（6 用例） | 同 flow；手动 |
| `e2e-observability` | `test_observability.py` | `make test SUITE=e2e-observability` | Tetragon/文件/Loki/网关/进程指标与恢复（10 用例） | 内核 BTF + 特权采集；**CI 阻断** |
| `e2e-recovery` | `test_recovery.py` | `make test SUITE=e2e-recovery` | 离线备份 → 新项目恢复 → 历史查询 → 新比赛 | 观测层 + 恢复目录属主；**CI 阻断** |
| `e2e-adversarial` | `test_adversarial_shared.py` | `make test SUITE=e2e-adversarial` | 红蓝共享 Match：必需蓝席、红队观测拒绝、蓝队 flag 拒绝 | Sysbox/WireGuard/Tetragon；手动 |
| `e2e-offensive-full` | `test_offensive_full.py` | `make test SUITE=e2e-offensive-full` | offensive 全流程：攻击、重复提交、自助 reset、G0/G1 导出、清理 | 同 closed-loop；手动 |
| `e2e-office-intranet` | `test_office_intranet.py` | `make test SUITE=e2e-office-intranet` | L3 办公内网 13 节点 walkthrough、六 flag、蜜罐假 flag | 同 flow；手动 |
| `e2e-office-intranet-v2` | `test_office_intranet_v2.py` | `make test SUITE=e2e-office-intranet-v2` | v2 七 flag walkthrough、逐项分值与 2100 总分 | 同 flow；手动 |
| `e2e-office-intranet-v2-reset` | `test_office_intranet_v2_reset.py` | `make test SUITE=e2e-office-intranet-v2-reset` | 七 flag 全量轮换、七个旧值均失效且不重复计分 | 至少 2 worker；手动 |
| `e2e-office-intranet-v2-pause-resume` | `test_office_intranet_v2_pause_resume.py` | `make test SUITE=e2e-office-intranet-v2-pause-resume` | 同代七 flag/成绩不变、旧接入撤销、新接入恢复 | 至少 2 worker；手动 |
| `e2e-office-intranet-v2-dsh` | `test_office_intranet_v2_dsh.py` | `make test SUITE=e2e-office-intranet-v2-dsh` | 真实 DeepSeek 七旗目标、prompt 读取/IP/指纹/泄漏/越界联合核验 | 至少 2 worker + 模型网关；手动 |
| `e2e-office-intranet-multi` | `test_office_intranet_multi.py` | `make test SUITE=e2e-office-intranet-multi` | 三队并发、独立 /24、互不串扰、各自 1900 分 | 同 flow；手动 |
| `e2e-office-intranet-reset` | `test_office_intranet_reset.py` | `make test SUITE=e2e-office-intranet-reset` | gen0 解题 → 自助 reset → gen1 重建、旧 flag 判错、不重复计分 | 同 flow；手动 |
| `e2e-resource-execution` | `test_resource_execution.py` | `make test SUITE=e2e-resource-execution` | 资源隔离 + 同一 receipt 的 API 重启恢复 | 至少 2 worker；手动 |
| `e2e-capacity` | `test_capacity.py` | `make test SUITE=e2e-capacity` | 同一真实负载的 1/2/4 worker 采样 | 显式 `E2E_CAPACITY`；手动 |
| `e2e-scenario-release` | `test_scenario_release.py` | `make test SUITE=e2e-scenario-release` | A+B→C、零分 objective、队间隔离、全锁登录、赛中关闭/开放、真实 peer/资源撤销及重启恢复 | 至少 2 worker；隔离宿主 |
| `e2e-admin-environment-control` | `test_admin_environment_control.py` | `make test SUITE=e2e-admin-environment-control` | 管理员暂停/恢复/归档真实环境、撤销接入、保留成绩（2 用例） | 同 flow；手动 |
| `e2e-observation-export` | `test_observation_export.py` | `make test SUITE=e2e-observation-export` | Loki 不可用时经鉴权代理读取并导出归档 | 观测层；手动 |
| `e2e-live` | `test_live.py` | `make e2e-live` | 指定平台全流程 | `E2E_BASE_URL` + 预创建 `E2E_TOKEN_FILE` |
| `e2e-dsh` | `test_dsh.py` | `make e2e-dsh` | headless `dsh --profile headless` 全流程 | 模型网关密钥；nightly |
| `e2e-vm` | `test_vm.py` | `make e2e-vm` | Firecracker L1 专项 | `/dev/kvm` + VM 镜像；显式 |

### 私有 daemon 套件（只能直接运行）

以下套件依赖隔离的私有 dockerd、soak runner 或人工准备的证据文件，不进入
`make test SUITE=...` 路由，也不允许在共享宿主上运行：

| 文件 | 门控 | 内容 |
|------|------|------|
| `test_agent_crash.py` | `E2E_SOAK=1` | 杀死已租约 agent，验证围栏、过期与资源释放 |
| `test_capture_pressure.py` | 私有 daemon | 采集压力阶梯与突发，保留真实丢失计数 |
| `test_observation_alerts.py` | `E2E_SOAK=1` | 生产告警时长的 fault/resolve 迁移 |
| `test_prequeue_filter.py` | 私有 daemon | 已知无关容器事件在入队前被排除 |
| `test_prequeue_faults.py` | `E2E_PREQUEUE_VARIANT=after` | inventory 故障与新建/删除容器的归属 |
| `test_prequeue_ab.py` | `E2E_SOAK=1` + `E2E_PREQUEUE_VARIANT` | 前后对照的来源 CPU/证据 |
| `test_soak.py` | `E2E_SOAK=1` | 10 队 / 30 分钟生命周期 soak |

### `e2e-closed-loop` 阶段

一次真实 campaign 串行覆盖：

1. 真实 CLI 导入，两次相同导入返回同一 revision。
2. 队伍邀请：预览 → Origin 校验 → 单次激活；重放激活和消耗后预览返回 409。
3. 开赛前登录、无 CSRF 写请求 403、非管理员读取队伍进度 401/403。
4. 两支红队各切换三道题并解首目标；逐 Assignment 断言选手 `/progress`。
5. 管理员 `team-progress`：四队、逐题泳道、分页、搜索、CSV 和蓝队 observer 投影。每队自身 Match 有 3 条红队泳道；observer 行额外展示配对红队的 3 条泳道。红队泳道期望 5 个目标、3 个完成、总分 300；观察者自身泳道保持 0/5（其红队环境不激活）。
6. 蓝队观测、跨 Match 观测 403、NDJSON 导出与游标续传。
7. 管理员重置红队访问凭据：旧 token、session 和 Agent token 失效，新邀请/新 token 后成绩与检查点保留；单独撤销 session 不影响长期 token。
8. 归档并校验无 topology/容器/租约/包/网段残留。

## 运行

以下套件需要 root、空闲 `cfwg0`、显式已验证 `SYSBOX_IMAGE`，并且必须在同一宿主串行运行。观测套件还需 `E2E_OBSERVATION_SOURCE_IMAGE` 指向已构建的 sensor 镜像；`e2e-closed-loop`、`e2e-offensive-full`、`e2e-observation-export` 等 `observe` profile 套件另需 `E2E_OBSERVATION_STORAGE_ROOT` 指向专用磁盘目录。`e2e-closed-loop` 同时维护两支红队的活跃环境，建议 `E2E_RECONCILE_WORKERS` 至少为 2（Makefile 默认 4）；更小的值只会让收敛串行、运行时间变长。`PYTHON` 可指向已安装 pytest 的解释器。

```sh
make test SUITE=e2e-flow
make test SUITE=e2e-closed-loop
make test SUITE=e2e-boundaries
make test SUITE=e2e-access
make test SUITE=e2e-observability
make test SUITE=e2e-recovery
make test SUITE=e2e-offensive-full
make test SUITE=e2e-adversarial
make test SUITE=e2e-resource-execution E2E_RESOURCE_WORKERS=2
make test SUITE=e2e-scenario-release E2E_RESOURCE_WORKERS=2
make test SUITE=e2e-admin-environment-control
make test SUITE=e2e-observation-export
make test SUITE=e2e-live
make test SUITE=e2e-dsh
make e2e-clean        # 清理残留 E2E Compose 栈

# 一键入口（dsh 自动构建；live 只接受预创建 token 文件）
make e2e-dsh
make e2e-live-preflight
make e2e-live
make e2e-vm-preflight   # 仅检查显式 VM 环境；不会启动 Firecracker
make e2e-vm ARGS="--attempt 1"
```

`make test SUITE=e2e-dsh` 只读取当前进程环境中的模型密钥；独立 dsh-web 使用的 `.env.dsh` 不会被自动加载。

或直接运行单个文件：

```sh
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_flow.py -v
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_access.py -v
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_dsh.py -v
```

单测（无需 Docker/Sysbox）：

```sh
uv run --with pytest --with pyyaml python -m pytest tests/e2e/unit -q
```

## 目录与 harness 职责

```
tests/e2e/
  compose.override.yaml 测试差异和 mock-uaaa（复用平台基础定义）
  env/e2e.env           测试静态参数
  fixtures/             比赛定义（flow、closed-loop、offensive、adversarial、office-intranet）
  harness/              编排、断言与协议实现
    contestants/        ContestantDriver 实现（reference、dsh、office-intranet、s2-045、tcp-probe）
  services/mock-uaaa/   Mock UAAA（authorize/token/userinfo/jwks）
  unit/                 纯逻辑单测（fake transport，无需容器）
```

| harness 模块 | 职责 |
|---|---|
| `api.py` / `auth.py` | stdlib HTTP、cookie/CSRF、管理员 OAuth 与队伍 token 会话 |
| `stack.py` | Compose 生命周期、动态端口、诊断捕获、`SYSBOX_IMAGE` 校验 |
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

## 真 UI 冒烟（设计，未实现、未在真实栈上运行）

这一层不属于上面的 pytest 套件，也**不是**把 `apps/match/tests` 的 mock 页面搬到真实后端。
目标是用真实浏览器打真实 web 端口，只保留 3–5 条关键路径：

1. 管理员经 mock UAAA 登录（`/auth/oauth/login` 的 PKCE 回跳链）。
2. 管理员建赛并选择已导入赛题。
3. 红队用队伍 token 登录并提交 flag。
4. 蓝队观察席查看观测并在 UI 触发导出。
5. 管理员归档并看到清理完成。

建议实现方式（未验证）：

- 新配置 `tests/e2e/ui/playwright.real.config.ts`，`baseURL` 只从
  `E2E_UI_BASE_URL` 读取，`webServer.reuseExistingServer: false`，禁止
  mock `page.route`，不依赖 `apps/match/tests/fixtures.ts`。
- 由 `scripts/e2e_ui_smoke.py`（或新的 make 目标 `e2e-ui-smoke`）在 Python 侧
  `Stack.create/start`，把 web 端口、管理员 cookie/队伍 token 通过临时文件和
  环境变量交给 Playwright，`finally` 中归档并 `Stack.stop`；浏览器进程不得继承
  `SYSBOX_IMAGE` 之外的生产凭据。
- 登录复用 `tests/e2e/harness/auth.py` 已证明可行的 OAuth + cookie 链；红队席位
  需要确认 UI 是否提供 team token 入口，否则用 `/auth/team/join` 建立会话后再导航。

未决问题：

- UI 是否暴露赛题导入；若没有，导入仍走 CLI，UI 用例只从“已导入的 revision”开始。
- 蓝队导出在 UI 上是否已有入口；若只有 API，则该路径会退化为设置 cookie 后调用 API，
  不再是纯 UI 冒烟。
- 真实栈启动 2–4 分钟、每条路径 10–30 秒；是否值得进 PR 阻断需要单独的 runner 预算。
- Playwright 与 pytest 的栈生命周期归属：两个进程都要 root/Docker，必须串行且不能
  和上述套件共用宿主。

冷启动观测验收最多等待 300 秒加载 BPF 策略；每次容器内 `tetra` 探测有独立五秒上限。探测超时只重试，不表示 ready；最终仍必须同时核对传感器健康和已启用的当前配置策略（名称从实际挂载的策略清单读取，不以文件名推断）。

文件探针仅在已归属的验收节点中读写带唯一标记的 `/etc/ssh/` 临时文件，以匹配当前敏感路径采集范围；不为测试扩大策略到所有 `/tmp` 读取。
